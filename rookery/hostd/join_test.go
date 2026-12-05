//go:build linux

package hostd_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/internal/race"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/meshclient"
)

// TestJoin: an admin invites a host through rookery.hosts; the host joins
// the mesh with the invite, dials the hub over it as host.<id>, takes the
// mesh configuration Rookery pushes, and renews its certificate as
// itself. rookery.hosts reports it online.
func TestJoin(t *testing.T) {
	race.SkipNebula(t)
	t.Parallel()
	e := testenv.New(t)
	m := meshtest.New(t)
	ln, err := m.Control.Listen(meshtest.HubPort)
	if err != nil {
		t.Fatal(err)
	}
	pc, err := m.Control.ListenUDP(meshtest.HubPort)
	if err != nil {
		t.Fatal(err)
	}
	pin := e.ServeOver(ln, pc, nebcfg.HubName)
	o := e.ServeOptions()
	o.Mesh = e.MeshOptions(m, authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: pin})
	e.Serve(o, true)

	ada := e.Client(testenv.AdminToken)
	e.Eventually("ada sees rookery.hosts", func() bool { return testenv.Sees(ada, "rookery.hosts") })
	ht := sval.New(ada.Session().PeerFacet("rookery.hosts"))
	ctx, cancel := context.WithTimeout(e.Ctx, 40*time.Second)
	defer cancel()
	res, err := ada.Call(ctx, "rookery.hosts", "Hosts.invite", ht.MustStruct("HostInviteRequest", map[string]any{"name": "web-2",
		"type": ht.Enum("HostType.managed"), "features": []any{}, "labels": map[string]any{"env": "test"}}))
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := ht.Fields("HostInvited", res)
	iv, _ := ht.Fields("Invite", inv["invite"])
	hi, _ := ht.Fields("HostInfo", inv["host"])
	if ht.EnumName(hi["state"]) != "pending" || ht.EnumName(hi["level"]) != "manage" {
		t.Fatalf("invited: %v", hi)
	}
	if ud := sval.String(inv, "cloudInit"); !strings.HasPrefix(ud, "#cloud-config\n") || !strings.Contains(ud, "sh -s -- host "+sval.String(iv, "token")+"'") {
		t.Fatalf("cloudInit: %q", ud)
	}
	if js := sval.String(inv, "joinScript"); !strings.HasPrefix(js, "curl -fsSL ") || !strings.HasSuffix(js, " | sudo sh -s -- host "+sval.String(iv, "token")) {
		t.Fatalf("joinScript: %q", js)
	}
	if _, err := ada.Call(ctx, "rookery.hosts", "Hosts.invite", ht.MustStruct("HostInviteRequest", map[string]any{"name": "web-2",
		"type": ht.Enum("HostType.managed"), "features": []any{}, "labels": map[string]any{}})); err == nil {
		t.Fatal("a second host of the same name was invited")
	}

	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	start := time.Now()
	id, err := hostd.Join(ctx, sval.String(iv, "token"), hostd.JoinOptions{Layout: l, Hostname: "web-2", Listen: "127.0.0.1:0", Timers: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("joined in %v", time.Since(start).Round(time.Millisecond))
	hid := hi["id"].(value.UUID)
	if id.Node() != hostNode(hid) || id.Hub != "https://hub.mesh.internal:7443" {
		t.Fatalf("identity: %+v", id)
	}
	if _, err := hostd.Join(ctx, sval.String(iv, "token"), hostd.JoinOptions{Layout: l}); err == nil {
		t.Fatal("an enrolled host joined again")
	}
	mn, err := meshclient.Open(l.Mesh, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mn.Close()
	hubPin, err := tlspin.Parse(id.Pin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := hostd.New(hostd.Options{Layout: l, Version: "test", Log: e.Log, ProbeAfter: 100 * time.Millisecond,
		BackoffMin: 10 * time.Millisecond, BackoffMax: 100 * time.Millisecond,
		Dial: func(ctx context.Context) (transport.Conn, error) { return hubclient.Dial(ctx, id.Hub, hubPin, mn) }})
	if err != nil {
		t.Fatal(err)
	}
	rctx, stop := context.WithCancel(e.Ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(rctx) }()
	defer func() { stop(); <-done }()
	e.Eventually("ada sees the host", func() bool { return testenv.Sees(ada, id.Node()) })
	e.Eventually("rookery.hosts says it is online", func() bool {
		res, err := ada.Call(ctx, "rookery.hosts", "Hosts.get", hid)
		f, _ := ht.Fields("HostInfo", res)
		return err == nil && ht.EnumName(f["state"]) == "online"
	})
	t.Logf("online %v after the invite", time.Since(start).Round(time.Millisecond))
	hf := sval.New(ada.Session().PeerFacet(id.Node()))
	if _, err := ada.Call(ctx, id.Node(), "Host.status", nil); err != nil {
		t.Fatal(err)
	}
	// Rookery pushes the mesh configuration, which the host confirms.
	e.Eventually("the host takes the mesh configuration", func() bool {
		res, err := ada.Call(ctx, id.Node(), "Mesh.status", nil)
		f, _ := hf.Fields("MeshStatus", res)
		return err == nil && f["revision"].(uint64) > 0 && f["pending"] == nil
	})
	res, err = ada.Call(ctx, id.Node(), "Mesh.status", nil)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := hf.Fields("MeshStatus", res)
	res, err = ada.Call(ctx, id.Node(), "Mesh.renew", nil)
	if err != nil {
		t.Fatal(err)
	}
	ren, _ := hf.Fields("Renewed", res)
	if string(ren["fingerprint"].([]byte)) == string(before["fingerprint"].([]byte)) {
		t.Fatal("the renewal kept the certificate")
	}
	p, err := nebcfg.Load(filepath.Join(l.Mesh, nebcfg.FileName))
	if err != nil || p.Role != "host" || p.Blocklist == "" {
		t.Fatalf("the host's profile: %+v %v", p, err)
	}
}

func hostNode(id value.UUID) string { return authority.HostNode(id) }
