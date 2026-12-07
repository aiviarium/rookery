package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/mesh/daemon"
	"github.com/aiviarium/rookery/rookery/mesh/hostsfile"
	"github.com/aiviarium/rookery/rookery/mesh/meshnet"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/mesh/socks"
	"github.com/aiviarium/rookery/rookery/meshclient"
)

// embedded starts Nebula in user space for a client whose hub is on the
// mesh and whose mesh is not the system's; nil when there is none to
// start. A hub on its client edge is reached directly, also from a
// machine on the mesh.
func embedded(c config.Client) (*meshnet.Net, error) {
	if c.Mesh == "" || c.SystemMesh || !onMesh(c.Hub) {
		return nil, nil
	}
	return meshclient.Open(c.Mesh, nil)
}

// onMesh reports whether a hub URL names a host under the mesh's domain.
func onMesh(hub string) bool {
	u, err := url.Parse(hub)
	if err != nil {
		return false
	}
	return strings.HasSuffix(u.Hostname(), "."+nebcfg.Domain)
}

// openHub is a hub client over this machine's mesh. done stops the mesh.
func openHub(e *Env, c config.Client) (h *hubclient.Hub, mn *meshnet.Net, done func(), err error) {
	mn, err = embedded(c)
	if err != nil {
		return nil, nil, nil, err
	}
	done = func() {}
	if mn != nil {
		done = func() { mn.Close() }
	}
	h, err = hubclient.New(c)
	if err != nil {
		done()
		return nil, nil, nil, err
	}
	h.Out, h.Version = e.Stderr, e.Version
	if mn != nil {
		h.Net = mn
	}
	return h, mn, done, nil
}

// hubSession connects through the hub and renews the machine's
// certificate when it is past half its life. The mesh stops with the
// session.
func hubSession(ctx context.Context, e *Env, c config.Client) (*node.Node, error) {
	h, mn, done, err := openHub(e, c)
	if err != nil {
		return nil, err
	}
	n, err := h.Connect(ctx)
	if err != nil {
		done()
		return nil, err
	}
	if mn != nil {
		go func() { _ = n.Wait(context.Background()); done() }()
	}
	switch {
	case c.Mesh != "" && !onMesh(c.Hub):
		dropPersonMesh(e, c)
	case c.Mesh != "":
		renewIfDue(ctx, e, n, c, mn)
	}
	return n, nil
}

// dropPersonMesh removes the mesh key, certificate and settings an
// earlier release kept for a person whose hub is on its edge now, and
// says how to remove a mesh service it installed on the system. A
// failure is only a warning: the hub is reached on its edge either way.
func dropPersonMesh(e *Env, c config.Client) {
	if !c.SystemMesh {
		if err := os.RemoveAll(c.Mesh); err != nil {
			fmt.Fprintf(e.Stderr, "rookery: warning: cannot remove this machine's mesh files in %s: %v\n", c.Mesh, err)
			return
		}
	}
	c.Mesh, c.SystemMesh = "", false
	if err := writeClient(c); err != nil {
		fmt.Fprintf(e.Stderr, "rookery: warning: %v\n", err)
		return
	}
	fmt.Fprintln(e.Stderr, "rookery: the hub is on its edge, so this machine's mesh settings are removed")
	if _, err := os.Stat(filepath.Join(install.UnitDir, install.MeshUnit)); err == nil {
		fmt.Fprintf(e.Stderr, "rookery: remove the mesh service an earlier release installed with: sudo systemctl disable --now %s && sudo rm -r %s %s\n",
			install.MeshUnit, filepath.Join(install.UnitDir, install.MeshUnit), config.MeshDir)
	}
}

// renewIfDue renews at half-life; a failure is only a warning, since the
// certificate still works.
func renewIfDue(ctx context.Context, e *Env, n *node.Node, c config.Client, mn *meshnet.Net) {
	due, err := meshclient.Due(c.Mesh, time.Now())
	if err != nil || !due {
		return
	}
	if _, err := meshclient.Renew(ctx, n, c.Mesh, mn); err != nil {
		fmt.Fprintf(e.Stderr, "rookery: warning: this machine's mesh certificate is past half its life and did not renew: %v\n", err)
	}
}

// proxyNote starts the SOCKS proxy a browser reaches the sign-in pages
// through, when the mesh is in this process only.
func proxyNote(e *Env, mn *meshnet.Net) (func(), error) {
	if mn == nil {
		return func() {}, nil
	}
	s, err := socks.Listen("127.0.0.1:0", mn.DialContext, nil)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(e.Stderr, "The sign-in pages are on the mesh. A browser reaches them through this machine's proxy, socks5://%s,\n"+
		"for example: chromium --proxy-server=socks5://%s URL (or run `rookery mesh join --system` once, for Nebula as a service).\n", s.Addr(), s.Addr())
	return func() { _ = s.Close() }, nil
}

func runMeshDaemon(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "mesh daemon")
	path := fs.String("config", filepath.Join(config.MeshDir, nebcfg.FileName), "the mesh profile")
	if err := parse(fs, args); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(e.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return daemon.Run(ctx, *path, daemon.Options{Log: log, Version: e.Version})
}

func runMeshKeygen(_ context.Context, e *Env, args []string) error {
	fs := flags(e, "mesh keygen")
	out := fs.String("out", install.HostKeyPath(), "the key file, made once and kept")
	if err := parse(fs, args); err != nil {
		return err
	}
	pub, _, err := install.EnsureHostKey(*out)
	if err != nil {
		return err
	}
	_, err = e.Stdout.Write(pub)
	return err
}

func runMeshInvite(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "mesh invite")
	local := fs.Bool("local", false, "make it through rookery serve's local socket, on the server")
	asJSON := fs.Bool("json", false, "print JSON")
	name := fs.String("name", "", "who or which machine it is for")
	uses := fs.Int("uses", 1, "how many machines may join with it")
	expires := fs.Duration("expires", 24*time.Hour, "how long it is valid, at most 24h")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *name == "" {
		return usagef("--name: say who or which machine the invite is for")
	}
	if *expires <= 0 || *expires > 24*time.Hour {
		return usagef("--expires: between 1s and 24h")
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer n.Close()
	inv, err := localsock.MakeInvite(ctx, n, *name, *expires, *uses)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(e.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(inv)
	}
	fmt.Fprintf(e.Stdout, "%s\n\nValid until %s for %d machine(s). On the machine, run:\n  rookery mesh join %s\n",
		inv.Token, inv.ExpiresAt.Local().Format(time.RFC1123), inv.Uses, inv.Token)
	return nil
}

type joinFlags struct {
	system, noLogin, noBrowser, device bool
	dir                                string
	// hub, if set, replaces the hub's mesh address: its client edge.
	hub string
}

func runMeshJoin(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "mesh join")
	var j joinFlags
	fs.BoolVar(&j.system, "system", false, "run Nebula as a service (rookery-mesh, with a TUN device; needs root), for browsers and other programs")
	fs.BoolVar(&j.noLogin, "no-login", false, "join only; sign in later with rookery login")
	fs.BoolVar(&j.noBrowser, "no-browser", false, "print the sign-in URL and do not open a browser")
	fs.BoolVar(&j.device, "device", false, "sign in on another device with a code")
	fs.StringVar(&j.dir, "dir", "", "this machine's mesh directory (default ~/.config/rookery/mesh)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err}
	}
	if fs.NArg() != 1 {
		return usagef("give the invite: rookery mesh join TOKEN")
	}
	return joinAndLogin(ctx, e, fs.Arg(0), j)
}

// joinAndLogin joins with an invite, keeps the hub's address, signs in,
// and claims the machine with its first renewal.
func joinAndLogin(ctx context.Context, e *Env, token string, j joinFlags) error {
	dir := j.dir
	if dir == "" {
		if j.system {
			dir = config.MeshDir
		} else {
			d, err := meshclient.DefaultDir()
			if err != nil {
				return err
			}
			dir = d
		}
	}
	if j.system && os.Geteuid() != 0 {
		return errors.New("--system needs root: it runs Nebula as a service with a TUN device; run it with sudo, or join without --system")
	}
	o := meshclient.JoinOptions{Out: e.Stderr}
	if j.system {
		o.HostsFile = hostsfile.Path
	}
	joined, err := meshclient.Join(ctx, token, dir, o)
	if err != nil {
		return err
	}
	c := joined.Client
	if j.system {
		c.SystemMesh = true
		if err := install.StartMeshUnit(ctx, nil); err != nil {
			return err
		}
	}
	if j.hub != "" {
		c.Hub = j.hub
	}
	if cur, err := loadClient(); err == nil {
		c.RedirectPort = cur.RedirectPort
	}
	if err := writeClient(c); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "Joined the mesh as %s; the hub is %s.\n", joined.Address, c.Hub)
	if j.noLogin {
		fmt.Fprintln(e.Stdout, "Sign in with: rookery login")
		return nil
	}
	return login(ctx, e, c, j.device, j.noBrowser)
}

func writeClient(c config.Client) error {
	d, err := config.UserDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	if err := config.Write(filepath.Join(d, "config.json"), c, 0o600); err != nil {
		return fmt.Errorf("cannot keep the hub's address: %w", err)
	}
	return nil
}

// login signs in over the client's mesh and shows the session works at
// the hub; a machine that joined and is not claimed yet is claimed.
func login(ctx context.Context, e *Env, c config.Client, device, noBrowser bool) error {
	h, mn, done, err := openHub(e, c)
	if err != nil {
		return err
	}
	defer done()
	if noBrowser {
		h.OpenBrowser = func(string) error { return nil }
	}
	stop, err := proxyNote(e, mn)
	if err != nil {
		return err
	}
	tok, err := h.Login(ctx, device)
	stop()
	if err != nil {
		return err
	}
	n, err := h.Connect(ctx)
	if err != nil {
		return fmt.Errorf("signed in at the identity provider, but the hub refuses the session: %w", err)
	}
	defer n.Close()
	if c.Mesh != "" {
		if !meshclient.Claimed(c.Mesh) {
			if _, err := meshclient.Renew(ctx, n, c.Mesh, mn); err != nil {
				return fmt.Errorf("signed in, but this machine is not claimed for you: %w", err)
			}
		} else {
			renewIfDue(ctx, e, n, c, mn)
		}
	}
	fmt.Fprintf(e.Stdout, "Signed in to %s as %s.\n", c.Hub, who(tok.IDToken))
	return nil
}

func runMeshStatus(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "mesh status")
	asJSON := fs.Bool("json", false, "print JSON")
	dirFlag := fs.String("dir", "", "the mesh directory (default: the one configured)")
	if err := parse(fs, args); err != nil {
		return err
	}
	dir := *dirFlag
	system := false
	if dir == "" {
		if c, err := loadClient(); err == nil && c.Mesh != "" {
			dir, system = c.Mesh, c.SystemMesh
		} else if _, err := os.Stat(filepath.Join(config.MeshDir, meshclient.CertFile)); err == nil {
			dir, system = config.MeshDir, true
		} else {
			return errors.New("this machine is not on a mesh; run `rookery mesh join` with an invite")
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, meshclient.CertFile))
	if err != nil {
		return err
	}
	crt, err := pki.ParseCertificate(b)
	if err != nil {
		return err
	}
	due, _ := meshclient.Due(dir, time.Now())
	st := struct {
		Dir         string    `json:"dir"`
		Name        string    `json:"name"`
		Address     string    `json:"address"`
		Groups      []string  `json:"groups"`
		NotAfter    time.Time `json:"notAfter"`
		Fingerprint string    `json:"fingerprint"`
		Due         bool      `json:"renewalDue"`
		System      bool      `json:"systemNebula"`
	}{dir, crt.Name(), crt.Networks()[0].Addr().String(), crt.Groups(), crt.NotAfter(), pki.Fingerprint(crt), due, system}
	if *asJSON {
		enc := json.NewEncoder(e.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "directory\t%s\n", st.Dir)
	fmt.Fprintf(tw, "address\t%s\n", st.Address)
	fmt.Fprintf(tw, "name\t%s\n", st.Name)
	fmt.Fprintf(tw, "groups\t%s\n", strings.Join(st.Groups, ", "))
	fmt.Fprintf(tw, "expires\t%s%s\n", st.NotAfter.Local().Format(time.RFC1123), map[bool]string{true: " (renewal due)", false: ""}[due])
	fmt.Fprintf(tw, "nebula\t%s\n", map[bool]string{true: "the system's (rookery-mesh)", false: "in each rookery command"}[system])
	return tw.Flush()
}

func runMeshProxy(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "mesh proxy")
	listen := fs.String("listen", "127.0.0.1:1080", "the SOCKS5 proxy's address")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := loadClient()
	if err != nil {
		return err
	}
	if c.Mesh == "" {
		return errors.New("this machine is not on a mesh; run `rookery mesh join` with an invite")
	}
	mn, err := meshclient.Open(c.Mesh, nil)
	if err != nil {
		return err
	}
	defer mn.Close()
	s, err := socks.Listen(*listen, mn.DialContext, nil)
	if err != nil {
		return err
	}
	defer s.Close()
	fmt.Fprintf(e.Stdout, "The mesh is at socks5://%s until interrupted.\n", s.Addr())
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	return nil
}

func runMeshCAInit(_ context.Context, e *Env, args []string) error {
	fs := flags(e, "mesh ca init")
	dir := fs.String("dir", "", "where the offline CA is kept (default ~/.config/rookery/ca)")
	overlay := fs.String("overlay", install.DefaultOverlay, "the overlay network")
	single := fs.Bool("single", false, "one CA on the server for both roles (a lab): pass --single to rookery server install instead")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *single {
		return usagef("--single makes the CA on the server, during its install: run `rookery server install --single` there. It gives up the split: whoever holds the server holds every identity on the mesh")
	}
	p, err := netip.ParsePrefix(*overlay)
	if err != nil {
		return usagef("--overlay: %v", err)
	}
	d, err := caDir(*dir)
	if err != nil {
		return err
	}
	ca, made, err := install.OfflineCA(d, p)
	if err != nil {
		return err
	}
	if !made {
		fmt.Fprintf(e.Stdout, "The offline CA is already in %s (%s).\n", d, ca.Fingerprint())
		return nil
	}
	fmt.Fprintf(e.Stdout, "Made the offline CA in %s (%s).\nKeep a copy somewhere safe: rookery mesh ca export --out PATH\n", d, ca.Fingerprint())
	return nil
}

func caDir(dir string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	d, err := config.UserDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "ca"), nil
}

func runMeshCAExport(_ context.Context, e *Env, args []string) error {
	fs := flags(e, "mesh ca export")
	dir := fs.String("dir", "", "the offline CA's directory (default ~/.config/rookery/ca)")
	server := fs.String("server", "", "the CA of a server installed over SSH, by its address")
	out := fs.String("out", "", "write PATH.crt and PATH.key (the key is a secret: put it on a USB stick or in a password manager)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *out == "" {
		return usagef("--out PATH is needed")
	}
	d := *dir
	var err error
	switch {
	case *server != "":
		if d, err = install.ServerDir(*server); err != nil {
			return err
		}
	case d == "":
		if d, err = caDir(""); err != nil {
			return err
		}
	}
	ca, err := pki.LoadCA(filepath.Join(d, "offline-ca.crt"), filepath.Join(d, "offline-ca.key"))
	if err != nil {
		return fmt.Errorf("no offline CA in %s: %w", d, err)
	}
	for _, f := range []struct {
		path string
		b    []byte
		mode os.FileMode
	}{{*out + ".key", ca.KeyPEM(), 0o600}, {*out + ".crt", ca.CertPEM(), 0o644}} {
		if _, err := os.Stat(f.path); err == nil {
			return fmt.Errorf("%s exists; choose another --out", f.path)
		}
		if err := config.WriteFile(f.path, f.b, f.mode); err != nil {
			return err
		}
	}
	fmt.Fprintf(e.Stdout, "Wrote %s.crt and %s.key (%s).\n", *out, *out, ca.Fingerprint())
	return nil
}

func runServerFirewall(ctx context.Context, e *Env, args []string) error {
	if len(args) != 1 || (args[0] != "confirm" && args[0] != "revert") {
		return usagef("rookery server firewall confirm|revert")
	}
	if args[0] == "confirm" {
		if err := install.ConfirmFirewall(ctx, nil); err != nil {
			return err
		}
		fmt.Fprintln(e.Stdout, "The firewall stays, and loads at boot.")
		return nil
	}
	if err := install.RevertFirewall(ctx, nil); err != nil {
		return err
	}
	fmt.Fprintln(e.Stdout, "The firewall is gone; everything this server listens on is reachable again.")
	return nil
}

// serverInstallRemote installs over SSH, then joins and signs in here.
func serverInstallRemote(ctx context.Context, e *Env, o install.RemoteOptions, j joinFlags) error {
	o.Out = e.Stderr
	r, err := install.InstallRemote(ctx, o)
	if err != nil {
		if install.IsUsage(err) {
			return usageError{err}
		}
		return err
	}
	fmt.Fprintln(e.Stderr)
	if r.Invite != nil {
		// A server that keeps a mesh and has no edge yet.
		return joinAndLogin(ctx, e, r.Invite.Token, j)
	}
	c := config.Client{Hub: r.Edge, Pin: r.Pin, CAFile: r.CAFile}
	if cur, err := loadClient(); err == nil {
		c.RedirectPort = cur.RedirectPort
	}
	if err := writeClient(c); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "The hub is %s.\n", c.Hub)
	if j.noLogin {
		fmt.Fprintln(e.Stdout, "Sign in with: rookery login")
		return nil
	}
	return login(ctx, e, c, j.device, j.noBrowser)
}
