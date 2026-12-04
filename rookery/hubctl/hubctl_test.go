package hubctl_test

import (
	"context"
	"encoding/hex"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/admin"
	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/transport"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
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

func grantsOf(t *testing.T, cfg *admin.Config) []hub.Grant {
	gs, err := hub.ParseGrants(cfg.Extensions[hub.PolicyExtension])
	if err != nil {
		t.Fatal(err)
	}
	return gs
}

func hasGrant(gs []hub.Grant, p, f string) bool {
	for _, g := range gs {
		if g.Principal == p && g.Facet == f {
			return true
		}
	}
	return false
}

func desired(t *testing.T, e *testenv.Env) *admin.Config {
	d, err := hubctl.Desired(context.Background(), e.Backend.Open())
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
		gs, _ := hub.ParseGrants(c.Extensions[hub.PolicyExtension])
		var keep []hub.Grant
		for _, g := range gs {
			if g.Facet != "sparrow.hub.admin" {
				keep = append(keep, g)
			}
		}
		c.Extensions[hub.PolicyExtension] = hub.EncodeGrants(keep)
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
	if _, err := hubctl.EnsureLink(e.Ctx, o.Platform, studio); err != nil {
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
	foreign.Extensions[hub.PolicyExtension] = hub.EncodeGrants(append(grantsOf(t, foreign),
		hub.Grant{Principal: "user:mallory", Facet: "*", Level: hub.LevelManage}))
	rev, err := ac.Commit(e.Ctx, snap.Revision, foreign, 0)
	if err != nil {
		t.Fatal(err)
	}
	e.Eventually("the foreign document is replaced", func() bool {
		sn := snapshot(t, ac)
		return sn.Revision > rev && sn.State == admin.Confirmed && !hasGrant(grantsOf(t, sn.Config), "user:mallory", "*")
	})
}

// Changes that arrive together go into one commit.
func TestCommitsAreBatched(t *testing.T) {
	e := testenv.New(t)
	o := e.ServeOptions()
	o.Hub.MinInterval = 500 * time.Millisecond
	s, _ := e.Serve(o, true)
	before := s.Status().Commits
	p := e.Backend.Open()
	for i := 0; i < 50; i++ {
		if err := p.Grants().Put(e.Ctx, api.Grant{Principal: fmt.Sprintf("user:u%d", i), Facet: "rookery.hosts", Level: "view"}); err != nil {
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

// Only the leader dials in; a standby takes over once the leader goes.
func TestLeaderHandoff(t *testing.T) {
	e := testenv.New(t)
	a, stopA := e.Serve(e.ServeOptions(), true)
	b, _ := e.Serve(e.ServeOptions(), false)
	time.Sleep(200 * time.Millisecond)
	if st := b.Status(); st.Leader || st.Linked {
		t.Fatalf("a standby leads or holds the hub link: %+v", st)
	}
	if !a.Status().Linked {
		t.Fatal("the leader holds no hub link")
	}
	ada := e.Client(testenv.AdminToken)
	stopA()
	select {
	case <-b.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the standby did not take over within 10 s")
	}
	if st := b.Status(); !st.Leader || !st.Linked {
		t.Fatalf("the new leader: %+v", st)
	}
	e.Eventually("rookery.hosts is back", func() bool { return testenv.Sees(ada, "rookery.hosts") })
	// A leader whose lock breaks drops the link at once, and takes the
	// lock again as the only server left: a new term, which a poll sees
	// even when the drop and the new link fall between two polls.
	term := b.Status().Since
	e.Backend.Depose()
	e.Eventually("the deposed leader leads again in a new term", func() bool {
		st := b.Status()
		return st.Linked && st.Since.After(term)
	})
}

// rookery.hosts lists the store's hosts, with their states from the hub.
func TestHostsFacet(t *testing.T) {
	e := testenv.New(t)
	p := e.Backend.Open()
	h, err := p.Hosts().Create(e.Ctx, api.Host{Name: "forge", Type: api.HostNest, Labels: map[string]string{"site": "home"}})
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
	p := e.Backend.Open()
	ctx := context.Background()
	if err := p.HubLinks().Put(ctx, hubctl.NewLink(hubctl.RookeryNode)); err != nil {
		t.Fatal(err)
	}
	h, err := p.Hosts().Create(ctx, api.Host{Name: "web-1", Type: api.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	hx := hex.EncodeToString(h.ID[:])
	if err := p.HubLinks().Put(ctx, hubctl.NewLink("host."+hx)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Access().Grant(ctx, api.ResourceGrant{Resource: "host://" + hx, Principal: "user:mo", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if err := p.Access().SetOwner(ctx, "host://"+hx, "user:ola"); err != nil {
		t.Fatal(err)
	}
	gs := grantsOf(t, desired(t, e))
	for _, w := range []struct{ p, f string }{{"user:mo", "host." + hx}, {"user:mo", "host." + hx + ".*"}, {"user:ola", "host." + hx}} {
		if !hasGrant(gs, w.p, w.f) {
			t.Fatalf("no grant of %s on %s in %v", w.p, w.f, gs)
		}
	}
	for _, g := range gs {
		if g.Principal == "user:ola" && g.Facet == "host."+hx && g.Level != hub.LevelManage {
			t.Fatalf("the owner holds %v", g.Level)
		}
	}
}

// The roles' levels everywhere come from the blanket grants.
func TestRoleLevel(t *testing.T) {
	for _, c := range []struct {
		groups []string
		facet  string
		want   api.Level
	}{
		{[]string{"group:admin"}, "host.00ff", api.LevelManage},
		{[]string{"group:ops"}, "host.00ff", api.LevelManage},
		{[]string{"group:ops"}, "rookery.provisioners", api.LevelUse},
		{[]string{"group:member", "group:ops"}, "rookery.provisioners", api.LevelUse},
		{[]string{"group:admin"}, "rookery.provisioners", api.LevelManage},
		// A member's grants are on single facets; Rookery checks their
		// level on each record.
		{[]string{"group:member"}, "rookery.provisioners", api.LevelNone},
		{[]string{"group:member"}, "host.00ff", api.LevelNone},
		{nil, "host.00ff", api.LevelNone},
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

func TestMemberBuiltinGrants(t *testing.T) {
	e := testenv.New(t)
	p := e.Backend.Open()
	if err := p.HubLinks().Put(context.Background(), hubctl.NewLink(hubctl.RookeryNode)); err != nil {
		t.Fatal(err)
	}
	gs := grantsOf(t, desired(t, e))
	wantUse := []string{
		"rookery.hosts", "rookery.provisioners", "rookery.machines", "rookery.services",
		"rookery.p.*", "rookery.console",
		"rookery.access", "rookery.blobs", "rookery.connections", "rookery.data",
		"rookery.documents", "rookery.entities", "rookery.events", "rookery.issues",
		"rookery.jobs", "rookery.messages", "rookery.notify", "rookery.schedules",
		"rookery.secrets", "rookery.settings", "rookery.sources", "rookery.spaces",
		"rookery.storage", "rookery.topics", "rookery.users",
	}
	for _, f := range wantUse {
		if !hasGrant(gs, "group:member", f) {
			t.Errorf("group:member lacks grant on %s", f)
		}
		for _, g := range gs {
			if g.Principal == "group:member" && g.Facet == f && g.Level != hub.LevelUse {
				t.Errorf("group:member on %s has level %v, want use", f, g.Level)
			}
		}
	}
	if !hasGrant(gs, "*", "rookery.mesh") {
		t.Error("* lacks grant on rookery.mesh")
	}
	for _, excluded := range []string{"rookery.audit", "rookery.plugins", "rookery.profiles", "rookery.release", "rookery.*"} {
		if hasGrant(gs, "group:member", excluded) {
			t.Errorf("group:member unexpectedly granted %s", excluded)
		}
	}
}
