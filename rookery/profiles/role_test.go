package profiles_test

import (
	"context"
	"slices"
	"testing"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"
	v "github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// The view edits overrides for the host and revision just read
// (rookery.clients.views.profile_role).
func TestRoleView(t *testing.T) {
	cat, _, err := facet.Deps{Plugins: plugins(t)}.Catalogue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	def, _, err := profiles.Definition(cat)
	if err != nil {
		t.Fatal(err)
	}
	view, err := v.Decode(v.Authored(def.Annotations)["role"])
	if err != nil {
		t.Fatal(err)
	}
	read := view.Body[0].Show
	get, _ := def.Method(read.Call.Method)
	if view.Input != sval.TypeOf(def, "HostId").ID || get.Name != "getRole" || read.Call.Set[0].From.Tag != v.SourceInput {
		t.Fatal("expected to read the host's current role settings")
	}
	form := read.Display.Each[0].Form
	save, _ := def.Method(form.Call.Method)
	set := form.Call.Set
	if save.Name != "saveRole" || len(set) != 2 || !slices.Equal(set[0].To, []uint64{0}) || set[0].From.Tag != v.SourceInput ||
		!slices.Equal(set[1].To, []uint64{1}) || set[1].From.Tag != v.SourceItem || !slices.Equal(set[1].From.Item, []uint64{1}) {
		t.Fatal("save must bind the host and revision")
	}
	fields := sval.TypeOf(def, "Settings").Fields
	if len(form.Fields) != len(fields) || len(form.Initial) != len(fields) {
		t.Fatal("expected the settings from the catalogue")
	}
	for i, fd := range fields {
		path := []uint64{2, fd.Tag}
		field := form.Fields[i]
		start := form.Initial[i]
		if fd.Flags&schema.FieldOptional == 0 || !slices.Equal(field.Path, path) || !slices.Equal(start.To, path) ||
			start.From.Tag != v.SourceItem || !slices.Equal(start.From.Item, path) {
			t.Errorf("%s must be an optional override with its current value", fd.Name)
		}
		switch fd.Name {
		case "agent":
			if field.When == nil || len(field.When.Any) != 1 || field.When.Any[0].Compare.Value.Text != "workstation" {
				t.Fatal("agent must be offered only on workstations")
			}
		case "zram":
			if field.When != nil || len(field.Choices) != 3 {
				t.Fatal("compressed swap needs all three choices on every host")
			}
		}
	}
	if form.Then == nil || form.Then.View != "profile" || form.Then.Input.Set[0].From.Tag != v.SourceInput {
		t.Fatal("save must return to the same host's profile")
	}
}

// A typed change replaces only the role settings in a profile
// (rookery.applying.profiles.typed_role).
func TestSaveRole(t *testing.T) {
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
	read := func(rev uint64) map[string]any {
		t.Helper()
		out, err := c.Call(e.Ctx, profiles.ConfigName, "FeatureConfig.getRole", id)
		if err != nil {
			t.Fatal(err)
		}
		state, err := ty.Fields("RoleState", out)
		if err != nil || state["type"] != string(h.Type) || state["revision"] != rev {
			t.Fatalf("expected a %s profile at revision %d: %v (%v)", h.Type, rev, state, err)
		}
		settings, err := ty.Fields("Settings", state["settings"])
		if err != nil {
			t.Fatal(err)
		}
		return settings
	}
	save := func(base uint64, overrides map[string]any) (any, error) {
		change := map[string]any{"host": id, "base": base}
		if overrides != nil {
			change["settings"] = ty.MustStruct("Settings", overrides)
		}
		return c.Call(e.Ctx, profiles.ConfigName, "FeatureConfig.saveRole", ty.MustStruct("RoleChange", change))
	}
	if defaults := read(0); len(defaults) != 0 {
		t.Fatalf("unexpected overrides on a new profile: %v", defaults)
	}
	cfg := ty.MustUnion("FeatureConfig", "demoThing", ty.MustStruct("DemoThingConfig", map[string]any{"fail": false}))
	if _, err := c.Call(e.Ctx, profiles.ConfigName, "FeatureConfig.set", ty.MustStruct("SetFeature", map[string]any{"host": id, "config": cfg})); err != nil {
		t.Fatal(err)
	}
	if rev, err := save(1, map[string]any{"timezone": "Etc/UTC", "securityUpdates": false}); err != nil || rev != uint64(2) {
		t.Fatalf("save answered %v (%v)", rev, err)
	}
	if _, err := save(1, nil); session.Code(err) != status.Aborted {
		t.Fatalf("stale revision: %v", err)
	}
	if _, err := save(2, map[string]any{"agent": "builder"}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("workstation overrides on a nest: %v", err)
	}
	who.Set(rk.Actor{Principal: "user:visitor@login.example.test"})
	if _, err := save(2, nil); session.Code(err) != status.PermissionDenied {
		t.Fatalf("change without manage: %v", err)
	}
	if got := read(2); len(got) != 2 || got["timezone"] != "Etc/UTC" || got["securityUpdates"] != false {
		t.Fatalf("stored overrides: %v", got)
	}
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Local: true})
	if _, err := save(2, nil); err != nil {
		t.Fatal(err)
	}
	if got := read(3); len(got) != 0 {
		t.Fatalf("reset kept overrides: %v", got)
	}
	cur, err := profiles.Store{P: st}.Current(e.Ctx, h)
	if err != nil || len(cur.Profile.Features) != 1 || cur.Profile.Features[0].Feature != "demo/thing" || cur.Profile.Features[0].Config["fail"] != false {
		t.Fatalf("role edits changed the feature config: %v (%v)", cur.Profile.Features, err)
	}
}
