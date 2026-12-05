package facet_test

import (
	"context"
	"testing"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func TestIsAdmin(t *testing.T) {
	for _, c := range []struct {
		a    rk.Actor
		want bool
	}{
		{rk.Actor{Principal: "local", Local: true}, true},
		{rk.System, true},
		{rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}}, true},
		{rk.Actor{Principal: testenv.MemberPrincipal, Groups: []string{testenv.MemberGroup}}, false},
		{rk.Actor{Principal: testenv.AdminPrincipal}, false},
		// The admin group of another issuer is not this person's.
		{rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{"group:admin@other.example.test"}}, false},
		// A plugin acting for an administrator is not one.
		{rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}, Plugin: "demo"}, false},
	} {
		if got := facet.IsAdmin(c.a); got != c.want {
			t.Errorf("IsAdmin(%+v) = %v", c.a, got)
		}
	}
}

func TestPluginMay(t *testing.T) {
	a := rk.Actor{Plugin: "demo", Permissions: []string{"jobs"}}
	for facetName, want := range map[string]bool{"rookery.jobs": true, "rookery.audit": true, "rookery.secrets": false,
		"rookery.hosts": false, "rookery.access": false, "rookery.machines": false} {
		if err := facet.PluginMay(a, facetName, "X.y"); (err == nil) != want {
			t.Errorf("a plugin with jobs calls %s: %v", facetName, err)
		}
	}
	a.Permissions = []string{"secrets:read", "hosts:view"}
	for _, f := range []string{"rookery.secrets", "rookery.hosts"} {
		if err := facet.PluginMay(a, f, "X.y"); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// The level is the highest the principal, a forwarded group and * hold.
func TestAccessLevel(t *testing.T) {
	ctx := context.Background()
	p := statetest.New(t)
	d := facet.Deps{State: p}
	const res = "host://00000000000000000000000000000001"
	a := rk.Actor{Principal: "user:mo", Groups: []string{"group:member", "group:ops"}}
	level := func() rk.Level {
		t.Helper()
		l, err := d.AccessLevel(ctx, a, res)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	grant := func(who string, l rk.Level) {
		t.Helper()
		if _, err := p.Access().Grant(ctx, rk.ResourceGrant{Resource: res, Principal: who, Level: l}); err != nil {
			t.Fatal(err)
		}
	}
	if l := level(); l != rk.LevelNone {
		t.Fatalf("with no grant: %v", l)
	}
	grant("*", rk.LevelView)
	if l := level(); l != rk.LevelView {
		t.Fatalf("a grant to *: %v", l)
	}
	grant("group:ops", rk.LevelManage)
	if l := level(); l != rk.LevelManage {
		t.Fatalf("a grant to a group: %v", l)
	}
	grant("group:ops", rk.LevelUse)
	grant("user:mo", rk.LevelUse)
	if l := level(); l != rk.LevelUse {
		t.Fatalf("the principal and a group: %v", l)
	}
	if l, _ := d.AccessLevel(ctx, rk.Actor{Principal: "user:ola", Groups: []string{"group:other"}}, res); l != rk.LevelView {
		t.Fatalf("someone else: %v", l)
	}
}
