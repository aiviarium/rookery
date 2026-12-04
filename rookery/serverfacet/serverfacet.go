// Package serverfacet is the facet rookery.server (interface
// rookery.server@1): the server itself, the version of the rookery
// program it runs and the newest release its release source offers. The
// leader reads the source on a schedule; an admin can ask for it at once.
package serverfacet

import (
	"context"
	"encoding/hex"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// Name is the facet's name.
const Name = "rookery.server"

// Module is rookery.server as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build, Jobs: Jobs}

// UpgradeKind is the job that upgrades the server.
const UpgradeKind = "server.upgrade"

// Jobs are the facet's job kinds. An upgrade runs once: it is not safe to
// repeat, and a person sees why it stopped.
func Jobs(d facet.Deps) []facet.Job {
	f := &serverFacet{d: d}
	return []facet.Job{{Kind: UpgradeKind, Handler: api.JobHandlerFunc(f.upgradeJob), Options: api.HandlerOptions{Once: true}}}
}

// CheckEvery is how often the leader reads the release source.
const CheckEvery = 6 * time.Hour

type serverFacet struct {
	d facet.Deps
	t *sval.Types
}

// Build makes rookery.server.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &serverFacet{d: d, t: sval.New(conform.Facet(interfaces.Server, Name))}
	return conform.Bind(interfaces.Server, Name, map[string]session.Handler{
		"Server.status":         session.HandlerFunc(f.status),
		"Server.checkRelease":   session.HandlerFunc(f.checkRelease),
		"Server.setAutoUpgrade": session.HandlerFunc(f.setAutoUpgrade),
		"Server.upgrade":        session.HandlerFunc(f.upgrade),
	})
}

func (f *serverFacet) version() string {
	if f.d.Release != nil {
		return f.d.Release.Version()
	}
	return "dev"
}

func (f *serverFacet) value(ctx context.Context) (any, error) {
	c, err := release.LastCheck(ctx, f.d.Platform)
	if err != nil {
		return nil, err
	}
	rel := map[string]any{"source": f.d.ReleaseSource.Name(), "newer": c.Newer(f.version())}
	if c.Latest != "" {
		rel["latest"] = c.Latest
	}
	if c.Notes != "" {
		rel["notes"] = c.Notes
	}
	if !c.Checked.IsZero() {
		rel["checkedAt"] = c.Checked
	}
	if c.Problem != "" {
		rel["problem"] = c.Problem
	}
	auto, err := release.AutoUpgrade(ctx, f.d.Platform)
	if err != nil {
		return nil, err
	}
	info := map[string]any{"version": f.version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
		"release": f.t.MustStruct("ReleaseCheck", rel), "autoUpgrade": auto, "canUpgrade": f.d.Upgrade != nil && f.d.Upgrade.Installed()}
	if f.d.Upgrade != nil {
		st, err := f.d.Upgrade.State()
		if err != nil {
			return nil, err
		}
		if st != nil {
			u := map[string]any{"id": st.ID, "state": f.t.Enum("UpgradeState." + st.State), "from": st.From, "to": st.To, "at": st.At}
			if st.Message != "" {
				u["message"] = st.Message
			}
			if id, err := hex.DecodeString(st.Job); err == nil && len(id) == 16 {
				u["job"] = value.UUID(id)
			}
			info["upgrade"] = f.t.MustStruct("Upgrade", u)
		}
	}
	return f.t.Struct("ServerInfo", info)
}

func (f *serverFacet) status(ctx context.Context, _ *session.ServerCall) (any, error) {
	return f.value(ctx)
}

func (f *serverFacet) checkRelease(ctx context.Context, _ *session.ServerCall) (any, error) {
	c, err := release.Look(ctx, f.d.Platform, f.d.ReleaseSource, time.Now())
	if err != nil {
		return nil, err
	}
	if c.Problem != "" {
		return nil, &session.Error{Code: status.Unavailable, Message: "the release source did not answer: " + c.Problem}
	}
	return f.value(ctx)
}

func (f *serverFacet) setAutoUpgrade(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	on, _ := in.(bool)
	if err := release.SetAutoUpgrade(ctx, f.d.Platform, on); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

// Watch has the leader read the release source now and then, until ctx
// ends. A source that does not answer is recorded and tried again at the
// next time, not louder.
func Watch(ctx context.Context, d facet.Deps, every time.Duration) {
	if every <= 0 {
		every = CheckEvery
	}
	for {
		// Right away unless it was read less than every ago, by this
		// server before it restarted, or by another that led.
		var wait time.Duration
		if c, err := release.LastCheck(ctx, d.Platform); err == nil && !c.Checked.IsZero() {
			wait = max(0, every-time.Since(c.Checked))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		cctx, cancel := context.WithTimeout(ctx, 2*release.RequestTimeout)
		c, err := release.Look(cctx, d.Platform, d.ReleaseSource, time.Now())
		cancel()
		switch {
		case err != nil:
			d.Log.Warn("cannot record the release check", "err", err)
		case c.Problem != "":
			d.Log.Info("the release source did not answer", "source", d.ReleaseSource.Name(), "err", c.Problem)
		default:
			d.Log.Info("checked for a newer release", "latest", c.Latest, "running", d.Release.Version())
			autoUpgrade(ctx, d, &serverFacet{d: d, t: sval.New(conform.Facet(interfaces.Server, Name))}, c)
		}
	}
}

// UnderWay is how long an upgrade that has not ended counts as under way:
// its unit gives up after 30 minutes.
const UnderWay = time.Hour

// upgrading reports whether an upgrade is under way, with its state.
func upgrading(ch *upgrade.Channel) (bool, error) {
	st, err := ch.State()
	if err != nil || st == nil {
		return false, err
	}
	return !st.Ended() && time.Since(st.At) < UnderWay, nil
}

// canStart checks that an upgrade can be asked for now.
func canStart(d facet.Deps) error {
	if d.Upgrade == nil || !d.Upgrade.Installed() {
		return api.Fail(9, "server.no_upgrade_unit", "this server has no upgrade unit: it was installed by a release before upgrades by call; run `rookery server install` on it once")
	}
	if on, err := upgrading(d.Upgrade); err != nil {
		return err
	} else if on {
		return api.Fail(9, "server.upgrading", "an upgrade of the server is under way")
	}
	return nil
}

func (f *serverFacet) upgrade(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := f.t.Fields("UpgradeRequest", in)
	if err != nil {
		return nil, err
	}
	version := sval.String(r, "version")
	if version != "" && !upgrade.ValidVersion(version) {
		return nil, f.t.Invalid([]string{"version"}, "a release's version, such as 0.9.1")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	if version == "" {
		// The newest release, which has to be newer: read the source now,
		// so an admin who just saw a release in the console gets it.
		c, err := release.Look(ctx, f.d.Platform, f.d.ReleaseSource, time.Now())
		switch {
		case err != nil:
			return nil, err
		case c.Problem != "":
			return nil, api.Fail(14, "server.release_source", "the release source did not answer: "+c.Problem)
		case !c.Newer(f.version()):
			return nil, api.Fail(9, "server.current", fmt.Sprintf("the server runs %s and the newest release is %s; name a version to go to another", f.version(), c.Latest))
		}
	}
	return f.enqueue(ctx, f.d.Caller(ctx, call).Principal, version)
}

func (f *serverFacet) enqueue(ctx context.Context, by, version string) (any, error) {
	j, err := f.d.Platform.Jobs().Enqueue(ctx, api.NewJob{Kind: UpgradeKind, Subject: "server://rookery", MaxAttempts: 1, CreatedBy: by,
		Params: api.Values{"version": version, "by": by}})
	if err != nil {
		return nil, err
	}
	return f.t.MustStruct("JobRef", map[string]any{"id": value.UUID(j.ID), "kind": j.Kind, "subject": j.Subject}), nil
}

// The upgrade job's waits: for the upgrade unit to take the request, and
// for the upgrade to hand over to the restart.
const (
	UnitStartTimeout = 2 * time.Minute
	UpgradeTimeout   = 30 * time.Minute
	followEvery      = 250 * time.Millisecond
)

// upgradeJob asks the upgrade unit for the upgrade and streams its log
// until the server restarts on the new program, which ends the job: this
// process is the one that restarts. How the upgrade comes out is in
// Server.status after that.
func (f *serverFacet) upgradeJob(ctx context.Context, run api.JobRun) (api.Value, error) {
	job := run.Job()
	version, _ := job.Params["version"].(string)
	by, _ := job.Params["by"].(string)
	ch := f.d.Upgrade
	if ch == nil {
		return nil, api.Fail(9, "server.no_upgrade_unit", "this server cannot upgrade itself")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	id := upgrade.NewID()
	if err := ch.Ask(upgrade.Request{ID: id, Version: version, Job: hex.EncodeToString(job.ID[:]), By: by}); err != nil {
		return nil, api.Fail(9, "server.upgrade_asked", err.Error())
	}
	logf := func(level, text string) { _ = run.Log(ctx, api.LogLine{Level: level, Text: text}) }
	logf(api.LogInfo, "asked the upgrade unit to upgrade the server")
	ctx, cancel := context.WithTimeout(ctx, UpgradeTimeout)
	defer cancel()
	started := time.Now()
	var offset int64
	tick := time.NewTicker(followEvery)
	defer tick.Stop()
	for {
		st, err := ch.State()
		if err != nil {
			return nil, err
		}
		mine := st != nil && st.ID == id
		if mine {
			lines, next, err := ch.Lines(offset)
			if err != nil {
				return nil, err
			}
			offset = next
			for _, l := range lines {
				logf(l.Level, l.Text)
			}
		}
		switch {
		case mine && st.State == upgrade.Restarting:
			logf(api.LogInfo, "the server restarts on "+st.To+" now; `Server.status` says how it came out")
			return api.Values{"from": st.From, "to": st.To, "state": st.State}, nil
		case mine && st.State == upgrade.Done:
			return api.Values{"from": st.From, "to": st.To, "state": st.State}, nil
		case mine && st.State == upgrade.RolledBack, mine && st.State == upgrade.Failed:
			return nil, api.Fail(9, "server.upgrade_"+st.State, st.Message)
		case !mine && time.Since(started) > UnitStartTimeout:
			ch.Withdraw()
			return nil, api.Fail(14, "server.upgrade_unit", "the upgrade unit did not start within "+UnitStartTimeout.String()+"; see `systemctl status "+install.UpgradeUnit+"` on the server")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}

// autoUpgrade upgrades to the newest release when an admin turned that
// on, once per release: one that was tried and did not come up is not
// tried again until a newer one is out.
func autoUpgrade(ctx context.Context, d facet.Deps, f *serverFacet, c release.Check) {
	if d.Upgrade == nil || !c.Newer(f.version()) {
		return
	}
	if on, err := release.AutoUpgrade(ctx, d.Platform); err != nil || !on {
		return
	}
	if canStart(d) != nil {
		return
	}
	if st, err := d.Upgrade.State(); err == nil && st != nil && st.Ended() && st.State != upgrade.Done && strings.TrimPrefix(st.To, "v") == strings.TrimPrefix(c.Latest, "v") {
		return
	}
	if _, err := f.enqueue(ctx, "system", c.Latest); err != nil {
		d.Log.Warn("cannot start the upgrade", "err", err)
		return
	}
	d.Log.Info("upgrading the server to the newest release, as an admin turned that on", "to", c.Latest)
}
