package install

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/relay"
)

// Installing from the owner's machine over SSH: the
// offline CA is made and kept here, it signs the control host's
// certificate here, and only certificates go to the server. The server
// runs the same install as from its own shell, then this machine joins
// the mesh with an invite the server makes.

// RemoteDir is where the files of an install over SSH go on the server.
const RemoteDir = "/root/.rookery-install"

// RemoteOptions configure an install over SSH.
type RemoteOptions struct {
	// Target is USER@HOST.
	Target     string
	SSHKey     string
	SSHOptions []string
	// Binary is the rookery binary for the server (default: this one).
	Binary string
	// Answers are passed on; Address defaults to HOST.
	Answers Answers
	// Dir keeps the offline CA (default ~/.config/rookery/servers/HOST).
	Dir string
	// InviteName names this machine's invite.
	InviteName string
	Out        io.Writer
	// SSH, if set, replaces running ssh (tests).
	SSH func(ctx context.Context, stdin io.Reader, out io.Writer, args ...string) ([]byte, error)
}

// Remote is what an install over SSH leaves for this machine.
type Remote struct {
	// Invite is a mesh invite, from a server that keeps a mesh and has no
	// edge; nil otherwise.
	Invite  *localsock.Invite
	Dir     string
	Address string
	// Edge is the hub's URL on the edge, "" for a server that keeps a
	// mesh and has none. Pin is the hub's pin, and CAFile the copy of
	// Rookery's CA in Dir when it certifies the edge.
	Edge, Pin, CAFile string
}

// SSH timeouts: one command, and the install itself.
const (
	sshTimeout     = 2 * time.Minute
	installTimeout = 10 * time.Minute
)

func (o *RemoteOptions) ssh(ctx context.Context, timeout time.Duration, stdin io.Reader, out io.Writer, cmd string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := []string{"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "-o", "ConnectTimeout=15",
		"-o", "ServerAliveInterval=15", "-o", "ControlMaster=no", "-o", "ControlPath=none"}
	if o.SSHKey != "" {
		args = append(args, "-i", o.SSHKey)
	}
	for _, s := range o.SSHOptions {
		args = append(args, "-o", s)
	}
	args = append(args, o.Target, "--", cmd)
	if o.SSH != nil {
		return o.SSH(ctx, stdin, out, args...)
	}
	c := exec.CommandContext(ctx, "ssh", args...)
	c.Stdin = stdin
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	if out != nil {
		c.Stdout = io.MultiWriter(&stdout, out)
	}
	c.Stderr = &stderr
	if out != nil {
		c.Stderr = io.MultiWriter(&stderr, out)
	}
	c.WaitDelay = 5 * time.Second
	err := c.Run()
	if ctx.Err() != nil {
		return stdout.Bytes(), fmt.Errorf("ssh %s %q did not finish within %v", o.Target, cmd, timeout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if out != nil {
			msg = "see above"
		}
		return stdout.Bytes(), fmt.Errorf("ssh %s %q: %w (%s)", o.Target, cmd, err, msg)
	}
	return stdout.Bytes(), nil
}

// upload copies a local file to path on the server unless it is there
// already.
func (o *RemoteOptions) upload(ctx context.Context, local, path string, mode os.FileMode) (bool, error) {
	f, err := os.Open(local)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	cur, _ := o.ssh(ctx, sshTimeout, nil, nil, "sha256sum "+shellQuote(path)+" 2>/dev/null || true")
	if strings.HasPrefix(string(cur), sum+" ") {
		return false, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	q, qn := shellQuote(path), shellQuote(path+".new")
	cmd := fmt.Sprintf("mkdir -p %s && cat > %s && chmod %o %s && mv %s %s", shellQuote(filepath.Dir(path)), qn, mode, qn, qn, q)
	if _, err := o.ssh(ctx, installTimeout, f, nil, cmd); err != nil {
		return false, err
	}
	return true, nil
}

func (o *RemoteOptions) put(ctx context.Context, b []byte, path string) error {
	q := shellQuote(path)
	_, err := o.ssh(ctx, sshTimeout, bytes.NewReader(b), nil, fmt.Sprintf("mkdir -p %s && umask 022 && cat > %s", shellQuote(filepath.Dir(path)), q))
	return err
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ServerDir is where this machine keeps a server's offline CA.
func ServerDir(host string) (string, error) {
	d, err := config.UserDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "servers", host), nil
}

// OfflineCA loads the offline CA in dir, making it for overlay if there
// is none. made says it is new.
func OfflineCA(dir string, overlay netip.Prefix) (ca *pki.CA, made bool, err error) {
	crt, key := filepath.Join(dir, "offline-ca.crt"), filepath.Join(dir, "offline-ca.key")
	if ca, err := pki.LoadCA(crt, key); err == nil {
		return ca, false, nil
	} else if _, serr := os.Stat(crt); !errors.Is(serr, os.ErrNotExist) {
		return nil, false, err
	}
	ca, err = NewOfflineCA(overlay)
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	if err := config.WriteFile(key, ca.KeyPEM(), 0o600); err != nil {
		return nil, false, err
	}
	if err := config.WriteFile(crt, ca.CertPEM(), 0o644); err != nil {
		return nil, false, err
	}
	return ca, true, nil
}

// InstallRemote installs Rookery on the server over SSH and returns an
// invite for this machine.
func InstallRemote(ctx context.Context, o RemoteOptions) (*Remote, error) {
	if o.Out == nil {
		o.Out = io.Discard
	}
	host := o.Target
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	if host == "" {
		return nil, usageErr("server install: give the server as USER@ADDRESS")
	}
	a := o.Answers
	if a.Address == "" {
		if _, err := netip.ParseAddr(host); err != nil {
			return nil, usageErr("server install: %s is not an IP address; pass --address with the server's public address", host)
		}
		a.Address = host
	}
	if a.Single || a.OfflineCAOut != "" || a.OfflineCA != "" || a.ControlCert != "" {
		return nil, usageErr("server install over SSH keeps the offline CA on this machine; --single, --offline-ca-out, --offline-ca and --control-cert are for an install from the server's shell")
	}
	start := time.Now()
	step := func(what string) func(string) {
		t := time.Now()
		fmt.Fprintf(o.Out, "  %-28s ", what)
		return func(detail string) { fmt.Fprintf(o.Out, "%s (%v)\n", detail, time.Since(t).Round(time.Millisecond)) }
	}
	fmt.Fprintf(o.Out, "Installing Rookery on %s over SSH.\n", o.Target)

	done := step("ssh")
	if _, err := o.ssh(ctx, sshTimeout, nil, nil, "test \"$(id -u)\" = 0 && uname -m"); err != nil {
		return nil, fmt.Errorf("%w; the install needs root on the server (ssh root@ADDRESS, with your key in its authorized_keys)", err)
	}
	done("reached as root")
	// A server an earlier release installed keeps its mesh until every
	// host has moved; a new one has none, and no offline CA.
	if out, err := o.ssh(ctx, sshTimeout, nil, nil, "test -e "+shellQuote(meshProfile)+" && echo mesh || true"); err == nil && strings.TrimSpace(string(out)) == "mesh" {
		a.Mesh = true
	}
	if a.RelayLink != "" {
		if a.Mesh {
			return nil, usageErr("server install: the server keeps its mesh until every host has moved off it; pair it with a relay once it has none (rookery server remove-mesh)")
		}
		l, err := relay.ParseLink(a.RelayLink)
		if err != nil {
			return nil, usageErr("server install: %v", err)
		}
		a.Relay = l.Address
	}
	a.Defaults()
	overlay := a.overlay()
	dir := o.Dir
	if dir == "" {
		var err error
		if dir, err = ServerDir(host); err != nil {
			return nil, err
		}
	}
	var ca *pki.CA
	if a.Mesh {
		done = step("offline CA")
		var made bool
		var err error
		if ca, made, err = OfflineCA(dir, overlay); err != nil {
			return nil, err
		}
		if ca.Cert.Networks()[0] != overlay {
			return nil, fmt.Errorf("the offline CA in %s is for %v, not %v; pass --overlay %v", dir, ca.Cert.Networks()[0], overlay, ca.Cert.Networks()[0])
		}
		if made {
			done("made " + filepath.Join(dir, "offline-ca.key") + "; keep a copy (rookery mesh ca export)")
		} else {
			done("in " + dir)
		}
	}
	var err error

	done = step("binary")
	bin := o.Binary
	if bin == "" {
		if bin, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	remoteBin := RemoteDir + "/rookery"
	changed, err := o.upload(ctx, bin, remoteBin, 0o755)
	if err != nil {
		return nil, err
	}
	done(map[bool]string{true: "copied", false: "up to date"}[changed])

	if a.Images != "" {
		done = step("images")
		remote := RemoteDir + "/images.tar"
		changed, err := o.upload(ctx, a.Images, remote, 0o600)
		if err != nil {
			return nil, err
		}
		a.Images = remote
		done(map[bool]string{true: "copied", false: "up to date"}[changed])
	}

	if a.Bun != "" {
		done = step("bun")
		remote := RemoteDir + "/" + filepath.Base(a.Bun)
		if !strings.HasSuffix(remote, ".zip") {
			remote = RemoteDir + "/bun"
		}
		changed, err := o.upload(ctx, a.Bun, remote, 0o755)
		if err != nil {
			return nil, err
		}
		a.Bun = remote
		done(map[bool]string{true: "copied", false: "up to date"}[changed])
	}

	if a.Sparrow != "" {
		done = step("sparrow")
		remote := RemoteDir + "/sparrow"
		changed, err := o.upload(ctx, a.Sparrow, remote, 0o755)
		if err != nil {
			return nil, err
		}
		a.Sparrow = remote
		done(map[bool]string{true: "copied", false: "up to date"}[changed])
	}

	args := []string{remoteBin, "server", "install", "--yes", "--address", a.Address, "--no-firewall-confirm", "--no-invite"}
	if a.Mesh {
		done = step("control host's certificate")
		pub, err := o.ssh(ctx, sshTimeout, nil, nil, remoteBin+" mesh keygen")
		if err != nil {
			return nil, err
		}
		pk, err := pki.ParsePublicKey(pub)
		if err != nil {
			return nil, fmt.Errorf("the server's Nebula key: %w", err)
		}
		crt, err := ca.Sign(ControlRequest(overlay, pk))
		if err != nil {
			return nil, err
		}
		if err := o.put(ctx, ca.CertPEM(), RemoteDir+"/offline-ca.crt"); err != nil {
			return nil, err
		}
		if err := o.put(ctx, pki.MustPEM(crt), RemoteDir+"/control.crt"); err != nil {
			return nil, err
		}
		done("signed here, for " + a.ControlAddress().String())
		args = append(args, "--overlay", overlay.String(), "--offline-ca", RemoteDir+"/offline-ca.crt", "--control-cert", RemoteDir+"/control.crt")
	}
	if a.AdminEmail != "" {
		args = append(args, "--admin-email", a.AdminEmail)
	}
	if a.Private {
		args = append(args, "--private")
	}
	if a.Nest {
		args = append(args, "--nest")
	}
	for _, f := range a.NestFeatures {
		args = append(args, "--nest-feature", f)
	}
	for _, f := range []struct {
		flag string
		v    int
	}{{"--hub-port", o.Answers.HubPort}, {"--identity-port", o.Answers.IdentityPort}, {"--postgres-port", o.Answers.PostgresPort}} {
		if f.v != 0 {
			args = append(args, f.flag, fmt.Sprint(f.v))
		}
	}
	for _, f := range []struct{ flag, v string }{{"--oidc-issuer", a.OIDCIssuer}, {"--oidc-client", a.OIDCClient}, {"--oidc-audience", a.OIDCAudience}, {"--images", a.Images}, {"--bun", a.Bun}, {"--sparrow", a.Sparrow},
		{"--edge-address", o.Answers.EdgeAddress}, {"--domain", a.Domain}, {"--hub-name", o.Answers.HubName}, {"--identity-name", o.Answers.IdentityName}, {"--nest-name", a.NestName}} {
		if f.v != "" {
			args = append(args, f.flag, f.v)
		}
	}
	// The relay link holds a pairing token: it goes on the install's
	// standard input, never in its arguments.
	var stdin io.Reader
	if a.RelayLink != "" {
		args = append(args, "--relay")
		stdin = strings.NewReader(a.RelayLink + "\n")
	}
	var q []string
	for _, s := range args {
		q = append(q, shellQuote(s))
	}
	fmt.Fprintln(o.Out)
	if _, err := o.ssh(ctx, installTimeout, stdin, indent(o.Out), strings.Join(q, " ")+" 2>&1"); err != nil {
		return nil, fmt.Errorf("the install on the server failed: %w", err)
	}

	// A new connection shows SSH still gets through the firewall.
	done = step("firewall")
	if _, err := o.ssh(ctx, sshTimeout, nil, nil, shellQuote(BinaryPath)+" server firewall confirm"); err != nil {
		return nil, fmt.Errorf("%w; the firewall reverts by itself within %v", err, RevertAfter)
	}
	done("confirmed from a new SSH connection")

	r := &Remote{Dir: dir, Address: a.Address}
	if a.Network().Edge == "" {
		done = step("invite")
		name := o.InviteName
		if name == "" {
			name, _ = os.Hostname()
		}
		out, err := o.ssh(ctx, sshTimeout, nil, nil, shellQuote(BinaryPath)+" mesh invite --local --json --name "+shellQuote(name))
		if err != nil {
			return nil, err
		}
		var inv localsock.Invite
		if err := json.Unmarshal(out, &inv); err != nil || inv.Token == "" {
			return nil, fmt.Errorf("the server's invite: %v: %q", err, out)
		}
		done("for " + name)
		r.Invite = &inv
	} else {
		b, err := o.ssh(ctx, sshTimeout, nil, nil, "cat "+shellQuote(filepath.Join(config.HubDir(config.DataDir), config.AddrsFile)))
		if err != nil {
			return nil, err
		}
		eps, err := config.ParseEndpoints(b)
		if err != nil || eps.Edge == "" {
			return nil, fmt.Errorf("the hub lists no edge in its endpoints: %v: %q", err, b)
		}
		r.Edge, r.Pin = eps.Edge, eps.Pin
		if a.Network().EdgeTLS == EdgeCA {
			pem, err := o.ssh(ctx, sshTimeout, nil, nil, "cat "+shellQuote(config.CAFile))
			if err != nil {
				return nil, err
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
			r.CAFile = filepath.Join(dir, "ca.pem")
			if err := os.WriteFile(r.CAFile, pem, 0o644); err != nil {
				return nil, err
			}
		}
	}
	fmt.Fprintf(o.Out, "The server is installed (%v).\n", time.Since(start).Round(time.Second))
	return r, nil
}

type usageErrorT struct{ error }

// usageErr is a mistake on the command line.
func usageErr(f string, a ...any) error { return usageErrorT{fmt.Errorf(f, a...)} }

// IsUsage reports whether err is a mistake on the command line.
func IsUsage(err error) bool {
	var u usageErrorT
	return errors.As(err, &u)
}

// indent prefixes the server's lines.
func indent(w io.Writer) io.Writer { return &prefixer{w: w, start: true} }

type prefixer struct {
	w     io.Writer
	start bool
}

func (p *prefixer) Write(b []byte) (int, error) {
	var out []byte
	for _, c := range b {
		if p.start {
			out = append(out, "  | "...)
			p.start = false
		}
		out = append(out, c)
		if c == '\n' {
			p.start = true
		}
	}
	if _, err := p.w.Write(out); err != nil {
		return 0, err
	}
	return len(b), nil
}
