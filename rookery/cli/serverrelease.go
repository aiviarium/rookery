package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// The server's version and the newest release, through rookery.server:
// from this machine through the hub, or on the server through its local
// socket.

const serverFacet = "rookery.server"

// serverInfo is rookery.server's ServerInfo as the CLI prints it.
type serverInfo struct {
	Version     string       `json:"version"`
	OS          string       `json:"os"`
	Arch        string       `json:"arch"`
	Release     releaseCheck `json:"release"`
	AutoUpgrade bool         `json:"autoUpgrade"`
	CanUpgrade  bool         `json:"canUpgrade"`
	// Upgrade is the last upgrade of the server, if one ran.
	Upgrade *upgradeState `json:"upgrade,omitempty"`
	// IdentityStack says the server still keeps the identity stack of an
	// earlier release, which `rookery server migrate-identity` moves off.
	IdentityStack bool `json:"identityStack,omitempty"`
	// Web is the web build the hub serves, when the server keeps one.
	Web *serverWeb `json:"web,omitempty"`
	// Network is where the server is reached, and how its hosts move off
	// the mesh.
	Network *serverNetwork `json:"network,omitempty"`
}

// serverWeb is rookery.server's ServerWeb as the CLI prints it.
type serverWeb struct {
	Serving     string     `json:"serving,omitempty"`
	Source      string     `json:"source,omitempty"`
	Candidate   string     `json:"candidate,omitempty"`
	FollowedAt  *time.Time `json:"followedAt,omitempty"`
	FollowError string     `json:"followError,omitempty"`
}

type releaseCheck struct {
	Source    string     `json:"source"`
	Latest    string     `json:"latest,omitempty"`
	Notes     string     `json:"notes,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	Problem   string     `json:"problem,omitempty"`
	Newer     bool       `json:"newer"`
	// Blockers refuse an upgrade to Latest without force.
	Blockers []releaseBlocker `json:"blockers,omitempty"`
}

type releaseBlocker struct {
	Message string `json:"message"`
	Plugin  string `json:"plugin,omitempty"`
	Version string `json:"version,omitempty"`
}

func readServerInfo(t *sval.Types, res any) (serverInfo, error) {
	f, err := t.Fields("ServerInfo", res)
	if err != nil {
		return serverInfo{}, err
	}
	rf, err := t.Fields("ReleaseCheck", f["release"])
	if err != nil {
		return serverInfo{}, err
	}
	i := serverInfo{Version: sval.String(f, "version"), OS: sval.String(f, "os"), Arch: sval.String(f, "arch")}
	i.AutoUpgrade, _ = f["autoUpgrade"].(bool)
	i.CanUpgrade, _ = f["canUpgrade"].(bool)
	i.IdentityStack, _ = f["identityStack"].(bool)
	i.Upgrade = readUpgradeState(t, f)
	i.Release = releaseCheck{Source: sval.String(rf, "source"), Latest: sval.String(rf, "latest"), Notes: sval.String(rf, "notes"),
		Problem: sval.String(rf, "problem")}
	i.Release.Newer, _ = rf["newer"].(bool)
	list, _ := rf["blockers"].([]any)
	for _, b := range list {
		bf, err := t.Fields("ReleaseBlocker", b)
		if err != nil {
			return serverInfo{}, err
		}
		i.Release.Blockers = append(i.Release.Blockers, releaseBlocker{Message: sval.String(bf, "message"), Plugin: sval.String(bf, "plugin"), Version: sval.String(bf, "version")})
	}
	if at := timeOf(rf["checkedAt"]); !at.IsZero() {
		i.Release.CheckedAt = &at
	}
	if v, ok := f["web"]; ok && v != nil {
		wf, err := t.Fields("ServerWeb", v)
		if err != nil {
			return serverInfo{}, err
		}
		w := &serverWeb{Serving: sval.String(wf, "serving"), Source: sval.String(wf, "source"),
			Candidate: sval.String(wf, "candidate"), FollowError: sval.String(wf, "followError")}
		if at := timeOf(wf["followedAt"]); !at.IsZero() {
			w.FollowedAt = &at
		}
		i.Web = w
	}
	i.Network = readNetwork(t, f)
	return i, nil
}

// serverCall is a call on rookery.server.
func serverCall(ctx context.Context, e *Env, local bool, what, method string, in any) (serverInfo, error) {
	n, err := connect(ctx, e, local)
	if err != nil {
		return serverInfo{}, err
	}
	defer n.Close()
	t, err := facetTypes(n, serverFacet, local)
	if err != nil {
		return serverInfo{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*CallTimeout)
	defer cancel()
	res, err := n.Call(cctx, serverFacet, method, in)
	if err != nil {
		return serverInfo{}, callError(what, err)
	}
	return readServerInfo(t, res)
}

func (i serverInfo) print(e *Env) {
	fmt.Fprintf(e.Stdout, "rookery %s (%s/%s)\n", i.Version, i.OS, i.Arch)
	r := i.Release
	switch {
	case r.Latest == "" && r.Problem == "":
		fmt.Fprintf(e.Stdout, "release: not checked yet (%s)\n", r.Source)
	case r.Newer && len(r.Blockers) > 0:
		fmt.Fprintf(e.Stdout, "release: %s is out, from %s, and an upgrade to it is blocked:\n", r.Latest, r.Source)
		for _, b := range r.Blockers {
			fmt.Fprintf(e.Stdout, "  %s\n", b.Message)
		}
	case r.Newer:
		fmt.Fprintf(e.Stdout, "release: %s is out, from %s; `rookery server upgrade` installs it\n", r.Latest, r.Source)
	case r.Latest != "":
		fmt.Fprintf(e.Stdout, "release: %s is the newest, from %s\n", r.Latest, r.Source)
	}
	if r.CheckedAt != nil {
		fmt.Fprintf(e.Stdout, "release checked: %s\n", r.CheckedAt.Local().Format("2006-01-02 15:04"))
	}
	if r.Problem != "" {
		fmt.Fprintf(e.Stdout, "release check failed: %s\n", r.Problem)
	}
	state := "off"
	if i.AutoUpgrade {
		state = "on"
	}
	fmt.Fprintf(e.Stdout, "upgrading by itself: %s\n", state)
	if !i.CanUpgrade {
		fmt.Fprintln(e.Stdout, "upgrading by call: not possible yet, because this server was installed by an earlier release; run `rookery server install` on it once")
	}
	if i.Upgrade != nil {
		i.Upgrade.print(e)
	}
	if i.Web != nil {
		serving := i.Web.Serving
		if serving == "" {
			serving = "none"
		}
		if i.Web.Source != "" {
			fmt.Fprintf(e.Stdout, "Web build: %s from %s\n", serving, i.Web.Source)
		} else {
			fmt.Fprintf(e.Stdout, "Web build: %s\n", serving)
		}
		if i.Web.FollowError != "" {
			fmt.Fprintf(e.Stdout, "web build follow failed: %s\n", i.Web.FollowError)
		}
	}
	i.Network.print(e)
}

// printRemoteStatus is `server status` from a machine that is not the
// server: what rookery.server says.
func printRemoteStatus(ctx context.Context, e *Env, asJSON bool) error {
	i, err := serverCall(ctx, e, false, "the server's status", "Server.status", nil)
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(e.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(i)
	}
	i.print(e)
	return nil
}

// onServer reports whether this machine has the server's config.
func onServer() bool {
	_, err := os.Stat(config.ServerFile)
	return !errors.Is(err, os.ErrNotExist)
}

func runServerCheck(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server check")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	if err := parse(fs, args); err != nil {
		return err
	}
	i, err := serverCall(ctx, e, *local, "the release check", "Server.checkRelease", nil)
	if err != nil {
		return err
	}
	i.print(e)
	return nil
}

func runServerAutoUpgrade(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server auto-upgrade")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	pos, err := leading(fs, args, 0, "server auto-upgrade [on|off]")
	if err != nil {
		return err
	}
	if len(pos) > 1 || len(pos) == 1 && pos[0] != "on" && pos[0] != "off" {
		return usagef("rookery server auto-upgrade [on|off]")
	}
	method, in := "Server.status", any(nil)
	if len(pos) == 1 {
		method, in = "Server.setAutoUpgrade", pos[0] == "on"
	}
	i, err := serverCall(ctx, e, *local, "the server's upgrades", method, in)
	if err != nil {
		return err
	}
	if i.AutoUpgrade {
		fmt.Fprintf(e.Stdout, "The server upgrades itself to a newer release when it finds one (it runs %s).\n", i.Version)
	} else {
		fmt.Fprintf(e.Stdout, "The server upgrades only when told to (it runs %s).\n", i.Version)
	}
	return nil
}
