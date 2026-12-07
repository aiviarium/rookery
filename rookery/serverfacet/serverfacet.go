// Package serverfacet is the facet rookery.server (interface
// rookery.server@1): the server itself, the version of the rookery
// program it runs and the newest release its release source offers. The
// server reads the source on a schedule; an admin can ask for it at once.
package serverfacet

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/upgrade"
	"github.com/aiviarium/rookery/rookery/webfacet"
)

// Name is the facet's name.
const Name = "rookery.server"

// Module is rookery.server as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build, Jobs: Jobs}

// UpgradeKind is the job that upgrades the server.
const UpgradeKind = "server.upgrade"

// Jobs are the facet's job kinds. An upgrade runs once: it is not safe to
// repeat, and a person sees why it stopped. The move off the identity stack
// has more attempts only to see its own switch through: a restart that cuts
// an attempt off leaves the job running, and the server that comes back runs
// the next, which finishes it with how the switch came out.
func Jobs(d facet.Deps) []facet.Job {
	f := &serverFacet{d: d}
	return []facet.Job{
		{Kind: UpgradeKind, Handler: rk.JobHandlerFunc(f.upgradeJob), Options: rk.HandlerOptions{Once: true}},
		{Kind: RestoreKind, Handler: rk.JobHandlerFunc(f.restoreJob), Options: rk.HandlerOptions{Once: true}},
		{Kind: NetworkKind, Handler: rk.JobHandlerFunc(f.networkJob), Options: rk.HandlerOptions{Once: true}},
		{Kind: MigrateIdentityKind, Handler: rk.JobHandlerFunc(f.migrateIdentityJob), Options: rk.HandlerOptions{MaxAttempts: migrateAttempts}},
	}
}

// CheckEvery is how often the server reads the release source.
const CheckEvery = 6 * time.Hour

type serverFacet struct {
	d facet.Deps
	t *sval.Types
}

// Build makes rookery.server.
func Build(d facet.Deps) (*node.Facet, error) {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	f := &serverFacet{d: d, t: sval.New(conform.Facet(interfaces.Server, Name))}
	return conform.Bind(interfaces.Server, Name, map[string]session.Handler{
		"Server.status":          wired(f.status),
		"Server.checkRelease":    wired(f.checkRelease),
		"Server.setAutoUpgrade":  wired(f.setAutoUpgrade),
		"Server.upgrade":         wired(f.upgrade),
		"Server.backup":          wired(f.backup),
		"Server.backups":         wired(f.backups),
		"Server.downloadBackup":  wired(f.downloadBackup),
		"Server.uploadBackup":    wired(f.uploadBackup),
		"Server.restore":         wired(f.restore),
		"Server.restoreHere":     wired(f.restoreHere),
		"Server.move":            wired(f.move),
		"Server.problems":        wired(f.problems),
		"Server.setEdgeAddress":  wired(f.setEdgeAddress),
		"Server.removeMesh":      wired(f.removeMesh),
		"Server.migrateIdentity": wired(f.migrateIdentity),
	})
}

// wired answers a failure with its own status code, such as
// failed_precondition, rather than unknown.
func wired(h func(context.Context, *session.ServerCall) (any, error)) session.Handler {
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		out, err := h(ctx, call)
		return out, facet.Wire(err)
	})
}

func (f *serverFacet) version() string {
	if f.d.Release != nil {
		return f.d.Release.Version()
	}
	return "dev"
}

func (f *serverFacet) value(ctx context.Context) (any, error) {
	c, err := release.LastCheck(ctx, f.d.State)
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
	if c.Newer(f.version()) {
		bs, err := f.blockers(ctx, c.Latest, c)
		if err != nil {
			return nil, err
		}
		if len(bs) > 0 {
			list := make([]any, 0, len(bs))
			for _, b := range bs {
				v := map[string]any{"message": b.Message}
				if b.Plugin != "" {
					v["plugin"], v["version"] = b.Plugin, b.Version
				}
				list = append(list, f.t.MustStruct("ReleaseBlocker", v))
			}
			rel["blockers"] = list
		}
	}
	auto, err := release.AutoUpgrade(ctx, f.d.State)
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
	if f.d.IdentityStack {
		info["identityStack"] = true
	}
	if w, err := webfacet.Status(ctx, f.d); err != nil {
		return nil, err
	} else if w != nil {
		info["web"] = f.t.MustStruct("ServerWeb", w)
	}
	info["network"] = f.t.MustStruct("ServerNetwork", f.network())
	return f.t.Struct("ServerInfo", info)
}

func (f *serverFacet) status(ctx context.Context, _ *session.ServerCall) (any, error) {
	return f.value(ctx)
}

func (f *serverFacet) checkRelease(ctx context.Context, _ *session.ServerCall) (any, error) {
	c, err := release.Look(ctx, f.d.State, f.d.ReleaseSource, time.Now())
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
	if err := release.SetAutoUpgrade(ctx, f.d.State, on); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

// Watch reads the release source now and then, until ctx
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
		if c, err := release.LastCheck(ctx, d.State); err == nil && !c.Checked.IsZero() {
			wait = max(0, every-time.Since(c.Checked))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		cctx, cancel := context.WithTimeout(ctx, 2*release.RequestTimeout)
		c, err := release.Look(cctx, d.State, d.ReleaseSource, time.Now())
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
		return rk.Fail(9, "server.no_upgrade_unit", "this server has no upgrade unit: it was installed by a release before upgrades by call; run `rookery server install` on it once")
	}
	if on, err := upgrading(d.Upgrade); err != nil {
		return err
	} else if on {
		return rk.Fail(9, "server.upgrading", "an upgrade of the server is under way")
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
	force, _ := r["force"].(bool)
	web := true
	if v, ok := r["web"].(bool); ok {
		web = v
	}
	if version != "" && !upgrade.ValidVersion(version) {
		return nil, f.t.Invalid([]string{"version"}, "a release's version, such as 0.9.1")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	target := version
	var c release.Check
	if version == "" {
		// The newest release, which has to be newer: read the source now,
		// so an admin who just saw a release in the console gets it.
		c, err = release.Look(ctx, f.d.State, f.d.ReleaseSource, time.Now())
		switch {
		case err != nil:
			return nil, err
		case c.Problem != "":
			return nil, rk.Fail(14, "server.release_source", "the release source did not answer: "+c.Problem)
		case !c.Newer(f.version()):
			return nil, rk.Fail(9, "server.current", fmt.Sprintf("the server runs %s and the newest release is %s; name a version to go to another", f.version(), c.Latest))
		}
		target = c.Latest
	} else if c, err = release.LastCheck(ctx, f.d.State); err != nil {
		return nil, err
	}
	bs, err := f.blockers(ctx, target, c)
	if err != nil {
		return nil, err
	}
	by := f.d.Caller(ctx, call).Principal
	if len(bs) > 0 {
		if !force {
			msgs := make([]string, len(bs))
			for i, b := range bs {
				msgs[i] = b.Message
			}
			return nil, rk.Fail(9, "server.blocked", strings.Join(msgs, "\n"))
		}
		f.d.Log.Warn("upgrading with force past the release's blockers", "to", target, "by", by, "blockers", len(bs))
	}
	// The release that was checked, not whatever is newest when the upgrade
	// unit gets to it.
	return f.enqueue(ctx, by, strings.TrimPrefix(target, "v"), web)
}

// blockers are what refuses an upgrade to the release target without
// force: the installed plugins whose requires its manifest doesn't meet,
// or its manifest that is missing, and the hosts still on the mesh when
// the release runs none (rookery.network.mesh_leftovers.upgrade_waits_for_mesh_hosts). The manifest is the one the last check
// read when target is that check's newest release, else it is read now.
func (f *serverFacet) blockers(ctx context.Context, target string, c release.Check) ([]release.Blocker, error) {
	var m *compat.Manifest
	var missing string
	if strings.TrimPrefix(target, "v") == strings.TrimPrefix(c.Latest, "v") && len(c.Manifest) > 0 {
		m, missing = c.ReleaseManifest()
	} else {
		var err error
		if _, m, err = f.d.ReleaseSource.Manifest(ctx, "v"+strings.TrimPrefix(target, "v")); err != nil {
			missing = err.Error()
		}
	}
	plugins, err := f.installedPlugins(ctx)
	if err != nil {
		return nil, err
	}
	bs := release.Blockers(target, m, missing, plugins)
	notMoved, err := f.notMoved(ctx)
	if err != nil {
		return nil, err
	}
	if b := release.MeshBlocker(target, m, notMoved); b != nil {
		bs = append(bs, *b)
	}
	return bs, nil
}

// installedPlugins are the manifests of the plugins installed from
// sources. The built-in ones follow the program, so no upgrade breaks
// them.
func (f *serverFacet) installedPlugins(ctx context.Context) ([]*plugindef.Manifest, error) {
	if f.d.PluginRecords == nil {
		return nil, nil
	}
	recs, err := f.d.PluginRecords.List(ctx)
	if err != nil {
		return nil, err
	}
	builtin := hex.EncodeToString(pluginsfacet.BuiltinSource[:])
	var out []*plugindef.Manifest
	for _, r := range recs {
		if r.Source == builtin {
			continue
		}
		m, err := plugindef.ParseManifestSyntax(r.Manifest)
		if err != nil {
			f.d.Log.Warn("an installed plugin's manifest doesn't read; an upgrade can't check it", "plugin", r.ID, "err", err)
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

func (f *serverFacet) enqueue(ctx context.Context, by, version string, web bool) (any, error) {
	j, err := f.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: UpgradeKind, Subject: "server://rookery", MaxAttempts: 1, CreatedBy: by,
		Params: rk.Values{"version": version, "by": by, "web": web}})
	if err != nil {
		return nil, err
	}
	return f.t.MustStruct("JobRef", map[string]any{"id": value.UUID(j.ID), "kind": j.Kind, "subject": j.Subject}), nil
}

// The upgrade job's waits: for the upgrade unit to take the request, and
// for the upgrade to hand over to the restart.
const (
	UpgradeTimeout = 30 * time.Minute
	followEvery    = 250 * time.Millisecond
)

// UnitStartTimeout is how long the unit has to take a request; a test
// shortens it.
var UnitStartTimeout = 2 * time.Minute

// upgradeJob asks the upgrade unit for the upgrade and streams its log
// until the server restarts on the new program, which ends the job: this
// process is the one that restarts. How the upgrade comes out is in
// Server.status after that.
func (f *serverFacet) upgradeJob(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	version, _ := job.Params["version"].(string)
	by, _ := job.Params["by"].(string)
	web, _ := job.Params["web"].(bool)
	ch := f.d.Upgrade
	if ch == nil {
		return nil, rk.Fail(9, "server.no_upgrade_unit", "this server cannot upgrade itself")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	logf := func(level, text string) { _ = run.Log(ctx, rk.LogLine{Level: level, Text: text}) }
	// The new server takes the web build along from the same source. The
	// marker is written before the restart, so a server that restarts on
	// the new program finds it.
	if marked, err := webfacet.MarkAfterUpgrade(ctx, f.d, version, by, web); err != nil {
		logf(rk.LogWarn, "cannot mark the web build to follow the upgrade: "+err.Error())
	} else if marked {
		logf(rk.LogInfo, "the web build follows once the new server is up")
	}
	id := upgrade.NewID()
	if err := ch.Ask(upgrade.Request{ID: id, Version: version, Job: hex.EncodeToString(job.ID[:]), By: by}); err != nil {
		return nil, rk.Fail(9, "server.upgrade_asked", err.Error())
	}
	logf(rk.LogInfo, "asked the upgrade unit to upgrade the server")
	st, err := followUnit(ctx, ch, id, "upgrade", logf)
	if err != nil {
		return nil, err
	}
	if st.State == upgrade.Restarting {
		logf(rk.LogInfo, "the server restarts on "+st.To+" now; `Server.status` says how it came out")
	}
	return rk.Values{"from": st.From, "to": st.To, "state": st.State}, nil
}

// followUnit streams the log of the upgrade unit's work on request id
// until it hands over to the restart of the server, which ends the job
// that asked (this process is the one that restarts), or is done; until
// names the states that end it instead. The unit rolling back or failing is
// the job's failure, under the reason server.WHAT_STATE. A unit that does
// not take the request in time is asked no more.
func followUnit(ctx context.Context, ch facet.Restorer, id, what string, logf func(level, text string), until ...string) (*upgrade.State, error) {
	if len(until) == 0 {
		until = []string{upgrade.Restarting, upgrade.Done}
	}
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
		case mine && slices.Contains(until, st.State):
			return st, nil
		case mine && (st.State == upgrade.RolledBack || st.State == upgrade.Failed):
			return nil, rk.Fail(9, "server."+what+"_"+st.State, st.Message)
		case !mine && time.Since(started) > UnitStartTimeout:
			ch.Withdraw()
			return nil, rk.Fail(14, "server."+what+"_unit", "the upgrade unit did not start within "+UnitStartTimeout.String()+"; see `systemctl status "+install.UpgradeUnit+"` on the server")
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
	if on, err := release.AutoUpgrade(ctx, d.State); err != nil || !on {
		return
	}
	if canStart(d) != nil {
		return
	}
	if st, err := d.Upgrade.State(); err == nil && st != nil && st.Ended() && st.State != upgrade.Done && strings.TrimPrefix(st.To, "v") == strings.TrimPrefix(c.Latest, "v") {
		return
	}
	// An upgrade by itself is never forced.
	if bs, err := f.blockers(ctx, c.Latest, c); err != nil || len(bs) > 0 {
		if err == nil {
			d.Log.Warn("not upgrading by itself: the newest release has blockers", "to", c.Latest, "blocker", bs[0].Message)
		}
		return
	}
	if _, err := f.enqueue(ctx, "system", c.Latest, true); err != nil {
		d.Log.Warn("cannot start the upgrade", "err", err)
		return
	}
	d.Log.Info("upgrading the server to the newest release, as an admin turned that on", "to", c.Latest)
}

// problems answers the last warnings and errors rookery serve logged.
func (f *serverFacet) problems(ctx context.Context, call *session.ServerCall) (any, error) {
	who, err := f.d.Who(ctx, call)
	if err != nil {
		return nil, err
	}
	if err := facet.NeedAdmin(who); err != nil {
		return nil, err
	}
	out := []any{}
	if p, ok := f.meshProblem(); ok {
		out = append(out, p)
	}
	if f.d.Problems == nil {
		return out, nil
	}
	for _, e := range f.d.Problems.Entries() {
		attrs := map[string]any{}
		for k, v := range e.Attrs {
			attrs[k] = v
		}
		level := "warn"
		if e.Level >= slog.LevelError {
			level = "error"
		}
		out = append(out, f.t.MustStruct("ServerProblem", map[string]any{"at": e.At, "level": level, "message": e.Message, "attrs": attrs}))
	}
	return out, nil
}
