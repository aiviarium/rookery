package plugins_test

import (
	"io/fs"
	"testing"

	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/rookery/plugins"
)

// TestDefinitions checks each built-in plugin's stored definition against
// its manifest and its files.
func TestDefinitions(t *testing.T) {
	if len(plugins.IDs()) != 7 {
		t.Fatalf("built-in plugins: %v", plugins.IDs())
	}
	for _, id := range plugins.IDs() {
		files, err := plugins.Files(id)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := fs.ReadFile(files, "plugin.json")
		if err != nil {
			t.Fatal(err)
		}
		m, err := plugindef.ParseManifest(raw)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if m.ID != id {
			t.Fatalf("%s: plugin.json says %s", id, m.ID)
		}
		b, err := plugins.Definition(id)
		if err != nil {
			t.Fatalf("%s: %v; run make plugin-definitions", id, err)
		}
		d, err := plugindef.DecodeDefinition(b)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if err := m.CheckDefinition(d); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if len(d.Features) == 0 {
			t.Fatalf("%s has no features", id)
		}
		for _, f := range d.Features {
			for _, p := range []string{f.Tasks, f.Script, f.Guide} {
				if p == "" {
					continue
				}
				if _, err := fs.Stat(files, p); err != nil {
					t.Errorf("%s/%s names %s, which the plugin lacks", id, f.ID, p)
				}
			}
			if f.Script == "" && len(f.Actions()) > 0 {
				t.Errorf("%s/%s has actions and no script", id, f.ID)
			}
		}
	}
	if _, err := fs.Stat(plugins.FS(), "definitions"); err == nil {
		t.Fatal("FS shows definitions/")
	}
	if _, err := fs.Stat(plugins.FS(), "docker/plugin.ts"); err != nil {
		t.Fatal(err)
	}
}
