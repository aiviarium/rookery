package pluginsfacet_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/plugin"
	"github.com/aiviarium/rookery/rookery/plugindef"
)

// heronOf is a plugin.heron with the metadata a manifest of the earlier
// format gives, which the test's runtime reads; its definition is the one
// the runtime was given.
func heronOf(t testing.TB, manifest string) string {
	t.Helper()
	var m plugindef.Manifest
	if err := json.Unmarshal([]byte(manifest), &m); err != nil {
		t.Fatalf("%s: %v", manifest, err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "import(%q)\n\n", plugin.Import)
	if m.Description != "" {
		fmt.Fprintf(&b, "/// %s\n", m.Description)
	}
	args := []string{fmt.Sprintf("name = %q", m.Name), fmt.Sprintf("version = %q", m.Version)}
	if m.Entry.Client != "" {
		args = append(args, fmt.Sprintf("client = %q", m.Entry.Client))
	}
	var perms []string
	for _, p := range m.Permissions {
		perms = append(perms, strings.NewReplacer(":", "_").Replace(p))
	}
	if len(perms) > 0 {
		args = append(args, "permissions = ["+strings.Join(perms, ", ")+"]")
	}
	var req []string
	if m.Requires.Rookery != "" {
		req = append(req, fmt.Sprintf("rookery = %q", m.Requires.Rookery))
	}
	if len(m.Requires.Capabilities) > 0 {
		q := make([]string, len(m.Requires.Capabilities))
		for i, c := range m.Requires.Capabilities {
			q[i] = fmt.Sprintf("%q", c)
		}
		req = append(req, "capabilities = ["+strings.Join(q, ", ")+"]")
	}
	if len(req) > 0 {
		args = append(args, "requires = Requires("+strings.Join(req, ", ")+")")
	}
	fmt.Fprintf(&b, "%s: plugin(%s)\n", strings.ReplaceAll(m.ID, "-", "_"), strings.Join(args, ", "))
	return b.String()
}

// heronFiles writes each plugin.json of files as plugin.heron, and leaves
// out plugin.ts.
func heronFiles(t testing.TB, files map[string]string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for name, data := range files {
		switch filepath.Base(name) {
		case "plugin.json":
			out[filepath.Join(filepath.Dir(name), plugindef.DefinitionFile)] = heronOf(t, data)
		case "plugin.ts":
		default:
			out[name] = data
		}
	}
	return out
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(files[name]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A plugin still written in TypeScript is listed by its plugin.json's id,
// or else its folder's name, and refused; the rest of its source reviews
// and installs (plugins.definitions.typescript.typescript_refused).
func TestTypeScriptPluginsAreRefused(t *testing.T) {
	w := newWorld(t)
	w.define()
	dir := t.TempDir()
	writePlugins(t, dir, notesV1, shelfV1)
	writeTree(t, dir, map[string]string{
		"old/plugin.json": `{"id":"ledger","name":"Ledger","version":"1.0.0","entry":{"definition":"plugin.ts"}}`,
		"old/plugin.ts":   "export default {}\n",
		"bare/plugin.ts":  "export default {}\n",
	})
	added, _ := w.t.Fields("SourceAdded", w.must(t, "Sources.add", w.t.MustStruct("AddSource", map[string]any{
		"kind": w.t.Enum("SourceKind.folder"), "location": dir,
	})))
	w.succeeds(t, added["job"])
	srcID := [16]byte(added["source"].(value.UUID))
	rs := w.review(t, srcID, "", "ledger", "bare", "shelf")
	for _, id := range []string{"ledger", "bare"} {
		if why, _ := rs[id]["refused"].(string); why != plugindef.TypeScriptMessage(id) {
			t.Errorf("%s's review is refused for %q", id, why)
		}
	}
	if why, _ := rs["shelf"]["refused"].(string); why != "" {
		t.Errorf("shelf was refused: %q", why)
	}
	install := func(id string) any {
		return w.must(t, "Plugins.install", w.t.MustStruct("InstallPlugins", map[string]any{
			"source": value.UUID(srcID), "plugins": w.accepted(map[string]map[string]any{id: rs[id]}),
		}))
	}
	w.jobFails(t, install("ledger"), plugindef.TypeScriptReason)
	w.succeeds(t, install("shelf"))
}
