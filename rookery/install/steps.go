package install

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/issuer"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/mesh/hostsfile"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// ReadyTimeout bounds each wait for a service to come up.
const ReadyTimeout = 2 * time.Minute

// The stages of a Docker install's setup. The outer CLI runs files and
// config in a one-off setup service, then finish through the running
// serve, because the invite needs serve's socket.
const (
	DockerStageFiles  = "files"
	DockerStageConfig = "config"
	DockerStageFinish = "finish"
)

type step struct {
	name, plan string
	// docker is the Docker setup stage the step belongs to, or "" when it
	// only runs on a Linux host.
	docker string
	// dockerOnly marks a step that makes the files Docker mode's services
	// mount and a Linux host does not need.
	dockerOnly bool
	do         func(ctx context.Context) (string, error)
}

// Secret files, in the secrets directory.
const (
	sealKeyFile      = "seal.key"
	bootstrapFile    = "hub-bootstrap"
	caKeyFile        = "ca.key"
	identityCertFile = "identity.pem"
	identityKeyFile  = "identity.key"
	// adminLinkName holds the first administrator's invite link until
	// that account is active, in rookery serve's directory.
	adminLinkName = "first-admin-link.json"
)

func secretPath(name string) string { return filepath.Join(config.SecretsDir(config.DataDir), name) }

func (i *Installer) steps() []step {
	s := []step{
		{name: "account", plan: "the system account " + config.Account + ", which runs the hub and rookery serve", do: i.account},
		{name: "directories", plan: config.EtcDir + ", " + config.DataDir + " and its secrets directory", docker: DockerStageFiles, do: i.directories},
		{name: "binary", plan: "this binary as " + BinaryPath, do: i.binary},
		{name: "sparrow", plan: "the sparrow program of Sparrow " + SparrowTag() + " as " + SparrowPath + ", which runs the hub", do: i.sparrowStep},
		{name: "bun", plan: "Bun " + BunVersion + " as " + BunPath + ", for evaluating plugins and building their client halves", do: i.bunStep},
		{name: "bubblewrap", plan: "bubblewrap from Ubuntu's packages, when missing: the jail plugin definitions are evaluated in", do: i.bubblewrap},
	}
	if i.a.Mesh {
		s = append(s,
			step{name: "mesh", plan: "Nebula as " + MeshUnit + ", kept until every host has moved to the edge: the CAs, the lighthouse at " + i.a.ControlAddress().String() + ", the mesh's names in /etc/hosts", do: i.meshStep},
			step{name: "mesh files", plan: "the mesh's CAs, the control host's certificate and " + meshProfile, docker: DockerStageFiles, dockerOnly: true, do: i.meshFilesStep})
	} else {
		if n := i.a.Network(); n.Edge != "" {
			s = append(s, step{name: "names", plan: n.HubName + " and " + n.IdentityName + " at " + n.Bind + " in /etc/hosts, so this server reaches its edge by name", do: i.namesStep})
		}
		if n := i.a.Network(); n.Relayed() {
			s = append(s, step{name: "relay", plan: "pair with the relay at " + n.Relay + " when given its link, and run " + RelayLinkUnit + ", which carries the edge from it to " + RelayBind, do: i.relayStep})
		} else if relayLinked() {
			s = append(s, step{name: "no relay", plan: "stop " + RelayLinkUnit + " and forget the relay: the edge is no longer relayed", do: i.noRelayStep})
		}
	}
	s = append(s, step{name: "secrets", plan: "generate the keys and passwords, into files only root or rookery can read", docker: DockerStageFiles, do: i.secrets})
	if i.certified() {
		s = append(s, step{name: "certificates", plan: "a CA of Rookery's own (" + config.CAFile + "), and " + i.certPlan(), docker: DockerStageFiles, do: i.certificates})
	}
	s = append(s,
		step{name: "server config", plan: config.ServerFile + ", the hub's and rookery serve's", docker: DockerStageConfig, do: i.serverConfig},
		step{name: "systemd units", plan: HubUnit + " and " + ServeUnit + ", enabled and started", do: i.units},
		step{name: "hub and serve", plan: "wait until rookery serve is linked to the hub", docker: DockerStageFinish, do: i.waitLinked},
	)
	if i.a.Embedded() {
		s = append(s, step{name: "first administrator", plan: "an invite for " + i.a.AdminEmail + " as the first administrator of the sign-in at " + i.a.Issuer() + ", which rookery serve serves", docker: DockerStageFinish, do: i.firstAdmin})
	}
	if i.nest() {
		s = append(s, step{name: "nest", plan: i.nestPlan(), do: i.nestStep})
	}
	outside := "only SSH"
	if i.a.Mesh {
		outside += ", UDP " + strconv.Itoa(nebcfg.Port)
	}
	s = append(s,
		step{name: "firewall", plan: "nftables: " + outside + i.edgePlan() + " from outside" + i.guestPlan() + ", reverting by itself unless confirmed", do: i.firewall},
	)
	if !i.a.NoInvite && i.a.Mesh {
		s = append(s, step{name: "invite", plan: "a one-time invite for your own machine, valid for a day", docker: DockerStageFinish, do: i.inviteStep})
	}
	kept := s[:0]
	for _, st := range s {
		if i.o.InsideDocker {
			if st.docker == i.o.DockerStage {
				kept = append(kept, st)
			}
		} else if !st.dockerOnly {
			kept = append(kept, st)
		}
	}
	return kept
}

func (i *Installer) guestPlan() string {
	if !i.nest() {
		return ""
	}
	return ", and DHCP and DNS for the nest's machines on the Incus bridges"
}

func (i *Installer) edgePlan() string {
	n := i.a.Network()
	if n.Edge == "" {
		return ""
	}
	if n.EdgeOnMesh() {
		return " (the edge is on the mesh, through the relay at " + n.Relay + ")"
	}
	if n.Relayed() {
		return " (the edge comes through the relay at " + n.Relay + ", over a link this server dials)"
	}
	var tcp []string
	if n.EdgeTLS == EdgeACME {
		tcp = append(tcp, "80")
	}
	for _, p := range i.edgeTCP() {
		tcp = append(tcp, strconv.Itoa(p))
	}
	s := " and the edge at " + n.Edge + " ("
	if len(tcp) > 0 {
		s += "TCP " + strings.Join(tcp, ", ") + ", "
	}
	return s + fmt.Sprintf("TCP and UDP %d)", n.HubPort)
}

// edgeTCP are the TCP ports rookery serve listens on at the edge besides
// the hub's: the sign-in's, and port 443 for the hub's name where the
// sign-in does not share it.
func (i *Installer) edgeTCP() []int {
	var ports []int
	if i.a.Embedded() {
		ports = append(ports, i.a.Network().IdentityPort)
	}
	if f := i.hubFront(); f != nil && len(f.Listen) > 0 {
		ports = append(ports, 443)
	}
	return ports
}

// hubFront is how rookery serve carries the hub's WebSocket endpoint on
// port 443 under the hub's name (rookery.network.edge.edge_ports): on the
// sign-in's own listeners where it is at 443, on listeners of its own
// otherwise. A Compose project publishes its edge itself.
func (i *Installer) hubFront() *config.HubFront { return hubFrontOf(&i.a) }

func hubFrontOf(a *Answers) *config.HubFront {
	n := a.Network()
	if n.Edge == "" || a.Docker {
		return nil
	}
	f := &config.HubFront{Name: n.HubName, Target: net.JoinHostPort(n.Bind, strconv.Itoa(n.HubPort))}
	if !a.Embedded() || n.IdentityPort != 443 {
		f.Listen = []string{net.JoinHostPort(n.Bind, "443")}
	}
	return f
}

func (i *Installer) account(ctx context.Context) (string, error) {
	if _, err := user.Lookup(config.Account); err == nil {
		return "exists", nil
	}
	if _, err := i.run(ctx, "useradd", "--system", "--home-dir", config.DataDir, "--no-create-home", "--shell", "/usr/sbin/nologin", "--user-group", config.Account); err != nil {
		return "", err
	}
	return "created", nil
}

func (i *Installer) ids() (uid, gid int, err error) {
	u, err := user.Lookup(config.Account)
	if err != nil {
		return 0, 0, fmt.Errorf("the account %s: %w", config.Account, err)
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	return uid, gid, nil
}

// ensureDir makes a directory with an owner and mode; it reports whether
// anything changed.
func ensureDir(path string, mode os.FileMode, uid, gid int) (bool, error) {
	changed := false
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(path, mode); err != nil {
			return false, err
		}
		changed = true
		fi, err = os.Stat(path)
	}
	if err != nil {
		return false, err
	}
	if fi.Mode().Perm() != mode {
		if err := os.Chmod(path, mode); err != nil {
			return false, err
		}
		changed = true
	}
	if owner(fi) != [2]int{uid, gid} {
		if err := os.Chown(path, uid, gid); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

func (i *Installer) directories(ctx context.Context) (string, error) {
	uid, gid, err := i.ids()
	if err != nil {
		return "", err
	}
	changed := false
	for _, d := range []struct {
		path     string
		mode     os.FileMode
		uid, gid int
	}{
		// Everyone may pass through to the hub's addrs.json, which the
		// CLI on this server reads; nothing else in them is theirs.
		{config.EtcDir, 0o755, 0, 0},
		{config.DataDir, 0o751, 0, gid},
		{config.SecretsDir(config.DataDir), 0o750, 0, gid},
		{config.HubDir(config.DataDir), 0o711, uid, gid},
		{config.ModulesDir(config.HubDir(config.DataDir)), 0o750, uid, gid},
		{config.ServeDir(config.DataDir), 0o700, uid, gid},
		{acmeDir(), 0o700, uid, gid},
	} {
		c, err := ensureDir(d.path, d.mode, d.uid, d.gid)
		if err != nil {
			return "", err
		}
		changed = changed || c
	}
	if err := i.upgradeDirs(); err != nil {
		return "", err
	}
	if changed {
		return "made", nil
	}
	return "exist", nil
}

func fileHash(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func (i *Installer) binary(ctx context.Context) (string, error) {
	src := i.o.Executable
	if src == "" {
		var err error
		if src, err = os.Executable(); err != nil {
			return "", err
		}
	}
	if fileHash(src) == fileHash(BinaryPath) {
		return "up to date", nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if err := config.WriteFile(BinaryPath, b, 0o755); err != nil {
		return "", err
	}
	i.binaryChanged = true
	return "installed", nil
}

// bubblewrap installs the jail tool the plugin sandbox uses when it is
// there. The install goes on without it.
func (i *Installer) bubblewrap(ctx context.Context) (string, error) {
	if _, err := i.run(ctx, "sh", "-c", "command -v bwrap"); err == nil {
		return "present", nil
	}
	if _, err := i.run(ctx, "apt-get", "update", "-q"); err != nil {
		return "skipped: apt-get update failed, definitions will be evaluated without a jail", nil
	}
	if _, err := i.run(ctx, "apt-get", "install", "-y", "-q", "--no-install-recommends", "bubblewrap"); err != nil {
		return "skipped: bubblewrap did not install, definitions will be evaluated without a jail", nil
	}
	return "installed bubblewrap", nil
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ensureSecret writes a new secret file unless there is one; rookery
// makes it the rookery account's, else root's. The value never goes to
// the output.
func (i *Installer) ensureSecret(name string, gen func() string, rookery bool) (bool, error) {
	path := secretPath(name)
	uid, gid := 0, 0
	if rookery {
		var err error
		if uid, gid, err = i.ids(); err != nil {
			return false, err
		}
	}
	created := false
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := config.WriteFile(path, []byte(gen()+"\n"), 0o600); err != nil {
			return false, err
		}
		created = true
	} else if err != nil {
		return false, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return false, err
	}
	return created, os.Chown(path, uid, gid)
}

func (i *Installer) secrets(ctx context.Context) (string, error) {
	if i.o.NewSecretKey == nil {
		return "", errors.New("this build cannot make a sealing key")
	}
	n := 0
	for _, s := range []struct {
		name    string
		gen     func() string
		rookery bool
	}{
		{sealKeyFile, i.o.NewSecretKey, true},
		{bootstrapFile, func() string { return randHex(32) }, true},
	} {
		c, err := i.ensureSecret(s.name, s.gen, s.rookery)
		if err != nil {
			return "", fmt.Errorf("%s: %w", s.name, err)
		}
		if c {
			n++
		}
	}
	if n == 0 {
		return "exist", nil
	}
	return fmt.Sprintf("made %d in %s", n, config.SecretsDir(config.DataDir)), nil
}

// certified says whether the install keeps Rookery's CA: for the
// built-in issuer's name, or for the hub's name on an edge.
func (i *Installer) certified() bool {
	if i.a.Mesh {
		return i.a.Embedded() || !i.a.Private
	}
	return i.a.EdgeTLS() == EdgeCA
}

// caNames are the names Rookery's CA certifies: the mesh's, and the edge's
// unless Let's Encrypt certifies them.
func (i *Installer) caNames() (hub []string, identity string) { return caNamesOf(&i.a) }

func caNamesOf(a *Answers) (hub []string, identity string) {
	n := a.Network()
	if a.Mesh {
		hub = []string{nebcfg.HubName}
	}
	if n.EdgeTLS == EdgeCA {
		hub = append(hub, n.HubName)
	}
	if a.Embedded() && n.EdgeTLS != EdgeACME {
		identity = n.IdentityName
	}
	return hub, identity
}

func (i *Installer) certPlan() string {
	hub, id := i.caNames()
	s := "the hub's certificate for " + strings.Join(hub, ", ")
	if id != "" {
		s = "the sign-in's for " + id + " and " + s
	}
	return s
}

func (i *Installer) certificates(ctx context.Context) (string, error) {
	hub, id := i.caNames()
	names := append([]string(nil), hub...)
	if id != "" {
		names = append(names, id)
	}
	d, err := ensureCA(names, id)
	if err != nil {
		return "", err
	}
	i.certChanged = d != "valid"
	uid, gid, err := i.ids()
	if err != nil {
		return "", err
	}
	// rookery serve, the rookery account's, serves the sign-in with them.
	if id != "" {
		for _, f := range []string{identityCertFile, identityKeyFile} {
			if err := os.Chown(secretPath(f), uid, gid); err != nil {
				return "", err
			}
		}
	}
	hd, changed, err := ensureHubCert(hub, uid, gid)
	if err != nil {
		return "", err
	}
	i.unitsChanged = i.unitsChanged || changed
	return d + "; " + hd, nil
}

// writeConfig writes a config file if its content changed.
func writeConfig(path string, v any, mode os.FileMode) (bool, error) {
	var buf bytes.Buffer
	tmp := path + ".new"
	if err := config.Write(tmp, v, mode); err != nil {
		return false, err
	}
	b, _ := os.ReadFile(tmp)
	buf.Write(b)
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, buf.Bytes()) {
		return false, os.Remove(tmp)
	}
	return true, os.Rename(tmp, path)
}

// keepEdits carries over what an admin set in server.json by hand and
// the install has no flag for, so that installing again does not undo it.
func keepEdits(c, cur *config.Server) {
	c.Log, c.Release = cur.Log, cur.Release
	c.Hub.WebDir = cur.Hub.WebDir
}

func (i *Installer) serverConfig(ctx context.Context) (string, error) {
	n := i.networkConfig()
	names := []string{"hub", "127.0.0.1", "localhost"}
	if i.a.Mesh {
		names = []string{nebcfg.HubName, "hub", n.Address, "127.0.0.1", "localhost"}
	}
	h := config.Hub{
		Listen: n.HubListen(),
		Names:  names,
		// Anonymous sessions are for the listeners that don't sign in:
		// loopback, and the mesh while one is kept, where mesh hosts join.
		// The edge's listeners and the sources its relays forward sign in
		// (config.Hub.Sparrow; rookery.network.edge.no_anonymous_on_edge).
		Anonymous: true,
		Enroll:    true,
		Bootstrap: config.Bootstrap{Principal: BootstrapAccount, CredentialFile: secretPath(bootstrapFile)},
	}
	if i.certified() {
		h.CertFile = hubCertFile()
	}
	caFile := config.CAFile
	var acme *config.ACME
	if n.Edge != "" {
		h.Edge = &config.HubEdge{Name: n.HubName}
		if i.o.InsideDocker {
			// The mesh container's namespace is the host: the hub serves
			// the edge on DockerEdgePort, which the project publishes at
			// the public hub port.
			h.Edge.Listen = []string{net.JoinHostPort("0.0.0.0", strconv.Itoa(DockerEdgePort))}
			h.Edge.PublicPort = n.HubPort
		} else if l := n.EdgeListen(); l != "" {
			h.Edge.Listen = []string{l}
		}
		if n.Relay != "" && !n.Relayed() {
			h.Edge.Relays = []string{n.Relay}
		}
		if n.EdgeTLS == EdgeACME {
			// rookery serve certifies the hub's own key, so its pin stays:
			// it is made here when the hub has not made it yet.
			uid, gid, err := i.ids()
			if err != nil {
				return "", err
			}
			if _, err := hubKey(filepath.Join(config.HubDir(config.DataDir), config.HubKeyFile), uid, gid); err != nil {
				return "", fmt.Errorf("the hub's key: %w", err)
			}
			h.Edge.CertFile = acmeFile("hub.pem")
			acme = &config.ACME{Email: i.a.AdminEmail, Listen: net.JoinHostPort(n.Bind, "80"), Dir: acmeDir()}
			caFile = ""
		}
	}
	c := config.Server{DataDir: config.DataDir, SecretKeyFile: secretPath(sealKeyFile), Hub: h, Install: i.saved, ACME: acme, HubFront: i.hubFront()}
	if i.a.Mesh {
		c.Mesh = i.serverMesh()
	}
	if i.a.Embedded() {
		iss := embeddedIssuer(n, i.o.InsideDocker, &config.IssuerAdmin{Email: i.a.AdminEmail, Name: adminName(i.a.AdminEmail)}, i.a.NoPasswords)
		if n.EdgeTLS == EdgeACME && acme == nil {
			return "", errors.New("the edge is certified by Let's Encrypt without an edge")
		}
		c.Issuer = iss
		c.Hub.OIDC = &config.OIDC{Issuer: i.issuer(), ClientID: issuer.ClientID, Audience: issuer.ClientID, CAFile: caFile}
	} else {
		c.Hub.OIDC = &config.OIDC{Issuer: i.issuer(), ClientID: i.a.OIDCClient, Audience: i.a.OIDCAudience}
	}
	if cur, err := config.ReadServer(config.ServerFile); err == nil {
		keepEdits(&c, cur)
	}
	changed, err := writeConfig(config.ServerFile, c, 0o644)
	if err != nil {
		return "", err
	}
	i.unitsChanged = i.unitsChanged || changed
	if changed {
		return "written", nil
	}
	return "up to date", nil
}

// adminName is the first administrator's name until they choose another:
// what comes before the @ of their address.
func adminName(email string) string {
	name, _, _ := strings.Cut(email, "@")
	return name
}

// embeddedIssuer is server.json's built-in issuer: where it listens, with
// which certificate, and the first administrator's invite when admin is
// set. It takes its certificate from Let's Encrypt where the edge does.
func embeddedIssuer(n network, inDocker bool, admin *config.IssuerAdmin, noPasswords bool) *config.Issuer {
	listen := n.IssuerListen()
	if inDocker {
		// The project publishes the sign-in's port from the mesh
		// container, whose namespace holds the edge's address only
		// as the host's.
		listen = []string{net.JoinHostPort("0.0.0.0", strconv.Itoa(n.IdentityPort))}
	}
	iss := &config.Issuer{Listen: listen, CertFile: secretPath(identityCertFile), KeyFile: secretPath(identityKeyFile),
		Redirects: []string{n.HubWeb() + "/"}, NoPasswords: noPasswords}
	if admin != nil {
		iss.Admin, iss.AdminLinkFile = admin, adminLinkFile()
	}
	if n.EdgeTLS == EdgeACME {
		iss.CertFile, iss.KeyFile = acmeFile("identity.pem"), acmeFile("identity.key")
	}
	return iss
}

func adminLinkFile() string { return filepath.Join(config.ServeDir(config.DataDir), adminLinkName) }

// acmeDir is where rookery serve keeps what Let's Encrypt issued: the
// account's key, the hub's certificate and the sign-in's.
func acmeDir() string { return filepath.Join(config.DataDir, "acme") }

func acmeFile(name string) string { return filepath.Join(acmeDir(), name) }

// firstAdmin waits for the invite rookery serve makes for the first
// administrator and keeps its link for the install's closing words.
func (i *Installer) firstAdmin(ctx context.Context) (string, error) {
	link, err := waitAdminLink(ctx, adminLinkFile(), ReadyTimeout, time.Second)
	if err != nil {
		if i.o.InsideDocker {
			return "", fmt.Errorf("%w; see `docker compose logs serve`", err)
		}
		return "", fmt.Errorf("%w; see journalctl -u %s", err, ServeUnit)
	}
	if link.URL == "" {
		return "an administrator is active already", nil
	}
	i.adminLink = link
	return "link valid until " + link.Expires.Local().Format("15:04 on Jan 2"), nil
}

// waitAdminLink reads the file in which serve keeps the first
// administrator's link, until it is there.
func waitAdminLink(ctx context.Context, path string, limit, every time.Duration) (*config.AdminLink, error) {
	var link *config.AdminLink
	err := poll(ctx, "the first administrator's invite", limit, every, func(context.Context) error {
		l, err := config.ReadAdminLink(path)
		if err != nil {
			return err
		}
		link = l
		return nil
	})
	return link, err
}

func (i *Installer) waitLinked(ctx context.Context) (string, error) {
	dir := config.HubDir(config.DataDir)
	var eps *config.Endpoints
	if err := poll(ctx, "the hub's endpoints", ReadyTimeout, 500*time.Millisecond, func(context.Context) error {
		e, err := config.ReadEndpoints(dir)
		eps = e
		return err
	}); err != nil {
		return "", fmt.Errorf("%w; see journalctl -u %s", err, HubUnit)
	}
	i.pin = eps.Pin
	var st *localsock.Status
	if err := poll(ctx, "rookery serve's link to the hub", ReadyTimeout, 500*time.Millisecond, func(ctx context.Context) error {
		s, err := localsock.GetStatus(ctx, config.SocketPath)
		if err != nil {
			return err
		}
		if !s.Linked {
			return errors.New("not linked yet")
		}
		st = s
		return nil
	}); err != nil {
		if i.o.InsideDocker {
			return "", fmt.Errorf("%w; see `docker compose logs hub serve`", err)
		}
		return "", fmt.Errorf("%w; see journalctl -u %s -u %s", err, ServeUnit, HubUnit)
	}
	return fmt.Sprintf("linked, hub document revision %d", st.Revision), nil
}

func jsonIndent(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	return append(b, '\n'), err
}

// namesStep puts the edge's names in /etc/hosts at the edge's address,
// so that the hub reaches the sign-in, and this server its edge, without
// a round trip through DNS.
func (i *Installer) namesStep(ctx context.Context) (string, error) {
	n := i.a.Network()
	changed, err := hostsfile.Update(hostsfile.Path, map[string]string{n.HubName: n.Bind, n.IdentityName: n.Bind})
	if err != nil {
		return "", err
	}
	if changed {
		return "written", nil
	}
	return "in place", nil
}

// inviteStep makes an invite for the owner's own machine, over the local
// socket, so the install ends with something to join with.
func (i *Installer) inviteStep(ctx context.Context) (string, error) {
	inv, err := localsock.NewInvite(ctx, config.SocketPath, "the owner's machine")
	if err != nil {
		return "", err
	}
	i.invite, i.inviteUntil = inv.Token, inv.ExpiresAt
	return "one use, valid until " + inv.ExpiresAt.Local().Format("15:04 on Jan 2"), nil
}
