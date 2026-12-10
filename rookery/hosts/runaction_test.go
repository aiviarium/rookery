package hosts_test

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// jobPlugin is a plugin with one action that declares a job: it streams
// three lines and then fails.
func jobPlugin(t *testing.T) *provision.Plugin {
	t.Helper()
	m, err := plugindef.ParseManifest([]byte(`{"id":"demo","version":"1.0.0","name":"Demo","entry":{"definition":"plugin.ts"},"permissions":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	f := plugindef.FeatureFacet("demo.job", "1.0.0")
	f.Services = []schema.Service{{ID: 0, Name: "Actions", Methods: []schema.Method{{
		ID: 0, Name: "run", Input: schema.Named(schema.TypeUnit), Output: schema.Stream(schema.Named(schema.TypeString)),
		Flags: schema.MethodOutputEnd,
		Annotations: schema.Annotations{
			"rookery.ui.label": cbor.AppendText(nil, "Run"),
			"rookery.account":  cbor.AppendText(nil, "agent"),
			"sparrow.level":    cbor.AppendText(nil, "use"),
			"rookery.job":      cbor.AppendBool(nil, true),
		},
	}}}}
	d := &plugindef.Definition{Features: []plugindef.Feature{{ID: "job", Label: "Job", HostTypes: []string{"nest", "workstation"},
		Script: "scripts/job.sh", Facet: f}}}
	if _, err := d.Encode(); err != nil {
		t.Fatal(err)
	}
	p, err := provision.NewPlugin(m, d, fstest.MapFS{
		"plugin.json":    {Data: m.Raw},
		"scripts/job.sh": {Data: []byte("#!/bin/sh\necho one\necho two\necho three\nexit 1\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunActionRefusals(t *testing.T) {
	w := newWorld(t)
	desk := w.host(t, "desk", rk.HostWorkstation)
	if _, err := (profiles.Store{P: w.p}).Put(w.e.Ctx, desk, 0, provision.Profile{Type: provision.TypeWorkstation,
		Features: []provision.FeatureUse{{Feature: "host/storage"}}, Settings: map[string]any{}}, "test"); err != nil {
		t.Fatal(err)
	}
	run := func(token, feature, action string, id value.UUID, args map[string]any) error {
		t.Helper()
		client := w.e.Client(token)
		plugin, f, _ := strings.Cut(feature, "/")
		_, err := w.call(client, hosts.Name, "Hosts.runAction", func(t *sval.Types) any {
			return t.MustStruct("ActionRun", map[string]any{"host": id, "plugin": plugin, "feature": f, "action": action, "args": args})
		})
		return err
	}
	runHere := func(token, action string, args map[string]any) error {
		return run(token, "host/storage", action, value.UUID(desk.ID), args)
	}
	if err := run(testenv.AdminToken, "host/storage", "cleanup", value.UUID{1}, map[string]any{}); session.Code(err) != status.NotFound {
		t.Fatalf("an unknown host: %v", err)
	}
	if err := run(testenv.AdminToken, "ghost/thing", "run", value.UUID(desk.ID), map[string]any{}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a feature the host has not applied: %v", err)
	}
	if err := runHere(testenv.AdminToken, "nope", map[string]any{}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("an unknown action: %v", err)
	}
	if err := runHere(testenv.AdminToken, "storage", map[string]any{}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("an action that does not declare a job: %v", err)
	}
	if err := runHere(testenv.AdminToken, "cleanup", map[string]any{"targets": "perhaps"}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("arguments that do not convert: %v", err)
	}
	// A member with use on the host may run use actions, not manage ones.
	if _, err := w.p.Access().Grant(w.e.Ctx, rk.ResourceGrant{Resource: "host://" + hex.EncodeToString(desk.ID[:]),
		Principal: testenv.MemberPrincipal, Level: rk.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if err := runHere(testenv.MemberToken, "cleanup", map[string]any{}); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a use caller and a manage action: %v", err)
	}
	// A feature the profile names but the catalogue does not hold.
	if _, err := (profiles.Store{P: w.p}).Put(w.e.Ctx, desk, 1, provision.Profile{Type: provision.TypeWorkstation,
		Features: []provision.FeatureUse{{Feature: "ghost/thing"}}, Settings: map[string]any{}}, "test"); err != nil {
		t.Fatal(err)
	}
	if err := run(testenv.AdminToken, "ghost/thing", "run", value.UUID(desk.ID), map[string]any{}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a feature no plugin provides: %v", err)
	}
}

func TestActionJob(t *testing.T) {
	w := newWorldWith(t, func(o *serve.Options) {
		plugins, err := provision.Builtin()
		if err != nil {
			t.Fatal(err)
		}
		plugins["demo"] = jobPlugin(t)
		o.Plugins = func(context.Context) (map[string]*provision.Plugin, error) { return plugins, nil }
	})
	scripts := t.TempDir()
	if err := os.WriteFile(filepath.Join(scripts, "demo-job"), []byte("#!/bin/sh\necho one\necho two\necho three\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.scripts = scripts
	desk := w.host(t, "desk", rk.HostWorkstation)
	if _, err := (profiles.Store{P: w.p}).Put(w.e.Ctx, desk, 0, provision.Profile{Type: provision.TypeWorkstation,
		Features: []provision.FeatureUse{{Feature: "demo/job"}}, Settings: map[string]any{}}, "test"); err != nil {
		t.Fatal(err)
	}
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))
	v, err := w.call(w.ada, hosts.Name, "Actions.apply", func(t *sval.Types) any {
		return t.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(desk.ID), "check": false, "tags": []any{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, ht, v)); j.State != rk.JobSucceeded {
		t.Fatalf("the apply: %s %+v", j.State, j.Failure)
	}
	w.e.Eventually("desk publishes demo/job", func() bool { return testenv.Sees(w.ada, hostd.FeatureFacet(hosts.NodeID(desk.ID), "demo/job")) })

	out, err := w.call(w.ada, hosts.Name, "Hosts.runAction", func(t *sval.Types) any {
		return t.MustStruct("ActionRun", map[string]any{"host": value.UUID(desk.ID), "plugin": "demo", "feature": "job", "action": "run", "args": map[string]any{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	j := w.waitJob(t, jobID(t, ht, out))
	if j.State != rk.JobFailed {
		t.Fatalf("the action job: %s %+v", j.State, j.Failure)
	}
	if j.Failure == nil || !strings.Contains(j.Failure.Message, "demo/job run exited with 1") {
		t.Fatalf("the job's failure does not carry the call's error: %+v", j.Failure)
	}
	logs, err := w.p.Jobs().Log(w.e.Ctx, j.ID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, l := range logs {
		text = append(text, l.Text)
	}
	all := strings.Join(text, "\n")
	for _, line := range []string{"one", "two", "three"} {
		if !strings.Contains(all, line) {
			t.Fatalf("the job's log has no %q:\n%s\nfailure: %+v", line, all, j.Failure)
		}
	}
}

// TestActionJobChecksTheAppliedLevel enqueues against a catalogue action
// that needs use, while the host's applied facet says manage: the caller's
// use level travels with the job, and the job fails permission denied
// without calling the action.
func TestActionJobChecksTheAppliedLevel(t *testing.T) {
	plugin := jobPlugin(t)
	var desk rk.Host
	var link rk.HubLink
	w := newWorldWith(t, func(o *serve.Options) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		plugins, err := provision.Builtin()
		if err != nil {
			t.Fatal(err)
		}
		plugins["demo"] = plugin
		o.Plugins = func(context.Context) (map[string]*provision.Plugin, error) { return plugins, nil }
		// The host and its link exist before the server reconciles, so the
		// link credential reaches the hub in its first pass.
		if desk, err = o.State.Hosts().Create(ctx, rk.Host{Name: "desk", Type: rk.HostWorkstation}); err != nil {
			t.Fatal(err)
		}
		if _, err := (profiles.Store{P: o.State}).Put(ctx, desk, 0, provision.Profile{Type: provision.TypeWorkstation,
			Features: []provision.FeatureUse{{Feature: "demo/job"}}, Settings: map[string]any{}}, "test"); err != nil {
			t.Fatal(err)
		}
		if _, err := o.State.Access().Grant(ctx, rk.ResourceGrant{Resource: "host://" + hex.EncodeToString(desk.ID[:]),
			Principal: testenv.MemberPrincipal, Level: rk.LevelUse}); err != nil {
			t.Fatal(err)
		}
		if link, err = hubctl.EnsureLink(ctx, o.State, hosts.NodeID(desk.ID)); err != nil {
			t.Fatal(err)
		}
	})
	// The applied facet says manage, unlike the catalogue's use.
	def, err := hostd.ComposeFeature("demo", plugin.Definition.Features[0], "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	def.Name = hostd.FeatureFacet(hosts.NodeID(desk.ID), "demo/job")
	runID := uint64(0)
	for i := range def.Services {
		if def.Services[i].Name != "Actions" {
			continue
		}
		for j := range def.Services[i].Methods {
			if m := &def.Services[i].Methods[j]; m.Name == "run" {
				m.Annotations["sparrow.level"] = cbor.AppendText(nil, "manage")
				runID = m.ID
			}
		}
	}
	def = def.Canonical()
	var called atomic.Bool
	b := node.NewFacet(def.Name, def.Version)
	b.Service("Actions").RawMethod("Actions.run", schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit),
		session.HandlerFunc(func(context.Context, *session.ServerCall) (any, error) {
			called.Store(true)
			return nil, nil
		}), node.MethodID(runID))
	nf, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	nf.Def = *def
	n := node.New(node.Options{ID: hosts.NodeID(desk.ID), Auth: &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, string(link.Credential))},
		Logger: w.e.Log, SchemaName: hosts.NodeID(desk.ID), Version: "test", Interfaces: interfaces.Docs(interfaces.HostSide()...)})
	if _, err := n.Add(w.e.Ctx, nf); err != nil {
		t.Fatal(err)
	}
	conn, err := w.e.Dial(w.e.Ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Connect(w.e.Ctx, conn, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	mo := w.e.Client(testenv.MemberToken)
	w.e.Eventually("the member sees the applied facet", func() bool { return testenv.Sees(mo, def.Name) })
	ht := sval.New(mo.Session().PeerFacet(hosts.Name))
	out, err := w.call(mo, hosts.Name, "Hosts.runAction", func(t *sval.Types) any {
		return t.MustStruct("ActionRun", map[string]any{"host": value.UUID(desk.ID), "plugin": "demo", "feature": "job", "action": "run", "args": map[string]any{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	j := w.waitJob(t, jobID(t, ht, out))
	if j.State != rk.JobFailed || j.Failure == nil || j.Failure.Code != uint64(status.PermissionDenied) {
		t.Fatalf("the job against a manage facet: %s %+v", j.State, j.Failure)
	}
	if called.Load() {
		t.Fatal("the action ran although the caller held only use")
	}
}
