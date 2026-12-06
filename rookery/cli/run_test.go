package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/rk"
)

// runJobPlugin is a plugin with one action that declares a job: it
// streams three lines and then fails.
func runJobPlugin(t *testing.T) *provision.Plugin {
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

// TestRunActionFollowsAJob runs the command against a real host whose
// feature action declares a job, and checks that it prints the job's log
// and fails with it.
func TestRunActionFollowsAJob(t *testing.T) {
	te := testenv.New(t)
	h, err := te.State.Hosts().Create(te.Ctx, rk.Host{Name: "anvil", Type: rk.HostWorkstation})
	if err != nil {
		t.Fatal(err)
	}
	o := te.ServeOptions()
	plugins, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	plugins["demo"] = runJobPlugin(t)
	o.Plugins = func(context.Context) (map[string]*provision.Plugin, error) { return plugins, nil }
	te.Serve(o, true)
	link, err := hubctl.EnsureLink(te.Ctx, te.State, authority.HostNode(h.ID))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	scripts := t.TempDir()
	if err := os.WriteFile(filepath.Join(scripts, "demo-job"), []byte("#!/bin/sh\necho one\necho two\necho three\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := &hostd.Identity{ID: strings.TrimPrefix(authority.HostNode(h.ID), "host."), Name: "anvil"}
	d, err := hostd.New(hostd.Options{Layout: hostd.SingleLayout(dir), Scripts: scripts, Version: "test", Log: te.Log, Identity: id, Credential: link.Credential,
		Dial: te.Dial, Ansible: &fakeansible.Ansible{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(te.Ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	client := te.Client(testenv.AdminToken)
	te.Eventually("anvil is online", func() bool {
		return testenv.Sees(client, authority.HostNode(h.ID)) && testenv.Sees(client, "rookery.hosts")
	})
	if _, err := (profiles.Store{P: te.State}).Put(te.Ctx, h, 0, provision.Profile{Type: provision.TypeWorkstation,
		Features: []provision.FeatureUse{{Feature: "demo/job"}}, Settings: map[string]any{}}, "test"); err != nil {
		t.Fatal(err)
	}
	ht := sval.New(client.Session().PeerFacet("rookery.hosts"))
	j, err := client.Call(te.Ctx, "rookery.hosts", "Actions.apply", ht.MustStruct("ApplyRequest", map[string]any{
		"host": value.UUID(h.ID), "check": false, "tags": []any{}}))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := ht.Fields("JobRef", j)
	if err != nil {
		t.Fatal(err)
	}
	jobID := ref["id"].(value.UUID)
	te.Eventually("the apply ends", func() bool {
		job, err := te.State.Jobs().Get(te.Ctx, jobID)
		return err == nil && job.State.Done()
	})
	if job, _ := te.State.Jobs().Get(te.Ctx, jobID); job.State != rk.JobSucceeded {
		t.Fatalf("the apply: %s %+v", job.State, job.Failure)
	}
	te.Eventually("anvil publishes demo/job", func() bool { return testenv.Sees(client, hostd.FeatureFacet(authority.HostNode(h.ID), "demo/job")) })

	env := &Env{Version: "test", Hub: connector(func(context.Context) (*node.Node, error) { return te.Client(testenv.AdminToken), nil })}
	code, out, errOut := run(t, env, "run", "anvil", "demo/job.run")
	if code != 1 {
		t.Fatalf("follow: exit %d, %s %s", code, out, errOut)
	}
	for _, line := range []string{"one", "two", "three"} {
		if !strings.Contains(out, line) {
			t.Fatalf("the output has no %q:\n%s", line, out)
		}
	}
	code, out, errOut = run(t, env, "run", "anvil", "demo/job.run", "--detach")
	if code != 0 || !strings.Contains(out, "job ") {
		t.Fatalf("detach: exit %d, %q %s", code, out, errOut)
	}
}

// TestRunOfflineAction checks that an offline host still queues a job
// action, and that an action which is not a job keeps the offline error.
func TestRunOfflineAction(t *testing.T) {
	te, e := hubEnv(t, testenv.AdminToken)
	h, err := te.State.Hosts().GetByName(te.Ctx, "anvil")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (profiles.Store{P: te.State}).Put(te.Ctx, h, 0, provision.Profile{Type: provision.TypeWorkstation,
		Features: []provision.FeatureUse{{Feature: "host/storage"}}, Settings: map[string]any{}}, "test"); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := run(t, e, "run", "anvil", "host/storage.storage")
	if code != 1 || !strings.Contains(errOut, "offline") {
		t.Fatalf("a non-job action on an offline host: %d %s", code, errOut)
	}
	code, out, errOut := run(t, e, "run", "anvil", "host/storage.cleanup", "targets=false", "--detach")
	if code != 0 || !strings.Contains(out, "job ") {
		t.Fatalf("a job action on an offline host: %d %q %s", code, out, errOut)
	}
}
