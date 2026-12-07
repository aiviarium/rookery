package pluginmanager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

type failSaveStore struct {
	Store
	fail error
}

func (s *failSaveStore) Put(ctx context.Context, r Record) error {
	if s.fail != nil {
		return s.fail
	}
	return s.Store.Put(ctx, r)
}

func TestFailedInstallDoesNotLeaveModuleInMemory(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "client.js"), []byte("export default 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	man, err := plugindef.ParseManifest([]byte(`{"id":"demo","name":"Demo","version":"1.0.0","entry":{"definition":"plugin.heron","client":"client.js"}}`))
	if err != nil {
		t.Fatal(err)
	}
	def := &plugindef.Definition{}
	if _, err := def.Encode(); err != nil {
		t.Fatal(err)
	}

	m := New(Options{
		Store:      st,
		ModulesDir: t.TempDir(),
	})

	// Failing Store.Put leaves m.modules clean.
	fs := &failSaveStore{Store: st, fail: errors.New("save failed")}
	mSave := New(Options{
		Store:      fs,
		ModulesDir: t.TempDir(),
	})
	if _, err := mSave.Install(ctx, Install{Dir: dir, Manifest: man, Definition: def}); err == nil {
		t.Fatal("expected Install to fail when Store.Put fails")
	}
	if got := mSave.ModuleOf("demo"); got != nil {
		t.Fatalf("failed Store.Put left module in memory: %+v", got)
	}

	// Once install succeeds, the module is recorded.
	if _, err := m.Install(ctx, Install{Dir: dir, Manifest: man, Definition: def}); err != nil {
		t.Fatalf("succeeding Install failed: %v", err)
	}
	if m.ModuleOf("demo") == nil {
		t.Fatal("ModuleOf is nil after successful Install")
	}
}
