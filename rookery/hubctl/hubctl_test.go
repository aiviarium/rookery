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

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hubctl"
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
	d, err := hubctl.Desired(context.Background(), e.State, testenv.Issuer)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A fresh hub knows only its bootstrap administrator. Rookery commits the
// document as that administrator, confirms it, dials in as node rookery,
// and its facets are there for people with a grant.
func TestBootstrap(t *testing.T) {
	e := testenv.New(t)
	s, stop := e.Serve(e.ServeOptions(), true)
	ac := e.Admin()
	snap := snapshot(t, ac)
	if snap.State != admin.Confirmed || snap.Config.Nodes[hubctl.RookeryNode] == nil {
		t.Fatalf("the hub's document after bootstrap: %+v", snap)
	}
	if !hasGrant(grantsOf(t, snap.Config), "node:rookery", "sparrow.hub.admin") {
		t.Fatal("node rookery has no grant on sparrow.hub.admin")
	}
	if !snap.Config.Equal(desired(t, e)) {
		t.Fatal("the hub's document is not the computed one")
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

// A commit that cuts node rookery off the admin facet is never confirmed,
// and the hub rolls it back by itself.
func TestCommitThatCutsRookeryOffRollsBack(t *testing.T) {
	e := testenv.New(t)
	var cut atomic.Bool
	o := e.ServeOptions()
	o.Hub.Mutate = func(c *admin.Config) {
		if !cut.Load() {
			return
		}
		var keep []admin.Grant
		for _, g := range c.Grants {
			if g.Target != "sparrow.hub.admin" {
				keep = append(keep, g)
			}
		}
		c.Grants = keep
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
			if c := snapshot(t, ac).Config; !hasGrant(grantsOf(t, c), "node:rookery", "sparrow.hub.admin") {
				t.Fatal("a document without node rookery's admin grant was confirmed")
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

// A document someone else commits is replaced by the computed one.
func TestForeignCommitIsOverwritten(t *testing.T) {
	e := testenv.New(t)
	e.Serve(e.ServeOptions(), true)
	ac := e.Admin()
	snap := snapshot(t, ac)
	foreign := snap.Config.Clone()
	foreign.Grants = append(foreign.Grants, admin.Grant{Principal: "user:mallory", Target: "*", Level: admin.LevelManage})
	rev, err := ac.Commit(e.Ctx, snap.Revision, foreign, 0)
	if err != nil {
		t.Fatal(err)
	}
	e.Eventually("the foreign document is replaced", func() bool {
		sn := snapshot(t, ac)
		return sn.Revision > rev && sn.State == admin.Confirmed && !hasGrant(grantsOf(t, sn.Config), "user:mallory", "*")
	})
}

// A slice a hub administrator added, and the grant that lets its
// controller in, survive Rookery's next commit; a stray grant does not.
func TestSlicesAreKept(t *testing.T) {
	e := testenv.New(t)
	e.Serve(e.ServeOptions(), true)
	ac := e.Admin()
	snap := snapshot(t, ac)
	foreign := snap.Config.Clone()
	foreign.Slices = map[string]*admin.Slice{"acme": {Scope: []string{"acme.*"}}}
	foreign.Grants = append(foreign.Grants,
		admin.Grant{Principal: "key:acme-controller", Target: "sparrow.hub.slice.acme", Level: admin.LevelManage},
		admin.Grant{Principal: "user:mallory", Target: "*", Level: admin.LevelManage})
	rev, err := ac.Commit(e.Ctx, snap.Revision, foreign, 0)
	if err != nil {
		t.Fatal(err)
	}
	e.Eventually("Rookery commits its document again", func() bool {
		sn := snapshot(t, ac)
		return sn.Revision > rev && sn.State == admin.Confirmed && !hasGrant(grantsOf(t, sn.Config), "user:mallory", "*")
	})
	sn := snapshot(t, ac)
	if sl := sn.Config.Slices["acme"]; sl == nil || len(sl.Scope) != 1 || sl.Scope[0] != "acme.*" {
		t.Errorf("the slice: %v", sn.Config.Slices)
	}
	if !hasGrant(grantsOf(t, sn.Config), "key:acme-controller", "sparrow.hub.slice.acme") {
		t.Error("the slice controller's grant was dropped")
	}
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

// Nodes the hub adopted through enrollment stay in the document Rookery
// commits; other nodes it does not know are removed.
func TestEnrolledNodesAreKept(t *testing.T) {
	e := testenv.New(t)
	e.Serve(e.ServeOptions(), true)
	ac := e.Admin()
	for _, s := range []string{hub.EnrollSecretPrefix + "0123", "other"} {
		if err := ac.SetSecret(e.Ctx, s, []byte("value of "+s)); err != nil {
			t.Fatal(err)
		}
	}
	snap := snapshot(t, ac)
	foreign := snap.Config.Clone()
	foreign.Nodes["tools"] = &admin.NodeConfig{Link: admin.DialIn(hub.EnrollSecretPrefix + "0123")}
	foreign.Nodes["stray"] = &admin.NodeConfig{Link: admin.DialIn("other")}
	rev, err := ac.Commit(e.Ctx, snap.Revision, foreign, 0)
	if err != nil {
		t.Fatal(err)
	}
	e.Eventually("the document is Rookery's again", func() bool {
		sn := snapshot(t, ac)
		return sn.Revision > rev && sn.State == admin.Confirmed && sn.Config.Nodes["stray"] == nil
	})
	if snapshot(t, ac).Config.Nodes["tools"] == nil {
		t.Fatal("the enrolled node was dropped")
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
		"rookery.p.*", "rookery.console",
		"rookery.access", "rookery.jobs", "rookery.secrets",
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
	if !hasGrant(gs, "*", "rookery.mesh") {
		t.Error("* lacks grant on rookery.mesh")
	}
	// The platform's facets are not Rookery's: the document grants nothing
	// on them.
	for _, gone := range []string{"rookery.blobs", "rookery.data", "rookery.documents", "rookery.entities",
		"rookery.events", "rookery.issues", "rookery.messages", "rookery.notify", "rookery.settings",
		"rookery.sources", "rookery.spaces", "rookery.storage", "rookery.topics", "rookery.users"} {
		for _, g := range gs {
			if g.Target == gone {
				t.Errorf("the document grants %s on %s, which Rookery no longer serves", g.Principal, gone)
			}
		}
	}
	for _, excluded := range []string{"rookery.audit", "rookery.plugins", "rookery.profiles", "rookery.release", "rookery.*"} {
		if hasGrant(gs, testenv.MemberGroup, excluded) {
			t.Errorf("the member group is unexpectedly granted %s", excluded)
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
