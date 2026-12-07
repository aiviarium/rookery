package pluginmanager_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/web"

	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
)

func manifest(t *testing.T, id, entry string) *plugindef.Manifest {
	t.Helper()
	m, err := plugindef.ParseManifest([]byte(`{"id":"` + id + `","name":"X","version":"1.0.0","entry":{"definition":"plugin.heron"` + entry + `}}`))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The manager keeps records, publishes client halves on rookery.p.<id>
// while their plugin is enabled, and counts each enabled plugin as
// running.
func TestManager(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st := pluginmanager.NewMemoryStore()
	m := pluginmanager.New(pluginmanager.Options{Store: st, AssetsDir: t.TempDir()})

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "client.js"), []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install(ctx, pluginmanager.Install{Dir: dir, Manifest: manifest(t, "board", `,"client":"client.js"`), Definition: &plugindef.Definition{}}); err != nil {
		t.Fatal(err)
	}
	if got := m.Active(); !slices.Equal(got, []string{"board"}) {
		t.Fatalf("active after install: %v", got)
	}
	fs := m.Facets()
	if len(fs) != 1 || fs[0].Def.Name != "rookery.p.board" || !slices.Equal(m.FacetsOf("board"), []string{"rookery.p.board"}) {
		t.Fatalf("the facets: %v", fs)
	}
	mh, ok, err := web.ManifestHash(&fs[0].Def)
	mod := m.ModuleOf("board")
	if err != nil || !ok || mod == nil || !bytes.Equal(mh, web.AssetHash(mod.Manifest)) {
		t.Fatalf("sparrow.assets: %x %v %v", mh, ok, err)
	}
	man, err := web.DecodeManifest(mod.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	es, rejected := web.ModulesOf("rookery.p.board", man)
	if len(rejected) != 0 || len(es) != 1 || es[0].ID != "rookery.p.board.client" || es[0].Load != "lazy" {
		t.Fatalf("the web modules: %v, %v", es, rejected)
	}

	changed := m.Changed()
	if _, err := m.SetEnabled(ctx, "board", false); err != nil || len(m.Active()) != 0 || len(m.Facets()) != 0 {
		t.Fatalf("after disable: %v, %v, %v", m.Active(), m.Facets(), err)
	}
	select {
	case <-changed:
	default:
		t.Fatal("disabling a client half did not signal a change")
	}
	if _, err := m.SetEnabled(ctx, "board", true); err != nil || len(m.Active()) != 1 || len(m.Facets()) != 1 {
		t.Fatalf("after enable: %v, %v, %v", m.Active(), m.Facets(), err)
	}

	// A client half that isn't an ES module file is refused.
	bad := manifest(t, "bad", `,"client":"client.ts"`)
	if _, err := m.Install(ctx, pluginmanager.Install{Dir: t.TempDir(), Manifest: bad, Definition: &plugindef.Definition{}}); err == nil {
		t.Fatal("a TypeScript client half was installed")
	}

	if err := m.Uninstall(ctx, "board"); err != nil || len(m.Active()) != 0 || len(m.Facets()) != 0 {
		t.Fatalf("uninstall: %v, %v", m.Active(), err)
	}
}

// Run gives a record of an earlier format that has a server half its
// Problem and leaves it inactive, and counts the others as running.
func TestRunMarksServerHalves(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st := pluginmanager.NewMemoryStore()
	put := func(id, entry string) {
		man := manifest(t, id, entry)
		if err := st.Put(ctx, pluginmanager.Record{ID: id, Version: "1.0.0", Manifest: man.Raw, Dir: t.TempDir(), Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	put("sync", `,"server":"host.ts"`)
	put("plain", ``)
	m := pluginmanager.New(pluginmanager.Options{Store: st})
	done := make(chan error, 1)
	rctx, stop := context.WithCancel(ctx)
	go func() { done <- m.Run(rctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		r, err := st.Get(ctx, "sync")
		if err == nil && r.Problem == plugindef.ServerHalfMessage("sync") && slices.Equal(m.Active(), []string{"plain"}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sync's problem %q, active %v", r.Problem, m.Active())
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
