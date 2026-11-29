package cli

import (
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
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
