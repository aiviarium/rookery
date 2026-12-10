//go:build linux

package hostd_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// Desktop.reportWindow is local only, and Desktop.watchWindows answers the
// last twenty windows before each live one.
func TestWindowEvents(t *testing.T) {
	h := start(t)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 20*time.Second)
	defer cancel()
	event := h.t.MustStruct("WindowEvent", map[string]any{
		"window": "0x1", "class": "Apport-gtk", "title": "System program problem detected",
		"action": h.t.Enum("WindowAction.dismiss"), "at": time.Now(),
	})
	if _, err := h.call("Desktop.reportWindow", event); err == nil {
		t.Fatal("a hub caller reported a window")
	}

	n, err := hostd.DialLocal(ctx, hostd.SingleLayout(h.dir).Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	facet := hostd.LocalFacet(n)
	if facet == "" {
		t.Fatal("the local socket publishes no host facet")
	}
	lt := sval.New(n.Session().PeerFacet(facet))
	report := func(id int, action, rule string) {
		t.Helper()
		ev := lt.MustStruct("WindowEvent", map[string]any{
			"window": fmt.Sprintf("0x%x", id), "class": "Apport-gtk", "title": "Crash", "pid": uint64(100 + id),
			"rule": rule, "action": lt.Enum("WindowAction." + action), "at": time.Now(),
		})
		if _, err := n.Call(ctx, facet, "Desktop.reportWindow", ev); err != nil {
			t.Fatalf("report %d: %v", id, err)
		}
	}
	for i := 0; i < 25; i++ {
		report(i, "dismiss", "crash-reporter")
	}

	cc, err := h.ada.Open(ctx, h.name, "Desktop.watchWindows", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	for i := 0; i < 20; i++ {
		v, err := cc.Recv(ctx)
		if err != nil {
			t.Fatalf("event %d: %v", i, err)
		}
		got = append(got, h.fields(t, "WindowEvent", v))
	}
	// The last twenty are the 25 reported, without the first five.
	if got[0]["window"] != "0x5" || got[19]["window"] != "0x18" {
		t.Fatalf("the snapshot: %v %v", got[0]["window"], got[19]["window"])
	}
	if got[19]["class"] != "Apport-gtk" || got[19]["rule"] != "crash-reporter" || h.t.EnumName(got[19]["action"]) != "dismiss" {
		t.Fatalf("the last event: %v", got[19])
	}

	report(25, "accept", "keyring")
	v, err := cc.Recv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if live := h.fields(t, "WindowEvent", v); live["window"] != "0x19" || h.t.EnumName(live["action"]) != "accept" {
		t.Fatalf("the live event: %v", live)
	}
}
