package cli

import (
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// An administrator invites, lists, deactivates, resets and removes people
// through the hub, naming them by login.
func TestUserCommands(t *testing.T) {
	idp := &testenv.IdentityProvider{People: []rk.Account{{Subject: "root1", Name: "Root", Login: "root@example.test", State: rk.AccountActive}}}
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) { o.Identity = idp })

	code, out, errOut := run(t, e, "user", "invite", "grace@example.test", "--name", "Grace")
	if code != 0 || !strings.Contains(out, "https://id.example.test/setup/s1") {
		t.Fatalf("invite: %d %q %s", code, out, errOut)
	}
	if code, out, errOut = run(t, e, "user", "list"); code != 0 || !strings.Contains(out, "grace@example.test") || !strings.Contains(out, "initial") || !strings.Contains(out, "root1") {
		t.Fatalf("list: %d %q %s", code, out, errOut)
	}
	if code, _, errOut = run(t, e, "user", "deactivate", "grace@example.test"); code != 0 {
		t.Fatalf("deactivate: %d %s", code, errOut)
	}
	if _, out, _ = run(t, e, "user", "list"); !strings.Contains(out, "inactive") {
		t.Fatalf("list after deactivate: %q", out)
	}
	if code, _, errOut = run(t, e, "user", "reactivate", "grace@example.test"); code != 0 {
		t.Fatalf("reactivate: %d %s", code, errOut)
	}
	if code, out, errOut = run(t, e, "user", "reset", "grace@example.test"); code != 0 || !strings.Contains(out, "https://id.example.test/reset/s1") {
		t.Fatalf("reset: %d %q %s", code, out, errOut)
	}
	if code, out, errOut = run(t, e, "user", "role", "grace@example.test", "admin"); code != 0 || !strings.Contains(out, "grace@example.test is now admin") {
		t.Fatalf("role: %d %q %s", code, out, errOut)
	}
	if idp.People[len(idp.People)-1].Role != "admin" {
		t.Fatalf("the role after the change: %+v", idp.People)
	}
	if code, _, errOut = run(t, e, "user", "role", "grace@example.test", "wizard"); code == 0 {
		t.Fatalf("an unknown role was accepted: %s", errOut)
	}
	if code, _, errOut = run(t, e, "user", "role", "grace@example.test"); code == 0 || !strings.Contains(errOut, "usage: rookery user role") {
		t.Fatalf("role without a role: %d %s", code, errOut)
	}
	if code, _, errOut = run(t, e, "user", "remove", "s1"); code != 0 {
		t.Fatalf("remove: %d %s", code, errOut)
	}
	if code, _, errOut = run(t, e, "user", "remove", "grace@example.test"); code == 0 || !strings.Contains(errOut, "no account") {
		t.Fatalf("remove again: %d %s", code, errOut)
	}
}

// A server that trusts another issuer says that its accounts are managed there.
func TestUserWithoutProvider(t *testing.T) {
	_, e := hubEnv(t, testenv.AdminToken)
	if code, _, errOut := run(t, e, "user", "list"); code == 0 || !strings.Contains(errOut, "trusts another issuer") {
		t.Fatalf("list: %d %s", code, errOut)
	}
}
