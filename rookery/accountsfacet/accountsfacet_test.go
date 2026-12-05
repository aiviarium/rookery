package accountsfacet_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/accountsfacet"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return status.OK
}

func TestImplementsInterface(t *testing.T) {
	f, err := accountsfacet.Build(facet.Deps{State: statetest.New(t), Identity: &testenv.IdentityProvider{},
		Caller: func(context.Context, *session.ServerCall) rk.Actor { return rk.System }})
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Accounts)
}

// Without an identity provider there is no facet to serve.
func TestNoProviderNoFacet(t *testing.T) {
	f, err := accountsfacet.Build(facet.Deps{State: statetest.New(t)})
	if f != nil || err != nil {
		t.Fatalf("a facet without a provider: %v, %v", f, err)
	}
}

func subject(s string) func(*sval.Types) any { return func(*sval.Types) any { return s } }

// An administrator manages the accounts through the hub; a member is
// refused every method and the provider is left as it was.
func TestAdministratorManagesAccounts(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	idp := &testenv.IdentityProvider{}
	o := e.ServeOptions()
	o.Identity = idp
	e.Serve(o, true)
	ada := e.Client(testenv.AdminToken)
	e.Eventually("the administrator sees rookery.accounts", func() bool { return testenv.Sees(ada, accountsfacet.Name) })

	invite := func(email, name string) func(*sval.Types) any {
		return func(t *sval.Types) any {
			return t.MustStruct("Invite", map[string]any{"email": email, "name": name, "mail": false})
		}
	}
	res, err := e.Call(ada, accountsfacet.Name, "Accounts.invite", invite("grace@example.test", "Grace"))
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	inv, _ := testenv.Types(ada, accountsfacet.Name).Fields("Invited", res)
	if inv["link"] != "https://id.example.test/setup/s1" {
		t.Fatalf("the link of the invitation: %v", inv["link"])
	}
	if _, err := e.Call(ada, accountsfacet.Name, "Accounts.invite", invite("grace@example.test", "Grace")); code(err) != status.AlreadyExists {
		t.Fatalf("inviting twice: %v", err)
	}
	if _, err := e.Call(ada, accountsfacet.Name, "Accounts.invite", invite("nobody", "Nobody")); code(err) != status.InvalidArgument {
		t.Fatalf("an invite without an address: %v", err)
	}
	if _, err := e.Call(ada, accountsfacet.Name, "Accounts.invite", invite("alan@example.test", "Alan")); err != nil {
		t.Fatal(err)
	}

	// Pages follow the cursor.
	var seen []string
	var after any
	for {
		res, err := e.Call(ada, accountsfacet.Name, "Accounts.list", func(t *sval.Types) any {
			return t.MustStruct("AccountQuery", map[string]any{"limit": uint64(1), "after": after})
		})
		if err != nil {
			t.Fatal(err)
		}
		ty := testenv.Types(ada, accountsfacet.Name)
		page, _ := ty.Fields("AccountPage", res)
		for _, a := range page["accounts"].([]any) {
			f, _ := ty.Fields("Account", a)
			seen = append(seen, sval.String(f, "login"))
		}
		if after = page["next"]; after == nil {
			break
		}
	}
	if fmt.Sprint(seen) != "[grace@example.test alan@example.test]" {
		t.Fatalf("the accounts listed: %v", seen)
	}

	if _, err := e.Call(ada, accountsfacet.Name, "Accounts.deactivate", subject("s1")); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if a, _ := idp.Account(e.Ctx, "s1"); a.State != rk.AccountInactive {
		t.Fatalf("the account after deactivate: %v", a.State)
	}
	if _, err := e.Call(ada, accountsfacet.Name, "Accounts.reactivate", subject("s1")); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	if a, _ := idp.Account(e.Ctx, "s1"); a.State != rk.AccountActive {
		t.Fatalf("the account after reactivate: %v", a.State)
	}
	res, err = e.Call(ada, accountsfacet.Name, "Accounts.reset", func(t *sval.Types) any {
		return t.MustStruct("PasswordReset", map[string]any{"subject": "s1", "mail": false})
	})
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if r, _ := testenv.Types(ada, accountsfacet.Name).Fields("ResetStarted", res); r["link"] != "https://id.example.test/reset/s1" {
		t.Fatalf("the reset link: %v", r["link"])
	}
	if _, err := e.Call(ada, accountsfacet.Name, "Accounts.deactivate", subject("missing")); code(err) != status.NotFound {
		t.Fatalf("an unknown account: %v", err)
	}

	// The hub grants members nothing on it.
	mo := e.Client(testenv.MemberToken)
	e.Eventually("the member sees rookery.secrets", func() bool { return testenv.Sees(mo, "rookery.secrets") })
	if testenv.Sees(mo, accountsfacet.Name) {
		t.Fatal("a member sees rookery.accounts")
	}
	if _, err := e.Call(ada, accountsfacet.Name, "Accounts.remove", subject("s2")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if as, _, _ := idp.Accounts(e.Ctx, 0, ""); len(as) != 1 {
		t.Fatalf("the accounts left: %v", as)
	}
}

// Only administrators call it, and they may not lock themselves out.
func TestNotYourOwnAccount(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	idp := &testenv.IdentityProvider{People: []rk.Account{{Subject: "root1", Login: "root@example.test", State: rk.AccountActive}}}
	var who testenv.Actor
	f, err := accountsfacet.Build(facet.Deps{State: statetest.New(t), Identity: idp, Caller: who.Get})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	who.Set(rk.Actor{Principal: "user:mo1@issuer"})
	if _, err := e.Call(c, accountsfacet.Name, "Accounts.remove", subject("root1")); code(err) != status.PermissionDenied {
		t.Fatalf("a member removes an account: %v", err)
	}
	who.Set(rk.Actor{Principal: "user:root1@issuer", Groups: []string{rk.AdminGroup("issuer")}})
	for _, m := range []string{"Accounts.deactivate", "Accounts.remove"} {
		if _, err := e.Call(c, accountsfacet.Name, m, subject("root1")); code(err) != status.FailedPrecondition {
			t.Fatalf("%s on their own account: %v", m, err)
		}
	}
	if a, _ := idp.Account(e.Ctx, "root1"); a.State != rk.AccountActive {
		t.Fatalf("the account changed: %v", a.State)
	}
}

// Rookery serves rookery.accounts only when it manages a provider.
func TestAbsentWithoutProvider(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	e.Serve(e.ServeOptions(), true)
	ada := e.Client(testenv.AdminToken)
	e.Eventually("the client sees rookery.secrets", func() bool { return testenv.Sees(ada, "rookery.secrets") })
	if testenv.Sees(ada, accountsfacet.Name) {
		t.Fatal("rookery.accounts is served without an identity provider")
	}
}
