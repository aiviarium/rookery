package facet_test

import (
	"context"
	"testing"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store/storetest"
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
	// No plugin code runs on the server, so no permission lets it call a facet;
	// the audit facet is free because what it holds is the plugin's own.
	a := rk.Actor{Plugin: "demo", Permissions: []string{"machines:apply"}}
	for facetName, want := range map[string]bool{"rookery.audit": true, "rookery.jobs": false, "rookery.secrets": false,
		"rookery.hosts": false, "rookery.access": false, "rookery.machines": false} {
		if err := facet.PluginMay(a, facetName, "X.y"); (err == nil) != want {
			t.Errorf("a plugin calls %s: %v", facetName, err)
		}
	}
}

// The level is that of the principal set: the principal, the groups the
// hub forwarded and the groups of Rookery's that hold them, and * for all.
func TestAccessLevel(t *testing.T) {
	ctx := context.Background()
	p := storetest.New(t)
	d := facet.Deps{State: p}
	const (
		res = "host://00000000000000000000000000000001"
		ops = "group:ops@login.example.test"
	)
	a := rk.Actor{Principal: "user:mo@login.example.test", Groups: []string{"group:member@login.example.test", ops}}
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
	grant(ops, rk.LevelManage)
	if l := level(); l != rk.LevelManage {
		t.Fatalf("a grant to a forwarded group: %v", l)
	}
	grant(ops, rk.LevelUse)
	grant("user:mo@login.example.test", rk.LevelUse)
	if l := level(); l != rk.LevelUse {
		t.Fatalf("the principal and a group: %v", l)
	}
	if l, _ := d.AccessLevel(ctx, rk.Actor{Principal: "user:ola@login.example.test", Groups: []string{"group:other@login.example.test"}}, res); l != rk.LevelView {
		t.Fatalf("someone else: %v", l)
	}
	// A group of Rookery's that holds a forwarded group reaches its callers.
	if _, err := p.Platform().Users().Seen(ctx, "user:root"); err != nil {
		t.Fatal(err)
	}
	crew, err := p.Platform().Groups().Create(ctx, "crew", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Platform().Groups().AddMember(ctx, crew.Principal, ops); err != nil {
		t.Fatal(err)
	}
	grant(ops, rk.LevelView)
	grant(crew.Principal, rk.LevelManage)
	if l := level(); l != rk.LevelManage {
		t.Fatalf("a grant to a group of Rookery's that holds a forwarded group: %v", l)
	}
	a.Groups = []string{"group:member@login.example.test"}
	if l := level(); l != rk.LevelUse {
		t.Fatalf("the forwarded group missing: %v", l)
	}
	// A group the hub names with no issuer is no one's group.
	a.Groups = []string{"group:ops"}
	grant("group:ops", rk.LevelManage)
	if l := level(); l != rk.LevelUse {
		t.Fatalf("a group with no issuer: %v", l)
	}
}
