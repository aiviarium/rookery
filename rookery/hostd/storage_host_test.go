//go:build linux

package hostd_test

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/hostd"
)

// Host.status carries the room, and Host.watchEvents tells a host that is low on it.
func TestStorageStatusAndEvents(t *testing.T) {
	const gib = 1 << 30
	h := startWith(t, func(o *hostd.Options) {
		o.StorageEvery = time.Hour
		o.Statfs = func(string) (uint64, uint64, error) { return 40 * gib, 1000 * gib, nil }
		o.Quota = func(context.Context) (uint64, uint64, string, bool) { return 95 * gib, 100 * gib, "/dev/vda1", true }
	})
	st := h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	// The watch has read at start; status shows the quota it found.
	h.e.Eventually("the status holds the quota", func() bool {
		st = h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
		if st["storage"] == nil {
			return false
		}
		return h.fields(t, "StorageStatus", st["storage"])["quota"] != nil
	})
	s := h.fields(t, "StorageStatus", st["storage"])
	q := h.fields(t, "QuotaStatus", s["quota"])
	if s["freeBytes"] != uint64(40*gib) || s["totalBytes"] != uint64(1000*gib) || q["usedBytes"] != uint64(95*gib) || q["limitBytes"] != uint64(100*gib) {
		t.Fatalf("storage: %v %v", s, q)
	}

	ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
	defer cancel()
	cc, err := h.ada.Open(ctx, h.name, "Host.watchEvents", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]map[string]any{}
	for len(got) < 2 {
		v, err := cc.Recv(ctx)
		if err != nil {
			t.Fatalf("events so far %v: %v", got, err)
		}
		ev := h.fields(t, "HostEvent", v)
		got[h.t.EnumName(ev["kind"])] = ev
	}
	if ev := got["lowStorage"]; ev["path"] != "/" || ev["freeBytes"] != uint64(40*gib) || ev["totalBytes"] != uint64(1000*gib) {
		t.Fatalf("low_storage: %v", ev)
	}
	if ev := got["quotaLow"]; ev["freeBytes"] != uint64(5*gib) || ev["totalBytes"] != uint64(100*gib) {
		t.Fatalf("quota_low: %v", ev)
	}
}
