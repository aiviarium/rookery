package hosts_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hosts"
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
	run := func(token, action string, args map[string]any) error {
		t.Helper()
		client := w.e.Client(token)
		_, err := w.call(client, hosts.Name, "Hosts.runAction", func(t *sval.Types) any {
			return t.MustStruct("ActionRun", map[string]any{"host": value.UUID(desk.ID), "plugin": "host", "feature": "storage", "action": action, "args": args})
		})
		return err
	}
	if err := run(testenv.AdminToken, "nope", map[string]any{}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("an unknown action: %v", err)
	}
	if err := run(testenv.AdminToken, "storage", map[string]any{}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("an action that does not declare a job: %v", err)
	}
	if err := run(testenv.AdminToken, "cleanup", map[string]any{"targets": "perhaps"}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("arguments that do not convert: %v", err)
	}
	if err := run(testenv.MemberToken, "cleanup", map[string]any{}); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a caller without the action's level: %v", err)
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
