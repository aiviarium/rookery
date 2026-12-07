package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/install"
)

// openHub is a hub client for the CLI's config. done closes it.
func openHub(e *Env, c config.Client) (h *hubclient.Hub, done func(), err error) {
	h, err = hubclient.New(c)
	if err != nil {
		return nil, nil, err
	}
	h.Out, h.Version = e.Stderr, e.Version
	return h, func() {}, nil
}

// hubSession connects through the hub. A config that still names an
// earlier release's mesh loses it.
func hubSession(ctx context.Context, e *Env, c config.Client) (*node.Node, error) {
	h, done, err := openHub(e, c)
	if err != nil {
		return nil, err
	}
	n, err := h.Connect(ctx)
	if err != nil {
		done()
		return nil, err
	}
	if c.Mesh != "" || c.SystemMesh {
		dropPersonMesh(e, c)
	}
	return n, nil
}

// dropPersonMesh removes the mesh key, certificate and settings an
// earlier release kept for a person, and says how to remove a mesh
// service it installed on the system
// (rookery.network.mesh_leftovers.person_mesh_removed). A failure is only
// a warning: the hub is reached on its edge either way.
func dropPersonMesh(e *Env, c config.Client) {
	if !c.SystemMesh && c.Mesh != "" {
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
	fmt.Fprintln(e.Stderr, "rookery: this release runs no mesh, so this machine's mesh settings are removed")
	if _, err := os.Stat(filepath.Join(install.UnitDir, install.MeshUnit)); err == nil {
		fmt.Fprintf(e.Stderr, "rookery: remove the mesh service an earlier release installed with: sudo systemctl disable --now %s && sudo rm -r %s %s\n",
			install.MeshUnit, filepath.Join(install.UnitDir, install.MeshUnit), config.MeshDir)
	}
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

// login signs in and shows the session works at the hub.
func login(ctx context.Context, e *Env, c config.Client, device, noBrowser bool) error {
	h, done, err := openHub(e, c)
	if err != nil {
		return err
	}
	defer done()
	if noBrowser {
		h.OpenBrowser = func(string) error { return nil }
	}
	tok, err := h.Login(ctx, device)
	if err != nil {
		return err
	}
	n, err := h.Connect(ctx)
	if err != nil {
		return fmt.Errorf("signed in at the identity provider, but the hub refuses the session: %w", err)
	}
	defer n.Close()
	fmt.Fprintf(e.Stdout, "Signed in to %s as %s.\n", c.Hub, who(tok.IDToken))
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

// loginFlags are how `server install` over SSH signs in here.
type loginFlags struct {
	noLogin, noBrowser, device bool
}

// serverInstallRemote installs over SSH, then signs in here.
func serverInstallRemote(ctx context.Context, e *Env, o install.RemoteOptions, j loginFlags) error {
	o.Out = e.Stderr
	r, err := install.InstallRemote(ctx, o)
	if err != nil {
		if install.IsUsage(err) {
			return usageError{err}
		}
		return err
	}
	fmt.Fprintln(e.Stderr)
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
