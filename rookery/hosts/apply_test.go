package hosts_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/docker/fakedocker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// world is a rookery serve with hosts whose rookeryd runs in this
// process, in single mode, with the fake Ansible.
type world struct {
	e       *testenv.Env
	p       rk.State
	ada     *node.Node
	fake    *fakeansible.Ansible
	scripts string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	return newWorldWith(t, nil)
}

// newWorldWith is newWorld with the serve options changed first.
func newWorldWith(t *testing.T, change func(*serve.Options)) *world {
	t.Helper()
	return newWorldIn(t, func(_ *testenv.Env, o *serve.Options) {
		if change != nil {
			change(o)
		}
	})
}

// newWorldIn is newWorldWith, with the environment at hand.
func newWorldIn(t *testing.T, change func(*testenv.Env, *serve.Options)) *world {
	t.Helper()
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	change(e, &o)
	e.Serve(o, true)
	return &world{e: e, p: o.State, ada: e.Client(testenv.AdminToken), fake: &fakeansible.Ansible{}}
}

// host adds a host and starts its rookeryd.
func (w *world) host(t *testing.T, name string, typ rk.HostType) rk.Host {
	t.Helper()
	h, err := w.p.Hosts().Create(w.e.Ctx, rk.Host{Name: name, Type: typ})
	if err != nil {
		t.Fatal(err)
	}
	w.start(t, h)
	return h
}

// start starts a rookeryd for a host Rookery has, as if it had joined.
func (w *world) start(t *testing.T, h rk.Host) {
	t.Helper()
	name := h.Name
	nodeID := hosts.NodeID(h.ID)
	link, err := hubctl.EnsureLink(w.e.Ctx, w.p, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	id := &hostd.Identity{ID: strings.TrimPrefix(nodeID, "host."), Name: name}
	// Fake engines, so a nest's features find theirs working.
	in, dk := fakeincus.New(filepath.Join(dir, "incus")), fakedocker.New(filepath.Join(dir, "docker"))
	ic, iv, dp := incus.NewContainers(), incus.NewVMs(), docker.New()
	ic.Connect = func() (incus.Engine, error) { return in, nil }
	iv.Connect = ic.Connect
	dp.Connect = func() (docker.Engine, error) { return dk, nil }
	d, err := hostd.New(hostd.Options{Layout: l, Version: "test", Log: w.e.Log, Identity: id, Credential: link.Credential, Dial: w.e.Dial, Ansible: w.fake,
		Scripts: w.scripts, Provisioners: map[string]machine.Provisioner{incus.TypeContainer: ic, incus.TypeVM: iv, docker.Type: dp}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(w.e.Ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("rookeryd did not stop within 10 s")
		}
	})
	w.e.Eventually(name+" is at the hub", func() bool { return testenv.Sees(w.ada, nodeID) })
}

func (w *world) call(n *node.Node, facetName, method string, in func(t *sval.Types) any) (any, error) {
	ctx, cancel := context.WithTimeout(w.e.Ctx, 15*time.Second)
	defer cancel()
	var v any
	if in != nil {
		pf := n.Session().PeerFacet(facetName)
		if pf == nil {
			return nil, &session.Error{Code: status.NotFound, Message: "no facet " + facetName}
		}
		v = in(sval.New(pf))
	}
	return n.Call(ctx, facetName, method, v)
}

// facetsNamed lists the facets at the hub whose names contain part.
func facetsNamed(n *node.Node, part string) []string {
	var out []string
	for _, f := range n.Session().PeerSchema().Schema().Facets {
		if strings.Contains(f.Name, part) {
			out = append(out, f.Name)
		}
	}
	return out
}

func draft(t *sval.Types, typ string, features ...string) value.Struct {
	fs := []any{}
	for _, f := range features {
		fs = append(fs, t.MustStruct("FeatureUse", map[string]any{"feature": f, "config": map[string]any{}}))
	}
	return t.MustStruct("ProfileDraft", map[string]any{"type": t.Enum("HostType." + typ), "features": fs, "settings": map[string]any{}})
}

// waitJob waits for a job to end.
func (w *world) waitJob(t *testing.T, id [16]byte) rk.Job {
	t.Helper()
	var j rk.Job
	w.e.Eventually("the job ends", func() bool {
		var err error
		j, err = w.p.Jobs().Get(w.e.Ctx, id)
		return err == nil && j.State.Done()
	})
	return j
}

func jobID(t *testing.T, ts *sval.Types, v any) [16]byte {
	t.Helper()
	r, err := ts.Fields("JobRef", v)
	if err != nil {
		t.Fatal(err)
	}
	return r["id"].(value.UUID)
}

// TestApplySteps: an apply reports connect, the host's own tasks and a
// step per feature, a failing feature names the failed task and what it
// said, and the job's failure starts with the step's name and summary.
func TestApplySteps(t *testing.T) {
	demo, err := fakeansible.Demo()
	if err != nil {
		t.Fatal(err)
	}
	plugins, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	plugins["demo"] = demo
	w := newWorldWith(t, func(o *serve.Options) {
		o.Plugins = func(context.Context) (map[string]*provision.Plugin, error) { return plugins, nil }
	})
	forge := w.host(t, "forge", rk.HostNest)
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))

	prof := func(t *sval.Types) value.Struct {
		return t.MustStruct("ProfileDraft", map[string]any{"type": t.Enum("HostType.nest"), "settings": map[string]any{}, "features": []any{
			t.MustStruct("FeatureUse", map[string]any{"feature": "demo/other", "config": sval.ValuesOut(t, map[string]any{})}),
			t.MustStruct("FeatureUse", map[string]any{"feature": "demo/thing", "config": sval.ValuesOut(t, map[string]any{"fail": true})}),
		}})
	}
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.put", func(t *sval.Types) any {
		return t.MustStruct("PutProfile", map[string]any{"host": value.UUID(forge.ID), "base": uint64(0), "profile": prof(t)})
	}); err != nil {
		t.Fatal(err)
	}
	v, err := w.call(w.ada, hosts.Name, "Actions.apply", func(t *sval.Types) any {
		return t.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(forge.ID), "check": false, "tags": []any{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	j := w.waitJob(t, jobID(t, ht, v))
	if j.State != rk.JobFailed {
		t.Fatalf("the apply: %s %+v", j.State, j.Failure)
	}
	if len(j.Steps) != 4 {
		t.Fatalf("%d steps: %+v", len(j.Steps), j.Steps)
	}
	if s := j.Steps[0]; s.ID != "connect" || s.Ordinal != 1 || s.State != rk.StepSucceeded || s.StartedAt == nil || s.EndedAt == nil {
		t.Fatalf("the connect step: %+v", s)
	}
	if s := j.Steps[1]; s.ID != "host" || s.Name != "Host setup" || s.Ordinal != 2 || s.State != rk.StepSucceeded || s.EndedAt == nil {
		t.Fatalf("the host step: %+v", s)
	}
	if s := j.Steps[2]; s.ID != "feature:demo/other" || s.Name != "Another thing" || s.Ordinal != 3 || s.State != rk.StepSucceeded || s.EndedAt == nil {
		t.Fatalf("demo/other's step: %+v", s)
	}
	if s := j.Steps[3]; s.ID != "feature:demo/thing" || s.Name != "A thing" || s.Ordinal != 4 || s.State != rk.StepFailed ||
		s.Summary != "Run the feature's tasks demo/thing: the profile asked for a failure" || s.EndedAt == nil {
		t.Fatalf("demo/thing's step: %+v", s)
	}
	if j.Failure == nil || !strings.HasPrefix(j.Failure.Message, "A thing: ") {
		t.Fatalf("the job's failure: %+v", j.Failure)
	}
	logs, err := w.p.Jobs().Log(w.e.Ctx, j.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, l := range logs {
		if l.Step != "" && strings.Contains(l.Text, "failed: Run the feature's tasks demo/thing") {
			steps = append(steps, l.Step)
		}
	}
	if len(steps) != 1 || steps[0] != "feature:demo/thing" {
		t.Fatalf("the failed task's log line names %v", steps)
	}
}

func TestApplyThroughTheHub(t *testing.T) {
	w := newWorld(t)
	forge := w.host(t, "forge", rk.HostNest)
	desk := w.host(t, "desk", rk.HostWorkstation)
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))
	pt := sval.New(w.ada.Session().PeerFacet("rookery.profiles"))

	// A managed host is not applied.
	spare, err := w.p.Hosts().Create(w.e.Ctx, rk.Host{Name: "spare", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.call(w.ada, hosts.Name, "Actions.apply", func(t *sval.Types) any {
		return t.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(spare.ID), "check": false, "tags": []any{}})
	}); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("applying a managed host: %v", err)
	}

	// Profiles: a nest with Docker and Incus, a workstation with GitHub's CLI.
	put := func(h rk.Host, base uint64, d func(t *sval.Types) value.Struct) (any, error) {
		return w.call(w.ada, "rookery.profiles", "Profiles.put", func(t *sval.Types) any {
			return t.MustStruct("PutProfile", map[string]any{"host": value.UUID(h.ID), "base": base, "profile": d(t)})
		})
	}
	if _, err := put(forge, 0, func(t *sval.Types) value.Struct { return draft(t, "nest", "docker/engine", "incus/server") }); err != nil {
		t.Fatal(err)
	}
	if _, err := put(forge, 0, func(t *sval.Types) value.Struct { return draft(t, "nest") }); session.Code(err) != status.Aborted {
		t.Fatalf("a stale base: %v", err)
	}
	if _, err := put(desk, 0, func(t *sval.Types) value.Struct { return draft(t, "workstation", "incus/server") }); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a nest feature on a workstation: %v", err)
	}
	if _, err := put(desk, 0, func(t *sval.Types) value.Struct { return draft(t, "workstation", "github/cli") }); err != nil {
		t.Fatal(err)
	}
	mo := w.e.Client(testenv.MemberToken)
	if _, err := w.call(mo, "rookery.profiles", "Profiles.get", func(*sval.Types) any { return value.UUID(forge.ID) }); err == nil {
		t.Fatal("a member read a profile")
	}

	// Apply forge alone, then roll out to every host.
	v, err := w.call(w.ada, hosts.Name, "Actions.apply", func(t *sval.Types) any {
		return t.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(forge.ID), "check": false, "tags": []any{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	j := w.waitJob(t, jobID(t, ht, v))
	if j.State != rk.JobSucceeded {
		t.Fatalf("the apply: %s %+v", j.State, j.Failure)
	}
	res := j.Result.(map[string]any)
	if res["ok"] != true || res["revision"] != int64(1) || res["changed"] != int64(2) {
		t.Fatalf("the apply's result: %v", res)
	}
	logs, _ := w.p.Jobs().Log(w.e.Ctx, j.ID, 0, 0)
	var text []string
	for _, l := range logs {
		text = append(text, l.Text)
	}
	if !strings.Contains(strings.Join(text, "\n"), "changed: Run the feature's tasks incus/server") {
		t.Fatalf("the apply's log:\n%s", strings.Join(text, "\n"))
	}
	// Its log ends with the slowest tasks, where its time went.
	if !strings.Contains(strings.Join(text, "\n"), "slowest task: ") {
		t.Fatalf("the apply's log has no slowest tasks:\n%s", strings.Join(text, "\n"))
	}

	// Every facet of Rookery's and of a host's has a title in a client's list, those of the applied features too.
	w.e.Eventually("the applied features are facets at the hub", func() bool {
		return len(facetsNamed(w.ada, ".f2.docker.engine")) > 0 && len(facetsNamed(w.ada, ".prov.")) > 0
	})
	for _, f := range w.ada.Session().PeerSchema().Schema().Facets {
		if (strings.HasPrefix(f.Name, "rookery.") || strings.HasPrefix(f.Name, "host.")) && viewsiface.Title(f.Annotations, "") == "" {
			t.Errorf("the facet %s has no title", f.Name)
		}
	}

	v, err = w.call(w.ada, hosts.Name, "Actions.rollout", func(t *sval.Types) any {
		return t.MustStruct("RolloutRequest", map[string]any{"hosts": []any{}, "types": []any{}, "batch": uint64(2), "stopOnFailure": true})
	})
	if err != nil {
		t.Fatal(err)
	}
	j = w.waitJob(t, jobID(t, ht, v))
	if j.State != rk.JobSucceeded || j.Result.(map[string]any)["ok"] != int64(2) {
		t.Fatalf("the roll-out: %s %+v %v", j.State, j.Failure, j.Result)
	}
	parent := j.ID
	kids, _ := w.p.Jobs().List(w.e.Ctx, rk.JobQuery{Parent: &parent})
	if len(kids.Jobs) != 2 {
		t.Fatalf("%d child jobs", len(kids.Jobs))
	}
	// The roll-out's log carries each host's slowest tasks.
	rolloutLogs, _ := w.p.Jobs().Log(w.e.Ctx, parent, 0, 0)
	text = nil
	for _, l := range rolloutLogs {
		text = append(text, l.Text)
	}
	if !strings.Contains(strings.Join(text, "\n"), "forge: slowest task: ") {
		t.Fatalf("the roll-out's log:\n%s", strings.Join(text, "\n"))
	}

	// Rookery and the hosts agree on what was applied.
	for _, h := range []rk.Host{forge, desk} {
		out, err := w.call(w.ada, hosts.Name, "Hosts.get", func(*sval.Types) any { return value.UUID(h.ID) })
		if err != nil {
			t.Fatal(err)
		}
		info, _ := ht.Fields("HostInfo", out)
		a, _ := ht.Fields("AppliedInfo", info["applied"])
		if a["ok"] != true || a["revision"] != uint64(1) || info["profileRevision"] != uint64(1) {
			t.Fatalf("%s: %v", h.Name, info)
		}
		st, err := w.call(w.ada, hosts.NodeID(h.ID), "Host.status", nil)
		if err != nil {
			t.Fatal(err)
		}
		hs := sval.New(w.ada.Session().PeerFacet(hosts.NodeID(h.ID)))
		sf, _ := hs.Fields("HostStatus", st)
		if hs.EnumName(sf["type"]) != map[string]string{"forge": "nest", "desk": "workstation"}[h.Name] {
			t.Fatalf("%s's rookeryd says it is a %s", h.Name, hs.EnumName(sf["type"]))
		}
	}
	pv, err := w.call(w.ada, "rookery.profiles", "Profiles.get", func(*sval.Types) any { return value.UUID(forge.ID) })
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := pt.Fields("Profile", pv); len(sval.List(p, "features")) != 2 {
		t.Fatalf("forge's profile: %v", p)
	}

	// forge offers its provisioners; desk none.
	var types []any
	w.e.Eventually("three provisioner types", func() bool {
		out, err := w.call(w.ada, "rookery.provisioners", "Provisioners.list", nil)
		types, _ = out.([]any)
		return err == nil && len(types) == 3
	})
	prt := sval.New(w.ada.Session().PeerFacet("rookery.provisioners"))
	got := map[string]bool{}
	for _, x := range types {
		f, _ := prt.Fields("ProvisionerInfo", x)
		if f["node"] != value.UUID(forge.ID) {
			t.Fatalf("a type not on forge: %v", f)
		}
		got[sval.String(f, "type")] = true
	}
	if !got["docker/container"] || !got["incus/vm"] || !got["incus/container"] {
		t.Fatalf("types: %v", got)
	}
	if n := len(w.fake.Runs()); n != 3 {
		t.Fatalf("%d runs of Ansible", n)
	}
}
