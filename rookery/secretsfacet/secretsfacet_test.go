package secretsfacet_test

import (
	"context"
	"errors"
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/secretsfacet"
	"github.com/aiviarium/rookery/rookery/services"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func TestImplementsInterface(t *testing.T) {
	f, err := secretsfacet.Build(facet.Deps{State: statetest.New(t),
		Caller: func(context.Context, *session.ServerCall) rk.Actor { return rk.System }})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Secrets)
}

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return status.OK
}

func key(t *sval.Types, ns, name, scope string) any {
	return t.MustStruct("SecretKey", map[string]any{"namespace": ns, "name": name, "scope": t.Enum("SecretScope." + scope)})
}

func set(ns, name, scope, value string) func(*sval.Types) any {
	return func(t *sval.Types) any {
		return t.MustStruct("SetSecret", map[string]any{"key": key(t, ns, name, scope), "value": []byte(value)})
	}
}

// An administrator sets a service's secrets, which the services' jobs read
// from the state; a member may not, and Rookery's own namespace is not
// served to people.
func TestServiceSecrets(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	p := o.State
	e.Serve(o, true)
	ada, mo := e.Client(testenv.AdminToken), e.Client(testenv.MemberToken)
	e.Eventually("clients see rookery.secrets", func() bool { return testenv.Sees(ada, "rookery.secrets") && testenv.Sees(mo, "rookery.secrets") })
	ns := services.SecretNamespace

	if _, err := e.Call(ada, "rookery.secrets", "Secrets.set", set(ns, "web-token", "global", "t0ken$")); err != nil {
		t.Fatalf("an administrator sets a service's secret: %v", err)
	}
	v, err := p.Secrets().Get(e.Ctx, rk.SecretKey{Namespace: ns, Name: "web-token"})
	if err != nil || string(v) != "t0ken$" {
		t.Fatalf("the stored secret: %q, %v", v, err)
	}
	if _, err := e.Call(mo, "rookery.secrets", "Secrets.set", set(ns, "web-token", "global", "other")); code(err) != status.PermissionDenied {
		t.Fatalf("a member sets a service's secret: %v", err)
	}
	if _, err := e.Call(mo, "rookery.secrets", "Secrets.get", func(t *sval.Types) any { return key(t, ns, "web-token", "global") }); code(err) != status.PermissionDenied {
		t.Fatalf("a member reads a service's secret: %v", err)
	}
	if v, _ := p.Secrets().Get(e.Ctx, rk.SecretKey{Namespace: ns, Name: "web-token"}); string(v) != "t0ken$" {
		t.Fatalf("a refused call changed the secret to %q", v)
	}
	// Rookery's own namespace, for no one reaching it from the hub.
	for _, c := range []struct {
		who  string
		name string
	}{{"ada", "mesh-ca"}, {"mo", "mesh-ca"}} {
		n := ada
		if c.who == "mo" {
			n = mo
		}
		if _, err := e.Call(n, "rookery.secrets", "Secrets.set", set(rk.RookeryNamespace, c.name, "global", "x")); code(err) != status.PermissionDenied {
			t.Fatalf("%s sets a secret of namespace rookery: %v", c.who, err)
		}
		if _, err := e.Call(n, "rookery.secrets", "Secrets.get", func(t *sval.Types) any { return key(t, rk.RookeryNamespace, c.name, "global") }); code(err) != status.PermissionDenied {
			t.Fatalf("%s reads a secret of namespace rookery: %v", c.who, err)
		}
	}
	// Rookery keeps no personal secrets.
	if _, err := e.Call(ada, "rookery.secrets", "Secrets.set", set(ns, "mine", "user", "x")); code(err) != status.InvalidArgument {
		t.Fatalf("a personal secret: %v", err)
	}
	// Listing shows an administrator the service's secret, never its value
	// and never Rookery's own.
	if err := p.Secrets().Set(e.Ctx, rk.SecretKey{Namespace: rk.RookeryNamespace, Name: "mesh-ca"}, []byte("k"), "node:rookery"); err != nil {
		t.Fatal(err)
	}
	out, err := e.Call(ada, "rookery.secrets", "Secrets.list", func(t *sval.Types) any { return t.MustStruct("SecretQuery", map[string]any{}) })
	if err != nil {
		t.Fatal(err)
	}
	list, _ := out.([]any)
	if len(list) != 1 {
		t.Fatalf("an administrator lists %v", list)
	}
	if _, err := e.Call(ada, "rookery.secrets", "Secrets.list", func(t *sval.Types) any {
		return t.MustStruct("SecretQuery", map[string]any{"scope": t.Enum("SecretScope.user")})
	}); code(err) != status.InvalidArgument {
		t.Fatalf("listing personal secrets: %v", err)
	}
	// The audit record names who set it, not the value; refusals set nothing.
	page, err := p.Audit().List(e.Ctx, rk.AuditQuery{Actions: []string{"secret.set"}})
	if err != nil || len(page.Entries) != 1 {
		t.Fatalf("audit entries: %v, %v", page.Entries, err)
	}
}

// Rookery itself and the local socket reach its own namespace.
func TestTrustedReachRookeryNamespace(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	p := statetest.New(t)
	var who testenv.Actor
	f, err := secretsfacet.Build(facet.Deps{State: p, Caller: who.Get})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	who.Set(rk.Actor{Principal: "local", Local: true})
	if _, err := e.Call(c, secretsfacet.Name, "Secrets.set", set(rk.RookeryNamespace, "token", "global", "v")); err != nil {
		t.Fatal(err)
	}
	if v, err := p.Secrets().Get(e.Ctx, rk.SecretKey{Namespace: rk.RookeryNamespace, Name: "token"}); err != nil || string(v) != "v" {
		t.Fatalf("the stored secret: %q, %v", v, err)
	}
	// A plugin's host half reaches its own namespace, and no other's.
	who.Set(rk.Actor{Plugin: "demo", Permissions: []string{"secrets:read"}})
	if _, err := e.Call(c, secretsfacet.Name, "Secrets.set", set("demo", "token", "global", "v")); err != nil {
		t.Fatalf("a plugin's own namespace: %v", err)
	}
	if _, err := e.Call(c, secretsfacet.Name, "Secrets.set", set("other", "token", "global", "v")); code(err) != status.PermissionDenied {
		t.Fatalf("another plugin's namespace: %v", err)
	}
}
