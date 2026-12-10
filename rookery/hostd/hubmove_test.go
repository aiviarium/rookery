//go:build linux

package hostd_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/transport"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// The connect loop tries the primary hub and then each fallback, in
// order, and stops at the first that answers.
func TestHubFallbacksInOrder(t *testing.T) {
	var tried []string
	d, err := hostd.New(hostd.Options{
		Layout: hostd.SingleLayout(t.TempDir()),
		Identity: &hostd.Identity{ID: strings.Repeat("a", 32), Hub: "https://one.example.test:7443",
			HubFallbacks: []string{"https://two.example.test:7443", "https://three.example.test:7443"}, Pin: strings.Repeat("0", 64)},
		DialURL: func(ctx context.Context, url, pin string) (transport.Conn, error) {
			tried = append(tried, url)
			if url == "https://two.example.test:7443" {
				return nil, nil
			}
			return nil, errors.New("not there")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DialHubForTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://one.example.test:7443", "https://two.example.test:7443"}
	if strings.Join(tried, " ") != strings.Join(want, " ") {
		t.Fatalf("tried %v, want %v", tried, want)
	}
}

// set_hub writes host.json atomically and answers what it wrote.
func TestSetHubWritesHostJSON(t *testing.T) {
	h := start(t)
	in := h.t.MustStruct("SetHub", map[string]any{"primary": "https://new.example.test:7443",
		"fallbacks": list("https://old.example.test:7443")})
	out := h.fields(t, "SetHub", h.must(t, "Host.setHub", in))
	if out["primary"] != "https://new.example.test:7443" || len(sval.List(out, "fallbacks")) != 1 {
		t.Fatalf("the answer: %v", out)
	}
	var id hostd.Identity
	b, err := os.ReadFile(filepath.Join(h.dir, "etc", "host.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &id); err != nil {
		t.Fatal(err)
	}
	if id.Hub != "https://new.example.test:7443" || len(id.HubFallbacks) != 1 || id.HubFallbacks[0] != "https://old.example.test:7443" {
		t.Fatalf("host.json: %+v", id)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "etc", "host.json.tmp")); !os.IsNotExist(err) {
		t.Fatalf("a temporary file was left: %v", err)
	}
}

// rehome points a host at another hub without an invite, with the old
// address as its fallback.
func TestRehome(t *testing.T) {
	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	if err := os.MkdirAll(filepath.Dir(l.Identity), 0o755); err != nil {
		t.Fatal(err)
	}
	old := &hostd.Identity{ID: strings.Repeat("b", 32), Hub: "https://old.example.test:7443", Pin: strings.Repeat("0", 64)}
	if err := writeIdentity(l.Identity, old); err != nil {
		t.Fatal(err)
	}
	id, err := hostd.Rehome(l, "https://new.example.test:7443")
	if err != nil {
		t.Fatal(err)
	}
	if id.Hub != "https://new.example.test:7443" || len(id.HubFallbacks) != 1 || id.HubFallbacks[0] != "https://old.example.test:7443" {
		t.Fatalf("rehomed: %+v", id)
	}
	again, err := hostd.Rehome(l, "https://new.example.test:7443")
	if err != nil {
		t.Fatal(err)
	}
	if len(again.HubFallbacks) != 0 {
		t.Fatalf("rehoming to the same address kept a fallback: %+v", again)
	}
}

// After a restore with --keep-address, rookery serve tells each host its
// own address, which drops the fallback to the old one.
func TestRehomePushDropsFallbacks(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "rehome")
	h := startServing(t, func(o *serve.Options) {
		o.HubURL = "https://new.example.test:7443"
		o.RehomeFile = marker
		o.RehomeEvery = 10 * time.Millisecond
	}, func(_ *host, o *hostd.Options) {
		o.Identity.Hub = "https://new.example.test:7443"
		o.Identity.HubFallbacks = []string{"https://old.example.test:7443"}
	})
	if err := os.WriteFile(marker, []byte("https://new.example.test:7443\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.e.Eventually("the host drops its fallback", func() bool {
		var id hostd.Identity
		b, err := os.ReadFile(filepath.Join(h.dir, "etc", "host.json"))
		if err != nil || json.Unmarshal(b, &id) != nil {
			return false
		}
		return id.Hub == "https://new.example.test:7443" && len(id.HubFallbacks) == 0
	})
	h.e.Eventually("the marker goes", func() bool {
		_, err := os.Stat(marker)
		return os.IsNotExist(err)
	})
}

// server move tells the connected hosts the new address and names the
// ones it could not reach.
func TestServerMoveNamesUnreachableHosts(t *testing.T) {
	h := startServing(t, func(o *serve.Options) { o.HubURL = "https://old.example.test:7443" }, nil)
	if _, err := h.e.State.Hosts().Create(h.e.Ctx, rk.Host{Name: "gone", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
	st := sval.New(h.ada.Session().PeerFacet("rookery.server"))
	in := st.MustStruct("Move", map[string]any{"to": "https://new.example.test:7443"})
	// The server's view of which hosts are connected can trail the host's
	// own connection by a status round, so ask until it counts web-1.
	var out map[string]any
	var hosts []any
	h.e.Eventually("the server counts web-1 as connected", func() bool {
		res, err := h.ada.Call(h.e.Ctx, "rookery.server", "Server.move", in)
		if err != nil {
			t.Fatal(err)
		}
		if out, err = st.Fields("MoveResult", res); err != nil {
			t.Fatal(err)
		}
		hosts = sval.List(out, "hosts")
		return len(hosts) == 1
	})
	moved, err := st.Fields("HostMoved", hosts[0])
	if err != nil {
		t.Fatal(err)
	}
	if moved["ok"] != true || moved["host"] != "web-1" {
		t.Fatalf("the moved host: %v", moved)
	}
	unreached := sval.List(out, "notConnected")
	if len(unreached) != 1 || unreached[0] != "gone" {
		t.Fatalf("not connected: %v", unreached)
	}
	h.e.Eventually("the host has the new address", func() bool {
		var id hostd.Identity
		b, err := os.ReadFile(filepath.Join(h.dir, "etc", "host.json"))
		if err != nil || json.Unmarshal(b, &id) != nil {
			return false
		}
		return id.Hub == "https://new.example.test:7443" && len(id.HubFallbacks) == 1 &&
			id.HubFallbacks[0] == "https://old.example.test:7443"
	})
}

func writeIdentity(path string, id *hostd.Identity) error {
	b, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
