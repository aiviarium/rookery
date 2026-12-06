package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
	"github.com/aiviarium/rookery/rookery/serve"
)

func TestProfileCommands(t *testing.T) {
	_, e := hubEnv(t, testenv.AdminToken)
	code, out, errOut := run(t, e, "profile", "show", "forge")
	if code != 0 || !strings.Contains(out, "forge: a nest at revision 0") {
		t.Fatalf("profile show: %d %q %s", code, out, errOut)
	}
	code, _, errOut = run(t, e, "profile", "set", "forge", "--feature", "docker/engine:sysbox=true", "--feature", "incus/server:pool=tank,virtual_machines=false",
		"--setting", "timezone=Europe/Berlin")
	if code != 0 {
		t.Fatalf("profile set: %s", errOut)
	}
	code, out, _ = run(t, e, "profile", "show", "forge")
	if code != 0 || !strings.Contains(out, "revision 1") || !strings.Contains(out, `feature incus/server pool="tank" virtual_machines=false`) ||
		!strings.Contains(out, `timezone="Europe/Berlin"`) {
		t.Fatalf("profile show after set:\n%s", out)
	}
	if code, _, errOut = run(t, e, "profile", "set", "forge", "--feature", "nope/thing"); code != 2 || !strings.Contains(errOut, "nope/thing") {
		t.Fatalf("an unknown feature: %d %s", code, errOut)
	}
	if code, _, errOut = run(t, e, "profile", "set", "forge", "--feature", "incus/server:virtual_machines=perhaps"); code != 2 || !strings.Contains(errOut, "virtual_machines") {
		t.Fatalf("a word where a boolean goes: %d %s", code, errOut)
	}
	if code, _, errOut = run(t, e, "profile", "set", "forge", "--feature", "incus/server:colour=red"); code != 2 || !strings.Contains(errOut, "takes no colour") {
		t.Fatalf("an argument the feature does not take: %d %s", code, errOut)
	}
	if code, _, errOut = run(t, e, "profile", "set", "anvil", "--type", "workstation", "--feature", "github/cli", "--setting", "agent=bot"); code != 0 {
		t.Fatalf("anvil as a workstation: %s", errOut)
	}
	code, out, _ = run(t, e, "profile", "features")
	if code != 0 || !strings.Contains(out, "incus/server") || !strings.Contains(out, "vm,container") {
		t.Fatalf("profile features:\n%s", out)
	}
	code, out, errOut = run(t, e, "apply", "forge", "--no-follow")
	if code != 0 || !strings.HasPrefix(out, "job ") || !strings.Contains(out, "hosts.apply") {
		t.Fatalf("apply: %d %q %s", code, out, errOut)
	}
	code, out, errOut = run(t, e, "rollout", "--type", "nest", "--no-follow")
	if code != 0 || !strings.Contains(out, "hosts.rollout") {
		t.Fatalf("rollout: %d %q %s", code, out, errOut)
	}
	code, out, _ = run(t, e, "provisioner", "list")
	if code != 0 || !strings.Contains(out, "No provisioners") {
		t.Fatalf("provisioner list: %d %q", code, out)
	}
}

// TestProfileRevisions: a profile's revisions listed newest first, shown at
// a revision, and restored as a new revision.
func TestProfileRevisions(t *testing.T) {
	_, e := hubEnv(t, testenv.AdminToken)
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--feature", "docker/engine:sysbox=true"); code != 0 {
		t.Fatalf("profile set: %s", errOut)
	}
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--feature", "incus/server:pool=tank"); code != 0 {
		t.Fatalf("profile set: %s", errOut)
	}
	code, out, errOut := run(t, e, "profile", "history", "forge")
	if code != 0 || !strings.Contains(out, "REVISION") || !strings.Contains(out, "AT") || !strings.Contains(out, "BY") {
		t.Fatalf("profile history: %d %s %s", code, out, errOut)
	}
	if two, one := strings.Index(out, "\n2 "), strings.Index(out, "\n1 "); two < 0 || one < 0 || two > one {
		t.Fatalf("profile history is not newest first:\n%s", out)
	}
	if code, out, _ = run(t, e, "profile", "history", "forge", "--limit", "1"); code != 0 || !strings.Contains(out, "\n2 ") || strings.Contains(out, "\n1 ") {
		t.Fatalf("profile history --limit 1: %d\n%s", code, out)
	}
	code, out, errOut = run(t, e, "profile", "show", "forge", "--revision", "1")
	if code != 0 || !strings.Contains(out, "revision 1") || !strings.Contains(out, "docker/engine") || strings.Contains(out, "incus/server") {
		t.Fatalf("profile show --revision 1: %d %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, e, "profile", "restore", "forge", "1")
	if code != 0 || !strings.Contains(out, "restored revision 1 as revision 3; apply it with: rookery apply forge") {
		t.Fatalf("profile restore: %d %q %s", code, out, errOut)
	}
	code, out, _ = run(t, e, "profile", "show", "forge")
	if code != 0 || !strings.Contains(out, "revision 3") || !strings.Contains(out, "docker/engine") || strings.Contains(out, "incus/server") {
		t.Fatalf("profile show after restore: %d\n%s", code, out)
	}
	var revs []struct{ Revision uint64 }
	code, out, _ = run(t, e, "profile", "history", "forge", "--json")
	if code != 0 || json.Unmarshal([]byte(out), &revs) != nil || len(revs) != 3 || revs[0].Revision != 3 {
		t.Fatalf("profile history --json: %d\n%s", code, out)
	}
	if code, _, errOut = run(t, e, "profile", "restore", "forge", "9"); code != 1 || !strings.Contains(errOut, "no revision 9") {
		t.Fatalf("a revision it has not got: %d %s", code, errOut)
	}
	if code, _, errOut = run(t, e, "profile", "restore", "forge", "one"); code != 2 || !strings.Contains(errOut, "a revision is a number") {
		t.Fatalf("a revision that is not a number: %d %s", code, errOut)
	}
}

func TestProfileSecrets(t *testing.T) {
	demo, err := fakeansible.Demo()
	if err != nil {
		t.Fatal(err)
	}
	plugins, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	plugins["demo"] = demo
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.Plugins = func(context.Context) (map[string]*provision.Plugin, error) { return plugins, nil }
	})
	const secret = "made-up-token-1"

	// A value on the command line is refused, whichever way it is given.
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--feature", "demo/thing:token="+secret); code != 2 ||
		!strings.Contains(errOut, "never on the command line") || strings.Contains(errOut, secret) {
		t.Fatalf("a secret in a feature's arguments: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--feature", "demo/thing", "--secret", "demo/thing:token="+secret); code != 2 ||
		!strings.Contains(errOut, "never on the command line") || strings.Contains(errOut, secret) {
		t.Fatalf("a secret in --secret: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--feature", "demo/thing", "--secret", "demo/thing:fail"); code != 2 || !strings.Contains(errOut, "no secret field fail") {
		t.Fatalf("a field that is not a secret: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--secret", "demo/thing:token"); code != 2 || !strings.Contains(errOut, "not among the features") {
		t.Fatalf("a secret of a feature the profile lacks: %d %s", code, errOut)
	}

	// It comes from standard input, and a read of the profile says only that it is set.
	e.Stdin = strings.NewReader(secret + "\n")
	if code, out, errOut := run(t, e, "profile", "set", "forge", "--feature", "demo/thing", "--secret", "demo/thing:token"); code != 0 || strings.Contains(out+errOut, secret) {
		t.Fatalf("profile set: %d %s %s", code, out, errOut)
	}
	for _, args := range [][]string{{"profile", "show", "forge"}, {"profile", "show", "forge", "--json"}} {
		code, out, errOut := run(t, e, args...)
		if code != 0 || strings.Contains(out+errOut, secret) || !strings.Contains(out, "token") {
			t.Fatalf("%v: %d %s %s", args, code, out, errOut)
		}
	}
	if _, out, _ := run(t, e, "profile", "show", "forge"); !strings.Contains(out, "token=(set)") {
		t.Fatalf("profile show:\n%s", out)
	}

	// A later write that does not name it keeps it; --clear-secret removes it.
	e.Stdin = strings.NewReader("")
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--keep", "--feature", "demo/other"); code != 0 {
		t.Fatalf("a write that leaves it out: %s", errOut)
	}
	if _, out, _ := run(t, e, "profile", "show", "forge"); !strings.Contains(out, "token=(set)") {
		t.Fatalf("kept:\n%s", out)
	}
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--keep", "--clear-secret", "demo/thing:token"); code != 0 {
		t.Fatalf("clear: %s", errOut)
	}
	if _, out, _ := run(t, e, "profile", "show", "forge"); strings.Contains(out, "(set)") {
		t.Fatalf("cleared:\n%s", out)
	}

	// An empty value is not a way to clear it.
	e.Stdin = strings.NewReader("\n")
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--keep", "--secret", "demo/thing:token"); code != 2 || !strings.Contains(errOut, "--clear-secret") {
		t.Fatalf("an empty secret: %d %s", code, errOut)
	}
	e.Stdin = strings.NewReader("")
	if code, _, errOut := run(t, e, "profile", "set", "forge", "--keep", "--secret", "demo/thing:token"); code != 2 || !strings.Contains(errOut, "no value") {
		t.Fatalf("no input: %d %s", code, errOut)
	}
}
