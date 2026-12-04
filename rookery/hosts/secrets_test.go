package hosts_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/serve"
)

const theSecret = "hunter2-made-up"

// thing is a draft of a nest with demo/thing, whose token is a secret.
// token nil leaves it out of the config.
func thing(t *sval.Types, token *string, fail bool) value.Struct {
	cfg := map[string]any{"fail": fail}
	if token != nil {
		cfg["token"] = *token
	}
	use := t.MustStruct("FeatureUse", map[string]any{"feature": "demo/thing", "config": sval.ValuesOut(t, cfg)})
	return t.MustStruct("ProfileDraft", map[string]any{"type": t.Enum("HostType.nest"), "features": []any{use}, "settings": map[string]any{}})
}

func TestFeatureSecrets(t *testing.T) {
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
	forge := w.host(t, "forge", api.HostNest)
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))
	pt := sval.New(w.ada.Session().PeerFacet("rookery.profiles"))
	s := profiles.Store{P: w.p}
	str := func(v string) *string { return &v }

	put := func(base uint64, token *string, fail bool) (any, error) {
		return w.call(w.ada, "rookery.profiles", "Profiles.put", func(t *sval.Types) any {
			return t.MustStruct("PutProfile", map[string]any{"host": value.UUID(forge.ID), "base": base, "profile": thing(t, token, fail)})
		})
	}
	// seen is what a read of the profile shows of the feature: its config and
	// the names of the secrets that have a value. Whatever a read returns,
	// the value is nowhere in it.
	seen := func(v any) (map[string]any, []any) {
		t.Helper()
		if strings.Contains(fmt.Sprintf("%v %#v", v, v), theSecret) {
			t.Fatalf("a read of the profile holds the secret: %v", v)
		}
		p, err := pt.Fields("Profile", v)
		if err != nil {
			t.Fatal(err)
		}
		fs := sval.List(p, "features")
		if len(fs) != 1 {
			t.Fatalf("features: %v", fs)
		}
		u, _ := sval.ToPlain(pt.Facet(), schema.Named(sval.TypeOf(pt.Facet(), "FeatureUse").ID), fs[0]).(map[string]any)
		cfg, _ := u["config"].(map[string]any)
		secrets, _ := u["secrets"].([]any)
		return cfg, secrets
	}
	get := func() (map[string]any, []any) {
		v, err := w.call(w.ada, "rookery.profiles", "Profiles.get", func(*sval.Types) any { return value.UUID(forge.ID) })
		if err != nil {
			t.Fatal(err)
		}
		return seen(v)
	}
	unsealed := func() string {
		cur, err := s.Current(w.e.Ctx, forge)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(fmt.Sprintf("%#v", cur), theSecret) {
			t.Fatalf("the stored profile holds the secret: %#v", cur)
		}
		full, err := s.Unseal(w.e.Ctx, forge, cur.Profile)
		if err != nil {
			t.Fatal(err)
		}
		tok, _ := full.Features[0].Config["token"].(string)
		return tok
	}

	// A write sets it: the write's answer and every read carry only its name.
	out, err := put(0, str(theSecret), false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, sec := seen(out); cfg["token"] != nil || len(sec) != 1 || sec[0] != "token" {
		t.Fatalf("the write's answer: %v %v", cfg, sec)
	}
	if cfg, sec := get(); cfg["token"] != nil || len(sec) != 1 || sec[0] != "token" {
		t.Fatalf("get: %v %v", cfg, sec)
	}
	rv, err := w.call(w.ada, "rookery.profiles", "Profiles.getRevision", func(t *sval.Types) any {
		return t.MustStruct("ProfileAt", map[string]any{"host": value.UUID(forge.ID), "revision": uint64(1)})
	})
	if err != nil {
		t.Fatal(err)
	}
	seen(rv)
	if got := unsealed(); got != theSecret {
		t.Fatalf("the sealed value: %q", got)
	}

	// A write that leaves it out keeps it, and a check of one that does
	// sees a profile that has it, though it never saw the value.
	if _, err := put(1, nil, false); err != nil {
		t.Fatal(err)
	}
	if cfg, sec := get(); cfg["token"] != nil || len(sec) != 1 {
		t.Fatalf("after a write that left it out: %v %v", cfg, sec)
	}
	if got := unsealed(); got != theSecret {
		t.Fatalf("kept: %q", got)
	}
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.check", func(t *sval.Types) any {
		return t.MustStruct("CheckProfile", map[string]any{"host": value.UUID(forge.ID), "profile": thing(t, nil, false)})
	}); err != nil {
		t.Fatal(err)
	}

	// Apply carries it to the host's tasks, and to nothing a person reads.
	v, err := w.call(w.ada, hosts.Name, "Actions.apply", func(t *sval.Types) any {
		return t.MustStruct("ApplyRequest", map[string]any{"host": value.UUID(forge.ID), "check": false, "tags": []any{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	j := w.waitJob(t, jobID(t, ht, v))
	if j.State != api.JobSucceeded {
		t.Fatalf("the apply: %s %+v", j.State, j.Failure)
	}
	if strings.Contains(fmt.Sprintf("%#v", j), theSecret) {
		t.Fatalf("the job holds the secret: %#v", j)
	}
	logs, _ := w.p.Jobs().Log(w.e.Ctx, j.ID, 0, 0)
	for _, l := range logs {
		if strings.Contains(l.Text, theSecret) {
			t.Fatalf("the job's log holds the secret: %s", l.Text)
		}
	}
	runs := w.fake.Vars()
	if len(runs) == 0 {
		t.Fatal("no run")
	}
	fs, _ := runs[len(runs)-1]["rookery_features"].([]any)
	var vars map[string]any
	if len(fs) == 1 {
		vars, _ = fs[0].(map[string]any)["vars"].(map[string]any)
	}
	if vars["rookery_demo_token"] != theSecret {
		t.Fatalf("the tasks were not given the secret: %v", runs)
	}
	if st, err := w.call(w.ada, hosts.NodeID(forge.ID), "Host.status", nil); err != nil || strings.Contains(fmt.Sprintf("%#v", st), theSecret) {
		t.Fatalf("the host's status: %v %v", st, err)
	}

	// A write clears it by saying so; a profile without the feature forgets it.
	cur, _ := s.Current(w.e.Ctx, forge)
	if _, err := put(cur.Revision, str(""), false); err != nil {
		t.Fatal(err)
	}
	if cfg, sec := get(); cfg["token"] != nil || len(sec) != 0 {
		t.Fatalf("after clearing: %v %v", cfg, sec)
	}
	if got := unsealed(); got != "" {
		t.Fatalf("cleared: %q", got)
	}

	// Setting a non-secret field to a value that is not text is refused.
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.put", func(t *sval.Types) any {
		use := t.MustStruct("FeatureUse", map[string]any{"feature": "demo/thing", "config": sval.ValuesOut(t, map[string]any{"token": true})})
		d := t.MustStruct("ProfileDraft", map[string]any{"type": t.Enum("HostType.nest"), "features": []any{use}, "settings": map[string]any{}})
		return t.MustStruct("PutProfile", map[string]any{"host": value.UUID(forge.ID), "base": uint64(0), "profile": d})
	}); session.Code(err) != status.InvalidArgument && session.Code(err) != status.Aborted {
		t.Fatalf("a secret that is not text: %v", err)
	}
}
