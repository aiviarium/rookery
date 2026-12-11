package facets_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/platform/api"
)

// An administrator records someone invited at the identity provider
// before they sign in; asking again changes nothing, and their first
// sign-in finds the same record.
func TestEnsureUser(t *testing.T) {
	e := newEnv(t)
	e.seen()
	ut := e.ty("rookery.users")
	const pat = "user:pat@" + testIssuer
	in := ut.MustStruct("EnsureUser", map[string]any{"principal": pat, "name": "Pat Example", "email": "pat@example.test"})
	_, err := e.call(mo, "rookery.users", "Users.ensure", in)
	wantCode(t, "a member ensuring", err, status.PermissionDenied)
	first := e.fields("rookery.users", "User", e.must(ada, "rookery.users", "Users.ensure", in))
	if first["name"] != "Pat Example" || first["email"] != "pat@example.test" {
		t.Fatalf("ensured %v", first)
	}
	again := e.fields("rookery.users", "User", e.must(ada, "rookery.users", "Users.ensure",
		ut.MustStruct("EnsureUser", map[string]any{"principal": pat, "name": "Someone Else"})))
	if again["id"] != first["id"] || again["name"] != "Pat Example" {
		t.Fatalf("ensured again %v, first %v", again, first)
	}
	me := e.fields("rookery.users", "Me", e.must(pat, "rookery.users", "Users.me", nil))
	if u := e.fields("rookery.users", "User", me["user"]); u["id"] != first["id"] || me["admin"] == true {
		t.Fatalf("first sign-in %v, ensured %v", me, first)
	}
	_, err = e.call(ada, "rookery.users", "Users.ensure", ut.MustStruct("EnsureUser", map[string]any{"principal": "group:ops"}))
	wantCode(t, "a group's principal", err, status.InvalidArgument)
}

// A person is found by the principal that grants and groups name them by,
// which is what a reference to one carries, with the fields their caller may
// see; a guest by theirs, with the little a server knows of them.
func TestUsersByPrincipal(t *testing.T) {
	e := newEnv(t)
	e.seen()
	const users = "rookery.users"
	for p, prof := range map[string]api.Profile{
		ada: {Name: "Ada Lovelace", Login: "ada@secret.example", Email: "ada@secret.example"},
		mo:  {Name: "Mo Example", Login: "mo@secret.example", Email: "mo@secret.example"},
	} {
		if _, err := e.p.Users().Record(e.ctx, p, prof); err != nil {
			t.Fatal(err)
		}
	}
	got := e.fields(users, "User", e.must(mo, users, "Users.byPrincipal", ada))
	if got["principal"] != ada || got["name"] != "Ada Lovelace" || got["email"] != nil {
		t.Fatalf("a member looking at ada: %v", got)
	}
	self := e.fields(users, "User", e.must(mo, users, "Users.byPrincipal", mo))
	if self["email"] != "mo@secret.example" {
		t.Fatalf("a person looking at themselves: %v", self)
	}
	byID := e.fields(users, "User", e.must(mo, users, "Users.get", got["id"]))
	if byID["id"] != got["id"] {
		t.Fatalf("by id %v, by principal %v", byID, got)
	}
	guest := e.fields(users, "User", e.must(mo, users, "Users.byPrincipal", "peer:hub.example/user:zed"))
	if guest["hub"] != "hub.example" || guest["name"] != "zed" {
		t.Fatalf("a guest: %v", guest)
	}
	_, err := e.call(mo, users, "Users.byPrincipal", "user:nobody@"+testIssuer)
	wantCode(t, "a person who is not here", err, status.NotFound)
	_, err = e.call(mo, users, "Users.byPrincipal", "group:ops")
	if err == nil {
		t.Fatal("a group's principal found a person")
	}
}
