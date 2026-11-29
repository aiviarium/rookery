package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
)

// TestMachineCommands: forge offers Incus containers (a fake engine
// behind the real provisioner); the commands register nothing by hand,
// make a machine without a host, run a command in it and destroy it.
func TestMachineCommands(t *testing.T) {
	te, e := hubEnv(t, testenv.AdminToken)
	p := te.Backend.Open()
	forge, err := p.Hosts().GetByName(te.Ctx, "forge")
	if err != nil {
		t.Fatal(err)
	}
	link, err := hubctl.EnsureLink(te.Ctx, p, hosts.NodeID(forge.ID))
	if err != nil {
		t.Fatal(err)
	}
	fake := fakeincus.New(t.TempDir())
	pr := incus.NewContainers()
	pr.Connect = func(machine.Config) (incus.Engine, error) { return fake, nil }
	f, err := machine.Facet(hosts.NodeID(forge.ID)+".prov.incus-container", pr, nil)
	if err != nil {
		t.Fatal(err)
	}
	te.Eventually("forge can dial in", func() bool {
		_, err := te.DialIn(hosts.NodeID(forge.ID), link.Credential, f)
		return err == nil
	})

	var provs []provisionerJSON
	eventually(t, "forge's provisioner is registered", func() bool {
		_, out, _ := run(t, e, "provisioner", "list", "--json")
		return json.Unmarshal([]byte(out), &provs) == nil && len(provs) == 1
	})
	if provs[0].Name != "forge-incus-container" || provs[0].Type != incus.TypeContainer {
		t.Fatalf("provisioners: %+v", provs)
	}
	if code, out, errOut := run(t, e, "provisioner", "check", "forge-incus-container"); code != 0 || !strings.Contains(out, "ready") {
		t.Fatalf("provisioner check: %d %q %s", code, out, errOut)
	}
	if code, out, errOut := run(t, e, "machine", "create", "box", "--provisioner", "forge-incus-container", "cpus=2", "--no-host", "--no-follow"); code != 0 ||
		!strings.Contains(out, "resources.create") {
		t.Fatalf("machine create: %d %q %s", code, out, errOut)
	}
	var ms []resourceJSON
	eventually(t, "box runs", func() bool {
		_, out, _ := run(t, e, "machine", "list", "--json")
		return json.Unmarshal([]byte(out), &ms) == nil && len(ms) == 1 && ms[0].State == "running"
	})
	if ms[0].Provisioner != "forge-incus-container" || ms[0].ExternalID != "box" || fmt.Sprint(ms[0].Arguments["cpus"]) != "2" {
		t.Fatalf("machines: %+v", ms)
	}
	if code, out, errOut := run(t, e, "machine", "exec", "box", "--", "echo", "hi there"); code != 0 || out != "hi there\n" {
		t.Fatalf("machine exec: %d %q %s", code, out, errOut)
	}
	if code, _, _ := run(t, e, "machine", "exec", "box", "--", "sh", "-c", "exit 3"); code != 3 {
		t.Fatalf("machine exec exits %d", code)
	}
	if code, _, errOut := run(t, e, "provisioner", "remove", "forge-incus-container"); code == 0 || !strings.Contains(errOut, "holds resources") {
		t.Fatalf("removing a provisioner with a machine: %d %s", code, errOut)
	}
	if code, out, errOut := run(t, e, "machine", "delete", "box", "--no-follow"); code != 0 {
		t.Fatalf("machine delete: %d %q %s", code, out, errOut)
	}
	eventually(t, "box is gone", func() bool {
		_, out, _ := run(t, e, "machine", "list")
		return strings.Contains(out, "No machines")
	})
	if code, _, errOut := run(t, e, "machine", "seed", "cloud-1", "--binary-url", "file:///rookery", "--sha256", strings.Repeat("0", 64)); code == 0 ||
		!strings.Contains(errOut, "http or https") {
		t.Fatalf("a seed with a file URL: %d %s", code, errOut)
	}
	if code, out, errOut := run(t, e, "provisioner", "remove", "forge-incus-container"); code != 0 || !strings.Contains(out, "Removed") {
		t.Fatalf("provisioner remove: %d %q %s", code, out, errOut)
	}
}
