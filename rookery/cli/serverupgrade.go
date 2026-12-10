package cli

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/upgrade"
	"github.com/aiviarium/rookery/rookery/webfacet"
)

// upgradeState is rookery.server's Upgrade as the CLI prints it.
type upgradeState struct {
	ID      string     `json:"id"`
	State   string     `json:"state"`
	From    string     `json:"from"`
	To      string     `json:"to"`
	At      *time.Time `json:"at,omitempty"`
	Message string     `json:"message,omitempty"`
	Job     string     `json:"job,omitempty"`
}

func readUpgradeState(t *sval.Types, info map[string]any) *upgradeState {
	v, ok := info["upgrade"]
	if !ok || v == nil {
		return nil
	}
	f, err := t.Fields("Upgrade", v)
	if err != nil {
		return nil
	}
	u := &upgradeState{ID: sval.String(f, "id"), State: t.EnumName(f["state"]), From: sval.String(f, "from"), To: sval.String(f, "to"), Message: sval.String(f, "message")}
	if at := timeOf(f["at"]); !at.IsZero() {
		u.At = &at
	}
	if id, ok := f["job"].(value.UUID); ok {
		u.Job = hex.EncodeToString(id[:])
	}
	return u
}

func (u *upgradeState) print(e *Env) {
	line := fmt.Sprintf("last upgrade: %s, from %s to %s", u.State, u.From, u.To)
	if u.At != nil {
		line += " at " + u.At.Local().Format("2006-01-02 15:04")
	}
	fmt.Fprintln(e.Stdout, line)
	if u.Message != "" {
		fmt.Fprintf(e.Stdout, "  %s\n", u.Message)
	}
}

// upgradePoll is how often the CLI asks how an upgrade came out while the
// server restarts, and upgradeWait how long it waits for that.
var (
	upgradePoll = 2 * time.Second
	upgradeWait = 10 * time.Minute
)

func runServerUpgrade(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server upgrade")
	to := fs.String("to", "", "a release's version, such as 0.9.1 (default: the newest, which has to be newer than the one that runs)")
	viaHub := fs.Bool("via-hub", false, "on the server as root too, ask the server to upgrade itself through the hub, as from another machine")
	noFollow := fs.Bool("no-follow", false, "do not stream the job's log; wait for the server to say how the upgrade came out")
	force := fs.Bool("force", false, "upgrade even when installed plugins would stop working on the release, or it has no manifest to check them against")
	noWeb := fs.Bool("no-web", false, "do not take the client web build from the web source along")
	docker := fs.String("docker", "", "with --image: the Docker project folder whose image to move")
	image := fs.Bool("image", false, "with --docker: move the project's image to the release that runs, or to --to, and recreate its container")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *docker != "" || *image {
		if *docker == "" || !*image {
			return usagef("rookery server upgrade --docker DIR --image [--to VERSION]: the server's own upgrade goes through the hub, and --image moves the project's image")
		}
		return install.UpgradeDockerImage(ctx, install.DockerImageOptions{Dir: *docker, To: *to, Out: e.Stdout})
	}
	if *to != "" && !upgrade.ValidVersion(*to) {
		return usagef("%q is not a release's version, such as 0.9.1", *to)
	}
	if onServer() && os.Geteuid() == 0 && !*viaHub && e.Hub == nil {
		return upgradeHere(ctx, e, *to, *noWeb)
	}
	return upgradeThroughHub(ctx, e, *to, *noFollow, *force, *noWeb)
}

// upgradeHere upgrades the server this is run on as root, without the hub
// or rookery serve: what to run when they are what is broken.
func upgradeHere(ctx context.Context, e *Env, to string, noWeb bool) error {
	c, err := config.ReadServer(config.ServerFile)
	if err != nil {
		return err
	}
	return upgradeHereWith(ctx, e, c, upgrade.DefaultLayout(), to, noWeb, nil)
}

// upgradeHereWith is upgradeHere over a server.json and a layout, with mod
// for tests.
func upgradeHereWith(ctx context.Context, e *Env, c *config.Server, l upgrade.Layout, to string, noWeb bool, mod func(*upgrade.Options)) error {
	o := upgrade.Options{Layout: l, ReleaseDir: release.Dir, Version: e.Version, Request: upgrade.Request{Version: to, By: "root"},
		Log: func(level, text string) {
			prefix := ""
			if level == "warn" || level == "error" {
				prefix = level + ": "
			}
			fmt.Fprintf(e.Stdout, "%s %s%s\n", time.Now().Format("15:04:05"), prefix, text)
		}}
	if c.Release != nil {
		o.Source = release.Source{Repo: c.Release.Repo, URL: c.Release.URL}
	}
	if !noWeb && c.DataDir != "" {
		o.BeforeReplace = func(_ context.Context, version string) error {
			if err := webfacet.WriteFollowMarker(config.ServeDir(c.DataDir), version, "root"); err != nil {
				fmt.Fprintf(e.Stderr, "note: cannot mark the web build to follow the upgrade: %v\n", err)
			} else {
				fmt.Fprintln(e.Stderr, "the web build follows once the new server is up")
			}
			return nil
		}
	}
	if mod != nil {
		mod(&o)
	}
	// Without rookery serve there is no list of installed plugins to check.
	fmt.Fprintln(e.Stderr, "note: an upgrade here, without the hub, doesn't check the installed plugins against the release; `rookery server status` lists what would block one")
	st, err := upgrade.Apply(ctx, o)
	if err != nil {
		return err
	}
	return upgradeResult(e, st.State, st.To, st.Message)
}

func upgradeResult(e *Env, state, to, message string) error {
	switch state {
	case upgrade.Done:
		fmt.Fprintf(e.Stderr, "done: %s\n", message)
		return nil
	case upgrade.RolledBack:
		return fmt.Errorf("the upgrade to %s did not hold: %s", to, message)
	default:
		return fmt.Errorf("the upgrade to %s failed: %s", to, message)
	}
}

func upgradeThroughHub(ctx context.Context, e *Env, to string, noFollow, force, noWeb bool) error {
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	t, err := facetTypes(n, serverFacet, false)
	if err != nil {
		n.Close()
		return err
	}
	req := map[string]any{}
	if to != "" {
		req["version"] = to
	}
	if force {
		req["force"] = true
	}
	if noWeb {
		req["web"] = false
	}
	in, err := t.Struct("UpgradeRequest", req)
	if err != nil {
		n.Close()
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*CallTimeout)
	res, err := n.Call(cctx, serverFacet, "Server.upgrade", in)
	cancel()
	if err != nil {
		n.Close()
		return callError("upgrade the server", err)
	}
	ref, err := t.Fields("JobRef", res)
	if err != nil {
		n.Close()
		return err
	}
	jobID, _ := ref["id"].(value.UUID)
	job := hex.EncodeToString(jobID[:])
	fmt.Fprintf(e.Stderr, "job %s (%s)\n", job, sval.String(ref, "kind"))
	// The job ends when the server is about to restart, and the
	// connection with it, so a stream that is cut is not yet a failure.
	var followErr error
	if !noFollow {
		followErr = followJob(ctx, e, n, jobID)
	}
	n.Close()
	return waitUpgrade(ctx, e, job, followErr)
}

// waitUpgrade reads how the upgrade the job asked for came out, once the
// server is back.
func waitUpgrade(ctx context.Context, e *Env, job string, followErr error) error {
	if followErr == nil {
		fmt.Fprintln(e.Stderr, "waiting for the server to come back on the new program")
	}
	ctx, cancel := context.WithTimeout(ctx, upgradeWait)
	defer cancel()
	tries := 0
	for {
		i, err := serverCall(ctx, e, false, "the server's status", "Server.status", nil)
		switch {
		case err == nil && i.Upgrade != nil && i.Upgrade.Job == job && i.Upgrade.isEnded():
			return upgradeResult(e, i.Upgrade.State, i.Upgrade.To, i.Upgrade.Message)
		case err == nil && followErr != nil:
			// The server answers, and holds no upgrade of this job: the
			// job failed before one started.
			return followErr
		}
		tries++
		if ctx.Err() != nil || followErr != nil && tries > 30 {
			if followErr != nil {
				return followErr
			}
			return errors.New("the server did not report how the upgrade came out in time; `rookery server status` says when it does")
		}
		select {
		case <-ctx.Done():
		case <-time.After(upgradePoll):
		}
	}
}

func (u *upgradeState) isEnded() bool {
	return u.State == upgrade.Done || u.State == upgrade.RolledBack || u.State == upgrade.Failed
}

// runServerUpgradeApply is what rookery-upgrade.service runs: the upgrade
// rookery serve asked for.
func runServerUpgradeApply(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server upgrade-apply")
	if err := parse(fs, args); err != nil {
		return err
	}
	req, err := upgrade.ReadRequest()
	if err != nil {
		return fmt.Errorf("the request for an upgrade: %w", err)
	}
	c, err := config.ReadServer(config.ServerFile)
	if err != nil {
		return err
	}
	o := upgrade.Options{Layout: upgrade.DefaultLayout(), ReleaseDir: release.Dir, Version: e.Version, Request: req, NewSecretKey: e.Wiring.NewSecretKey,
		Log: func(level, text string) { fmt.Fprintf(e.Stdout, "%s: %s\n", level, text) }}
	if c.Release != nil {
		o.Source = release.Source{Repo: c.Release.Repo, URL: c.Release.URL}
	}
	// Without rookery serve there is no list of installed plugins to check.
	fmt.Fprintln(e.Stderr, "note: an upgrade here, without the hub, doesn't check the installed plugins against the release; `rookery server status` lists what would block one")
	st, err := upgrade.Apply(ctx, o)
	if err != nil {
		return err
	}
	if st.State != upgrade.Done {
		return fmt.Errorf("the upgrade %s: %s", st.State, strings.TrimSpace(st.Message))
	}
	return nil
}

// runServerRefresh brings the units and the hub's program in step with this program,
// after an upgrade replaced it.
func runServerRefresh(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server refresh")
	docker := fs.Bool("docker", false, "in a Docker install's container: fetch the hub's program into --dir")
	dir := fs.String("dir", install.DockerProgramDir, "where a Docker install's upgrade keeps the programs")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *docker {
		return install.RefreshDocker(ctx, *dir, e.Stdout)
	}
	return install.Refresh(ctx, nil, e.Stdout)
}
