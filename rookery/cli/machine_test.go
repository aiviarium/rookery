package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
)

// TestMachineCommands: forge offers Incus containers (a fake engine
// behind the real provisioner); the commands make a machine without a
// host, run a command in it and destroy it.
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
	pr.Connect = func() (incus.Engine, error) { return fake, nil }
	facet := hosts.NodeID(forge.ID) + ".prov.incus.container"
	f, err := machine.Facet(facet, pr, nil)
	if err != nil {
		t.Fatal(err)
	}
	te.Eventually("forge can dial in", func() bool {
		_, err := te.DialIn(hosts.NodeID(forge.ID), link.Credential, f)
		return err == nil
	})

	var provs []map[string]any
	eventually(t, "forge's provisioner is listed", func() bool {
		_, out, _ := run(t, e, "provisioner", "list", "--json")
		return json.Unmarshal([]byte(out), &provs) == nil && len(provs) == 1
	})
	if provs[0]["facet"] != facet || provs[0]["type"] != incus.TypeContainer {
		t.Fatalf("provisioners: %+v", provs)
	}
	if code, out, errOut := run(t, e, "provisioner", "check", incus.TypeContainer); code != 0 || !strings.Contains(out, "ready") {
		t.Fatalf("provisioner check: %d %q %s", code, out, errOut)
	}
	if code, _, errOut := run(t, e, "machine", "create", "box", "--provisioner", incus.TypeContainer, "nesting=maybe", "--no-host"); code == 0 || !strings.Contains(errOut, "nesting") {
		t.Fatalf("a word where a boolean goes: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "machine", "create", "box", "--provisioner", incus.TypeContainer, "colour=red", "--no-host"); code == 0 || !strings.Contains(errOut, "takes no colour") {
		t.Fatalf("an argument it does not take: %d %s", code, errOut)
	}
	if code, out, errOut := run(t, e, "machine", "create", "box", "--provisioner", incus.TypeContainer, "cpus=2", "--no-host", "--no-follow"); code != 0 ||
		!strings.Contains(out, "machines.create") {
		t.Fatalf("machine create: %d %q %s", code, out, errOut)
	}
	var ms []map[string]any
	eventually(t, "box runs", func() bool {
		_, out, _ := run(t, e, "machine", "list", "--json")
		return json.Unmarshal([]byte(out), &ms) == nil && len(ms) == 1 && ms[0]["state"] == "running"
	})
	args, _ := ms[0]["arguments"].(map[string]any)
	if ms[0]["provisioner"] != facet || ms[0]["externalId"] != "box" || fmt.Sprint(args["cpus"]) != "2" {
		t.Fatalf("machines: %+v", ms)
	}
	if code, out, errOut := run(t, e, "machine", "exec", "box", "--", "echo", "hi there"); code != 0 || out != "hi there\n" {
		t.Fatalf("machine exec: %d %q %s", code, out, errOut)
	}
	if code, _, _ := run(t, e, "machine", "exec", "box", "--", "sh", "-c", "exit 3"); code != 3 {
		t.Fatalf("machine exec exits %d", code)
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
}

// TestRunCallsAFeatureMethod: forge publishes a feature facet; `rookery
// run` reads the method's input from K=V words and prints what it
// answers, a value or a stream.
func TestRunCallsAFeatureMethod(t *testing.T) {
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
	b := node.NewFacet(hosts.NodeID(forge.ID)+".f2.demo.thing", "1.0.0")
	in := b.Struct("Greet", node.Field("name", node.String), node.OptionalField("times", node.Int), node.OptionalField("loud", node.Bool))
	line := b.Struct("Line", node.Field("text", node.String))
	b.Service("Thing").Method("greet", in, node.String, func(ctx context.Context, c *session.ServerCall) (any, error) {
		v, _ := c.Input()
		s := v.(value.Struct)
		msg := "hello " + s[0].(string)
		if loud, _ := s[2].(bool); loud {
			msg = strings.ToUpper(msg)
		}
		return msg, nil
	})
	b.Service("Lines").Method("count", node.Int, node.Stream(line), func(ctx context.Context, c *session.ServerCall) (any, error) {
		v, _ := c.Input()
		for i := int64(1); i <= v.(int64); i++ {
			if err := c.Send(ctx, value.Struct{0: fmt.Sprintf("line %d", i)}); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	f, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	te.Eventually("forge can dial in", func() bool {
		_, err := te.DialIn(hosts.NodeID(forge.ID), link.Credential, f)
		return err == nil
	})
	eventually(t, "forge is online", func() bool {
		code, _, _ := run(t, e, "run", "forge", "demo/thing.greet", "name=ann")
		return code == 0
	})
	if code, out, errOut := run(t, e, "run", "forge", "demo/thing.greet", "name=ann", "loud=true"); code != 0 || out != "HELLO ANN\n" {
		t.Fatalf("run greet: %d %q %s", code, out, errOut)
	}
	if code, out, errOut := run(t, e, "run", "forge", "demo/thing.greet", "name=ann", "--json"); code != 0 || out != "\"hello ann\"\n" {
		t.Fatalf("run greet --json: %d %q %s", code, out, errOut)
	}
	if code, _, errOut := run(t, e, "run", "forge", "demo/thing.greet", "name=ann", "times=x"); code == 0 || !strings.Contains(errOut, "times") {
		t.Fatalf("a bad number: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "run", "forge", "demo/thing.wave"); code == 0 || !strings.Contains(errOut, "no method wave") {
		t.Fatalf("a missing method: %d %s", code, errOut)
	}
	if code, out, errOut := run(t, e, "run", hosts.NodeID(forge.ID)[len("host."):], "demo/thing.Lines.count", "3"); code != 0 || out != "line 1\nline 2\nline 3\n" {
		t.Fatalf("run count by id: %d %q %s", code, out, errOut)
	}
	if code, _, errOut := run(t, e, "run", "forge", "demo/other.x"); code == 0 || !strings.Contains(errOut, "publishes no feature demo/other") {
		t.Fatalf("a feature not applied: %d %s", code, errOut)
	}
	if code, out, errOut := run(t, e, "host", "remove", "forge", "--no-follow"); code != 0 || !strings.Contains(out, "job ") {
		t.Fatalf("host remove: %d %q %s", code, out, errOut)
	}
	if code, _, errOut := run(t, e, "host", "remove", "nobody"); code == 0 || !strings.Contains(errOut, "no host nobody") {
		t.Fatalf("removing a host that is not there: %d %s", code, errOut)
	}
}
