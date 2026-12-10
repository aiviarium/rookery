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

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

const theSecret = "hunter2-made-up"

// thing is a draft of a nest with demo/thing, whose token is a declared
// secret, set apart from its config.
func thing(t *sval.Types, fail bool) value.Struct {
	cfg := map[string]any{"fail": fail}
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
	forge := w.host(t, "forge", rk.HostNest)
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))
	pt := sval.New(w.ada.Session().PeerFacet("rookery.profiles"))
	s := profiles.Store{P: w.p}

	put := func(base uint64, fail bool) (any, error) {
		return w.call(w.ada, "rookery.profiles", "Profiles.put", func(t *sval.Types) any {
			return t.MustStruct("PutProfile", map[string]any{"host": value.UUID(forge.ID), "base": base, "profile": thing(t, fail)})
		})
	}
	secret := func(method, name, val string) (any, error) {
		return w.call(w.ada, "rookery.profiles", method, func(t *sval.Types) any {
			ref := t.MustStruct("SecretRef", map[string]any{"host": value.UUID(forge.ID), "feature": "demo/thing", "name": name})
			if method == "Profiles.setSecret" {
				return t.MustStruct("SetSecret", map[string]any{"ref": ref, "value": val})
			}
			return ref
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
	unsealed := func() map[string]string {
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
		return full.Features[0].SecretValues
	}

	// A write stores the profile without the value; set_secret keeps it.
	if _, err := put(0, false); err != nil {
		t.Fatal(err)
	}
	if cfg, sec := get(); cfg["token"] != nil || len(sec) != 0 {
		t.Fatalf("before setting: %v %v", cfg, sec)
	}
	if _, err := secret("Profiles.setSecret", "token", theSecret); err != nil {
		t.Fatal(err)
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
	if _, sec := seen(rv); len(sec) != 1 {
		t.Fatalf("a revision: %v", sec)
	}
	if got := unsealed(); got["token"] != theSecret {
		t.Fatalf("the sealed value: %q", got)
	}

	// A name the feature does not declare is invalid; a feature the profile
	// does not list is a failed precondition.
	if _, err := secret("Profiles.setSecret", "other", "x"); session.Code(err) != status.InvalidArgument {
		t.Fatalf("an undeclared name: %v", err)
	}
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.setSecret", func(t *sval.Types) any {
		ref := t.MustStruct("SecretRef", map[string]any{"host": value.UUID(forge.ID), "feature": "backup/restic", "name": "password"})
		return t.MustStruct("SetSecret", map[string]any{"ref": ref, "value": "x"})
	}); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("a feature the profile does not list: %v", err)
	}

	// Apply carries it to the host's tasks, and to nothing a person reads.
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
	if runs[len(runs)-1]["rookery_demo_token"] != theSecret {
		t.Fatalf("the tasks were not given the secret: %v", runs[len(runs)-1])
	}
	fs, _ := runs[len(runs)-1]["rookery_features"].([]any)
	if len(fs) != 1 || len(fs[0].(map[string]any)["secrets"].([]any)) != 1 {
		t.Fatalf("the feature's declarations: %v", fs)
	}
	if st, err := w.call(w.ada, hosts.NodeID(forge.ID), "Host.status", nil); err != nil || strings.Contains(fmt.Sprintf("%#v", st), theSecret) {
		t.Fatalf("the host's status: %v %v", st, err)
	}

	// Clear_secret forgets it, and the next apply removes the host's file.
	if _, err := secret("Profiles.clearSecret", "token", ""); err != nil {
		t.Fatal(err)
	}
	if cfg, sec := get(); cfg["token"] != nil || len(sec) != 0 {
		t.Fatalf("after clearing: %v %v", cfg, sec)
	}
	if got := unsealed(); len(got) != 0 {
		t.Fatalf("cleared: %q", got)
	}

	// A profile write takes no secret value: one sent in config is an
	// unknown field, as any other would be.
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.put", func(t *sval.Types) any {
		use := t.MustStruct("FeatureUse", map[string]any{"feature": "demo/thing", "config": sval.ValuesOut(t, map[string]any{"token": theSecret})})
		d := t.MustStruct("ProfileDraft", map[string]any{"type": t.Enum("HostType.nest"), "features": []any{use}, "settings": map[string]any{}})
		return t.MustStruct("PutProfile", map[string]any{"host": value.UUID(forge.ID), "base": uint64(1), "profile": d})
	}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a secret in a write's config: %v", err)
	}

	// Dropping the feature forgets its secret.
	if _, err := secret("Profiles.setSecret", "token", theSecret); err != nil {
		t.Fatal(err)
	}
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.put", func(t *sval.Types) any {
		d := t.MustStruct("ProfileDraft", map[string]any{"type": t.Enum("HostType.nest"), "features": []any{}, "settings": map[string]any{}})
		return t.MustStruct("PutProfile", map[string]any{"host": value.UUID(forge.ID), "base": uint64(1), "profile": d})
	}); err != nil {
		t.Fatal(err)
	}
	if names, err := s.SecretNames(w.e.Ctx, forge, "demo/thing"); err != nil || len(names) != 0 {
		t.Fatalf("the dropped feature's secret is still there: %v %v", names, err)
	}
}
