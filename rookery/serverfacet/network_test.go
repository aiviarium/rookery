package serverfacet_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/store/storetest"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// set_edge_address asks the upgrade unit through a job; status names the
// edge and no mesh, and Server.removeMesh is gone
// (rookery.network.edge.set_edge_address_call).
func TestEdgeAddress(t *testing.T) {
	e := testenv.New(t)
	st := storetest.New(t)
	dir := t.TempDir()
	l := upgrade.Layout{Dir: filepath.Join(dir, "upgrade"), RequestDir: filepath.Join(dir, "upgrade", "request"), UnitDir: filepath.Join(dir, "units")}
	put(t, filepath.Join(l.UnitDir, install.UpgradePath), "")
	var who testenv.Actor
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}})
	fake := &fakeRestorer{}
	d := facet.Deps{State: st, Caller: who.Get, Upgrade: &upgrade.Channel{L: l}, Restore: fake,
		EdgeURL: "https://hub.example.test:7443", EdgeAddress: "203.0.113.7", EdgeName: "hub.example.test"}
	f, err := serverfacet.Build(d)
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	ty := testenv.Types(c, serverfacet.Name)
	var handler rk.JobHandler
	for _, j := range serverfacet.Jobs(d) {
		if j.Kind == serverfacet.NetworkKind {
			handler = j.Handler
		}
	}
	if handler == nil {
		t.Fatal("the network job is not registered")
	}
	runJob := func(res any) upgrade.Request {
		t.Helper()
		ref, err := ty.Fields("JobRef", res)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := ref["id"].(value.UUID)
		job, err := st.Jobs().Get(e.Ctx, [16]byte(id))
		if err != nil {
			t.Fatal(err)
		}
		fake.asked = upgrade.Request{}
		if _, err := handler.Run(e.Ctx, fakeRun{job: job}); err != nil {
			t.Fatal(err)
		}
		return fake.asked
	}

	if _, err := c.Call(e.Ctx, serverfacet.Name, "Server.setEdgeAddress", "hub.example.test"); code(err) != status.InvalidArgument {
		t.Fatalf("a name as the edge address: %v", err)
	}
	res, err := c.Call(e.Ctx, serverfacet.Name, "Server.setEdgeAddress", "198.51.100.20")
	if err != nil {
		t.Fatal(err)
	}
	if r := runJob(res); r.Action != upgrade.ActionEdge || r.EdgeAddress != "198.51.100.20" {
		t.Fatalf("asked %+v", r)
	}

	if _, err := c.Call(e.Ctx, serverfacet.Name, "Server.removeMesh", nil); err == nil {
		t.Fatal("Server.removeMesh still answers")
	}

	res, err = c.Call(e.Ctx, serverfacet.Name, "Server.status", nil)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := ty.Fields("ServerInfo", res)
	n, err := ty.Fields("ServerNetwork", info["network"])
	if err != nil {
		t.Fatal(err)
	}
	if sval.String(n, "edge") != "203.0.113.7" || sval.String(n, "hub") != "https://hub.example.test:7443" || !strings.HasPrefix(sval.String(n, "connect"), "sparrow://connect?") {
		t.Fatalf("network %v", n)
	}
	if _, ok := n["mesh"]; ok {
		t.Fatalf("network names a mesh: %v", n)
	}
}

// A relayed edge: status answers the link to the relay as its status
// file says, and a link that never ran is down.
func TestRelayStatus(t *testing.T) {
	e := testenv.New(t)
	st := storetest.New(t)
	var who testenv.Actor
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}})
	file := filepath.Join(t.TempDir(), "relay-status.json")
	d := facet.Deps{State: st, Caller: who.Get, EdgeURL: "https://hub.example.test:7443", EdgeAddress: "198.51.100.7", EdgeName: "hub.example.test",
		RelayStatusFile: file}
	f, err := serverfacet.Build(d)
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	ty := testenv.Types(c, serverfacet.Name)
	relayOf := func() map[string]any {
		t.Helper()
		res, err := c.Call(e.Ctx, serverfacet.Name, "Server.status", nil)
		if err != nil {
			t.Fatal(err)
		}
		info, _ := ty.Fields("ServerInfo", res)
		n, err := ty.Fields("ServerNetwork", info["network"])
		if err != nil {
			t.Fatal(err)
		}
		r, err := ty.Fields("RelayStatus", n["relay"])
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := relayOf(); r["up"] != false || sval.String(r, "address") != "198.51.100.7" || !strings.Contains(sval.String(r, "error"), "has not run") {
		t.Fatalf("a link that never ran: %v", r)
	}
	put(t, file, `{"address": "198.51.100.7", "up": true, "since": "2026-12-07T10:00:00Z", "transport": "quic", "version": "1.2.3"}`)
	if r := relayOf(); r["up"] != true || sval.String(r, "transport") != "quic" || sval.String(r, "version") != "1.2.3" || r["since"] == nil {
		t.Fatalf("a link that is up: %v", r)
	}
}
