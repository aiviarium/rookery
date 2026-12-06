//go:build linux

package hostd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

const gib = 1 << 30

func TestStorageLow(t *testing.T) {
	for _, c := range []struct {
		free, total uint64
		low, clear  bool
	}{
		{500 * gib, 1000 * gib, false, true},
		{90 * gib, 1000 * gib, true, false},   // under 10%
		{120 * gib, 1000 * gib, false, false}, // between 10% and 15%: not low, not yet clear
		{160 * gib, 1000 * gib, false, true},  // above 15%
		{4 * gib, 20 * gib, true, false},      // under 5 GiB
		{5 * gib, 20 * gib, false, true},      // 25%
		{3 * gib, 1000 * gib, true, false},    // both
		{200 * gib, 1000 * gib, false, true},  // plenty
		{150 * gib, 10000 * gib, true, false}, // 1.5% of a big disk
		{4 * gib, 25 * gib, true, false},      // 16% but under 5 GiB: not clear
		{0, 0, false, true},                   // nothing to read
	} {
		low, clear := storageLow(c.free, c.total)
		if low != c.low || clear != c.clear {
			t.Errorf("free %d of %d: low %v clear %v, want %v %v", c.free, c.total, low, clear, c.low, c.clear)
		}
	}
}

func TestQuotaLow(t *testing.T) {
	for _, c := range []struct {
		used, limit uint64
		low, clear  bool
	}{
		{50, 100, false, true},
		{85, 100, false, false},
		{89, 100, false, false},
		{90, 100, true, false},
		{120, 100, true, false},
		{1, 0, false, true},
	} {
		low, clear := quotaLow(c.used, c.limit)
		if low != c.low || clear != c.clear {
			t.Errorf("%d of %d: low %v clear %v, want %v %v", c.used, c.limit, low, clear, c.low, c.clear)
		}
	}
}

func TestParseQuota(t *testing.T) {
	out := `Disk quotas for user agent (uid 1000):
     Filesystem  blocks   quota   limit   grace   files   quota   limit   grace
      /dev/vda1  1000000*  900000  950000   6days     120       0       0
      /dev/vdb1   100000       0 5000000               30       0       0
      /dev/vdc1    10000       0       0                5       0       0
`
	q, ok := parseQuota(out)
	if !ok || q.path != "/dev/vda1" || q.used != 1000000<<10 || q.limit != 900000<<10 {
		t.Fatalf("quota: %+v %v", q, ok)
	}
	if _, ok := parseQuota("Disk quotas for user agent (uid 1000): none\n"); ok {
		t.Fatal("quota found where there is none")
	}
	// With no soft limit the hard one counts.
	q, ok = parseQuota("      /dev/vdb1   100000       0 5000000               30       0       0\n")
	if !ok || q.limit != 5000000<<10 {
		t.Fatalf("hard limit: %+v %v", q, ok)
	}
}

// A condition is told once when it begins, again only after it has cleared.
func TestStorageCrossings(t *testing.T) {
	free := uint64(500 * gib)
	quota := quotaReading{path: "/dev/vda1", used: 10 * gib, limit: 100 * gib}
	d, err := New(Options{Layout: SingleLayout(t.TempDir()), Identity: &Identity{ID: "0123456789abcdef0123456789abcdef"},
		Statfs: func(string) (uint64, uint64, error) { return free, 1000 * gib, nil },
		Quota: func(context.Context) (uint64, uint64, string, bool) {
			return quota.used, quota.limit, quota.path, quota.limit > 0
		}})
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan hostEvent, 16)
	d.stor.subs = map[chan hostEvent]struct{}{ch: {}}
	ctx := context.Background()
	got := func() []string {
		var out []string
		for {
			select {
			case ev := <-ch:
				out = append(out, ev.kind)
			default:
				return out
			}
		}
	}
	step := func(f uint64, used uint64, want ...string) {
		t.Helper()
		free, quota.used = f, used
		d.checkStorage(ctx)
		g := got()
		if len(g) != len(want) || (len(g) > 0 && g[0] != want[0]) || (len(g) > 1 && g[1] != want[1]) {
			t.Fatalf("free %d used %d: told %v, want %v", f>>30, used>>30, g, want)
		}
	}
	step(500*gib, 10*gib)
	step(90*gib, 10*gib, "low_storage")
	step(80*gib, 10*gib)               // still low: nothing again
	step(120*gib, 10*gib)              // between 10% and 15%: still the same crossing
	step(60*gib, 10*gib)               // and low again without having cleared: nothing
	step(200*gib, 95*gib, "quota_low") // clear, and the quota crosses
	step(200*gib, 88*gib)              // between 85% and 90%: nothing
	step(200*gib, 80*gib)              // clear
	step(50*gib, 91*gib, "low_storage", "quota_low")
	d.stor.mu.Lock()
	n := len(d.stor.active)
	d.stor.mu.Unlock()
	if n != 2 {
		t.Fatalf("%d conditions active, want 2", n)
	}
}

// An action's temporary folder is the account's own, under rookery's.
func TestRunTmp(t *testing.T) {
	base := filepath.Join(t.TempDir(), "tmp")
	d, err := New(Options{Layout: SingleLayout(t.TempDir()), Identity: &Identity{ID: "0123456789abcdef0123456789abcdef"}, RunTmp: base})
	if err != nil {
		t.Fatal(err)
	}
	tmp, done, err := d.runTmp(self())
	if err != nil || filepath.Dir(tmp) != base {
		t.Fatalf("tmp %q: %v", tmp, err)
	}
	st, err := os.Stat(base)
	if err != nil || st.Mode().Perm() != 0o711 {
		t.Fatalf("the base: %v %v", st, err)
	}
	if st, err = os.Stat(tmp); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("the run's folder: %v %v", st, err)
	}
	done()
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("the folder stays: %v", err)
	}
	// Single mode without RunTmp makes none.
	d.o.RunTmp = ""
	if tmp, _, err := d.runTmp(self()); tmp != "" || err != nil {
		t.Fatalf("single mode made %q: %v", tmp, err)
	}
}
