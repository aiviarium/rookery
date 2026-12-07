package hosts

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Updating hosts' rookeryd to the server's own program, from the console
// and the CLI, never over SSH (spec: rookery.hosts.updates). rookery.release offers the
// program; Host.updateRookeryd has a host fetch it, check it and restart
// on it. The server reads each host's build as it links (Agents) and,
// unless it is turned off (Release.setAutoUpdate), updates a host that is
// behind with an update job. A host whose rookeryd predates
// Host.updateRookeryd gets the program pushed into a root process instead,
// through the session methods every rookeryd has.

// ReleaseName is the facet that offers the program.
const ReleaseName = "rookery.release"

// ReleaseModule is rookery.release as rookery serve publishes it.
var ReleaseModule = facet.Module{Name: ReleaseName, Build: BuildRelease}

// UpdateKind updates hosts' rookeryd, a few at a time.
const UpdateKind = "hosts.updateRookeryd"

// UpdateBatch is how many hosts update at once.
const UpdateBatch = 4

// Timeouts of an update: fetching and replacing, then the host's return.
const (
	UpdateTimeout = 10 * time.Minute
	ReturnTimeout = 2 * time.Minute
	// FacetWait is how long an update waits for a linked host's facet.
	FacetWait = 10 * time.Second
)

type releaseFacet struct {
	d facet.Deps
	t *sval.Types
}

// BuildRelease makes rookery.release.
func BuildRelease(d facet.Deps) (*node.Facet, error) {
	f := &releaseFacet{d: d, t: sval.New(conform.Facet(interfaces.Release, ReleaseName))}
	return conform.Bind(interfaces.Release, ReleaseName, map[string]session.Handler{
		"Release.current":       session.HandlerFunc(f.current),
		"Release.download":      session.HandlerFunc(f.download),
		"Release.setAutoUpdate": session.HandlerFunc(f.setAutoUpdate),
	})
}

func (f *releaseFacet) offer() (*release.Release, error) {
	if f.d.Release == nil {
		return nil, &session.Error{Code: status.Unavailable, Message: "this server offers no rookery program"}
	}
	return f.d.Release, nil
}

func (f *releaseFacet) buildValue(b release.Build) value.Struct {
	return f.t.MustStruct("Build", map[string]any{"os": b.OS, "arch": b.Arch, "sha256": b.SHA256, "size": b.Size})
}

func (f *releaseFacet) value(ctx context.Context) (any, error) {
	r, err := f.offer()
	if err != nil {
		return nil, err
	}
	bs, err := r.Builds()
	if err != nil {
		return nil, err
	}
	builds := []any{}
	for _, b := range bs {
		builds = append(builds, f.buildValue(b))
	}
	auto, err := release.AutoUpdate(ctx, f.d.State)
	if err != nil {
		return nil, err
	}
	return f.t.Struct("Release", map[string]any{"version": r.Version(), "builds": builds, "autoUpdate": auto})
}

func (f *releaseFacet) current(ctx context.Context, _ *session.ServerCall) (any, error) {
	return f.value(ctx)
}

func (f *releaseFacet) download(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	q, err := f.t.Fields("DownloadRequest", in)
	if err != nil {
		return nil, err
	}
	r, err := f.offer()
	if err != nil {
		return nil, err
	}
	b, rc, err := r.Open(sval.String(q, "os"), sval.String(q, "arch"))
	if errors.Is(err, release.ErrNoBuild) {
		return nil, &session.Error{Code: status.NotFound, Message: "this server holds no rookery for " + sval.String(q, "os") + "/" + sval.String(q, "arch")}
	}
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	if err := call.Respond(ctx, f.t.MustStruct("Download", map[string]any{"build": f.buildValue(b), "data": value.Token(1)})); err != nil {
		return nil, err
	}
	w := call.Writer(ctx, 1)
	if _, err := io.Copy(w, rc); err != nil {
		return nil, err
	}
	return nil, w.Close()
}

func (f *releaseFacet) setAutoUpdate(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	on, _ := in.(bool)
	if err := release.SetAutoUpdate(ctx, f.d.State, on); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

// agentFields adds what Rookery read of a host's rookeryd to its HostInfo.
func (h *hostsFacet) agentFields(x rk.Host, f map[string]any) {
	if h.d.Release == nil {
		return
	}
	a, ok := h.d.Release.Agent(NodeID(x.ID))
	if !ok {
		return
	}
	if a.Version != "" {
		f["version"] = a.Version
	}
	if len(a.Build) > 0 {
		f["build"] = a.Build
	}
	if a.Arch != "" {
		f["arch"] = a.Arch
	}
	f["behind"] = h.d.Release.Behind(a)
}

// updateRookeryd is Actions.updateRookeryd: one job for the hosts asked
// for, or for every online host the caller manages that is behind.
func (h *hostsFacet) updateRookeryd(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("RookerydUpdateRequest", in)
	if err != nil {
		return nil, err
	}
	if h.d.Release == nil {
		return nil, h.t.Error(status.FailedPrecondition, "this server offers no rookery program", "precondition", "Precondition",
			map[string]any{"reason": "hosts.no_release", "message": "this server offers no rookery program"})
	}
	force, _ := r["force"].(bool)
	c := h.d.Caller(ctx, call)
	var todo []rk.Host
	if l := sval.List(r, "hosts"); len(l) > 0 {
		for _, v := range l {
			id, ok := v.(value.UUID)
			if !ok {
				return nil, h.t.Invalid([]string{"hosts"}, "a host id is a UUID")
			}
			x, err := h.d.State.Hosts().Get(ctx, id)
			if errors.Is(err, rk.ErrNotFound) {
				return nil, h.t.NotFound("host", hex.EncodeToString(id[:]))
			}
			if err != nil {
				return nil, err
			}
			if h.level(ctx, x, c) < rk.LevelManage {
				return nil, &session.Error{Code: status.PermissionDenied, Message: "updating " + x.Name + "'s rookeryd needs manage on it"}
			}
			todo = append(todo, x)
		}
	} else {
		all, err := allHosts(ctx, h.d.State)
		if err != nil {
			return nil, err
		}
		for _, x := range all {
			if h.state(x) != "online" || h.level(ctx, x, c) < rk.LevelManage {
				continue
			}
			if a, ok := h.d.Release.Agent(NodeID(x.ID)); !force && (!ok || !h.d.Release.Behind(a)) {
				continue
			}
			todo = append(todo, x)
		}
		if len(todo) == 0 {
			return nil, h.t.Error(status.FailedPrecondition, "every online host you manage runs the server's rookeryd", "precondition", "Precondition",
				map[string]any{"reason": "hosts.up_to_date", "message": "every online host you manage runs the server's rookeryd"})
		}
	}
	j, err := EnqueueUpdate(ctx, h.d, todo, force, c.Principal)
	if err != nil {
		return nil, err
	}
	return h.jobRef(j), nil
}

// EnqueueUpdate queues an update job for hosts.
func EnqueueUpdate(ctx context.Context, d facet.Deps, hosts []rk.Host, force bool, by string) (rk.Job, error) {
	ids := []any{}
	for _, x := range hosts {
		ids = append(ids, hex.EncodeToString(x.ID[:]))
	}
	nj := rk.NewJob{Kind: UpdateKind, CreatedBy: by, MaxAttempts: 1, Params: rk.Values{"hosts": ids, "force": force}}
	if len(hosts) == 1 {
		nj.Subject = Resource(hosts[0].ID)
	}
	return d.State.Jobs().Enqueue(ctx, nj)
}

func allHosts(ctx context.Context, p rk.State) ([]rk.Host, error) {
	var out []rk.Host
	q := rk.HostQuery{Limit: 1000}
	for {
		page, err := p.Hosts().List(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Hosts...)
		if page.Next == "" {
			return out, nil
		}
		q.After = page.Next
	}
}

// updateJob is the update job: each host in turn, UpdateBatch at a time.
func (a *applier) updateJob(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	force, _ := job.Params["force"].(bool)
	l, _ := job.Params["hosts"].([]any)
	var todo []rk.Host
	for _, v := range l {
		id, err := hostParam(rk.Values{"host": v})
		if err != nil {
			return nil, err
		}
		x, err := a.d.State.Hosts().Get(ctx, id)
		if errors.Is(err, rk.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		todo = append(todo, x)
	}
	if a.d.Release == nil {
		return nil, rk.Fail(9, "hosts.no_release", "this server offers no rookery program")
	}
	var mu sync.Mutex
	var updated, current int64
	var failed []string
	sem := make(chan struct{}, UpdateBatch)
	var wg sync.WaitGroup
	for _, x := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			did, err := a.updateOne(ctx, run, x, force)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				failed = append(failed, x.Name)
				logf(ctx, run, rk.LogError, "%s: %v", x.Name, err)
			case did:
				updated++
			default:
				current++
			}
			_ = run.Progress(ctx, rk.Progress{Done: uint64(updated + current + int64(len(failed))), Total: uint64(len(todo))})
		}()
	}
	wg.Wait()
	if len(failed) > 0 {
		return nil, rk.Fail(9, "hosts.update_failed", fmt.Sprintf("%d of %d hosts are not updated: %s", len(failed), len(todo), strings.Join(failed, ", ")))
	}
	return rk.Values{"hosts": int64(len(todo)), "updated": updated, "current": current}, nil
}

// updateOne updates one host and waits for it to come back on the new
// program. It answers whether the program was replaced.
func (a *applier) updateOne(ctx context.Context, run rk.JobRun, x rk.Host, force bool) (bool, error) {
	n, err := a.d.HubNode()
	if err != nil {
		return false, err
	}
	nodeID := NodeID(x.ID)
	pf := awaitFacet(ctx, n, nodeID)
	if pf == nil {
		return false, fmt.Errorf("its rookeryd is not connected")
	}
	t := sval.New(pf)
	ctx, cancel := context.WithTimeout(ctx, UpdateTimeout+ReturnTimeout)
	defer cancel()
	var to []byte
	if hasMethod(pf, "Host", "updateRookeryd") {
		in, err := t.Struct("RookerydUpdate", map[string]any{"force": force})
		if err != nil {
			return false, err
		}
		cctx, ccancel := context.WithTimeout(ctx, UpdateTimeout)
		res, err := n.Call(cctx, nodeID, "Host.updateRookeryd", in)
		ccancel()
		if err != nil {
			return false, hostError(x, err)
		}
		f, _ := t.Fields("RookerydUpdated", res)
		if ok, _ := f["updated"].(bool); !ok {
			logf(ctx, run, rk.LogInfo, "%s runs the server's rookeryd already", x.Name)
			return false, nil
		}
		to, _ = f["to"].([]byte)
		logf(ctx, run, rk.LogInfo, "%s replaced its rookeryd with %s (%x); waiting for it to restart", x.Name, sval.String(f, "version"), to[:min(6, len(to))])
	} else {
		if to, err = a.push(ctx, run, n, t, x); err != nil {
			return false, err
		}
	}
	a.d.Release.Forget(nodeID)
	if err := a.awaitBuild(ctx, n, x, to); err != nil {
		return true, err
	}
	logf(ctx, run, rk.LogInfo, "%s is back on the new rookeryd", x.Name)
	return true, nil
}

// awaitFacet is a host's facet on the hub node, waiting up to FacetWait
// for it: a host that has just linked is online a moment before its facet
// reaches this server.
func awaitFacet(ctx context.Context, n *node.Node, name string) *schema.Facet {
	deadline := time.Now().Add(FacetWait)
	for {
		if f := peerFacet(n, name); f != nil || time.Now().After(deadline) {
			return f
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func peerFacet(n *node.Node, name string) *schema.Facet {
	s := n.Session()
	if s == nil {
		return nil
	}
	return s.PeerFacet(name)
}

func hasMethod(f *schema.Facet, service, method string) bool {
	for _, s := range f.Services {
		if s.Name != service {
			continue
		}
		for _, m := range s.Methods {
			if m.Name == method {
				return true
			}
		}
	}
	return false
}

// awaitBuild waits for a host to link again and report the build it was
// updated to.
func (a *applier) awaitBuild(ctx context.Context, n *node.Node, x rk.Host, want []byte) error {
	deadline := time.Now().Add(ReturnTimeout)
	poll := time.Second
	if a.d.AgentsEvery > 0 && a.d.AgentsEvery < poll {
		poll = a.d.AgentsEvery
	}
	nodeID := NodeID(x.ID)
	for {
		ag, err := ReadAgent(ctx, n, nodeID)
		if err == nil {
			a.d.Release.Seen(nodeID, ag)
			if bytes.Equal(ag.Build, want) {
				return nil
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("it did not come back within %s: %v", ReturnTimeout, err)
			}
			return fmt.Errorf("it still runs %x after %s: its restart did not take; see its journal (rookery logs %s --unit rookeryd)", ag.Build[:min(6, len(ag.Build))], ReturnTimeout, x.Name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// ReadAgent asks a host's rookeryd who it is: Host.status's version,
// build and system.
func ReadAgent(ctx context.Context, n *node.Node, nodeID string) (release.Agent, error) {
	pf := peerFacet(n, nodeID)
	if pf == nil {
		return release.Agent{}, fmt.Errorf("this server's hub node has no facet for %s, though the hub has it linked", nodeID)
	}
	t := sval.New(pf)
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := n.Call(cctx, nodeID, "Host.status", nil)
	if err != nil {
		return release.Agent{}, err
	}
	f, err := t.Fields("HostStatus", res)
	if err != nil {
		return release.Agent{}, err
	}
	osf, err := t.Fields("OsInfo", f["os"])
	if err != nil {
		return release.Agent{}, fmt.Errorf("its status has no system information: %w", err)
	}
	ag := release.Agent{Version: sval.String(f, "version"), OS: "linux", Arch: sval.String(osf, "arch"), At: time.Now()}
	ag.Build, _ = f["build"].([]byte)
	return ag, nil
}

// pushScript, run as root on a host whose rookeryd has no
// Host.updateRookeryd, takes the program on standard input, checks its
// SHA-256 (the first argument) and that it runs, puts it in place of
// /usr/local/bin/rookery in one rename and has systemd restart rookeryd,
// a moment after saying so, while rookeryd can still pass that on.
const pushScript = `set -eu
prog=$(readlink -f /usr/local/bin/rookery)
tmp=$(mktemp "$(dirname "$prog")/.rookery.new.XXXXXX")
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
echo "$1  $tmp" | sha256sum -c --status - || { echo "the program sent does not match its SHA-256" >&2; exit 3; }
chmod 0755 "$tmp"
"$tmp" version >/dev/null
mv -f "$tmp" "$prog"
trap - EXIT
echo replaced
sleep 2
systemctl --no-block restart rookeryd.service`

// push sends the program to an older rookeryd through a root process.
func (a *applier) push(ctx context.Context, run rk.JobRun, n *node.Node, t *sval.Types, x rk.Host) ([]byte, error) {
	nodeID := NodeID(x.ID)
	ag, err := ReadAgent(ctx, n, nodeID)
	if err != nil {
		return nil, hostError(x, err)
	}
	b, rc, err := a.d.Release.Open("linux", ag.Arch)
	if errors.Is(err, release.ErrNoBuild) {
		return nil, fmt.Errorf("this server holds no rookery for linux/%s; put one at %s/rookery-linux-%s", ag.Arch, release.Dir, ag.Arch)
	}
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	logf(ctx, run, rk.LogInfo, "%s runs a rookeryd without Host.updateRookeryd; sending it the program (%d MiB) through a root process", x.Name, b.Size>>20)
	sum := hex.EncodeToString(b.SHA256)
	open, err := t.Struct("OpenSessionAs", map[string]any{"account": "root", "session": t.MustStruct("OpenSession", map[string]any{
		"kind": t.Enum("SessionKind.process"), "command": []any{"/bin/sh", "-c", pushScript, "rookery-update", sum},
		"env": map[string]any{}, "title": "Update rookeryd", "timeoutMs": uint64(UpdateTimeout / time.Millisecond)})})
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, UpdateTimeout)
	defer cancel()
	res, err := n.Call(cctx, nodeID, "Sessions.openPrivileged", open)
	if err != nil {
		return nil, hostError(x, err)
	}
	sf, _ := t.Fields("Session", res)
	sid := sf["id"]
	defer func() {
		c2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel2()
		_, _ = n.Call(c2, nodeID, "Sessions.close", sid)
	}()
	att, err := t.Struct("AttachRequest", map[string]any{"session": sid, "from": uint64(0), "readOnly": false, "input": value.Token(1)})
	if err != nil {
		return nil, err
	}
	cc, err := n.Open(cctx, nodeID, "Sessions.attach", att, bulk.CallOptions())
	if err != nil {
		return nil, hostError(x, err)
	}
	sent := make(chan error, 1)
	go func() {
		w := cc.Writer(cctx, 1)
		_, err := io.Copy(w, rc)
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		sent <- err
	}()
	ar, err := cc.Response(cctx)
	if err != nil {
		return nil, hostError(x, err)
	}
	af, _ := t.Fields("Attached", ar)
	var out bytes.Buffer
	if tok, ok := af["output"].(value.Token); ok {
		_, _ = io.Copy(&out, io.LimitReader(cc.Reader(uint64(tok)), 64<<10))
	}
	if err := <-sent; err != nil {
		return nil, hostError(x, err)
	}
	// The script says so last when it replaced the program; rookeryd may
	// be restarting by then, so its exit status is only read otherwise.
	if strings.HasSuffix(strings.TrimSpace(out.String()), "replaced") {
		logf(ctx, run, rk.LogInfo, "%s replaced its rookeryd; waiting for it to restart", x.Name)
		return b.SHA256, nil
	}
	for {
		g, err := n.Call(cctx, nodeID, "Sessions.get", sid)
		if err != nil {
			// Gone mid-way, as when it restarts on the new program:
			// awaitBuild tells.
			logf(ctx, run, rk.LogWarn, "%s: the update's process cannot be read (%v); waiting for the host", x.Name, err)
			return b.SHA256, nil
		}
		gf, _ := t.Fields("Session", g)
		if t.EnumName(gf["state"]) == "exited" {
			if code, _ := gf["exitCode"].(int64); code != 0 {
				return nil, fmt.Errorf("the update failed (exit status %d): %s", code, strings.TrimSpace(out.String()))
			}
			return nil, fmt.Errorf("the update ended without replacing the program: %s", strings.TrimSpace(out.String()))
		}
		select {
		case <-cctx.Done():
			return nil, cctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Agents runs while this server leads: it reads the rookeryd of each host
// as it links (and again every RecheckEvery), and, unless turned off,
// queues an update for a host that is behind. A host is tried once per
// build it runs, so a failed update is not retried until it changes or
// Rookery restarts.
func Agents(ctx context.Context, d facet.Deps, every time.Duration) {
	if d.Release == nil {
		if d.Log != nil {
			d.Log.Info("hosts' rookeryd is not updated: this server offers no rookery program")
		}
		return
	}
	if every <= 0 {
		every = AgentsEvery
	}
	w := &agents{d: d, online: map[string]bool{}, tried: map[string]string{}, said: map[string]string{}}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		w.pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// How often the server looks for hosts that linked, and reads each
// host's rookeryd again regardless.
const (
	AgentsEvery  = 5 * time.Second
	RecheckEvery = 10 * time.Minute
)

type agents struct {
	d      facet.Deps
	online map[string]bool
	// tried is the build each host was last auto-updated from, as
	// buildKey gives it.
	tried map[string]string
	// said is what was last logged about each subject, so a pass that
	// ends the same way again stays quiet.
	said map[string]string
}

// buildKey tells builds apart, and a host that reports none from one
// that was never tried.
func buildKey(b []byte) string { return "build:" + hex.EncodeToString(b) }

// say logs msg about subject once, until something else is said of it;
// level warn for problems.
func (w *agents) say(subject string, warn bool, msg string, args ...any) {
	key := fmt.Sprint(msg, args)
	if w.said[subject] == key {
		return
	}
	w.said[subject] = key
	if warn {
		w.d.Log.Warn(msg, args...)
	} else {
		w.d.Log.Info(msg, args...)
	}
}

// quiet forgets what was said of subject, once it is fine again.
func (w *agents) quiet(subject string) { delete(w.said, subject) }

func (w *agents) pass(ctx context.Context) {
	n, err := w.d.HubNode()
	if err != nil {
		w.say("pass", false, "not reading hosts' rookeryd yet", "err", err)
		return
	}
	if w.d.Nodes == nil {
		w.say("pass", true, "not reading hosts' rookeryd: this server has no view of the hub's nodes")
		return
	}
	hosts, err := allHosts(ctx, w.d.State)
	if err != nil {
		w.say("pass", true, "not reading hosts' rookeryd: cannot list the hosts", "err", err)
		return
	}
	auto, err := release.AutoUpdate(ctx, w.d.State)
	if err != nil {
		w.say("pass", true, "not reading hosts' rookeryd: cannot read whether hosts update as they link", "err", err)
		return
	}
	if auto {
		w.say("pass", false, "updating hosts' rookeryd as they link")
	} else {
		w.say("pass", false, "not updating hosts' rookeryd as they link: it is turned off (rookery host auto-update on)")
	}
	var behind []rk.Host
	for _, x := range hosts {
		nodeID := NodeID(x.ID)
		st, _, known := w.d.Nodes.Node(nodeID)
		if st != "connected" {
			if w.online[nodeID] {
				w.d.Release.Forget(nodeID) // read it again when it links
			}
			delete(w.online, nodeID)
			if known {
				w.say(nodeID, false, "a host's rookeryd is not read while its node is not connected", "host", x.Name, "state", st)
			}
			continue
		}
		w.online[nodeID] = true
		ag, ok := w.d.Release.Agent(nodeID)
		if !ok || time.Since(ag.At) > RecheckEvery {
			if ag, err = ReadAgent(ctx, n, nodeID); err != nil {
				w.say(nodeID, true, "cannot read a host's rookeryd", "host", x.Name, "err", err)
				continue
			}
			w.d.Release.Seen(nodeID, ag)
		}
		if ag.Arch == "" {
			w.say(nodeID, true, "a host's rookeryd reports no architecture, so it cannot be updated", "host", x.Name, "version", ag.Version)
			continue
		}
		if _, has, _ := w.d.Release.For("linux", ag.Arch); !has {
			w.say(nodeID, true, "this server holds no rookery for a host's system", "host", x.Name, "arch", ag.Arch,
				"fix", release.Dir+"/rookery-linux-"+ag.Arch)
			continue
		}
		if !w.d.Release.Behind(ag) {
			w.quiet(nodeID)
			continue
		}
		key := buildKey(ag.Build)
		// While the server keeps a mesh, a host that is behind has not
		// moved to the edge: it updates even with updates turned off, as
		// the mesh can only go once every host runs a daemon that needs
		// none.
		moving := w.d.Mesh != nil && w.d.Mesh() != nil
		switch {
		case !auto && !moving:
			w.say(nodeID, false, "a host's rookeryd is out of date; updating as hosts link is off", "host", x.Name)
		case w.tried[nodeID] == key:
			w.say(nodeID, true, "a host's rookeryd is still out of date after its update; not trying again until it runs another build or Rookery restarts", "host", x.Name)
		default:
			w.quiet(nodeID)
			w.tried[nodeID] = key
			behind = append(behind, x)
		}
	}
	if len(behind) == 0 {
		return
	}
	names := make([]string, 0, len(behind))
	for _, x := range behind {
		names = append(names, x.Name)
	}
	if _, err := EnqueueUpdate(ctx, w.d, behind, false, "node:rookery"); err != nil {
		w.d.Log.Warn("cannot queue the update of hosts' rookeryd", "hosts", strings.Join(names, ", "), "err", err)
		for _, x := range behind {
			delete(w.tried, NodeID(x.ID)) // try again next pass
		}
		return
	}
	w.d.Log.Info("updating the rookeryd of hosts that are behind", "hosts", strings.Join(names, ", "))
}
