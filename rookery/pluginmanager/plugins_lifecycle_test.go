package pluginmanager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/rk"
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

// failQueue is a JobQueue a test controls.
type failQueue struct {
	prefix string
	why    rk.Failure
	n      int
	err    error
}

func (q *failQueue) FailQueued(ctx context.Context, prefix string, why rk.Failure) (int, error) {
	q.prefix, q.why = prefix, why
	return q.n, q.err
}

// TestUninstallFailsWaitingJobs: uninstalling fails the plugin's waiting
// jobs, as rookery.plugins.lifecycle.uninstall requires.
func TestUninstallFailsWaitingJobs(t *testing.T) {
	ctx := context.Background()
	st := NewMemoryStore()
	if err := st.Put(ctx, Record{ID: "demo", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	q := &failQueue{n: 2}
	m := New(Options{Store: st, Jobs: q})
	if err := m.Uninstall(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if q.prefix != "demo." || q.why.Reason != "plugin.uninstalled" {
		t.Errorf("the waiting jobs: %q %+v", q.prefix, q.why)
	}
	if _, err := st.Get(ctx, "demo"); !errors.Is(err, rk.ErrNotFound) {
		t.Errorf("the record after uninstall: %v", err)
	}

	// A queue that fails keeps the record, so the uninstall can be tried
	// again.
	if err := st.Put(ctx, Record{ID: "kept", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	m = New(Options{Store: st, Jobs: &failQueue{err: errors.New("the queue is down")}})
	if err := m.Uninstall(ctx, "kept"); err == nil {
		t.Error("a failing queue did not fail the uninstall")
	}
	if _, err := st.Get(ctx, "kept"); err != nil {
		t.Errorf("the record went with a failed uninstall: %v", err)
	}
}
