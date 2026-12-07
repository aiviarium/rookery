package install

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	oidc "github.com/aiviarium/sparrow/go/client"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/mesh/hostsfile"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/zitadel"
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
	sealKeyFile         = "seal.key"
	bootstrapFile       = "hub-bootstrap"
	postgresPassFile    = "postgres-password"
	zitadelDBPassFile   = "postgres-zitadel-password"
	masterkeyFile       = "zitadel-masterkey"
	iamPasswordFile     = "zitadel-iam-password"
	cookieSecretFile    = "zitadel-login-cookie-secret"
	setupKeyFile        = "zitadel-setup-key.json"
	adminPasswordFile   = zitadel.AdminPasswordFile
	hubSecretFile       = zitadel.HubSecretFile
	usersKeyFile        = zitadel.UsersKeyFile
	caKeyFile           = "ca.key"
	identityCertFile    = "identity.pem"
	identityKeyFile     = "identity.key"
	redirectPortDefault = config.DefaultRedirectPort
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
			step{name: "mesh files", plan: "the mesh's CAs, the control host's certificate and " + meshProfile, docker: DockerStageFiles, dockerOnly: true, do: i.meshFilesStep},
			step{name: "docker", plan: "Docker from Ubuntu's packages (docker.io), when missing, started after the mesh", do: i.docker})
	} else {
		if n := i.a.Network(); n.Edge != "" {
			s = append(s, step{name: "names", plan: n.HubName + " and " + n.IdentityName + " at " + n.Bind + " in /etc/hosts, so this server reaches its edge by name", do: i.namesStep})
		}
		if n := i.a.Network(); n.Relayed() {
			s = append(s, step{name: "relay", plan: "pair with the relay at " + n.Relay + " when given its link, and run " + RelayLinkUnit + ", which carries the edge from it to " + RelayBind, do: i.relayStep})
		} else if relayLinked() {
			s = append(s, step{name: "no relay", plan: "stop " + RelayLinkUnit + " and forget the relay: the edge is no longer relayed", do: i.noRelayStep})
		}
		s = append(s, step{name: "docker", plan: "Docker from Ubuntu's packages (docker.io), when missing", do: i.docker})
	}
	s = append(s,
		step{name: "images", plan: "load --images, or pull the images that are missing", do: i.images},
		step{name: "secrets", plan: "generate the keys and passwords, into files only root or rookery can read", docker: DockerStageFiles, do: i.secrets},
		step{name: "docker network", plan: "the Docker network " + Network, do: i.network},
	)
	if i.a.Zitadel() {
		s = append(s,
			step{name: "postgres", plan: PostgresImage + " as " + PostgresName + ", Zitadel's database, on 127.0.0.1:" + strconv.Itoa(i.a.PostgresPort), do: i.postgres},
			step{name: "databases", plan: "the database zitadel", do: i.databases})
	}
	if i.certified() {
		s = append(s, step{name: "certificates", plan: "a CA of Rookery's own (" + config.CAFile + "), and " + i.certPlan(), docker: DockerStageFiles, do: i.certificates})
	}
	if i.a.Zitadel() {
		s = append(s,
			step{name: "zitadel", plan: ZitadelImage + " as " + ZitadelName, do: i.zitadelContainer},
			step{name: "login pages", plan: LoginImage + " as " + LoginName, do: i.loginContainer},
			step{name: "zitadel config", plan: "Zitadel's and the login pages' configuration in " + config.SecretsDir(config.DataDir), docker: DockerStageFiles, dockerOnly: true, do: i.zitadelConfigStep})
	}
	if i.proxied() {
		s = append(s, step{name: "proxy", plan: ProxyImage + " as " + ProxyName + ", " + i.proxyPlan(), do: i.proxy})
		s = append(s, step{name: "proxy config", plan: config.EtcDir + "/Caddyfile, for the proxy in its container namespace", docker: DockerStageFiles, dockerOnly: true, do: i.proxyConfigStep})
	}
	if i.a.Zitadel() {
		s = append(s,
			step{name: "identity", plan: "wait until Zitadel, its login pages and its setup key are ready", docker: DockerStageConfig, dockerOnly: true, do: i.identity},
			step{name: "zitadel setup", plan: "the organisation, project, roles, apps and first admin in Zitadel", docker: DockerStageConfig, do: i.zitadelSetup})
	}
	s = append(s,
		step{name: "server config", plan: config.ServerFile + ", the hub's and rookery serve's", docker: DockerStageConfig, do: i.serverConfig},
		step{name: "systemd units", plan: HubUnit + " and " + ServeUnit + ", enabled and started", do: i.units},
		step{name: "hub and serve", plan: "wait until rookery serve is linked to the hub", docker: DockerStageFinish, do: i.waitLinked},
	)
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
	if i.proxied() {
		tcp = append(tcp, strconv.Itoa(n.IdentityPort))
	}
	s := " and the edge at " + n.Edge + " ("
	if len(tcp) > 0 {
		s += "TCP " + strings.Join(tcp, ", ") + ", "
	}
	return s + fmt.Sprintf("TCP and UDP %d)", n.HubPort)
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

func (i *Installer) docker(ctx context.Context) (string, error) {
	detail := "present"
	if _, err := i.run(ctx, "sh", "-c", "command -v docker"); err != nil {
		if _, err := i.run(ctx, "apt-get", "update", "-q"); err != nil {
			return "", fmt.Errorf("apt-get update: %w", err)
		}
		if _, err := i.run(ctx, "apt-get", "install", "-y", "-q", "--no-install-recommends", "docker.io"); err != nil {
			return "", fmt.Errorf("installing docker.io: %w", err)
		}
		detail = "installed docker.io"
	}
	if _, err := i.run(ctx, "systemctl", "enable", "--now", "docker"); err != nil {
		return "", err
	}
	err := poll(ctx, "Docker", ReadyTimeout, time.Second, func(ctx context.Context) error {
		_, err := i.run(ctx, "docker", "info", "--format", "{{.ServerVersion}}")
		return err
	})
	return detail, err
}

func (i *Installer) images(ctx context.Context) (string, error) {
	want := []string{PostgresImage}
	if i.a.Zitadel() {
		want = append(want, ZitadelImage, LoginImage)
	}
	if i.proxied() {
		want = append(want, ProxyImage)
	}
	var missing []string
	for _, im := range want {
		if _, err := i.run(ctx, "docker", "image", "inspect", im); err != nil {
			missing = append(missing, im)
		}
	}
	if len(missing) == 0 {
		return "present", nil
	}
	if i.a.Images != "" {
		if _, err := i.run(ctx, "docker", "load", "-i", i.a.Images); err != nil {
			return "", err
		}
		for _, im := range missing {
			if _, err := i.run(ctx, "docker", "image", "inspect", im); err != nil {
				return "", fmt.Errorf("%s holds no %s; make it with docker save %s", i.a.Images, im, strings.Join(want, " "))
			}
		}
		return "loaded " + strings.Join(missing, ", "), nil
	}
	for _, im := range missing {
		if _, err := i.run(ctx, "docker", "pull", "-q", im); err != nil {
			return "", fmt.Errorf("pulling %s: %w (or pass --images FILE made by docker save)", im, err)
		}
	}
	return "pulled " + strings.Join(missing, ", "), nil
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

func readSecret(name string) (string, error) { return config.ReadSecret(secretPath(name)) }

func password() string { return "Rk-" + randHex(12) + "-Aa1!" }

func (i *Installer) secrets(ctx context.Context) (string, error) {
	if i.o.NewSecretKey == nil {
		return "", errors.New("this build cannot make a sealing key")
	}
	n := 0
	for _, s := range []struct {
		name    string
		gen     func() string
		rookery bool
		zitadel bool
	}{
		{sealKeyFile, i.o.NewSecretKey, true, false},
		{bootstrapFile, func() string { return randHex(32) }, true, false},
		{postgresPassFile, func() string { return randHex(24) }, false, true},
		{zitadelDBPassFile, func() string { return randHex(24) }, false, true},
		{masterkeyFile, func() string { return randHex(16) }, false, true},
		{iamPasswordFile, password, false, true},
		{cookieSecretFile, func() string { return randHex(24) }, false, true},
	} {
		if s.zitadel && !i.a.Zitadel() {
			continue
		}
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

func (i *Installer) network(ctx context.Context) (string, error) {
	if _, err := i.run(ctx, "docker", "network", "inspect", Network); err == nil {
		return "exists", nil
	}
	if _, err := i.run(ctx, "docker", "network", "create", Network); err != nil {
		return "", err
	}
	return "created", nil
}

// argsLabel is the label that holds the hash of a container's create
// arguments, so a run with other arguments makes it again.
const argsLabel = "dev.rookery.args"

// container makes and starts a container unless it runs. create gets the
// arguments of docker create; files are copied in before the first start.
// With recreate, a container made with other arguments (or before they
// were labelled) is removed and made again: its state is in volumes and
// in Postgres, never in the container.
func (i *Installer) container(ctx context.Context, name string, create []string, files func() (string, []file, error), recreate bool) (string, error) {
	sum := sha256.Sum256([]byte(strings.Join(create, "\x00")))
	hash := hex.EncodeToString(sum[:8])
	state, err := i.run(ctx, "docker", "inspect", "-f", "{{.State.Running}} {{index .Config.Labels \""+argsLabel+"\"}}", name)
	remade := false
	if err == nil && recreate {
		if running, label, _ := strings.Cut(state, " "); label != hash {
			if _, err := i.run(ctx, "docker", "rm", "-f", name); err != nil {
				return "", err
			}
			remade, err = true, errors.New("removed")
		} else {
			state = running
		}
	} else if err == nil {
		state, _, _ = strings.Cut(state, " ")
	}
	if err == nil {
		if state == "true" {
			return "running", nil
		}
		if _, err := i.run(ctx, "docker", "start", name); err != nil {
			return "", err
		}
		return "started", nil
	}
	args := []string{"create", "--name", name, "--network", Network, "--restart", "unless-stopped"}
	if recreate {
		args = append(args, "--label", argsLabel+"="+hash)
	}
	args = append(args, create...)
	if _, err := i.run(ctx, "docker", args...); err != nil {
		return "", err
	}
	if files != nil {
		dir, fs, err := files()
		if err != nil {
			return "", err
		}
		if err := i.copyIn(ctx, name, dir, fs...); err != nil {
			return "", err
		}
	}
	if _, err := i.run(ctx, "docker", "start", name); err != nil {
		return "", err
	}
	if remade {
		return "made again with the new settings", nil
	}
	return "created", nil
}

func (i *Installer) postgres(ctx context.Context) (string, error) {
	// The image's entrypoint reads the password file as the postgres
	// user (uid 70 in the Alpine image).
	detail, err := i.container(ctx, PostgresName, []string{
		"-p", fmt.Sprintf("127.0.0.1:%d:5432", i.a.PostgresPort),
		"-v", PostgresVolume + ":/var/lib/postgresql/data",
		"-e", "POSTGRES_PASSWORD_FILE=/run/rookery/postgres-password",
		PostgresImage,
	}, func() (string, []file, error) {
		pw, err := readSecret(postgresPassFile)
		if err != nil {
			return "", nil, err
		}
		return "/run", []file{{name: "rookery/", mode: 0o700, uid: 70, gid: 70}, {name: "rookery/postgres-password", data: []byte(pw), mode: 0o400, uid: 70, gid: 70}}, nil
	}, false)
	if err != nil {
		return "", err
	}
	err = poll(ctx, "Postgres", ReadyTimeout, time.Second, func(ctx context.Context) error {
		_, err := i.run(ctx, "docker", "exec", PostgresName, "pg_isready", "-q", "-U", "postgres", "-h", "127.0.0.1")
		return err
	})
	return detail, err
}

func (i *Installer) psql(ctx context.Context, sql string) (string, error) {
	return i.runIn(ctx, []byte(sql), "docker", "exec", "-i", PostgresName, "psql", "-q", "-At", "-U", "postgres", "-v", "ON_ERROR_STOP=1")
}

func (i *Installer) databases(ctx context.Context) (string, error) {
	type db struct {
		name     string
		password func() (string, error)
	}
	dbs := []db{{"zitadel", func() (string, error) { return readSecret(zitadelDBPassFile) }}}
	var made []string
	for _, d := range dbs {
		pw, err := d.password()
		if err != nil {
			return "", err
		}
		// The password goes on stdin, not on a command line. It is hex.
		if _, err := i.psql(ctx, fmt.Sprintf(`DO $$ BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '%[1]s') THEN CREATE ROLE %[1]s LOGIN; END IF;
END $$;
ALTER ROLE %[1]s PASSWORD '%[2]s';
`, d.name, pw)); err != nil {
			return "", err
		}
		out, err := i.psql(ctx, fmt.Sprintf("SELECT 1 FROM pg_database WHERE datname = '%s';\n", d.name))
		if err != nil {
			return "", err
		}
		if out != "1" {
			if _, err := i.psql(ctx, fmt.Sprintf("CREATE DATABASE %[1]s OWNER %[1]s;\n", d.name)); err != nil {
				return "", err
			}
			made = append(made, d.name)
		}
	}
	detail := "exist"
	if len(made) > 0 {
		detail = "made " + strings.Join(made, ", ")
	}
	return detail, nil
}

// certified says whether the install keeps Rookery's CA: for Zitadel, or
// for the hub's name on an edge.
func (i *Installer) certified() bool {
	if i.a.Mesh {
		return i.a.Zitadel() || !i.a.Private
	}
	return i.a.EdgeTLS() == EdgeCA
}

// proxied says whether the proxy runs: for Zitadel, or to fetch the hub's
// certificate from Let's Encrypt.
func (i *Installer) proxied() bool {
	return i.a.Zitadel() || i.a.EdgeTLS() == EdgeACME || i.hubOn443()
}

// hubOn443 says whether the proxy serves the hub's WebSocket on TCP 443
// under the hub's name: on every edge but a Compose project's.
func (i *Installer) hubOn443() bool { return i.a.Network().Edge != "" && !i.a.Docker }

// caNames are the names Rookery's CA certifies: the mesh's, and the edge's
// unless Let's Encrypt certifies them.
func (i *Installer) caNames() (hub []string, identity string) {
	n := i.networkConfig()
	if i.a.Mesh {
		hub = []string{nebcfg.HubName}
	}
	if n.EdgeTLS == EdgeCA {
		hub = append(hub, n.HubName)
	}
	if i.a.Zitadel() && n.EdgeTLS != EdgeACME {
		identity = n.IdentityName
	}
	return hub, identity
}

func (i *Installer) certPlan() string {
	hub, id := i.caNames()
	s := "the hub's certificate for " + strings.Join(hub, ", ")
	if id != "" {
		s = "the identity provider's for " + id + " and " + s
	}
	return s
}

func (i *Installer) proxyPlan() string {
	n := i.a.Network()
	var names []string
	if i.a.Zitadel() {
		names = append(names, "serving "+i.a.Issuer())
	}
	if n.EdgeTLS == EdgeACME {
		names = append(names, "with certificates from Let's Encrypt for "+strings.Join(i.acmeNames(), " and "))
	}
	return strings.Join(names, ", ")
}

// acmeNames are the names the proxy gets from Let's Encrypt.
func (i *Installer) acmeNames() []string {
	n := i.a.Network()
	if n.EdgeTLS != EdgeACME {
		return nil
	}
	if i.a.Zitadel() {
		return []string{n.IdentityName, n.HubName}
	}
	return []string{n.HubName}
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
	hd, changed, err := ensureHubCert(hub, uid, gid)
	if err != nil {
		return "", err
	}
	i.unitsChanged = i.unitsChanged || changed
	// The proxy serves the hub's certificate too, under the hub's name.
	i.certChanged = i.certChanged || changed
	return d + "; " + hd, nil
}

func yamlString(s string) string { return strconv.Quote(s) }

// zitadelConfigYAML is Zitadel's config.yaml: its database on host, with
// the user's and the administrator's passwords.
func zitadelConfigYAML(host, zitadelPW, postgresPW string) string {
	return fmt.Sprintf(`Database:
  postgres:
    Host: %s
    Port: 5432
    Database: zitadel
    User:
      Username: zitadel
      Password: %s
      SSL:
        Mode: disable
    Admin:
      Username: postgres
      Password: %s
      SSL:
        Mode: disable
`, host, yamlString(zitadelPW), yamlString(postgresPW))
}

// zitadelStepsYAML is Zitadel's steps.yaml: the first instance's admin
// password, which the setup then replaces with the owner's.
func zitadelStepsYAML(iamPW string) string {
	return fmt.Sprintf("FirstInstance:\n  Org:\n    Human:\n      Password: %s\n", yamlString(iamPW))
}

// The files the Docker setup writes for Zitadel and its login pages.
const (
	zitadelConfigFile   = "zitadel.yaml"
	zitadelStepsFile    = "zitadel-steps.yaml"
	zitadelLoginEnvFile = "zitadel-login.env"
)

// zitadelConfigStep writes Zitadel's configuration into the state's
// secrets folder, where its container and the login pages read it.
func (i *Installer) zitadelConfigStep(ctx context.Context) (string, error) {
	zpw, err := readSecret(zitadelDBPassFile)
	if err != nil {
		return "", err
	}
	ppw, err := readSecret(postgresPassFile)
	if err != nil {
		return "", err
	}
	iam, err := readSecret(iamPasswordFile)
	if err != nil {
		return "", err
	}
	cookie, err := readSecret(cookieSecretFile)
	if err != nil {
		return "", err
	}
	mk, err := readSecret(masterkeyFile)
	if err != nil {
		return "", err
	}
	// Zitadel reads this file itself and needs exactly 32 bytes; the
	// secrets step writes every secret with a newline, so it goes again
	// without one.
	changed, err := writeIfChanged(secretPath(masterkeyFile), []byte(mk), 0o600)
	if err != nil {
		return "", err
	}
	wrote := changed
	for _, f := range []struct {
		name string
		data string
	}{
		{zitadelConfigFile, zitadelConfigYAML("postgres", zpw, ppw)},
		{zitadelStepsFile, zitadelStepsYAML(iam)},
		{zitadelLoginEnvFile, "ZITADEL_SESSION_COOKIE_SECRET=" + cookie + "\n"},
	} {
		changed, err := writeIfChanged(secretPath(f.name), []byte(f.data), 0o600)
		if err != nil {
			return "", err
		}
		wrote = wrote || changed
	}
	if !wrote {
		return "exist", nil
	}
	return "written", nil
}

func (i *Installer) zitadelContainer(ctx context.Context) (string, error) {
	n := i.a.Network()
	issuer := i.a.Issuer()
	detail, err := i.container(ctx, ZitadelName, []string{
		"--user", "0",
		"-e", "ZITADEL_PORT=8080", "-e", "ZITADEL_TLS_ENABLED=false",
		"-e", "ZITADEL_EXTERNALDOMAIN=" + n.IdentityName, "-e", "ZITADEL_EXTERNALPORT=" + strconv.Itoa(n.IdentityPort), "-e", "ZITADEL_EXTERNALSECURE=true",
		"-e", "ZITADEL_FIRSTINSTANCE_ORG_NAME=Instance",
		"-e", "ZITADEL_FIRSTINSTANCE_ORG_HUMAN_USERNAME=iam-admin",
		"-e", "ZITADEL_FIRSTINSTANCE_ORG_HUMAN_PASSWORDCHANGEREQUIRED=false",
		"-e", "ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_USERNAME=rookery-setup",
		"-e", "ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_NAME=Rookery setup",
		"-e", "ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINEKEY_TYPE=1",
		"-e", "ZITADEL_FIRSTINSTANCE_MACHINEKEYPATH=/zitadel/bootstrap/setup-key.json",
		"-e", "ZITADEL_FIRSTINSTANCE_LOGINCLIENTPATPATH=/zitadel/bootstrap/login-client.pat",
		"-e", "ZITADEL_FIRSTINSTANCE_ORG_LOGINCLIENT_MACHINE_USERNAME=login-client",
		"-e", "ZITADEL_FIRSTINSTANCE_ORG_LOGINCLIENT_MACHINE_NAME=Login client",
		"-e", "ZITADEL_FIRSTINSTANCE_ORG_LOGINCLIENT_PAT_EXPIRATIONDATE=2099-01-01T00:00:00Z",
		"-e", "ZITADEL_DEFAULTINSTANCE_FEATURES_LOGINV2_REQUIRED=true",
		"-e", "ZITADEL_DEFAULTINSTANCE_FEATURES_LOGINV2_BASEURI=" + issuer + "/ui/v2/login/",
		"-e", "ZITADEL_OIDC_DEFAULTLOGINURLV2=" + issuer + "/ui/v2/login/login?authRequest=",
		"-e", "ZITADEL_OIDC_DEFAULTLOGOUTURLV2=" + issuer + "/ui/v2/login/logout?post_logout_redirect=",
		"-e", "ZITADEL_SAML_DEFAULTLOGINURLV2=" + issuer + "/ui/v2/login/login?samlRequest=",
		"-v", BootstrapVolume + ":/zitadel/bootstrap",
		// start-from-init runs Zitadel's setup, which adds a changed
		// external domain to the instance (its config_change step), so a
		// new identity name only needs the container made again.
		ZitadelImage, "start-from-init", "--masterkeyFile", "/zitadel/config/masterkey",
		"--config", "/zitadel/config/config.yaml", "--steps", "/zitadel/config/steps.yaml",
	}, func() (string, []file, error) {
		mk, err := readSecret(masterkeyFile)
		if err != nil {
			return "", nil, err
		}
		zpw, err := readSecret(zitadelDBPassFile)
		if err != nil {
			return "", nil, err
		}
		ppw, err := readSecret(postgresPassFile)
		if err != nil {
			return "", nil, err
		}
		iam, err := readSecret(iamPasswordFile)
		if err != nil {
			return "", nil, err
		}
		cfg := zitadelConfigYAML(PostgresName, zpw, ppw)
		steps := zitadelStepsYAML(iam)
		return "/", []file{{name: "zitadel/", mode: 0o755}, {name: "zitadel/config/", mode: 0o700}, {name: "zitadel/config/masterkey", data: []byte(mk), mode: 0o600},
			{name: "zitadel/config/config.yaml", data: []byte(cfg), mode: 0o600}, {name: "zitadel/config/steps.yaml", data: []byte(steps), mode: 0o600}}, nil
	}, true)
	if err != nil {
		return "", err
	}
	if err := poll(ctx, "Zitadel", ReadyTimeout, time.Second, func(ctx context.Context) error {
		_, err := i.run(ctx, "docker", "exec", ZitadelName, "/app/zitadel", "ready")
		return err
	}); err != nil {
		return "", fmt.Errorf("%w; see docker logs %s", err, ZitadelName)
	}
	// The setup account's key, which Zitadel writes once.
	if _, err := os.Stat(secretPath(setupKeyFile)); err != nil {
		var key []byte
		if err := poll(ctx, "Zitadel's setup key", ReadyTimeout, time.Second, func(ctx context.Context) error {
			b, err := i.copyOut(ctx, ZitadelName, "/zitadel/bootstrap/setup-key.json")
			if err == nil && len(bytes.TrimSpace(b)) == 0 {
				err = errMissing
			}
			key = b
			return err
		}); err != nil {
			return "", err
		}
		if err := config.WriteFile(secretPath(setupKeyFile), key, 0o600); err != nil {
			return "", err
		}
	}
	return detail, nil
}

func (i *Installer) loginContainer(ctx context.Context) (string, error) {
	cookie, err := readSecret(cookieSecretFile)
	if err != nil {
		return "", err
	}
	host := strings.TrimPrefix(i.a.Issuer(), "https://")
	return i.container(ctx, LoginName, []string{
		"--user", "0",
		"-e", "ZITADEL_API_URL=http://" + ZitadelName + ":8080", "-e", "NEXT_PUBLIC_BASE_PATH=/ui/v2/login",
		"-e", "ZITADEL_SERVICE_USER_TOKEN_FILE=/zitadel/bootstrap/login-client.pat",
		"-e", "ZITADEL_SESSION_COOKIE_SECRET=" + cookie,
		"-e", "CUSTOM_REQUEST_HEADERS=Host:" + host + ",X-Forwarded-Proto:https",
		"-v", BootstrapVolume + ":/zitadel/bootstrap:ro",
		LoginImage,
	}, nil, true)
}

// The proxy's Let's Encrypt storage: Caddy's data directory, in
// Rookery's, where the hub reads its certificate.
const (
	proxyDataDir = "proxy"
	// acmeIssuerKey is where Caddy keeps what Let's Encrypt issued.
	acmeIssuerKey = "acme-v02.api.letsencrypt.org-directory"
)

func proxyData() string { return filepath.Join(config.DataDir, proxyDataDir) }

// acmeFile is Caddy's file for name with the extension ext (crt or key).
func acmeFile(name, ext string) string {
	return filepath.Join(proxyData(), "caddy", "certificates", acmeIssuerKey, name, name+"."+ext)
}

// caddyfile is the proxy's configuration. With Zitadel it serves the
// issuer: the login pages to zitadel-login, the rest to Zitadel (h2c).
// Its certificate is Rookery's CA's, or with acme Let's Encrypt's, which
// Caddy fetches over HTTP-01 only, so the identity name works behind a
// proxy such as Cloudflare's. With acme it also keeps the hub's
// certificate for the hub's own key (reuse_private_keys, the key put in
// its storage before), which the hub reads, so the pin stays. Clients
// that dial an address send no SNI, so default_sni picks the certificate.
func caddyfile(n network, zitadel bool, email, certDir string, hubWS bool) string {
	login := `
	@login path /ui/v2/login /ui/v2/login/*
	handle @login {
		reverse_proxy ` + LoginName + `:3000
	}
	handle {
		reverse_proxy h2c://` + ZitadelName + `:8080
	}
`
	defaultName := n.IdentityName
	if !zitadel {
		defaultName = n.HubName
	}
	hubURL := "https://" + net.JoinHostPort(n.HubName, strconv.Itoa(n.HubPort))
	if n.EdgeTLS != EdgeACME {
		g := `{
	admin off
	persist_config off
	auto_https disable_redirects
	skip_install_trust
	default_sni ` + defaultName + `
}
`
		if !hubWS {
			return g + `
https://:443 {
	tls ` + filepath.Join(certDir, identityCertFile) + ` ` + filepath.Join(certDir, identityKeyFile) + `
` + login + `}
`
		}
		if zitadel {
			g += "\nhttps://" + n.IdentityName + ":443 {\n\ttls " + filepath.Join(certDir, identityCertFile) + " " + filepath.Join(certDir, identityKeyFile) + "\n" + login + "}\n"
		}
		return g + "\nhttps://" + n.HubName + ":443 {\n\ttls " + filepath.Join(certDir, proxyHubCert) + " " + filepath.Join(certDir, proxyHubKey) + "\n" +
			hubSite(n, hubURL, filepath.Join(certDir, proxyHubCA)) + "}\n"
	}
	acme := `issuer acme {
			disable_tlsalpn_challenge
		}`
	g := "{\n\tadmin off\n\tpersist_config off\n\tskip_install_trust\n"
	if email != "" {
		g += "\temail " + email + "\n"
	}
	g += "\tdefault_sni " + defaultName + "\n}\n"
	if zitadel {
		g += "\n" + n.IdentityName + " {\n\ttls {\n\t\t" + acme + "\n\t}\n" + login + "}\n"
	}
	g += "\n" + n.HubName + " {\n\ttls {\n\t\treuse_private_keys\n\t\t" + acme + "\n\t}\n"
	if hubWS {
		return g + hubSite(n, hubURL, "") + "}\n"
	}
	return g + "\tredir " + hubURL + "{uri}\n}\n"
}

// hubSite is the hub's site on 443: its WebSocket endpoint goes to the
// hub's edge listener, where every session signs in, and everything
// else to the hub's own port. The certificate it serves has the hub's
// key, so the pin holds there too. ca, if set, is Rookery's CA, which
// certifies the hub's name on its listener; else the system's roots do.
func hubSite(n network, hubURL, ca string) string {
	trust := ""
	if ca != "" {
		trust = "\t\t\ttls_trust_pool file " + ca + "\n"
	}
	return "\t@ws path /sparrow/ws\n\thandle @ws {\n\t\treverse_proxy https://" + net.JoinHostPort(n.Bind, strconv.Itoa(n.HubPort)) + " {\n" +
		"\t\t\ttransport http {\n\t\t\t\ttls_server_name " + n.HubName + "\n" + strings.ReplaceAll(trust, "\t\t\t", "\t\t\t\t") + "\t\t\t}\n\t\t}\n\t}\n" +
		"\thandle {\n\t\tredir " + hubURL + "{uri}\n\t}\n"
}

// The hub's certificate, its key and Rookery's CA, in the proxy's
// certificate directory when it serves the hub's WebSocket under Rookery's
// CA.
const (
	proxyHubCert = "hub.pem"
	proxyHubKey  = "hub.key"
	proxyHubCA   = "ca.pem"
)

// proxyConfigStep writes the Caddyfile the proxy container reads, with
// the identity provider's certificate where the state volume holds it.
func (i *Installer) proxyConfigStep(ctx context.Context) (string, error) {
	path := filepath.Join(config.EtcDir, "Caddyfile")
	changed, err := writeIfChanged(path, []byte(caddyfile(i.a.Network(), i.a.Zitadel(), i.a.AdminEmail, config.SecretsDir(config.DataDir), i.hubOn443())), 0o644)
	if err != nil {
		return "", err
	}
	if !changed {
		return "up to date", nil
	}
	return "written", nil
}

func (i *Installer) proxy(ctx context.Context) (string, error) {
	n := i.a.Network()
	acme := n.EdgeTLS == EdgeACME
	args := []string{}
	for _, h := range n.ProxyListen() {
		args = append(args, "-p", net.JoinHostPort(h, strconv.Itoa(n.IdentityPort))+":443")
	}
	if i.hubOn443() && n.IdentityPort != 443 && !n.EdgeOnMesh() {
		args = append(args, "-p", net.JoinHostPort(n.Bind, "443")+":443")
	}
	if acme {
		// Let's Encrypt's HTTP-01 challenge comes to port 80 of the edge.
		// Caddy runs as the rookery account, so the hub reads what it
		// writes; Docker lets a container's user bind low ports.
		uid, gid, err := i.ids()
		if err != nil {
			return "", err
		}
		if _, err := ensureDir(proxyData(), 0o700, uid, gid); err != nil {
			return "", err
		}
		if err := i.seedHubKey(uid, gid); err != nil {
			return "", err
		}
		args = append(args, "-p", net.JoinHostPort(n.Bind, "80")+":80", "--user", fmt.Sprintf("%d:%d", uid, gid), "-v", proxyData()+":/data")
	}
	args = append(args, ProxyImage)
	files := func() (string, []file, error) {
		fs := []file{{name: "etc/caddy/Caddyfile", data: []byte(caddyfile(n, i.a.Zitadel(), i.a.AdminEmail, "/certs", i.hubOn443())), mode: 0o644}}
		if acme {
			return "/", fs, nil
		}
		fs = append(fs, file{name: "certs/", mode: 0o700})
		var copies [][3]string
		if i.a.Zitadel() {
			copies = append(copies, [3]string{secretPath(identityCertFile), identityCertFile, "0644"}, [3]string{secretPath(identityKeyFile), identityKeyFile, "0600"})
		}
		if i.hubOn443() {
			copies = append(copies, [3]string{hubCertFile(), proxyHubCert, "0644"},
				[3]string{filepath.Join(config.HubDir(config.DataDir), config.HubKeyFile), proxyHubKey, "0600"},
				[3]string{config.CAFile, proxyHubCA, "0644"})
		}
		for _, c := range copies {
			b, err := os.ReadFile(c[0])
			if err != nil {
				return "", nil, err
			}
			mode := int64(0o600)
			if c[2] == "0644" {
				mode = 0o644
			}
			fs = append(fs, file{name: "certs/" + c[1], data: b, mode: mode})
		}
		return "/", fs, nil
	}
	detail, err := i.container(ctx, ProxyName, args, files, true)
	if err != nil {
		return "", err
	}
	if i.certChanged && !acme && (detail == "running" || detail == "started") {
		dir, fs, err := files()
		if err != nil {
			return "", err
		}
		if err := i.copyIn(ctx, ProxyName, dir, fs...); err != nil {
			return "", err
		}
		if _, err := i.run(ctx, "docker", "restart", ProxyName); err != nil {
			return "", err
		}
		detail = "restarted with the new certificate"
	}
	why := ""
	if acme {
		why = fmt.Sprintf("; Let's Encrypt reaches %s over HTTP on port 80: check that DNS gives %s (see docker logs %s)", strings.Join(i.acmeNames(), " and "), n.Edge, ProxyName)
		if err := poll(ctx, "the hub's certificate from Let's Encrypt", ReadyTimeout, time.Second, func(context.Context) error {
			_, err := os.Stat(acmeFile(n.HubName, "crt"))
			return err
		}); err != nil {
			return "", fmt.Errorf("%w%s", err, why)
		}
	}
	if !i.a.Zitadel() {
		return detail, nil
	}
	if err := i.waitIdentity(ctx); err != nil {
		return "", fmt.Errorf("%w%s", err, why)
	}
	return detail, nil
}

// waitIdentity waits until Zitadel and its login pages answer through the
// issuer's name.
func (i *Installer) waitIdentity(ctx context.Context) error {
	hc, err := i.issuerHTTP()
	if err != nil {
		return err
	}
	if err := zitadel.WaitReady(withTimeout(ctx, ReadyTimeout), hc, i.a.Issuer()); err != nil {
		return fmt.Errorf("%w; check the proxy's and Zitadel's logs", err)
	}
	if err := poll(ctx, "Zitadel's login pages", ReadyTimeout, time.Second, func(ctx context.Context) error {
		return get(ctx, hc, i.a.Issuer()+"/ui/v2/login/healthy")
	}); err != nil {
		return fmt.Errorf("%w; check the login pages' logs", err)
	}
	return nil
}

// identity is the Docker setup's config-stage wait for Zitadel, its login
// pages and the setup key Zitadel writes once.
func (i *Installer) identity(ctx context.Context) (string, error) {
	if err := i.waitIdentity(ctx); err != nil {
		return "", err
	}
	if err := poll(ctx, "Zitadel's setup key", ReadyTimeout, time.Second, func(context.Context) error {
		b, err := os.ReadFile(i.setupKeyPath())
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(b)) == 0 {
			return errMissing
		}
		return nil
	}); err != nil {
		return "", err
	}
	return "ready", nil
}

// seedHubKey puts the hub's key where Caddy looks for a key to reuse for
// the hub's name, so Let's Encrypt certifies the hub's own key and its pin
// stays. It is written only when missing or different.
func (i *Installer) seedHubKey(uid, gid int) error {
	keyFile := filepath.Join(config.HubDir(config.DataDir), config.HubKeyFile)
	if _, err := hubKey(keyFile, uid, gid); err != nil {
		return fmt.Errorf("the hub's key: %w", err)
	}
	key, err := os.ReadFile(keyFile)
	if err != nil {
		return fmt.Errorf("the hub's key: %w", err)
	}
	path := acmeFile(i.a.Network().HubName, "key")
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, key) {
		return nil
	}
	dir := proxyData()
	for _, d := range []string{"caddy", "certificates", acmeIssuerKey, i.a.Network().HubName} {
		dir = filepath.Join(dir, d)
		if _, err := ensureDir(dir, 0o700, uid, gid); err != nil {
			return err
		}
	}
	// A certificate for another key would be renewed with that key.
	for _, ext := range []string{"crt", "json"} {
		if err := os.Remove(acmeFile(i.a.Network().HubName, ext)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := config.WriteFile(path, key, 0o600); err != nil {
		return err
	}
	return os.Chown(path, uid, gid)
}

// issuerHTTP reaches the identity provider: through the system's roots
// for Let's Encrypt's certificate, else Rookery's CA only. On the server
// its name is the control host's overlay address (the mesh's names in
// /etc/hosts), so the call stays on this machine, with the public name as
// its host, also when the name is behind a proxy such as Cloudflare's.
func (i *Installer) issuerHTTP() (*http.Client, error) {
	if i.a.EdgeTLS() == EdgeACME {
		return &http.Client{Timeout: 20 * time.Second}, nil
	}
	return caClient()
}

// withTimeout is a context that ends after d; its cancel runs when ctx
// ends, which is when the install ends.
func withTimeout(ctx context.Context, d time.Duration) context.Context {
	c, cancel := context.WithTimeout(ctx, d)
	go func() { <-c.Done(); cancel() }()
	return c
}

func get(ctx context.Context, hc *http.Client, u string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", u, resp.Status)
	}
	return nil
}

// caClient trusts Rookery's CA only.
func caClient() (*http.Client, error) {
	b, err := os.ReadFile(config.CAFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b) {
		return nil, fmt.Errorf("%s holds no certificate", config.CAFile)
	}
	return &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, TLSHandshakeTimeout: 10 * time.Second}}, nil
}

// zitadelRedirects are the redirects of the CLI's app: the CLI's loopback
// one, and the hub's root, where the web client the hub serves signs in.
func zitadelRedirects(n network) []string {
	return []string{oidc.RedirectURI(redirectPortDefault), "https://" + net.JoinHostPort(n.HubName, strconv.Itoa(n.HubPort)) + "/"}
}

func (i *Installer) zitadelSetup(ctx context.Context) (string, error) {
	hc, err := i.issuerHTTP()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, ReadyTimeout)
	defer cancel()
	var r *zitadel.Result
	for {
		r, err = zitadel.Setup(ctx, zitadel.Options{Issuer: i.issuer(), HTTP: hc, SetupKeyFile: i.setupKeyPath(),
			SecretsDir: config.SecretsDir(config.DataDir), AdminEmail: i.a.AdminEmail,
			RedirectURIs: zitadelRedirects(i.networkConfig())})
		// Zitadel's gRPC gateway can answer 503 for a moment while its
		// own gRPC server starts: the setup is idempotent, so it goes
		// again until the deadline.
		if err == nil || !strings.Contains(err.Error(), "connection refused") && !strings.Contains(err.Error(), "503") {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
			continue
		}
		break
	}
	if err != nil {
		return "", err
	}
	// The hub reads its client secret, and rookery serve the key it
	// manages people with, as the rookery account.
	uid, gid, err := i.ids()
	if err != nil {
		return "", err
	}
	for _, f := range []string{hubSecretFile, usersKeyFile} {
		if err := os.Chown(secretPath(f), uid, gid); err != nil {
			return "", err
		}
	}
	if r.Branded {
		if i.o.InsideDocker {
			// Compose has no socket in serve; the login service takes its
			// look from Zitadel when it next starts.
		} else if _, err := i.run(ctx, "docker", "restart", LoginName); err != nil {
			return "", fmt.Errorf("restarting the login pages for their new look: %w", err)
		}
	}
	i.zitadel = &zitadelResult{OrgID: r.OrgID, ProjectID: r.ProjectID, CLIClientID: r.CLIClientID, HubClientID: r.HubClientID, AdminLoginName: r.AdminLoginName}
	if r.Changes == 0 {
		return "nothing changed", nil
	}
	return fmt.Sprintf("%d change(s)", r.Changes), nil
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

// hubConfig is the hub's section of server.json.
func (i *Installer) hubConfig() (config.Hub, error) {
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
		// A first-party relay forwards to RelayBind, on loopback, where its
		// link end writes PROXY headers: the hub then names each relayed
		// client by its own address (rookery.network.relay.relayed_proxy_header).
		h.Edge.ProxyProtocol = n.Relayed()
		if n.EdgeTLS == EdgeACME {
			h.Edge.CertFile = acmeFile(n.HubName, "crt")
			caFile = ""
		}
	}
	if i.a.Zitadel() {
		if i.zitadel == nil {
			return config.Hub{}, errors.New("the Zitadel setup did not run")
		}
		h.OIDC = &config.OIDC{Issuer: i.issuer(), ClientID: i.zitadel.CLIClientID, Audience: i.zitadel.ProjectID,
			IntrospectionURL: i.issuer() + "/oauth/v2/introspect", IntrospectionClientID: i.zitadel.HubClientID,
			IntrospectionClientSecretFile: secretPath(hubSecretFile), CAFile: caFile}
	} else {
		h.OIDC = &config.OIDC{Issuer: i.issuer(), ClientID: i.a.OIDCClient, Audience: i.a.OIDCAudience}
	}
	return h, nil
}

func (i *Installer) serverConfig(ctx context.Context) (string, error) {
	h, err := i.hubConfig()
	if err != nil {
		return "", err
	}
	c := config.Server{DataDir: config.DataDir, SecretKeyFile: secretPath(sealKeyFile), Hub: h, Install: i.saved}
	if i.a.Mesh {
		c.Mesh = i.serverMesh()
	}
	if i.a.Zitadel() {
		c.Zitadel = &config.Zitadel{OrgID: i.zitadel.OrgID, ProjectID: i.zitadel.ProjectID, KeyFile: secretPath(usersKeyFile)}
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
// so that the hub reaches the identity provider, and this server its
// edge, without a round trip through DNS or a proxy in front of it.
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
