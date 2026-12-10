package pluginmanager

import (
	"context"
	"errors"
	"testing"

	"github.com/aiviarium/rookery/rookery/rk"
)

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
