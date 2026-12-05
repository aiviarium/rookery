package accessfacet_test

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/accessfacet"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func TestImplementsInterface(t *testing.T) {
	f, err := accessfacet.Build(facet.Deps{State: statetest.New(t),
		Caller: func(context.Context, *session.ServerCall) rk.Actor { return rk.System }})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Access)
}

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return status.OK
}

// Granting and revoking on host://<hex> changes the hub's document: the
// host's facet gets, or loses, a grant for the principal. Whoever manages
// the host may do it; a member without that may not.
func TestGrantAndRevokeChangeTheHubDocument(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	p := o.State
	ctx := e.Ctx
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "web-1", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	hx := hex.EncodeToString(h.ID[:])
	node := "host." + hx
	if err := p.HubLinks().Put(ctx, hubctl.NewLink(node)); err != nil {
		t.Fatal(err)
	}
	e.Serve(o, true)
	ac := e.Admin()
	granted := func(principal string) bool {
		s, err := ac.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		gs, err := hub.ParseGrants(s.Config.Extensions[hub.PolicyExtension])
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range gs {
			if g.Principal == principal && g.Facet == node {
				return true
			}
		}
		return false
	}
	ada, mo := e.Client(testenv.AdminToken), e.Client(testenv.MemberToken)
	e.Eventually("clients see rookery.access", func() bool { return testenv.Sees(ada, "rookery.access") && testenv.Sees(mo, "rookery.access") })
	res := facet.HostResource(h.ID)
	grant := func(level string) func(*sval.Types) any {
		return func(t *sval.Types) any {
			return t.MustStruct("GrantRequest", map[string]any{"resource": res, "principal": "user:ola", "level": t.Enum("Level." + level)})
		}
	}
	revoke := func(t *sval.Types) any {
		return t.MustStruct("RevokeRequest", map[string]any{"resource": res, "principal": "user:ola"})
	}
	if granted("user:ola") {
		t.Fatal("user:ola holds a grant before any")
	}
	if _, err := e.Call(mo, "rookery.access", "Access.grant", grant("use")); code(err) != status.PermissionDenied {
		t.Fatalf("a member without manage grants: %v", err)
	}
	if _, err := e.Call(ada, "rookery.access", "Access.grant", grant("use")); err != nil {
		t.Fatal(err)
	}
	e.Eventually("the hub document grants user:ola the host", func() bool { return granted("user:ola") })
	if l, err := p.Access().Level(ctx, "user:ola", res); err != nil || l != rk.LevelUse {
		t.Fatalf("the level user:ola holds: %v, %v", l, err)
	}
	// Someone who manages the host grants on it too.
	if _, err := p.Access().Grant(ctx, rk.ResourceGrant{Resource: res, Principal: "user:mo", Level: rk.LevelManage}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Call(mo, "rookery.access", "Access.grant", grant("view")); err != nil {
		t.Fatalf("a manager grants: %v", err)
	}
	if _, err := e.Call(ada, "rookery.access", "Access.revoke", revoke); err != nil {
		t.Fatal(err)
	}
	e.Eventually("the hub document loses user:ola's grant", func() bool { return !granted("user:ola") })
	if _, err := e.Call(ada, "rookery.access", "Access.revoke", revoke); code(err) != status.NotFound {
		t.Fatalf("revoking what is not there: %v", err)
	}
	// The audit record says who did what.
	page, err := p.Audit().List(ctx, rk.AuditQuery{Actions: []string{"rookery.access.*"}})
	if err != nil || len(page.Entries) < 3 {
		t.Fatalf("audit entries: %v, %v", page.Entries, err)
	}
}

// A forwarded group or * in a grant counts for everyone in it, and a
// member sees the level it gives.
func TestGroupGrantsCount(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	p := o.State
	ctx := e.Ctx
	e.Serve(o, true)
	mo := e.Client(testenv.MemberToken)
	e.Eventually("members see rookery.access", func() bool { return testenv.Sees(mo, "rookery.access") })
	level := func(res string) string {
		t.Helper()
		out, err := e.Call(mo, "rookery.access", "Access.level", func(*sval.Types) any { return res })
		if err != nil {
			t.Fatal(err)
		}
		ty := testenv.Types(mo, "rookery.access")
		m, err := ty.Fields("Held", out)
		if err != nil {
			t.Fatal(err)
		}
		if m["level"] == nil {
			return ""
		}
		return ty.EnumName(m["level"])
	}
	if l := level("host://00000000000000000000000000000001"); l != "" {
		t.Fatalf("a level with no grant: %q", l)
	}
	if _, err := p.Access().Grant(ctx, rk.ResourceGrant{Resource: "host://00000000000000000000000000000001", Principal: "group:member", Level: rk.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if l := level("host://00000000000000000000000000000001"); l != "use" {
		t.Fatalf("a member's level on a resource granted to group:member: %q", l)
	}
	if _, err := p.Access().Grant(ctx, rk.ResourceGrant{Resource: "host://00000000000000000000000000000002", Principal: "*", Level: rk.LevelView}); err != nil {
		t.Fatal(err)
	}
	if l := level("host://00000000000000000000000000000002"); l != "view" {
		t.Fatalf("a level granted to *: %q", l)
	}
}
