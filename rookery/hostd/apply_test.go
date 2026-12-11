//go:build linux

package hostd_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/docker/fakedocker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
)

func demoPlugin(t *testing.T) *provision.Plugin {
	t.Helper()
	p, err := fakeansible.Demo()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func bundle(t *testing.T, p provision.Profile, rev uint64) *provision.Bundle {
	t.Helper()
	plugins, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	plugins["demo"] = demoPlugin(t)
	b, err := provision.Build(p, rev, plugins)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type applied struct {
	tasks  []map[string]any
	logs   []string
	result map[string]any
}

// applyBundle streams a bundle to the host and reads its events.
func (h *host) applyBundle(t *testing.T, b *provision.Bundle, data []byte, rev uint64, check bool) (*applied, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(h.e.Ctx, 20*time.Second)
	defer cancel()
	features, err := provision.Values(h.t, b.Features)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := h.ada.Open(ctx, h.name, "Apply.apply", h.t.MustStruct("ApplyRequest", map[string]any{"bundle": value.Token(1),
		"sha256": b.SHA256[:], "revision": rev, "check": check, "tags": []any{}, "features": features}), nil)
	if err != nil {
		return nil, err
	}
	if err := cc.Writer(ctx, 1).WriteAll(data); err != nil {
		// The host can answer before it reads the bundle (it refuses a second
		// apply at once), and then the write finds the call ended: its answer
		// says why.
		if werr := cc.Wait(ctx); werr != nil {
			return nil, werr
		}
		return nil, err
	}
	out := &applied{}
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, err
		}
		name, x := h.t.Variant("ApplyEvent", v)
		switch name {
		case "log":
			out.logs = append(out.logs, sval.String(h.fields(t, "LogItem", x), "text"))
		case "task":
			out.tasks = append(out.tasks, h.fields(t, "TaskEvent", x))
		case "result":
			out.result = h.fields(t, "ApplyResult", x)
		}
	}
	if err := cc.Wait(ctx); err != nil {
		return out, err
	}
	return out, nil
}

// engines are fake Incus and Docker engines; there is none for incus/vm.
func engines(t *testing.T) map[string]machine.Provisioner {
	dir := t.TempDir()
	in, dk := fakeincus.New(filepath.Join(dir, "incus")), fakedocker.New(filepath.Join(dir, "docker"))
	ic := incus.NewContainers()
	ic.Connect = func() (incus.Engine, error) { return in, nil }
	dp := docker.New()
	dp.Connect = func() (docker.Engine, error) { return dk, nil }
	return map[string]machine.Provisioner{incus.TypeContainer: ic, docker.Type: dp}
}

func TestApply(t *testing.T) {
	fake := &fakeansible.Ansible{}
	h := startWith(t, func(o *hostd.Options) { o.Ansible = fake; o.Provisioners = engines(t) })
	node := provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{{Feature: "docker/engine"},
		{Feature: "incus/server", Config: map[string]any{"virtual_machines": false}}}}
	b := bundle(t, node, 3)

	// A damaged bundle is refused before anything runs.
	bad := append([]byte{}, b.Data...)
	bad[len(bad)/2] ^= 0xff
	if _, err := h.applyBundle(t, b, bad, 3, false); session.Code(err) != status.DataLoss {
		t.Fatalf("a damaged bundle: %v", err)
	}
	if n := len(fake.Runs()); n != 0 {
		t.Fatalf("%d runs of a damaged bundle", n)
	}

	// A check changes nothing and records nothing.
	res, err := h.applyBundle(t, b, b.Data, 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.result["ok"] != true || !fake.Runs()[0].Check {
		t.Fatalf("check: %v", res.result)
	}
	st := h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	if _, ok := st["applied"]; ok || h.t.EnumName(st["type"]) != "managed" {
		t.Fatalf("after a check: %v", st)
	}

	res, err = h.applyBundle(t, b, b.Data, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.result["ok"] != true || res.result["revision"] != uint64(3) || len(res.tasks) != 4 || len(res.logs) == 0 {
		t.Fatalf("apply: %v, %d tasks, logs %q", res.result, len(res.tasks), res.logs)
	}
	if h.t.EnumName(res.tasks[2]["status"]) != "changed" || res.result["changed"] != uint64(2) {
		t.Fatalf("tasks: %v, result %v", res.tasks, res.result)
	}
	st = h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	a := h.fields(t, "Applied", st["applied"])
	if h.t.EnumName(st["type"]) != "nest" || len(sval.List(st, "features")) != 2 || a["ok"] != true || a["revision"] != uint64(3) {
		t.Fatalf("status after the apply: %v", st)
	}
	sum := sha256.Sum256(b.Data)
	if string(a["sha256"].([]byte)) != string(sum[:]) {
		t.Fatal("the applied bundle's SHA-256")
	}

	h.e.Eventually("the host's workspace gains the Docker pages", func() bool { return h.dockerPages(t) })

	// The node publishes a facet for each feature, and offers the
	// provisioners its features declare that it has a working engine for:
	// not incus/vm, which has none here.
	for _, typ := range []string{"docker/container", "incus/container"} {
		f := hostd.ProvisionerFacet(h.name, typ)
		h.e.Eventually("ada sees "+f, func() bool { return testenv.Sees(h.ada, f) })
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		out, err := h.ada.Call(ctx, f, "Provisioner.describe", nil)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		pt := sval.New(h.ada.Session().PeerFacet(f))
		if d, _ := pt.Fields("About", out); sval.String(d, "label") == "" {
			t.Fatalf("describe of %s: %v", f, d)
		}
	}
	if testenv.Sees(h.ada, hostd.ProvisionerFacet(h.name, "incus/vm")) {
		t.Fatal("incus/vm is offered without an engine")
	}
	incusFacet := hostd.FeatureFacet(h.name, "incus/server")
	h.e.Eventually("ada sees "+incusFacet, func() bool { return testenv.Sees(h.ada, incusFacet) })
	ft := sval.New(h.ada.Session().PeerFacet(incusFacet))
	conform.AssertImplements(t, ft.Facet(), interfaces.Feature)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
	out, err := h.ada.Call(ctx, incusFacet, "Feature.state", nil)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	fs, _ := ft.Fields("FeatureState", out)
	cfg, _ := sval.ValuesIn(ft, fs["config"])
	if fs["plugin"] != "incus" || fs["feature"] != "server" || cfg["virtual_machines"] != false || cfg["pool"] != "default" ||
		len(sval.List(fs, "units")) != 1 {
		t.Fatalf("incus/server's state: %v, config %v", fs, cfg)
	}

	// Applying a profile without them withdraws them; a failing feature
	// fails the apply and keeps what the last good one recorded.
	b2 := bundle(t, provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{{Feature: "demo/thing"}}}, 4)
	if res, err = h.applyBundle(t, b2, b2.Data, 4, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply 4: %v %v", res, err)
	}
	for _, f := range []string{hostd.ProvisionerFacet(h.name, "docker/container"), hostd.FeatureFacet(h.name, "docker/engine")} {
		h.e.Eventually("ada no longer sees "+f, func() bool { return !testenv.Sees(h.ada, f) })
	}
	h.e.Eventually("the host's workspace drops the Docker pages", func() bool { return !h.dockerPages(t) })
	h.e.Eventually("ada sees demo/thing", func() bool { return testenv.Sees(h.ada, hostd.FeatureFacet(h.name, "demo/thing")) })
	b3 := bundle(t, provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{{Feature: "demo/thing", Config: map[string]any{"fail": true}}}}, 5)
	res, err = h.applyBundle(t, b3, b3.Data, 5, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.result["ok"] != false || res.result["failed"] != uint64(1) || res.result["failure"] == nil {
		t.Fatalf("a failing apply: %v", res.result)
	}
	if ff := h.fields(t, "Failure", res.result["failure"]); !strings.Contains(sval.String(ff, "message"), "demo/thing: the profile asked for a failure") {
		t.Fatalf("the failure says %q", sval.String(ff, "message"))
	}
	st = h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	if a := h.fields(t, "Applied", st["applied"]); a["ok"] != false || a["revision"] != uint64(5) || len(sval.List(st, "features")) != 1 {
		t.Fatalf("status after a failed apply: %v", st)
	}
	rec, err := hostd.ReadRecord(hostd.SingleLayout(h.dir))
	if err != nil || rec.Type != "nest" || len(rec.Applied) != 1 || rec.Applied[0].Plugin != "demo" || rec.Last.Revision != 5 || rec.Good.Revision != 4 {
		t.Fatalf("the record: %+v %v", rec, err)
	}

	// A workstation's apply names the accounts the role made; a nest's
	// profile does not apply over it.
	b6 := bundle(t, provision.Profile{Type: provision.TypeWorkstation, Settings: map[string]any{"agent": "bot", "operator": "ada"}}, 6)
	if res, err = h.applyBundle(t, b6, b6.Data, 6, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply 6: %v %v", res, err)
	}
	if rec, _ = hostd.ReadRecord(hostd.SingleLayout(h.dir)); rec.Agent != "bot" || rec.Operator != "ada" || rec.Type != "workstation" || len(rec.Applied) != 0 {
		t.Fatalf("the record after a workstation: %+v", rec)
	}
	if res, err = h.applyBundle(t, b2, b2.Data, 7, false); err != nil || res.result["ok"] != false {
		t.Fatalf("a nest over a workstation: %v %v", res, err)
	}
}

func TestApplyOneAtATime(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	fake := &fakeansible.Ansible{BeforeRun: func(ctx context.Context) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
	}}
	h := startWith(t, func(o *hostd.Options) { o.Ansible = fake })
	b := bundle(t, provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{{Feature: "demo/thing"}}}, 1)
	first := make(chan error, 1)
	go func() {
		_, err := h.applyBundle(t, b, b.Data, 1, false)
		first <- err
	}()
	select {
	case <-started:
	case <-h.e.Ctx.Done():
		t.Fatal("the first apply did not start")
	}
	if _, err := h.applyBundle(t, b, b.Data, 1, false); session.Code(err) != status.Aborted {
		close(release)
		t.Fatalf("a second apply at once: %v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

func TestFeatureActions(t *testing.T) {
	scripts := t.TempDir()
	if err := os.WriteFile(filepath.Join(scripts, "demo-thing"), []byte(fakeansible.DemoScript), 0o755); err != nil {
		t.Fatal(err)
	}
	h := startWith(t, func(o *hostd.Options) { o.Ansible = &fakeansible.Ansible{}; o.Scripts = scripts })
	b := bundle(t, provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{{Feature: "demo/thing"}}}, 2)
	if res, err := h.applyBundle(t, b, b.Data, 2, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	name := hostd.FeatureFacet(h.name, "demo/thing")
	h.e.Eventually("ada sees "+name, func() bool { return testenv.Sees(h.ada, name) })

	// The facet's definition holds nothing of the host: it is the one
	// every host that applied the feature publishes.
	pf := h.ada.Session().PeerFacet(name)
	want, err := hostd.ComposeFeature("demo", b.Features[0].Feature, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	ph, _ := pf.Hash()
	wh, _ := want.Hash()
	if string(ph) != string(wh) {
		t.Fatal("the feature's facet is not the definition every host shares")
	}

	lines := func(method string, in map[string]any) ([]string, error) {
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		defer cancel()
		pf := h.ada.Session().PeerFacet(name)
		if pf == nil {
			return nil, errors.New("no facet")
		}
		ft := sval.New(pf)
		_, m, err := h.ada.Resolve(name, method)
		if err != nil {
			return nil, err
		}
		v, err := ft.Struct(pf.Type(m.Input.ID).Name, in)
		if err != nil {
			return nil, err
		}
		cc, err := h.ada.Open(ctx, name, method, v, nil)
		if err != nil {
			return nil, err
		}
		var out []string
		for {
			x, err := cc.Recv(ctx)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return out, err
			}
			out = append(out, x.(string))
		}
		return out, cc.Wait(ctx)
	}
	check := func() {
		t.Helper()
		out, err := lines("Actions.hello", map[string]any{"who": "ada"})
		if err != nil || strings.Join(out, "|") != "hello, ada|from demo/thing" {
			t.Fatalf("hello: %q %v", out, err)
		}
		out, err = lines("Actions.boom", nil)
		if session.Code(err) != status.FailedPrecondition || strings.Join(out, "|") != "going" {
			t.Fatalf("boom: %q %v", out, err)
		}
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		defer cancel()
		v, err := h.ada.Call(ctx, name, "Feature.state", nil)
		if err != nil {
			t.Fatal(err)
		}
		ft := sval.New(h.ada.Session().PeerFacet(name))
		st, _ := ft.Fields("FeatureState", v)
		cfg, _ := sval.ValuesIn(ft, st["config"])
		ap, _ := ft.Fields("FeatureApply", st["applied"])
		if _, leaked := cfg["token"]; leaked || cfg["fail"] != false || st["version"] != "1.0.0" || ap["revision"] != uint64(2) {
			t.Fatalf("state: %v, config %v", st, cfg)
		}
	}
	check()
	// The facet and its actions come back after a restart, from the record.
	h.restart()
	h.e.Eventually("the restarted rookeryd serves "+name, func() bool {
		out, err := lines("Actions.hello", map[string]any{"who": "ada"})
		return err == nil && len(out) == 2
	})
	check()
}

// TestFeatureActionResults checks a typed result action: one JSON
// document of the method's type, and the two errors for output that is
// not it, or too large.
func TestFeatureActionResults(t *testing.T) {
	scripts := t.TempDir()
	if err := os.WriteFile(filepath.Join(scripts, "demo-thing"), []byte(fakeansible.DemoScript), 0o755); err != nil {
		t.Fatal(err)
	}
	h := startWith(t, func(o *hostd.Options) { o.Ansible = &fakeansible.Ansible{}; o.Scripts = scripts })
	b := bundle(t, provision.Profile{Type: provision.TypeNest, Features: []provision.FeatureUse{{Feature: "demo/thing"}}}, 1)
	if res, err := h.applyBundle(t, b, b.Data, 1, false); err != nil || res.result["ok"] != true {
		t.Fatalf("apply: %v %v", res, err)
	}
	name := hostd.FeatureFacet(h.name, "demo/thing")
	h.e.Eventually("ada sees "+name, func() bool { return testenv.Sees(h.ada, name) })

	call := func(action string) (any, error) {
		ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
		defer cancel()
		return h.ada.Call(ctx, name, "Actions."+action, nil)
	}
	v, err := call("state")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	ft := sval.New(h.ada.Session().PeerFacet(name))
	st, err := ft.Fields("StatusResult", v)
	if err != nil || st["summary"] != "A thing is well." || ft.EnumName(st["state"]) != "ok" {
		t.Fatalf("state: %v %v", st, err)
	}
	details, _ := st["details"].([]any)
	if len(details) != 1 {
		t.Fatalf("details: %v", st["details"])
	}

	reason := func(err error) string {
		t.Helper()
		var se *session.Error
		if !errors.As(err, &se) {
			t.Fatalf("not a call error: %v", err)
		}
		c, err := ft.Codec()
		if err != nil {
			t.Fatal(err)
		}
		v, err := c.Decode(schema.Named(schema.TypeDynamic), se.Details)
		if err != nil {
			t.Fatal(err)
		}
		d, ok := v.(value.Dynamic)
		if !ok {
			t.Fatalf("the error detail is %T", v)
		}
		u, ok := d.Value.(value.Union)
		if !ok {
			t.Fatalf("the error detail is %T", d.Value)
		}
		pre, err := ft.Fields("Precondition", u.Value)
		if err != nil {
			t.Fatal(err)
		}
		return sval.String(pre, "reason")
	}
	if _, err := call("bad"); session.Code(err) != status.FailedPrecondition || reason(err) != "feature.bad_result" {
		t.Fatalf("bad: %v", err)
	}
	if _, err := call("big"); session.Code(err) != status.FailedPrecondition || reason(err) != "feature.result_too_large" {
		t.Fatalf("big: %v", err)
	}
}
