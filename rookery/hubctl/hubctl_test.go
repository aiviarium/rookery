package hubctl_test

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/names"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
)

func snapshot(t *testing.T, ac *admin.Client) *admin.Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := ac.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func grantsOf(t *testing.T, cfg *admin.Config) []admin.Grant {
	t.Helper()
	return cfg.Grants
}

func hasGrant(gs []admin.Grant, p, f string) bool {
	for _, g := range gs {
		if g.Principal == p && g.Target == f {
			return true
		}
	}
	return false
}

func desired(t *testing.T, e *testenv.Env) *admin.Config {
	d, err := hubctl.Desired(context.Background(), e.State, testenv.Issuer, "")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A fresh hub knows only its bootstrap administrator. Rookery adds its
// slice to the hub's document and commits the slice's as that
// administrator, confirms both, dials in as node rookery, and its facets
// are there for people with a grant.
func TestBootstrap(t *testing.T) {
	e := testenv.New(t)
	s, stop := e.Serve(e.ServeOptions(), true)
	ac := e.Admin()
	snap := snapshot(t, ac)
	if snap.State != admin.Confirmed || snap.Config.Nodes[hubctl.RookeryNode] == nil {
		t.Fatalf("the slice's document after bootstrap: %+v", snap)
	}
	if !snap.Config.Equal(desired(t, e)) {
		t.Fatal("the slice's document is not the computed one")
	}
	hd := snapshot(t, e.HubAdmin()).Config
	if hd.Slices[hubctl.SliceID] == nil || !hasGrant(grantsOf(t, hd), "node:rookery", hubctl.SliceFacet) || len(hd.Nodes) != 0 {
		t.Fatalf("the hub's document after bootstrap: %+v", hd)
	}
	if st := s.Status(); !st.Linked || !st.Leader || st.Commits != 1 {
		t.Fatalf("status after bootstrap: %+v", st)
	}
	ada := e.Client(testenv.AdminToken)
	e.Eventually("an admin sees rookery.hosts", func() bool { return testenv.Sees(ada, "rookery.hosts") })
	if testenv.Sees(e.Client(testenv.NobodyToken), "rookery.hosts") {
		t.Fatal("someone with no grant sees rookery.hosts")
	}
	// A second start dials straight in and commits nothing.
	stop()
	s2, _ := e.Serve(e.ServeOptions(), true)
	if st := s2.Status(); st.Commits != 0 || !st.Linked {
		t.Fatalf("status after a restart: %+v", st)
	}
	if snapshot(t, ac).Revision != snap.Revision {
		t.Fatal("a restart committed a new revision")
	}
	e.Eventually("an admin sees rookery.hosts again", func() bool { return testenv.Sees(ada, "rookery.hosts") })
}

// A commit that cuts node rookery off its slice is never confirmed, and
// the hub rolls it back by itself.
func TestCommitThatCutsRookeryOffRollsBack(t *testing.T) {
	e := testenv.New(t)
	var cut atomic.Bool
	o := e.ServeOptions()
	o.Hub.Mutate = func(c *admin.Config) {
		if !cut.Load() {
			return
		}
		delete(c.Nodes, hubctl.RookeryNode)
	}
	s, _ := e.Serve(o, true)
	ac := e.Admin()
	good := snapshot(t, ac)
	w, err := ac.Watch(e.Ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	cut.Store(true)
	s.Controller().Kick()
	rolledBack := false
	for !rolledBack {
		ev, err := w.Next(e.Ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ev.Revision != nil && ev.Revision.State == admin.RolledBack {
			rolledBack = true
		}
		if ev.Revision != nil && ev.Revision.State == admin.Confirmed && ev.Revision.Revision > good.Revision {
			if snapshot(t, ac).Config.Nodes[hubctl.RookeryNode] == nil {
				t.Fatal("a document without node rookery was confirmed")
			}
		}
	}
	cut.Store(false)
	e.Eventually("the hub holds the computed document again", func() bool {
		sn := snapshot(t, ac)
		return sn.State == admin.Confirmed && sn.Config.Equal(desired(t, e))
	})
	e.Eventually("node rookery is linked", func() bool { return s.Status().Linked })
}

// A confirmation slower than the window asked for, but within the
// controller's own timeouts, is not rolled back. Rolled back, a revision
// that added a host's node would cut off the host, which has linked.
func TestSlowConfirmationIsNotRolledBack(t *testing.T) {
	e := testenv.New(t)
	o := e.ServeOptions()
	o.Hub.ConfirmWithin, o.Hub.Timeout = 500*time.Millisecond, 2*time.Second
	var slow atomic.Bool
	o.Dial = func(ctx context.Context) (transport.Conn, error) {
		if slow.Load() {
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return e.Dial(ctx)
	}
	e.Serve(o, true)
	ac := e.Admin()
	before := snapshot(t, ac)
	w, err := ac.Watch(e.Ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	slow.Store(true)
	const studio = "host.0123456789abcdef0123456789abcdef"
	if _, err := hubctl.EnsureLink(e.Ctx, o.State, studio); err != nil {
		t.Fatal(err)
	}
	for {
		ev, err := w.Next(e.Ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ev.Revision == nil || ev.Revision.Revision <= before.Revision {
			continue
		}
		if ev.Revision.State == admin.RolledBack {
			t.Fatalf("revision %d was rolled back while it was being confirmed", ev.Revision.Revision)
		}
		if ev.Revision.State == admin.Confirmed {
			if snapshot(t, ac).Config.Nodes[studio] == nil {
				t.Fatalf("revision %d was confirmed without the host's node", ev.Revision.Revision)
			}
			return
		}
	}
}

// A slice document someone else commits is replaced by the computed one.
func TestForeignCommitIsOverwritten(t *testing.T) {
	e := testenv.New(t)
	e.Serve(e.ServeOptions(), true)
	ac := e.Admin()
	snap := snapshot(t, ac)
	foreign := snap.Config.Clone()
	foreign.Grants = append(foreign.Grants, admin.Grant{Principal: "user:mallory", Target: "rookery.hosts", Level: admin.LevelManage})
	rev, err := ac.Commit(e.Ctx, snap.Revision, foreign, 0)
	if err != nil {
		t.Fatal(err)
	}
	e.Eventually("the foreign document is replaced", func() bool {
		sn := snapshot(t, ac)
		return sn.Revision > rev && sn.State == admin.Confirmed && !hasGrant(grantsOf(t, sn.Config), "user:mallory", "rookery.hosts")
	})
}

// Changes that arrive together go into one commit.
func TestCommitsAreBatched(t *testing.T) {
	e := testenv.New(t)
	o := e.ServeOptions()
	o.Hub.MinInterval = 500 * time.Millisecond
	s, _ := e.Serve(o, true)
	before := s.Status().Commits
	p := e.State
	for i := 0; i < 50; i++ {
		if err := p.Grants().Put(e.Ctx, rk.Grant{Principal: fmt.Sprintf("user:u%d", i), Facet: "rookery.hosts", Level: "view"}); err != nil {
			t.Fatal(err)
		}
	}
	ac := e.Admin()
	e.Eventually("every grant is at the hub", func() bool {
		return hasGrant(grantsOf(t, snapshot(t, ac).Config), "user:u49", "rookery.hosts")
	})
	if n := s.Status().Commits - before; n > 2 {
		t.Fatalf("50 changes took %d commits, want at most 2", n)
	}
}

// rookery.hosts lists the store's hosts, with their states from the hub.
func TestHostsFacet(t *testing.T) {
	e := testenv.New(t)
	p := e.State
	h, err := p.Hosts().Create(e.Ctx, rk.Host{Name: "forge", Type: rk.HostNest, Labels: map[string]string{"site": "home"}})
	if err != nil {
		t.Fatal(err)
	}
	e.Serve(e.ServeOptions(), true)
	ada := e.Client(testenv.AdminToken)
	e.Eventually("an admin sees rookery.hosts", func() bool { return testenv.Sees(ada, "rookery.hosts") })
	ty := sval.New(conform.Facet(interfaces.Hosts, "rookery.hosts"))
	q := ty.MustStruct("HostQuery", map[string]any{"types": []any{}, "states": []any{}, "labels": map[string]any{}})
	out, err := ada.Call(e.Ctx, "rookery.hosts", "Hosts.list", q)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := ty.Fields("HostPage", out)
	hosts := sval.List(page, "hosts")
	if len(hosts) != 1 {
		t.Fatalf("list: %+v", page)
	}
	info, _ := ty.Fields("HostInfo", hosts[0])
	if info["name"] != "forge" || ty.EnumName(info["state"]) != "pending" || ty.EnumName(info["type"]) != "nest" ||
		sval.StringMap(info["labels"])["site"] != "home" || info["facet"] != "host."+hex.EncodeToString(h.ID[:]) {
		t.Fatalf("host: %+v", info)
	}
	got, err := ada.Call(e.Ctx, "rookery.hosts", "Hosts.get", value.UUID(h.ID))
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := ty.Fields("HostInfo", got); f["name"] != "forge" {
		t.Fatalf("get: %v", f)
	}
	if _, err := ada.Call(e.Ctx, "rookery.hosts", "Hosts.getByName", "nope"); err == nil {
		t.Fatal("getByName of a missing host succeeds")
	}
}

// A grant on host://<hex> becomes hub grants on the host's facet and its
// services' facets; the owner manages them.
func TestHostGrants(t *testing.T) {
	e := testenv.New(t)
	p := e.State
	ctx := context.Background()
	if err := p.HubLinks().Put(ctx, hubctl.NewLink(hubctl.RookeryNode)); err != nil {
		t.Fatal(err)
	}
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "web-1", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	hx := hex.EncodeToString(h.ID[:])
	if err := p.HubLinks().Put(ctx, hubctl.NewLink("host."+hx)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Access().Grant(ctx, rk.ResourceGrant{Resource: "host://" + hx, Principal: "user:mo", Level: rk.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if err := p.Access().SetOwner(ctx, "host://"+hx, "user:ola"); err != nil {
		t.Fatal(err)
	}
	gs := grantsOf(t, desired(t, e))
	for _, w := range []struct{ p, f string }{{"user:mo", "host." + hx + ".*"}, {"user:ola", "host." + hx + ".*"}} {
		if !hasGrant(gs, w.p, w.f) {
			t.Fatalf("no grant of %s on %s in %v", w.p, w.f, gs)
		}
	}
	for _, g := range gs {
		if g.Principal == "user:ola" && g.Target == "host."+hx+".*" && g.Level != admin.LevelManage {
			t.Fatalf("the owner holds %v", g.Level)
		}
	}
}

// A guest of a peer hub and a program with a key, each named by a grant on
// a space, get the hub grants to reach what that grant gives, and lose
// them with it.
func TestNamedGrants(t *testing.T) {
	e := testenv.New(t)
	p := e.State
	ctx := context.Background()
	if err := p.HubLinks().Put(ctx, hubctl.NewLink(hubctl.RookeryNode)); err != nil {
		t.Fatal(err)
	}
	const guest, program = "peer:hub-b/user:g1", "key:0a1b2c3d"
	for _, who := range []string{guest, program} {
		if _, err := p.Access().Grant(ctx, rk.ResourceGrant{Resource: "space://launch", Principal: who, Level: rk.LevelView}); err != nil {
			t.Fatal(err)
		}
	}
	gs := grantsOf(t, desired(t, e))
	for _, w := range []struct{ p, f string }{{guest, "rookery.spaces"}, {"node:hub-b", "rookery.spaces"}, {guest, "rookery.users"},
		{program, "rookery.spaces"}, {program, "rookery.data"}} {
		if !hasGrant(gs, w.p, w.f) {
			t.Fatalf("no grant of %s on %s in %v", w.p, w.f, gs)
		}
	}
	if hasGrant(gs, guest, "rookery.data") {
		t.Fatalf("a guest may call rookery.data: %v", gs)
	}
	for _, who := range []string{guest, program} {
		if err := p.Access().Revoke(ctx, "space://launch", who); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range grantsOf(t, desired(t, e)) {
		if g.Principal == guest || g.Principal == program || g.Principal == "node:hub-b" {
			t.Fatalf("a grant of %s stays after the last grant naming it: %v", g.Principal, g)
		}
	}
}

// The roles' levels everywhere come from the blanket grants.
func TestRoleLevel(t *testing.T) {
	ops := names.IssuerGroup(testenv.Issuer, "ops")
	for _, c := range []struct {
		groups []string
		facet  string
		want   rk.Level
	}{
		{[]string{testenv.AdminGroup}, "host.00ff", rk.LevelManage},
		{[]string{ops}, "host.00ff", rk.LevelManage},
		{[]string{ops}, "rookery.provisioners", rk.LevelUse},
		{[]string{testenv.MemberGroup, ops}, "rookery.provisioners", rk.LevelUse},
		{[]string{testenv.AdminGroup}, "rookery.provisioners", rk.LevelManage},
		// A member's grants are on single facets; Rookery checks their
		// level on each record.
		{[]string{testenv.MemberGroup}, "rookery.provisioners", rk.LevelNone},
		{[]string{testenv.MemberGroup}, "host.00ff", rk.LevelNone},
		{nil, "host.00ff", rk.LevelNone},
	} {
		if got := hubctl.RoleLevel(c.groups, c.facet); got != c.want {
			t.Errorf("RoleLevel(%v, %s) = %v, want %v", c.groups, c.facet, got, c.want)
		}
	}
}

// TestMemberBuiltinGrants is the desired document without the platform's
// facets: the members' grants name Rookery's own only.
func TestMemberBuiltinGrants(t *testing.T) {
	e := testenv.New(t)
	p := e.State
	if err := p.HubLinks().Put(context.Background(), hubctl.NewLink(hubctl.RookeryNode)); err != nil {
		t.Fatal(err)
	}
	gs := grantsOf(t, desired(t, e))
	wantUse := []string{
		"rookery.hosts", "rookery.provisioners", "rookery.machines", "rookery.services",
		"rookery.access", "rookery.jobs", "rookery.secrets", "rookery.accounts",
	}
	for _, f := range wantUse {
		if !hasGrant(gs, testenv.MemberGroup, f) {
			t.Errorf("the member group lacks grant on %s", f)
		}
		for _, g := range gs {
			if g.Principal == testenv.MemberGroup && g.Target == f && g.Level != admin.LevelUse {
				t.Errorf("the member group on %s has level %v, want use", f, g.Level)
			}
		}
	}
	if hasGrant(gs, "*", "rookery.mesh") {
		t.Error("* keeps a grant on the retired rookery.mesh")
	}
	// The platform's facets are Rookery's too: members use each of them.
	for _, f := range hubctl.PlatformFacets {
		if !hasGrant(gs, testenv.MemberGroup, f) {
			t.Errorf("the member group lacks a grant on %s", f)
		}
	}
	for _, excluded := range []string{"rookery.audit", "rookery.plugins", "rookery.profiles", "rookery.release", "rookery.*"} {
		if hasGrant(gs, testenv.MemberGroup, excluded) {
			t.Errorf("the member group is unexpectedly granted %s", excluded)
		}
	}
}

// Where nobody signs in, the one administrator, the hub's key holder,
// manages Rookery's facets and hosts, and the document names no group.
func TestAdministratorManagesWhereNobodySignsIn(t *testing.T) {
	e := testenv.New(t)
	if _, err := hubctl.EnsureLink(e.Ctx, e.State, hubctl.RookeryNode); err != nil {
		t.Fatal(err)
	}
	const admin1 = "key:0123456789abcdef"
	d, err := hubctl.Desired(e.Ctx, e.State, "", admin1)
	if err != nil {
		t.Fatal(err)
	}
	gs := grantsOf(t, d)
	for _, f := range []string{"rookery.*", "host.*"} {
		found := false
		for _, g := range gs {
			found = found || (g.Principal == admin1 && g.Target == f && g.Level == admin.LevelManage)
		}
		if !found {
			t.Errorf("the administrator has no manage grant on %s", f)
		}
		if hasGrant(gs, testenv.MemberGroup, f) {
			t.Errorf("a group is granted %s with no issuer", f)
		}
	}
}

// The document Rookery computes holds no interface documents (nodes bring
// their own), so it stays far below the least message a peer must take,
// however many releases of hosts link.
func TestDesiredHoldsNoInterfaceDocuments(t *testing.T) {
	e := testenv.New(t)
	if _, err := hubctl.EnsureLink(e.Ctx, e.State, hubctl.RookeryNode); err != nil {
		t.Fatal(err)
	}
	d := desired(t, e)
	for k := range d.Extensions {
		if strings.Contains(k, "interfaces") {
			t.Fatalf("the document has the extension %s", k)
		}
	}
	size := len(admin.EncodeValidateRequest(0, d))
	if limit := wire.DefaultMaxMessageSize / 32; size > limit {
		t.Fatalf("the bootstrap commit is %d bytes, over %d: it holds interface documents", size, limit)
	}
}

// Rookery's part of the hub's document: its slice and grants go in, the
// nodes and grants of its scope that a whole document of Rookery's held
// go out, and everything of the hub administrator's stays.
func TestHubDocument(t *testing.T) {
	old := admin.EmptyConfig()
	old.Nodes[hubctl.RookeryNode] = &admin.NodeConfig{Link: admin.DialIn("rk-1")}
	old.Nodes["host.0123"] = &admin.NodeConfig{Link: admin.DialIn("rk-2")}
	old.Nodes["tools"] = &admin.NodeConfig{Link: admin.DialIn(hub.EnrollSecretPrefix + "0123")}
	old.Slices = map[string]*admin.Slice{"acme": {Scope: []string{"acme.*"}}}
	old.Grants = []admin.Grant{
		{Principal: "node:rookery", Target: "sparrow.hub.admin", Level: admin.LevelManage},
		{Principal: "group:admin@old.example.com", Target: "sparrow.hub.enroll", Level: admin.LevelManage},
		{Principal: "group:ops@login.example.com", Target: "host.*", Level: admin.LevelManage},
		{Principal: "key:acme", Target: "sparrow.hub.slice.acme", Level: admin.LevelManage},
		{Principal: "user:ada@login.example.com", Target: "tools", Level: admin.LevelUse},
	}
	want := hubctl.HubDocument(old, testenv.Issuer)
	if want == nil {
		t.Fatal("no change")
	}
	if len(want.Nodes) != 1 || want.Nodes["tools"] == nil {
		t.Errorf("nodes: %v", want.NodeIDs())
	}
	if want.Slices["acme"] == nil || want.Slices[hubctl.SliceID] == nil {
		t.Errorf("slices: %v", want.Slices)
	}
	gs := grantsOf(t, want)
	for _, g := range [][2]string{{"node:rookery", hubctl.SliceFacet}, {"key:acme", "sparrow.hub.slice.acme"}, {"user:ada@login.example.com", "tools"}} {
		if !hasGrant(gs, g[0], g[1]) {
			t.Errorf("no grant of %s on %s", g[0], g[1])
		}
	}
	for _, g := range [][2]string{{"node:rookery", "sparrow.hub.admin"}, {"group:admin@old.example.com", "sparrow.hub.enroll"}, {"group:ops@login.example.com", "host.*"}} {
		if hasGrant(gs, g[0], g[1]) {
			t.Errorf("the grant of %s on %s stayed", g[0], g[1])
		}
	}
	if hubctl.HubDocument(want, testenv.Issuer) != nil {
		t.Error("a second pass changes the document")
	}
}
