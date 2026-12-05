package main

import (
	"context"
	"github.com/aiviarium/rookery/rookery/internal/platformshim"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/cli"

	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
)

// userEnv is rookery serve with rookery.users on a fake identity
// provider, and the CLI as ada, its first person and so an administrator.
type connector func(ctx context.Context) (*node.Node, error)

func (c connector) Connect(ctx context.Context) (*node.Node, error) { return c(ctx) }

func run(t *testing.T, e *cli.Env, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut strings.Builder
	e.Stdout, e.Stderr = &out, &errOut
	code := cli.Run(context.Background(), e, args)
	return code, out.String(), errOut.String()
}

func userEnv(t *testing.T, idp rk.IdentityProvider) *cli.Env {
	te := testenv.New(t)
	o := te.ServeOptions()
	p := platformshim.New(te.State)
	o.State = te.State
	o.PlatformFacets = func(d facet.Deps) ([]*node.Facet, error) {
		return facets.Build(facets.Deps{Platform: p, Caller: d.Caller, Log: d.Log, Identity: idp})
	}
	te.Serve(o, true)
	probe := te.Client(testenv.AdminToken)
	te.Eventually("the hub lists rookery.users", func() bool { return testenv.Sees(probe, "rookery.users") })
	return &cli.Env{Version: "test", Hub: connector(func(context.Context) (*node.Node, error) { return te.Client(testenv.AdminToken), nil })}
}

func TestUserCommandsIntegration(t *testing.T) {
	idp := apitest.NewFakeIdentity(
		rk.Account{Subject: "ada", Name: "Ada Lovelace", Login: "ada@example.com", Email: "ada@example.com", State: rk.AccountActive},
		rk.Account{Subject: "mo", Name: "Mo", Login: "mo@example.com", Email: "mo@example.com", State: rk.AccountActive})
	e := userEnv(t, idp)
	code, out, errOut := run(t, e, "user", "list")
	if code != 0 || !strings.Contains(out, "Ada Lovelace") || !strings.Contains(out, "mo@example.com") || !strings.Contains(out, "never") {
		t.Fatalf("list: %d %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, e, "user", "invite", "eve@example.com", "--name", "Eve Example", "--group", "admins")
	if code != 0 || !strings.Contains(out, "Invited Eve Example <eve@example.com>") || !strings.Contains(out, "https://id.example/verify?") {
		t.Fatalf("invite: %d %s %s", code, out, errOut)
	}
	if code, _, errOut = run(t, e, "user", "invite", "x@example.com", "--name", "X", "--group", "nope"); code != 1 || !strings.Contains(errOut, `no group "nope"`) {
		t.Fatalf("a group that is not there: %d %s", code, errOut)
	}
	if code, _, _ = run(t, e, "user", "invite", "x@example.com"); code != 2 {
		t.Fatalf("no name: %d", code)
	}
	code, out, errOut = run(t, e, "user", "deactivate", "mo@example.com")
	if code != 0 || !strings.Contains(out, "deactivated") {
		t.Fatalf("deactivate: %d %s %s", code, out, errOut)
	}
	if a, _ := idp.Account(context.Background(), "mo"); a.State != rk.AccountInactive {
		t.Fatalf("mo: %+v", a)
	}
	if code, out, _ = run(t, e, "user", "list"); !strings.Contains(out, "inactive, disabled in Rookery") && !strings.Contains(out, "inactive") {
		t.Fatalf("list after deactivate: %d %s", code, out)
	}
	if code, _, errOut = run(t, e, "user", "reactivate", "mo"); code != 0 {
		t.Fatalf("reactivate: %d %s", code, errOut)
	}
	code, out, errOut = run(t, e, "user", "reset", "mo")
	if code != 0 || !strings.Contains(out, "https://id.example/password/set?") {
		t.Fatalf("reset: %d %s %s", code, out, errOut)
	}
	if code, out, _ = run(t, e, "user", "reset", "mo", "--mail"); code != 0 || !strings.Contains(out, "emails") || idp.Mailed != 1 {
		t.Fatalf("a mailed reset: %d %s", code, out)
	}
	if code, _, errOut = run(t, e, "user", "remove", "ada"); code != 1 || !strings.Contains(errOut, "your own account") {
		t.Fatalf("removing oneself: %d %s", code, errOut)
	}
	if code, _, errOut = run(t, e, "user", "remove", "mo@example.com"); code != 0 {
		t.Fatalf("remove: %d %s", code, errOut)
	}
	if code, _, errOut = run(t, e, "user", "remove", "mo@example.com"); code != 1 || !strings.Contains(errOut, "no account") {
		t.Fatalf("removing again: %d %s", code, errOut)
	}
}

func TestUserListWithoutProvider(t *testing.T) {
	e := userEnv(t, nil)
	code, _, errOut := run(t, e, "user", "list")
	if code != 1 || !strings.Contains(errOut, "OIDC provider") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
}
