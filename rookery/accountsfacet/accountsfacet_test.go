package accountsfacet_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/accountsfacet"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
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

// Under another issuer, which manages its own accounts, every method
// answers unavailable, to an administrator and to a person's own too.
func TestExternalIssuerAnswersUnavailable(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	var who testenv.Actor
	f, err := accountsfacet.Build(facet.Deps{State: statetest.New(t), Caller: who.Get})
	if err != nil || f == nil {
		t.Fatalf("a facet without a provider: %v, %v", f, err)
	}
	c := e.Direct(f)
	who.Set(rk.Actor{Principal: "user:ada1@issuer", Groups: []string{rk.AdminGroup("issuer")}})
	in := map[string]func(*sval.Types) any{
		"Accounts.list": func(t *sval.Types) any { return t.MustStruct("AccountQuery", map[string]any{}) },
		"Accounts.invite": func(t *sval.Types) any {
			return t.MustStruct("Invite", map[string]any{"email": "a@example.test", "name": "A", "mail": false})
		},
		"Accounts.deactivate": subject("s1"),
		"Accounts.reactivate": subject("s1"),
		"Accounts.remove":     subject("s1"),
		"Accounts.reset": func(t *sval.Types) any {
			return t.MustStruct("PasswordReset", map[string]any{"subject": "s1", "mail": false})
		},
		"Accounts.setRole": func(t *sval.Types) any {
			return t.MustStruct("RoleChange", map[string]any{"subject": "s1", "role": "admin"})
		},
		"Accounts.unlock":           subject("s1"),
		"Accounts.credentials":      nil,
		"Accounts.removeCredential": subject("c1"),
		"Accounts.credentialLink":   nil,
	}
	for m, mk := range in {
		if _, err := e.Call(c, accountsfacet.Name, m, mk); code(err) != status.Unavailable {
			t.Errorf("%s under another issuer: %v", m, err)
		}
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

	// The hub grants members use, which is their own credentials: the
	// methods on other accounts need manage.
	mo := e.Client(testenv.MemberToken)
	e.Eventually("the member sees rookery.accounts", func() bool { return testenv.Sees(mo, accountsfacet.Name) })
	if _, err := e.Call(mo, accountsfacet.Name, "Accounts.list", func(t *sval.Types) any {
		return t.MustStruct("AccountQuery", map[string]any{})
	}); code(err) != status.PermissionDenied {
		t.Fatalf("a member lists the accounts: %v", err)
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

// An administrator changes another account's role and unlocks it, and may
// not change their own. A role the issuer does not know is refused.
func TestRoleAndUnlock(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	idp := &testenv.IdentityProvider{People: []rk.Account{
		{Subject: "root1", Login: "root@example.test", State: rk.AccountActive, Role: "admin"},
		{Subject: "mo1", Login: "mo@example.test", State: rk.AccountLocked, Role: "member"},
	}}
	var who testenv.Actor
	f, err := accountsfacet.Build(facet.Deps{State: statetest.New(t), Identity: idp, Caller: who.Get})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	role := func(sub, role string) func(*sval.Types) any {
		return func(t *sval.Types) any {
			return t.MustStruct("RoleChange", map[string]any{"subject": sub, "role": role})
		}
	}
	who.Set(rk.Actor{Principal: "user:mo1@issuer"})
	if _, err := e.Call(c, accountsfacet.Name, "Accounts.setRole", role("mo1", "admin")); code(err) != status.PermissionDenied {
		t.Fatalf("a member makes themselves an administrator: %v", err)
	}
	who.Set(rk.Actor{Principal: "user:root1@issuer", Groups: []string{rk.AdminGroup("issuer")}})
	res, err := e.Call(c, accountsfacet.Name, "Accounts.setRole", role("mo1", "admin"))
	if err != nil {
		t.Fatalf("setRole: %v", err)
	}
	if a, _ := testenv.Types(c, accountsfacet.Name).Fields("Account", res); a["role"] != "admin" {
		t.Fatalf("the account after setRole: %v", a)
	}
	if _, err := e.Call(c, accountsfacet.Name, "Accounts.setRole", role("root1", "member")); code(err) != status.FailedPrecondition {
		t.Fatalf("an administrator changes their own role: %v", err)
	}
	if _, err := e.Call(c, accountsfacet.Name, "Accounts.setRole", role("mo1", "owner")); code(err) != status.InvalidArgument {
		t.Fatalf("a role that is none: %v", err)
	}
	if _, err := e.Call(c, accountsfacet.Name, "Accounts.unlock", subject("mo1")); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if a, _ := idp.Account(e.Ctx, "mo1"); a.State != rk.AccountActive {
		t.Fatalf("the account after unlock: %v", a.State)
	}
	if _, err := e.Call(c, accountsfacet.Name, "Accounts.unlock", subject("missing")); code(err) != status.NotFound {
		t.Fatalf("an unknown account: %v", err)
	}
}

// A signed-in person lists and changes their own credentials, found by
// their principal, and nobody else's. Someone with no account has none.
func TestOwnCredentials(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	idp := &testenv.IdentityProvider{People: []rk.Account{
		{Subject: "mo1", Login: "mo@example.test", State: rk.AccountActive, Role: "member"},
	}}
	var who testenv.Actor
	f, err := accountsfacet.Build(facet.Deps{State: statetest.New(t), Identity: idp, Caller: who.Get})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	ty := testenv.Types(c, accountsfacet.Name)

	who.Set(rk.Actor{Principal: "user:mo1@issuer"})
	res, err := e.Call(c, accountsfacet.Name, "Accounts.credentials", nil)
	if err != nil {
		t.Fatalf("credentials: %v", err)
	}
	list, _ := res.([]any)
	if len(list) != 1 {
		t.Fatalf("the credentials: %v", res)
	}
	if cr, _ := ty.Fields("Credential", list[0]); cr["kind"] != "password" || cr["id"] != "c-mo1" {
		t.Fatalf("the credential: %v", cr)
	}
	if _, err := e.Call(c, accountsfacet.Name, "Accounts.removeCredential", subject("c-mo1")); code(err) != status.FailedPrecondition {
		t.Fatalf("removing the last credential: %v", err)
	}
	res, err = e.Call(c, accountsfacet.Name, "Accounts.credentialLink", nil)
	if err != nil {
		t.Fatalf("credentialLink: %v", err)
	}
	if l, _ := ty.Fields("CredentialLink", res); l["link"] != "https://id.example.test/credential/mo1" {
		t.Fatalf("the link: %v", l)
	}

	who.Set(rk.Actor{Principal: "user:ghost@issuer"})
	for _, m := range []string{"Accounts.credentials", "Accounts.credentialLink"} {
		if _, err := e.Call(c, accountsfacet.Name, m, nil); code(err) != status.NotFound {
			t.Fatalf("%s without an account: %v", m, err)
		}
	}
}

// The first administrator's invite is made on the local socket and nowhere
// else, and only while no administrator is active: the break-glass of an
// operator who lost the link the install printed.
func TestFirstAdminIsForTheLocalSocket(t *testing.T) {
	t.Parallel()
	e := testenv.New(t)
	idp := &testenv.IdentityProvider{}
	var who testenv.Actor
	f, err := accountsfacet.Build(facet.Deps{State: statetest.New(t), Identity: idp, Caller: who.Get})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	ty := testenv.Types(c, accountsfacet.Name)

	// An administrator at the hub is refused: the call is the server's own.
	who.Set(rk.Actor{Principal: "user:ada1@issuer", Groups: []string{rk.AdminGroup("issuer")}})
	if _, err := e.Call(c, accountsfacet.Name, "Accounts.firstAdmin", nil); code(err) != status.PermissionDenied {
		t.Fatalf("at the hub: %v", err)
	}
	who.Set(rk.Actor{Principal: "local", Local: true})
	res, err := e.Call(c, accountsfacet.Name, "Accounts.firstAdmin", nil)
	if err != nil {
		t.Fatalf("on the local socket: %v", err)
	}
	link, _ := ty.Fields("FirstAdminLink", res)
	if link["link"] != "https://id.example.test/first/1" {
		t.Fatalf("the link: %v", link)
	}
	if res, err = e.Call(c, accountsfacet.Name, "Accounts.firstAdmin", nil); err != nil {
		t.Fatalf("asking again: %v", err)
	}
	if l, _ := ty.Fields("FirstAdminLink", res); l["link"] != "https://id.example.test/first/2" {
		t.Fatalf("the second link: %v", l)
	}
	// With an active administrator it is refused.
	idp.People = append(idp.People, rk.Account{Subject: "s1", Role: "admin", State: rk.AccountActive})
	if _, err := e.Call(c, accountsfacet.Name, "Accounts.firstAdmin", nil); code(err) != status.FailedPrecondition {
		t.Fatalf("with an administrator active: %v", err)
	}
}
