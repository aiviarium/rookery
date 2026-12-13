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

// The catalogue picker edits a single field and stores only overrides
// (rookery.applying.profiles.package_sets).
func TestPackageSets(t *testing.T) {
	e := testenv.New(t)
	st := storetest.New(t)
	h, err := st.Hosts().Create(e.Ctx, rk.Host{Name: "studio", Type: rk.HostWorkstation})
	if err != nil {
		t.Fatal(err)
	}
	var who testenv.Actor
	admin := rk.Actor{Principal: testenv.AdminPrincipal, Local: true}
	who.Set(admin)
	f, err := profiles.Build(facet.Deps{State: st, Plugins: plugins(t), Caller: who.Get})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	ty := testenv.Types(c, profiles.Name)
	id := value.UUID(h.ID)
	store := profiles.Store{P: st}
	initial := provision.Profile{Type: string(h.Type),
		Settings: map[string]any{"timezone": "Etc/UTC", "packages": []any{"apt:legacy-extra"}},
		Features: []provision.FeatureUse{
			{Feature: "workstation/desktop", Config: map[string]any{"geometry": "1440x900"}},
			{Feature: "workstation/applications"},
		},
	}
	if _, err := store.Put(e.Ctx, h, 0, initial, testenv.AdminPrincipal); err != nil {
		t.Fatal(err)
	}
	read := func(key string) map[string]any {
		t.Helper()
		out, err := c.Call(e.Ctx, profiles.Name, "Profiles.packageSets", id)
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range out.([]any) {
			set, err := ty.Fields("PackageSet", raw)
			if err != nil {
				t.Fatal(err)
			}
			if set["key"] == key {
				return set
			}
		}
		t.Fatalf("no selection for %s", key)
		return nil
	}
	save := func(set map[string]any, selected []any, extra map[string]any) error {
		t.Helper()
		change := map[string]any{"host": id, "base": set["revision"], "catalogue": set["catalogue"], "key": set["key"]}
		if selected != nil {
			change["selected"] = selected
		}
		for k, v := range extra {
			change[k] = v
		}
		_, err := c.Call(e.Ctx, profiles.Name, "Profiles.savePackages", ty.MustStruct("PackageChange", change))
		return err
	}
	choice := func(set map[string]any, id string) map[string]any {
		t.Helper()
		for _, raw := range set["available"].([]any) {
			v, err := ty.Fields("PackageChoice", raw)
			if err != nil {
				t.Fatal(err)
			}
			if v["id"] == id {
				return v
			}
		}
		return nil
	}
	const role, feature = "role/packages", "workstation/applications/packages"
	const recipe = "recipe:workstation/playwright"
	host := read(role)
	if host["label"] != "Host" || host["apt"] != true || host["npm"] != true || host["pipx"] != true ||
		choice(host, recipe) != nil || choice(host, "apt:legacy-extra") == nil || !slices.Equal(host["selected"].([]any), []any{"apt:legacy-extra"}) {
		t.Fatalf("wrong host package sources or migrated selection %v", host["selected"])
	}
	who.Set(rk.Actor{Principal: "user:visitor@login.example.test"})
	if err := save(host, []any{}, nil); session.Code(err) != status.PermissionDenied {
		t.Fatalf("edit without manage: %v", err)
	}
	who.Set(admin)
	if err := save(host, []any{}, map[string]any{"catalogue": "obsolete"}); session.Code(err) != status.Aborted {
		t.Fatalf("stale catalogue: %v", err)
	}
	for field, name := range map[string]string{"selected": "apt:unlisted", "apt": "--invalid", "npm": "@example/tool@1", "pipx": "https://example.test/script"} {
		if err := save(host, []any{}, map[string]any{field: []any{name}}); session.Code(err) != status.InvalidArgument {
			t.Fatalf("invalid %s %q: %v", field, name, err)
		}
	}
	if err := save(host, nil, map[string]any{"apt": []any{"studio-cli"}, "npm": []any{"@example/tool"}, "pipx": []any{"tiny-tool"}}); err != nil {
		t.Fatal(err)
	}
	if err := save(host, []any{}, nil); session.Code(err) != status.Aborted {
		t.Fatalf("stale revision: %v", err)
	}
	host = read(role)
	want := []any{"apt:legacy-extra", "apt:studio-cli", "npm:@example/tool", "pipx:tiny-tool"}
	if !slices.Equal(host["selected"].([]any), want) || choice(host, "npm:@example/tool") == nil {
		t.Fatalf("reopened host packages %v", host["selected"])
	}
	if err := save(host, want[1:], nil); err != nil {
		t.Fatal(err)
	}
	apps := read(feature)
	defaults := apps["selected"].([]any)
	if apps["label"] != "Applications" || choice(apps, recipe)["defaultOn"] != true || !slices.Contains(defaults, any(recipe)) {
		t.Fatalf("missing default recipe in %v", defaults)
	}
	if err := save(apps, []any{}, nil); err != nil {
		t.Fatal(err)
	}
	apps = read(feature)
	if len(apps["selected"].([]any)) != 0 {
		t.Fatal("explicitly empty selection did not clear the defaults")
	}
	next := slices.DeleteFunc(slices.Clone(defaults), func(x any) bool { return x == recipe })
	if err := save(apps, next, map[string]any{"apt": []any{"studio-art"}}); err != nil {
		t.Fatal(err)
	}
	cur, err := store.Current(e.Ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	delta := cur.Profile.Features[1].Config["packages"].(map[string]any)
	if !slices.Equal(delta["add"].([]any), []any{"apt:studio-art"}) || !slices.Equal(delta["remove"].([]any), []any{recipe}) {
		t.Fatalf("expected only the changes, got %v", delta)
	}
	apps = read(feature)
	if !slices.Equal(apps["selected"].([]any), append(next, "apt:studio-art")) {
		t.Fatalf("wrong selection %v", apps["selected"])
	}
	if err := save(apps, defaults, nil); err != nil {
		t.Fatal(err)
	}
	cur, err = store.Current(e.Ctx, h)
	if err != nil || cur.Profile.Features[1].Config["packages"] != nil || cur.Profile.Settings["timezone"] != "Etc/UTC" ||
		cur.Profile.Features[0].Config["geometry"] != "1440x900" || !slices.Equal(read(role)["selected"].([]any), want[1:]) {
		t.Fatalf("profile after restoring defaults: %+v (%v)", cur.Profile, err)
	}
}
