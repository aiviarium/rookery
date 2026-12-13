package profiles_test

import (
	"slices"
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// A form reads and replaces only the selected features (rookery.applying.profiles.edit_features).
func TestSaveFeatures(t *testing.T) {
	e := testenv.New(t)
	st := storetest.New(t)
	h, err := st.Hosts().Create(e.Ctx, rk.Host{Name: "studio", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	var who testenv.Actor
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Local: true})
	f, err := profiles.BuildConfig(e.Ctx, facet.Deps{State: st, Plugins: plugins(t), Caller: who.Get})
	if err != nil || f == nil {
		t.Fatalf("no facet: %v", err)
	}
	c := e.Direct(f)
	ty := testenv.Types(c, profiles.ConfigName)
	id := value.UUID(h.ID)
	store := profiles.Store{P: st}
	initial := provision.Profile{Type: string(h.Type), Settings: map[string]any{"timezone": "Etc/UTC"}, Features: []provision.FeatureUse{
		{Feature: "demo/thing", Config: map[string]any{"fail": false}},
		{Feature: "demo/other"},
	}}
	if _, err := store.Put(e.Ctx, h, 0, initial, testenv.AdminPrincipal); err != nil {
		t.Fatal(err)
	}
	read := func(rev uint64) (string, map[string]any) {
		t.Helper()
		out, err := c.Call(e.Ctx, profiles.ConfigName, "FeatureConfig.getFeatures", id)
		if err != nil {
			t.Fatal(err)
		}
		state, err := ty.Fields("FeaturesState", out)
		if err != nil || state["type"] != string(h.Type) || state["revision"] != rev {
			t.Fatalf("expected profile at revision %d: %v (%v)", rev, state, err)
		}
		values, err := ty.Fields("FeatureSelection", state["features"])
		if err != nil {
			t.Fatal(err)
		}
		return state["catalogue"].(string), values
	}
	save := func(rev uint64, cat string, fields map[string]any) (any, error) {
		change := map[string]any{"host": id, "base": rev, "catalogue": cat}
		if fields != nil {
			change["features"] = ty.MustStruct("FeatureSelection", fields)
		}
		return c.Call(e.Ctx, profiles.ConfigName, "FeatureConfig.saveFeatures", ty.MustStruct("FeaturesChange", change))
	}
	cat, values := read(1)
	cfg, err := ty.Fields("DemoThingConfig", values["demoThing"])
	if err != nil || cfg["fail"] != false || values["demoOther"] == nil || len(values) != 2 || cat == "" {
		t.Fatalf("missing current feature selection: %v (%v)", values, err)
	}
	if _, err := save(1, "obsolete", nil); session.Code(err) != status.Aborted {
		t.Fatalf("stale catalogue: %v", err)
	}
	values["demoThing"] = ty.MustStruct("DemoThingConfig", map[string]any{"fail": true})
	if rev, err := save(1, cat, values); err != nil || rev != uint64(2) {
		t.Fatalf("save answered %v (%v)", rev, err)
	}
	cur, err := store.Current(e.Ctx, h)
	if err != nil || !slices.Equal(cur.Profile.FeatureIDs(), initial.FeatureIDs()) || cur.Profile.Features[0].Config["fail"] != true || cur.Profile.Settings["timezone"] != "Etc/UTC" {
		t.Fatalf("profile after edit: %+v (%v)", cur, err)
	}
	if _, err := save(1, cat, nil); session.Code(err) != status.Aborted {
		t.Fatalf("stale revision: %v", err)
	}
	who.Set(rk.Actor{Principal: "user:visitor@login.example.test"})
	if _, err := save(2, cat, nil); session.Code(err) != status.PermissionDenied {
		t.Fatalf("edit without manage: %v", err)
	}
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Local: true})
	if _, err := save(2, cat, nil); err != nil {
		t.Fatal(err)
	}
	if _, got := read(3); len(got) != 0 {
		t.Fatalf("remaining selections: %v", got)
	}
	if _, err := save(3, cat, map[string]any{"demoThing": ty.MustStruct("DemoThingConfig", nil)}); err != nil {
		t.Fatal(err)
	}
	if _, got := read(4); len(got) != 1 || got["demoThing"] == nil {
		t.Fatalf("default feature lost: %v", got)
	}
}

func TestCheckInitialProfile(t *testing.T) {
	e := testenv.New(t)
	f, err := profiles.BuildConfig(e.Ctx, facet.Deps{State: storetest.New(t), Plugins: plugins(t)})
	if err != nil || f == nil {
		t.Fatalf("no facet: %v", err)
	}
	c := e.Direct(f)
	ty := testenv.Types(c, profiles.ConfigName)
	features := ty.MustStruct("NestFeatureSelection", map[string]any{"demoThing": ty.MustStruct("DemoThingConfig", map[string]any{"fail": false})})
	cfg := ty.MustUnion("InitialProfile", "nest", ty.MustStruct("NestProfile", map[string]any{"features": features}))
	if _, err := c.Call(e.Ctx, profiles.ConfigName, "FeatureConfig.check", cfg); err != nil {
		t.Fatal(err)
	}
}
