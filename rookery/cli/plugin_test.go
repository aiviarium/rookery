package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/internal/pluginfake"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/plugin"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

func TestPluginCommands(t *testing.T) {
	te := testenv.New(t)
	recs := pluginfake.NewPluginRecords()
	rt := pluginfake.NewPluginManager(recs)
	rt.Define("shelf", "1.0.0", &plugindef.Definition{Features: []plugindef.Feature{{ID: "books", Label: "Books", HostTypes: []string{"nest"},
		Tasks: "tasks/books.yml", Facet: plugindef.FeatureFacet("shelf.books", "1.0.0", plugindef.ConfigField("shelves", schema.Named(schema.TypeInt), "Shelves", int64(1)))}}})
	o := te.ServeOptions()
	o.PluginManager, o.PluginRecords, o.StateDir = rt, recs, t.TempDir()
	o.Web = &webbuild.Store{Dir: filepath.Join(t.TempDir(), "hub", "web")}
	te.Serve(o, true)
	probe := te.Client(testenv.AdminToken)
	te.Eventually("the hub lists rookery.plugins", func() bool { return testenv.Sees(probe, "rookery.plugins") })
	e := &Env{Version: "test", Hub: connector(func(context.Context) (*node.Node, error) { return te.Client(testenv.AdminToken), nil }),
		Wiring: Wiring{EvaluatePlugin: rt.Evaluate}}

	code, out, errOut := run(t, e, "plugin", "list")
	if code != 0 || !strings.Contains(out, "docker") || !strings.Contains(out, "active") || !strings.Contains(out, "docker/engine") {
		t.Fatalf("plugin list: %d %q %s", code, out, errOut)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "shelf", "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"shelf/plugin.heron":    "import(\"" + plugin.Import + "\")\n\nshelf: plugin(name = \"Shelf\", version = \"1.0.0\", permissions = [machines_apply])\n",
		"shelf/tasks/books.yml": "---\n- name: Shelve\n  ansible.builtin.debug:\n    msg: books\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut = run(t, e, "plugin", "check", filepath.Join(dir, "shelf"))
	if code != 0 || !strings.Contains(out, "feature shelf/books: Books, for nest") || !strings.Contains(out, "config shelves: number = 1") ||
		!strings.Contains(out, "permissions: machines:apply") {
		t.Fatalf("plugin check: %d %q %s", code, out, errOut)
	}
	if !strings.Contains(out, "not signed") {
		t.Fatalf("plugin check of an unsigned plugin: %q", out)
	}
	// A folder still written in TypeScript is refused before any call.
	old := filepath.Join(t.TempDir(), "old")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "plugin.ts"), []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"plugin", "check", old}, {"plugin", "source", "upload", "team", old}} {
		if code, out, errOut := run(t, e, args...); code == 0 || !strings.Contains(errOut, plugindef.TypeScriptMessage("old")) {
			t.Fatalf("%v: %d %q %s", args, code, out, errOut)
		}
	}
	// A key, and shelf signed with it.
	keyFile := filepath.Join(t.TempDir(), "plugins.key")
	code, out, errOut = run(t, e, "plugin", "key", "new", keyFile)
	pub := strings.TrimSpace(out)
	if fi, err := os.Stat(keyFile); code != 0 || !strings.HasPrefix(pub, "mldsa65-ed25519:") || err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("plugin key new: %d %q %s", code, out, errOut)
	}
	if code, _, _ = run(t, e, "plugin", "key", "new", keyFile); code == 0 {
		t.Fatal("plugin key new wrote over a key")
	}
	id, err := plugindef.KeyID(pub)
	if err != nil {
		t.Fatal(err)
	}
	if code, out, errOut = run(t, e, "plugin", "sign", filepath.Join(dir, "shelf"), "--key", keyFile); code != 0 || !strings.Contains(out, "signed by "+id) {
		t.Fatalf("plugin sign: %d %q %s", code, out, errOut)
	}
	if code, out, _ = run(t, e, "plugin", "check", filepath.Join(dir, "shelf")); code != 0 || !strings.Contains(out, "signed by: "+id) {
		t.Fatalf("plugin check of a signed plugin: %q", out)
	}
	// This hub has no rookery.jobs to follow jobs with; the test polls.
	code, out, errOut = run(t, e, "plugin", "source", "add", "folder", dir, "--trust", pub, "--no-follow")
	if code != 0 || !strings.Contains(out, "plugins.read") {
		t.Fatalf("plugin source add: %d %q %s", code, out, errOut)
	}
	var srcs []struct {
		ID      string
		Plugins []string
	}
	eventually(t, "the source is read", func() bool {
		_, out, _ := run(t, e, "plugin", "source", "list", "--json")
		return json.Unmarshal([]byte(out), &srcs) == nil && len(srcs) == 2 && len(srcs[1].Plugins) == 1 && srcs[1].Plugins[0] == "shelf"
	})
	if code, out, _ = run(t, e, "plugin", "review", srcs[1].ID, "shelf"); code != 0 || !strings.Contains(out, "digest: ") || !strings.Contains(out, "signed by: "+id) {
		t.Fatalf("plugin review: %q", out)
	}
	if code, out, errOut = run(t, e, "plugin", "search", srcs[1].ID); code != 0 || !strings.Contains(out, "NAME") ||
		!strings.Contains(out, "shelf") || !strings.Contains(out, "Shelf") || !strings.Contains(out, "1.0.0") {
		t.Fatalf("plugin search: %d %q %s", code, out, errOut)
	}
	if code, out, _ = run(t, e, "plugin", "search", srcs[1].ID, "shelf"); code != 0 || !strings.Contains(out, "shelf") {
		t.Fatalf("plugin search with a text: %q", out)
	}
	if code, out, _ = run(t, e, "plugin", "search", srcs[1].ID, "--installed"); code != 0 || strings.Contains(out, "shelf") {
		t.Fatalf("plugin search --installed before installing: %q", out)
	}
	if code, out, _ = run(t, e, "plugin", "search", srcs[1].ID, "--available", "--limit", "1"); code != 0 || !strings.Contains(out, "shelf") {
		t.Fatalf("plugin search --available: %q", out)
	}
	_, other, _ := plugindef.NewKey(plugindef.Ed25519)
	if code, out, errOut = run(t, e, "plugin", "source", "trust", srcs[1].ID, other); code != 0 || !strings.Contains(out, other) {
		t.Fatalf("plugin source trust: %d %q %s", code, out, errOut)
	}
	if code, _, errOut = run(t, e, "plugin", "install", srcs[1].ID, "shelf", "--yes", "--no-follow"); code == 0 || !strings.Contains(errOut, "refused") {
		t.Fatalf("plugin install signed by a key the source does not trust: %d %s", code, errOut)
	}
	if code, out, _ = run(t, e, "plugin", "source", "trust", srcs[1].ID); code != 0 || !strings.Contains(out, "trusts no keys") {
		t.Fatalf("plugin source trust with no keys: %q", out)
	}
	if code, out, errOut = run(t, e, "plugin", "install", srcs[1].ID, "shelf", "--no-follow"); code == 0 || !strings.Contains(errOut, "not confirmed") {
		t.Fatalf("plugin install, not confirmed: %d %q %s", code, out, errOut)
	}
	if code, out, errOut = run(t, e, "plugin", "install", srcs[1].ID, "shelf", "--yes", "--no-follow"); code != 0 || !strings.Contains(out, "feature shelf/books") {
		t.Fatalf("plugin install: %d %q %s", code, out, errOut)
	}
	// The install runs as a job that --no-follow doesn't wait for.
	eventually(t, "plugin search --installed lists shelf", func() bool {
		code, out, _ := run(t, e, "plugin", "search", srcs[1].ID, "--installed")
		return code == 0 && strings.Contains(out, "shelf")
	})
	if code, out, _ = run(t, e, "plugin", "search", srcs[1].ID, "--available"); code != 0 || strings.Contains(out, "shelf") {
		t.Fatalf("plugin search --available after installing: %q", out)
	}
	eventually(t, "shelf is installed", func() bool {
		_, out, _ := run(t, e, "profile", "features")
		return strings.Contains(out, "shelf/books")
	})
	if code, out, _ = run(t, e, "plugin", "disable", "shelf"); code != 0 || !strings.Contains(out, "shelf: disabled") {
		t.Fatalf("plugin disable: %q", out)
	}
	if code, _, errOut = run(t, e, "plugin", "source", "remove", srcs[1].ID); code == 0 || !strings.Contains(errOut, "shelf") {
		t.Fatalf("removing a source in use: %d %s", code, errOut)
	}
	// A folder's files go up as an archive, and its source reads as any
	// folder's does.
	if code, out, errOut = run(t, e, "plugin", "source", "upload", "team", dir, "--no-follow"); code != 0 || !strings.Contains(out, "plugins.read") {
		t.Fatalf("plugin source upload: %d %q %s", code, out, errOut)
	}
	var uploaded string
	eventually(t, "the uploaded source is read", func() bool {
		_, out, _ := run(t, e, "plugin", "source", "list", "--json")
		var list []struct {
			ID       string
			Kind     string
			Location string
			Plugins  []string
		}
		if json.Unmarshal([]byte(out), &list) != nil {
			return false
		}
		for _, s := range list {
			if strings.Contains(s.Location, "plugin-sources") && len(s.Plugins) == 1 && s.Plugins[0] == "shelf" {
				uploaded = s.ID
				return true
			}
		}
		return false
	})
	if code, out, errOut = run(t, e, "plugin", "source", "upload", uploaded, dir, "--no-follow"); code != 0 || !strings.Contains(out, "plugins.read") {
		t.Fatalf("plugin source upload, replacing: %d %q %s", code, out, errOut)
	}
}

func TestInstallGroups(t *testing.T) {
	got, err := installGroups([]string{"aaa/shelf", "bbb/notes", "aaa/books"})
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"aaa", "shelf", "books"}, {"bbb", "notes"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("source/plugin groups: %v, want %v", got, want)
	}
	if got, err = installGroups([]string{"aaa", "shelf", "books"}); err != nil || fmt.Sprint(got) != "[[aaa shelf books]]" {
		t.Fatalf("a source and plugins: %v %v", got, err)
	}
	if _, err = installGroups([]string{"aaa/shelf", "books"}); err == nil {
		t.Fatal("a mixed source and source/plugin was accepted")
	}
}

// TestSourceArchive checks what an upload sends: a folder as a tar.gz
// whose bytes do not depend on the files' times, or a file as it is.
func TestSourceArchive(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{"b/plugin.json": `{"id":"b"}`, "a/plugin.ts": "// a\n"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before, err := sourceArchive(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(dir, "a", "plugin.ts"), time.Unix(1000, 0), time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	after, err := sourceArchive(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("the archive's bytes depend on the files' times")
	}
	zr, err := gzip.NewReader(bytes.NewReader(before))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, h.Name)
		if h.ModTime.Unix() != 0 {
			t.Fatalf("%s has a time: %v", h.Name, h.ModTime)
		}
	}
	if strings.Join(names, " ") != "a/plugin.ts b/plugin.json" {
		t.Fatalf("the entries: %v", names)
	}
	file := filepath.Join(t.TempDir(), "one.tar.gz")
	if err := os.WriteFile(file, before, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := sourceArchive(file)
	if err != nil || !bytes.Equal(got, before) {
		t.Fatalf("a .tar.gz as it is: %v", err)
	}
}

func TestPluginMinimumRookeryRefusedInCLI(t *testing.T) {
	te := testenv.New(t)
	recs := pluginfake.NewPluginRecords()
	rt := pluginfake.NewPluginManager(recs)
	o := te.ServeOptions()
	o.PluginManager, o.PluginRecords, o.StateDir = rt, recs, t.TempDir()
	te.Serve(o, true)
	probe := te.Client(testenv.AdminToken)
	te.Eventually("the hub lists rookery.plugins", func() bool { return testenv.Sees(probe, "rookery.plugins") })
	e := &Env{Version: "test", Hub: connector(func(context.Context) (*node.Node, error) { return te.Client(testenv.AdminToken), nil }),
		Wiring: Wiring{EvaluatePlugin: rt.Evaluate}}

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "future"), 0o755); err != nil {
		t.Fatal(err)
	}
	future := "import(\"" + plugin.Import + "\")\n\nfuture: plugin(name = \"Future\", version = \"1.0.0\", requires = Requires(rookery = \">=2.0.0\", capabilities = [\"plugin-v2\"]))\n"
	if err := os.WriteFile(filepath.Join(dir, "future", "plugin.heron"), []byte(future), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := run(t, e, "plugin", "source", "add", "folder", dir, "--no-follow"); code != 0 {
		t.Fatalf("plugin source add: %d %q %s", code, out, errOut)
	}
	var srcs []struct {
		ID      string
		Plugins []string
	}
	eventually(t, "source with future plugin is read", func() bool {
		_, out, _ := run(t, e, "plugin", "source", "list", "--json")
		return json.Unmarshal([]byte(out), &srcs) == nil && len(srcs) == 2 && len(srcs[1].Plugins) == 1 && srcs[1].Plugins[0] == "future"
	})

	code, out, errOut := run(t, e, "plugin", "review", srcs[1].ID, "future")
	if code != 0 || !strings.Contains(out, "requires: rookery >=2.0.0") || !strings.Contains(out, "capabilities: plugin-v2") ||
		!strings.Contains(out, "refused:") || !strings.Contains(out, "plugin future needs Rookery's plugin API >=2.0.0") {
		t.Fatalf("plugin review: %d %q %s", code, out, errOut)
	}

	code, out, errOut = run(t, e, "plugin", "install", srcs[1].ID, "future", "--yes", "--no-follow")
	if code == 0 || !strings.Contains(out, "refused:") || !strings.Contains(errOut, "refused: install cannot go ahead") {
		t.Fatalf("plugin install: %d %q %s", code, out, errOut)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 10 s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
