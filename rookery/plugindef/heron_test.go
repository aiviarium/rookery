package plugindef_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiviarium/rookery/rookery/plugin"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/rk"
)

const head = `import("` + plugin.Import + `")

`

func tree(files map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for k, v := range files {
		m[k] = &fstest.MapFile{Data: []byte(v)}
	}
	return m
}

const notes = head + `/// Notes on a host.
notes: plugin(name = "Notes", version = "1.4.0", requires = Requires(rookery = "^1.6.0"), permissions = [machines_apply]) {
  /// The notes server.
  server: feature(label = "Notes server", host_types = [nest, workstation], recommended = [nest], tasks = "tasks/server.yml", script = "run.sh") {
    Config: type {
      /// How many notes it keeps.
      @label("Kept")
      keep: Int = 3

      @label("Mode")
      @choices(["fast", "safe"])
      mode: String = "fast"

      tool_version?: String
    }

    /// Its status.
    status: action(label = "Notes", role = status, result = status)

    /// Removes old notes.
    prune(
      /// Days kept.
      @label("Days")
      days: Int = 30,
    ): action(label = "Prune", job = true, confirm = "Prune?")

    token: secret(label = "Token", file = "~/.notes/token")
    web: port(8080, label = "Notes", protocol = http)
  }

  moved: rename(server, from = "max", to = "keep", before = "1.2.0")
  gone: drop(server, keys = ["ref"])
  mode: setDefault(server, key = "mode", value = "safe")
  carry: scripted(server, task = carry_server, before = "1.3.0")

  carry_server(feature: String, from: String, config: Map(String, Any)): task(returns = Map(String, Any)) do {
    let keep = if "keep" in config { config.keep } else { 3 }
    return {keep = keep + 1, mode = config.get("mode"), dropped = null}
  }
}
`

func notesFS() fstest.MapFS {
	return tree(map[string]string{"plugin.heron": notes, "tasks/server.yml": "---\n", "run.sh": "#!/bin/sh\n"})
}

func TestEvaluate(t *testing.T) {
	ev, err := plugindef.Evaluate(context.Background(), notesFS())
	if err != nil {
		t.Fatal(err)
	}
	m := ev.Manifest
	if m.ID != "notes" || m.Version != "1.4.0" || m.Description != "Notes on a host." || !m.Allows("machines:apply") || m.Entry.Definition != plugindef.DefinitionFile {
		t.Fatalf("metadata: %+v", m)
	}
	f, ok := ev.Definition.Feature("server")
	if !ok || f.Label != "Notes server" || !reflect.DeepEqual(f.Recommended, []string{"nest"}) || len(f.Secrets) != 1 || len(f.Ports) != 1 || f.Ports[0].Protocol != "http" {
		t.Fatalf("server: %+v", f)
	}
	var names []string
	for _, a := range f.Actions() {
		names = append(names, a.Name)
	}
	if !reflect.DeepEqual(names, []string{"status", "prune"}) {
		t.Errorf("actions: %v", names)
	}
	cfg := plugindef.ConfigType(f.Facet)
	if cfg == nil || len(cfg.Fields) != 3 {
		t.Fatalf("config: %+v", cfg)
	}
	if d, _ := plugindef.Annotation(cfg.Fields[0].Annotations, "rookery.ui.default"); d != int64(3) {
		t.Errorf("keep's default: %v", d)
	}
	if !ev.Definition.Migrates || len(ev.Steps) != 4 {
		t.Fatalf("steps: %+v", ev.Steps)
	}
	if w := ev.Steps[0].Words(); w != "server: moves max to keep, for values from before 1.2.0" {
		t.Errorf("a rename in words: %q", w)
	}
	if len(ev.Warnings) != 1 || !strings.Contains(ev.Warnings[0], "tool_version") {
		t.Errorf("warnings: %v", ev.Warnings)
	}
}

func TestMigrate(t *testing.T) {
	ctx := context.Background()
	// From 1.1.0 every step applies, the task last.
	got, err := plugindef.Migrate(ctx, notesFS(), "server", "1.1.0", map[string]any{"max": int64(5), "ref": "main"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"keep": int64(6), "mode": "safe"}; !reflect.DeepEqual(got, want) {
		t.Errorf("from 1.1.0: %#v", got)
	}
	// From 1.3.0 the steps before it are passed over.
	got, err = plugindef.Migrate(ctx, notesFS(), "server", "1.3.0", map[string]any{"max": int64(5), "keep": int64(1)})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"max": int64(5), "keep": int64(1), "mode": "safe"}; !reflect.DeepEqual(got, want) {
		t.Errorf("from 1.3.0: %#v", got)
	}
	// A rename whose target is taken drops the old key.
	got, err = plugindef.Migrate(ctx, notesFS(), "server", "1.2.5", map[string]any{"max": int64(5), "keep": int64(1)})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"keep": int64(2), "mode": "safe"}; !reflect.DeepEqual(got, want) {
		t.Errorf("from 1.2.5: %#v", got)
	}
}

func TestScriptedFailure(t *testing.T) {
	src := head + `spin: plugin(name = "Spin", version = "1.0.0", permissions = [machines_apply]) {
  a: feature(label = "A")
  s: scripted(a, task = loop)

  loop(feature: String, from: String, config: Map(String, Any)): task(returns = Map(String, Any)) do {
    let xs = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]
    for a in xs { for b in xs { for c in xs { for d in xs { for e in xs { for f in xs { for g in xs { log("x") } } } } } } }
    return config
  }
}
`
	_, err := plugindef.Migrate(context.Background(), tree(map[string]string{"plugin.heron": src}), "a", "", map[string]any{})
	// The step budget usually ends it; on a loaded machine the clock can
	// end it first. Either bound is the one the spec asks for.
	if !errors.Is(err, rk.ErrInvalid) || !strings.Contains(err.Error(), "budget") && !strings.Contains(err.Error(), "ran out of time") {
		t.Fatalf("an endless task: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		is    error
		want  string
	}{
		"an error": {map[string]string{"plugin.heron": head + `x: plugin(name = "X", version = "1.0.0") {
  a: feature(label = 3)
}
`}, rk.ErrInvalid, "plugin.heron:4:"},
		"a Config that is not a record": {map[string]string{"plugin.heron": head + `x: plugin(name = "X", version = "1.0.0") {
  a: feature(label = "A") {
    Config: enum { on: Self }
  }
}
`}, rk.ErrInvalid, `plugin x: feature a: Config is of kind "enum"`},
		"a newer kinds major": {map[string]string{"plugin.heron": strings.Replace(head, "@v1", "@v2", 1) + `x: plugin(name = "X", version = "1.0.0")
`}, plugindef.ErrIncompatibleRookery, "version 2 of the plugin kinds"},
		"requires before errors": {map[string]string{"plugin.heron": head + `x: plugin(name = "X", version = "1.0.0", requires = Requires(rookery = ">=9.0.0")) {
  a: newer_kind(label = "A")
}
`}, plugindef.ErrIncompatibleRookery, ">=9.0.0"},
		"another package": {map[string]string{"plugin.heron": `import("std/json@1")
` + head + `x: plugin(name = "X", version = "1.0.0")
`}, rk.ErrInvalid, "unknown package std/json"},
		"a file outside": {map[string]string{"plugin.heron": head + `include("../other.heron")
x: plugin(name = "X", version = "1.0.0")
`}, rk.ErrInvalid, "no such file"},
		"two plugins": {map[string]string{"plugin.heron": head + `x: plugin(name = "X", version = "1.0.0")
y: plugin(name = "Y", version = "1.0.0")
`}, rk.ErrInvalid, "2 plugin nodes"},
		"a TypeScript client": {map[string]string{"plugin.heron": head + `x: plugin(name = "X", version = "1.0.0", client = "client.ts")
`}, rk.ErrInvalid, "isn't a .js or .mjs file"},
		"a missing client": {map[string]string{"plugin.heron": head + `x: plugin(name = "X", version = "1.0.0", client = "client.js")
`}, rk.ErrInvalid, "missing from its folder"},
		"a bad scripted task": {map[string]string{"plugin.heron": head + `x: plugin(name = "X", version = "1.0.0") {
  a: feature(label = "A")
  s: scripted(a, task = t)
  t(config: Map(String, Any)): task(returns = Map(String, Any)) do {
    return config
  }
}
`}, rk.ErrInvalid, "doesn't take feature"},
	} {
		_, err := plugindef.Evaluate(context.Background(), tree(c.files))
		if !errors.Is(err, c.is) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReadDir(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for name, data := range map[string]string{"plugin.heron": notes, "tasks/server.yml": "---\n", "run.sh": "#!/bin/sh\n"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := plugindef.ReadDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	// A link out of the folder is refused before anything is read.
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	if _, err := plugindef.ReadDir(ctx, dir); !errors.Is(err, rk.ErrInvalid) || !strings.Contains(err.Error(), "outside the plugin's folder") {
		t.Errorf("a link out: %v", err)
	}
	// A folder of the earlier format is refused, by its plugin.json's id.
	old := t.TempDir()
	if err := os.WriteFile(filepath.Join(old, "plugin.json"), []byte(`{"id":"ledger"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := plugindef.ReadDir(ctx, old)
	var fe *rk.FailureError
	if !errors.As(err, &fe) || fe.Failure.Reason != plugindef.TypeScriptReason || fe.Failure.Message != plugindef.TypeScriptMessage("ledger") {
		t.Errorf("a plugin.json folder: %v", err)
	}
}
