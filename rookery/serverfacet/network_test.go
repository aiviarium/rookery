package serverfacet_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/state/statetest"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// set_edge_address and remove_mesh ask the upgrade unit through a job;
// remove_mesh refuses while a host hasn't moved, unless forced, and
// answers at once without a mesh. status names the edge and the move.
func TestEdgeAndMeshRemoval(t *testing.T) {
	e := testenv.New(t)
	st := statetest.New(t)
	dir := t.TempDir()
	l := upgrade.Layout{Dir: filepath.Join(dir, "upgrade"), RequestDir: filepath.Join(dir, "upgrade", "request"), UnitDir: filepath.Join(dir, "units")}
	put(t, filepath.Join(l.UnitDir, install.UpgradePath), "")
	var who testenv.Actor
	who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}})
	fake := &fakeRestorer{}
	var mesh *authority.Authority
	move := &facet.MeshMove{Moved: []string{"web-1"}, Waiting: []facet.HostWaiting{{Host: "web-2", Reason: facet.WaitingOffline}}}
	d := facet.Deps{State: st, Caller: who.Get, Upgrade: &upgrade.Channel{L: l}, Restore: fake,
		EdgeURL: "https://hub.example.test:7443", EdgeAddress: "203.0.113.7", EdgeName: "hub.example.test",
		Mesh: func() *authority.Authority { return mesh }, MeshMove: func() *facet.MeshMove { return move }}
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

	// No mesh: nothing to remove.
	res, err = c.Call(e.Ctx, serverfacet.Name, "Server.removeMesh", ty.MustStruct("RemoveMesh", map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := ty.Fields("RemoveMeshResult", res); len(sval.List(r, "notMoved")) != 0 || r["job"] != nil {
		t.Fatalf("without a mesh: %v", r)
	}

	mesh = new(authority.Authority)
	if _, err := c.Call(e.Ctx, serverfacet.Name, "Server.removeMesh", ty.MustStruct("RemoveMesh", map[string]any{})); code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "web-2") {
		t.Fatalf("a host hasn't moved: %v", err)
	}
	res, err = c.Call(e.Ctx, serverfacet.Name, "Server.removeMesh", ty.MustStruct("RemoveMesh", map[string]any{"force": true}))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := ty.Fields("RemoveMeshResult", res)
	if left := sval.List(r, "notMoved"); len(left) != 1 || left[0] != "web-2" {
		t.Fatalf("not moved %v", left)
	}
	if a := runJob(r["job"]); a.Action != upgrade.ActionRemoveMesh {
		t.Fatalf("asked %+v", a)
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
	m, err := ty.Fields("MeshMove", n["mesh"])
	if err != nil {
		t.Fatal(err)
	}
	if moved := sval.List(m, "moved"); len(moved) != 1 || len(sval.List(m, "waiting")) != 1 {
		t.Fatalf("move %v", m)
	}

	// A mesh without an edge: the hosts can't move, and problems says so.
	move = &facet.MeshMove{Moved: []string{}, Waiting: []facet.HostWaiting{{Host: "web-2", Reason: facet.WaitingLinking}}, Blocked: "this server has no edge address"}
	res, err = c.Call(e.Ctx, serverfacet.Name, "Server.problems", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := res.([]any)
	if len(list) == 0 {
		t.Fatal("no problem for a mesh without an edge")
	}
	if p, _ := ty.Fields("ServerProblem", list[0]); !strings.Contains(sval.String(p, "message"), "no edge address") {
		t.Fatalf("problem %v", p)
	}
}

// A relayed edge: status answers the link to the relay as its status
// file says, and a link that never ran is down.
func TestRelayStatus(t *testing.T) {
	e := testenv.New(t)
	st := statetest.New(t)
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
