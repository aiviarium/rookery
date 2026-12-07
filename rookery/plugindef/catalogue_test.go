package plugindef_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

// catalogueValue is a plugin definition value with the catalogue file
// name, as plugin.ts evaluates it.
func catalogueValue(t *testing.T, file string) any {
	t.Helper()
	tp, _ := plugindef.DefinitionTypes()
	cat, err := tp.Struct("PackageCatalogue", map[string]any{"file": file})
	if err != nil {
		t.Fatal(err)
	}
	v, err := tp.Struct("PluginDefinition", map[string]any{"features": []any{}, "migrates": false, "catalogue": cat})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestCatalogueRead: the entries are read from the file in the plugin's
// folder and kept in the definition, with a recipe's tasks files.
func TestCatalogueRead(t *testing.T) {
	tp, _ := plugindef.DefinitionTypes()
	files := fstest.MapFS{
		"catalogue.json":                   {Data: []byte(`{"entries":[{"id":"recipe:demo/firefox","label":"Firefox (Mozilla)","description":"Mozilla's build.","group":"browsers","recipe":"tasks/recipes/firefox.yml","remove":"tasks/recipes/firefox-remove.yml"}]}`)},
		"tasks/recipes/firefox.yml":        {Data: []byte("---\n")},
		"tasks/recipes/firefox-remove.yml": {Data: []byte("---\n")},
	}
	v, err := plugindef.ReadCatalogue(tp, catalogueValue(t, "catalogue.json"), files, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tp.Fields("PluginDefinition", v); err != nil {
		t.Fatal(err)
	}
}

// TestCatalogueRefused: a catalogue whose file is missing, is not JSON,
// names another source, or has a recipe that is not this plugin's, or has
// no tasks file, is refused.
func TestCatalogueRefused(t *testing.T) {
	tp, _ := plugindef.DefinitionTypes()
	for name, tc := range map[string]struct {
		file  string
		entry string
		want  string
	}{
		"a missing file":                 {"catalogue.json", "", "catalogue.json"},
		"bad JSON":                       {"catalogue.json", `{"entries":[`, "catalogue.json"},
		"another source":                 {"catalogue.json", `{"entries":[{"id":"snap:firefox","label":"Firefox","description":"A snap.","group":"browsers"}]}`, "snap:firefox"},
		"another plugin's recipe":        {"catalogue.json", `{"entries":[{"id":"recipe:other/firefox","label":"Firefox","description":"Elsewhere.","group":"browsers","recipe":"tasks/firefox.yml"}]}`, "recipe:other/firefox"},
		"a recipe without its file":      {"catalogue.json", `{"entries":[{"id":"recipe:demo/firefox","label":"Firefox","description":"A recipe.","group":"browsers"}]}`, "recipe:demo/firefox"},
		"a recipe naming a missing file": {"catalogue.json", `{"entries":[{"id":"recipe:demo/firefox","label":"Firefox","description":"A recipe.","group":"browsers","recipe":"tasks/missing.yml"}]}`, "tasks/missing.yml"},
		"a file outside the folder":      {"../catalogue.json", `{"entries":[]}`, "catalogue"},
	} {
		t.Run(name, func(t *testing.T) {
			files := fstest.MapFS{"catalogue.json": {Data: []byte(tc.entry)}}
			_, err := plugindef.ReadCatalogue(tp, catalogueValue(t, tc.file), files, "demo")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("the catalogue: %v, want %s", err, tc.want)
			}
		})
	}
}

// TestCatalogueInDefinition: a definition keeps its catalogue's entries,
// and one from a source that is no package source is refused.
func TestCatalogueInDefinition(t *testing.T) {
	d := &plugindef.Definition{
		Features:      []plugindef.Feature{{ID: "thing", Label: "Thing", HostTypes: []string{"workstation"}, Facet: plugindef.FeatureFacet("demo.thing", "1.0.0")}},
		CatalogueFile: "catalogue.json",
		Catalogue:     []plugindef.PackageEntry{{ID: "recipe:demo/firefox", Label: "Firefox (Mozilla)", Description: "Mozilla's build.", Group: "browsers", Recipe: "tasks/recipes/firefox.yml"}},
	}
	b, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.CatalogueFile != "catalogue.json" || len(got.Catalogue) != 1 || got.Catalogue[0].ID != "recipe:demo/firefox" || got.Catalogue[0].Recipe != "tasks/recipes/firefox.yml" {
		t.Fatalf("the catalogue: %+v", got.Catalogue)
	}
	d.Catalogue = []plugindef.PackageEntry{{ID: "snap:firefox", Label: "Firefox", Description: "A snap.", Group: "browsers"}}
	b, err = d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plugindef.DecodeDefinition(b); err == nil || !strings.Contains(err.Error(), "snap:firefox") {
		t.Fatalf("a snap package: %v", err)
	}
}
