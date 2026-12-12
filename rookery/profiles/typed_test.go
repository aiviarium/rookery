package profiles_test

import (
	"context"
	"slices"
	"testing"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// plugins are the built-in plugins and demo, whose feature thing has the
// config {fail: bool}.
func plugins(t *testing.T) func(context.Context) (map[string]*provision.Plugin, error) {
	t.Helper()
	demo, err := fakeansible.Demo()
	if err != nil {
		t.Fatal(err)
	}
	all, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	all["demo"] = demo
	return func(context.Context) (map[string]*provision.Plugin, error) { return all, nil }
}

// The schema of rookery.featureconfig holds the config of each feature as a
// variant of the union FeatureConfig, typed as the feature's own Config; its
// version follows its content.
func TestTheSchemaHoldsEachFeaturesConfig(t *testing.T) {
	cat, _, err := facet.Deps{Plugins: plugins(t)}.Catalogue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	def, variants, err := profiles.Definition(cat)
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, ft := range cat.Features {
		if ft.Facet != nil && plugindef.ConfigType(ft.Facet) != nil {
			want++
		}
	}
	if len(variants) != want || want < 3 {
		t.Fatalf("%d of %d features with a Config are variants", len(variants), want)
	}
	if variants["demoThing"] != "demo/thing" || variants["demoOther"] != "demo/other" {
		t.Fatalf("variants = %v", variants)
	}
	probe := def.Clone()
	probe.ID = schema.FirstFreeFacetID
	if err := probe.Validate(); err != nil {
		t.Fatalf("the typed definition is not a facet: %v", err)
	}
	again, _, err := profiles.Definition(cat)
	if err != nil || profiles.Content(again) != profiles.Content(def) || profiles.Content(def) == "" {
		t.Fatalf("the same plugins give content %q, then %q (%v)", profiles.Content(def), profiles.Content(again), err)
	}
	if def.Version != "1.0.0" {
		t.Fatalf("the version is %s, not a first major", def.Version)
	}
	fewer := cat
	fewer.Features = slices.DeleteFunc(slices.Clone(cat.Features), func(ft provision.Feature) bool { return ft.Plugin == "demo" })
	if other, _, err := profiles.Definition(fewer); err != nil || profiles.Content(other) == profiles.Content(def) {
		t.Fatalf("a catalogue without demo's features keeps content %s (%v)", profiles.Content(def), err)
	}
	union := sval.TypeOf(def, "FeatureConfig")
	var fail bool
	for _, v := range union.Fields {
		if v.Name != "demoThing" {
			continue
		}
		for _, f := range sval.TypeOf(def, "DemoThingConfig").Fields {
			fail = fail || f.Name == "fail" && f.Optional()
		}
	}
	if !fail {
		t.Fatalf("demo/thing's variant is not typed as its Config: %+v", union.Fields)
	}
}

// A host profile binds its id both to the edit and to the return link
// (rookery.clients.views.profile_feature).
func TestConfigureFeatureView(t *testing.T) {
	cat, _, err := facet.Deps{Plugins: plugins(t)}.Catalogue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	def, _, err := profiles.Definition(cat)
	if err != nil {
		t.Fatal(err)
	}
	v, err := viewsiface.Decode(viewsiface.Authored(def.Annotations)["configure"])
	if err != nil {
		t.Fatal(err)
	}
	if v.Input != sval.TypeOf(def, "HostId").ID || len(v.Body) != 1 || v.Body[0].Tag != viewsiface.ElementForm {
		t.Fatal("expected a feature form for a host")
	}
	form := v.Body[0].Form
	method, _ := def.Method(form.Call.Method)
	if method == nil || method.Name != "set" || len(form.Call.Set) != 1 || !slices.Equal(form.Call.Set[0].To, []uint64{0}) || form.Call.Set[0].From.Tag != viewsiface.SourceInput {
		t.Fatal("configure must supply the host to set")
	}
	if len(form.Fields) != 2 || !slices.Equal(form.Fields[0].Path, []uint64{2}) || !slices.Equal(form.Fields[1].Path, []uint64{1}) {
		t.Fatal("ask only for the feature config and base revision")
	}
	next := form.Then
	if next == nil || next.Facet == nil || next.Facet.Value.Text != profiles.Name || next.View != "profile" || next.Input == nil || len(next.Input.Set) != 1 || next.Input.Set[0].From.Tag != viewsiface.SourceInput {
		t.Fatal("configure must return to the profile")
	}
	if len(viewsiface.Served(def, v, func(*schema.Method) bool { return false }).Body) > 0 {
		t.Fatal("form offered without permission to set")
	}
}

// FeatureConfig.set takes a feature's config as its own type, stores it as a
// profile value, and replaces it the next time.
func TestSetFeatureStoresTheTypedConfig(t *testing.T) {
	e := testenv.New(t)
	st := storetest.New(t)
	h, err := st.Hosts().Create(e.Ctx, rk.Host{Name: "forge", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	var who testenv.Actor
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Local: true})
	d := facet.Deps{State: st, Plugins: plugins(t), Caller: who.Get}
	f, err := profiles.BuildConfig(e.Ctx, d)
	if err != nil || f == nil {
		t.Fatalf("no facet: %v", err)
	}
	c := e.Direct(f)
	ty := testenv.Types(c, profiles.ConfigName)
	set := func(fail bool) (any, error) {
		cfg := ty.MustUnion("FeatureConfig", "demoThing", ty.MustStruct("DemoThingConfig", map[string]any{"fail": fail}))
		return c.Call(e.Ctx, profiles.ConfigName, "FeatureConfig.set", ty.MustStruct("SetFeature", map[string]any{"host": value.UUID(h.ID), "config": cfg}))
	}
	if rev, err := set(true); err != nil || rev != uint64(1) {
		t.Fatalf("the first set is revision %v (%v)", rev, err)
	}
	if rev, err := set(false); err != nil || rev != uint64(2) {
		t.Fatalf("the second set is revision %v (%v)", rev, err)
	}
	r, err := profiles.Store{P: st}.Current(e.Ctx, h)
	if err != nil || len(r.Profile.Features) != 1 || r.Profile.Features[0].Feature != "demo/thing" || r.Profile.Features[0].Config["fail"] != false {
		t.Fatalf("a second set replaces the feature's config: %+v (%v)", r.Profile, err)
	}
	// Omit the field entirely after setting it. The plugin supplies false.
	empty := ty.MustUnion("FeatureConfig", "demoThing", ty.MustStruct("DemoThingConfig", nil))
	in := ty.MustStruct("SetFeature", map[string]any{"host": value.UUID(h.ID), "config": empty})
	if rev, err := c.Call(e.Ctx, profiles.ConfigName, "FeatureConfig.set", in); err != nil || rev != uint64(3) {
		t.Fatalf("omitting a defaulted field gave revision %v (%v)", rev, err)
	}
}
