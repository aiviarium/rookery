package facets_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/status"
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
