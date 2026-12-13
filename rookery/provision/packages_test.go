package provision_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

func pkgIDs(ps []provision.Package) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

// TestPackageSelection: a feature's packages field is its defaults plus
// what the profile adds minus what it removes, in that order; a recipe
// carries the tasks files of its catalogue entry; and every applied
// feature's ids are in rookery_all_package_ids.
func TestPackageSelection(t *testing.T) {
	p := provision.Profile{Type: "workstation", Features: []provision.FeatureUse{{Feature: "workstation/applications",
		Config: map[string]any{"packages": map[string]any{
			"add":    []any{"apt:krita"},
			"remove": []any{"apt:gimp", "recipe:workstation/firefox"},
		}}}}}
	b, err := provision.Build(p, 1, builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	ids := pkgIDs(b.Features[0].Packages)
	if len(ids) == 0 || ids[0] != "apt:mousepad" {
		t.Fatalf("the selection starts with the defaults: %v", ids)
	}
	if slices.Contains(ids, "apt:gimp") || slices.Contains(ids, "recipe:workstation/firefox") {
		t.Errorf("a removed package is in the selection: %v", ids)
	}
	if !slices.Contains(ids, "apt:krita") || ids[len(ids)-1] != "apt:krita" {
		t.Errorf("an added package comes after the defaults: %v", ids)
	}
	var playwright *provision.Package
	for i := range b.Features[0].Packages {
		if b.Features[0].Packages[i].ID == "recipe:workstation/playwright" {
			playwright = &b.Features[0].Packages[i]
		}
	}
	if playwright == nil || playwright.Source != "recipe" || playwright.Name != "workstation/playwright" || playwright.Recipe != "tasks/recipes/playwright.yml" {
		t.Fatalf("the playwright recipe: %+v", playwright)
	}
	if got := b.Vars[provision.AllPackageIDsVar]; !slices.Contains(got.([]any), "apt:krita") {
		t.Errorf("%s: %v", provision.AllPackageIDsVar, got)
	}

	rf, err := provision.RoleFeatures(b.Features)
	if err != nil {
		t.Fatal(err)
	}
	app := rf[0].(map[string]any)
	if got := app["packages"].([]any); len(got) != len(ids) {
		t.Errorf("the role's packages: %v", got)
	}
	if got := app["fixed_packages"].([]any); len(got) != 0 {
		t.Errorf("applications has no fixed packages: %v", got)
	}
	vars := app["vars"].(map[string]any)
	if got := vars["rookery_workstation_packages"].([]any); len(got) != len(ids) {
		t.Errorf("the feature's tasks read the selection: %v", got)
	}
	// A feature whose packages are fixed keeps them apart.
	for _, x := range rf {
		m := x.(map[string]any)
		if m["id"] == "workstation/desktop" && len(m["fixed_packages"].([]any)) == 0 {
			t.Errorf("desktop's fixed packages: %v", m["fixed_packages"])
		}
	}
}

func TestHostExtrasProtectFeaturePackages(t *testing.T) {
	p := provision.Profile{Type: "workstation",
		Settings: map[string]any{"packages": map[string]any{
			"add":    []any{"apt:gimp", "apt:krita", "npm:pnpm"},
			"remove": []any{"apt:mousepad", "apt:krita"},
		}},
		Features: []provision.FeatureUse{{Feature: "workstation/applications",
			Config: map[string]any{"packages": map[string]any{"add": []any{}, "remove": []any{"apt:gimp"}}}}},
	}
	b, err := provision.Build(p, 2, builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	ids := b.Vars[provision.AllPackageIDsVar].([]any)
	if slices.Contains(pkgIDs(b.Features[0].Packages), "apt:gimp") ||
		!slices.Contains(ids, "apt:gimp") || !slices.Contains(ids, "npm:pnpm") ||
		!slices.Contains(ids, "apt:mousepad") || slices.Contains(ids, "apt:krita") {
		t.Fatalf("unexpected protection across selections: %v", ids)
	}
}

// TestPackageSelectionRefused: an id from a source that is no package
// source, or a recipe no catalogue has, is refused at apply, naming it.
func TestPackageSelectionRefused(t *testing.T) {
	for _, id := range []string{"snap:firefox", "recipe:other/firefox"} {
		p := provision.Profile{Type: "workstation", Features: []provision.FeatureUse{{Feature: "workstation/applications",
			Config: map[string]any{"packages": map[string]any{"add": []any{id}, "remove": []any{}}}}}}
		_, err := provision.Build(p, 1, builtin(t))
		if err == nil || !strings.Contains(err.Error(), id) || !errors.Is(err, rk.ErrInvalid) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// TestExtraPackagesMigrate: a stored role setting that was a list is what
// the profile adds, and an unknown source is refused.
func TestExtraPackagesMigrate(t *testing.T) {
	p := provision.Profile{Type: "workstation", Settings: map[string]any{"packages": []any{"apt:htop"}}}
	b, err := provision.Build(p, 1, builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := b.Vars["rookery_packages"].(map[string]any)
	if !ok || len(got["add"].([]any)) != 1 || got["add"].([]any)[0] != "apt:htop" || len(got["remove"].([]any)) != 0 {
		t.Fatalf("the extra packages: %v", b.Vars["rookery_packages"])
	}
	p.Settings["packages"] = []any{"snap:firefox"}
	if _, err := provision.Build(p, 1, builtin(t)); err == nil || !strings.Contains(err.Error(), "snap:firefox") {
		t.Fatalf("an extra package from another source: %v", err)
	}
}
