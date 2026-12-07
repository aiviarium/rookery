package incus_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
	"github.com/aiviarium/rookery/rookery/rk"
)

func provisioner(t *testing.T, vm bool) (*incus.Provisioner, *fakeincus.Fake) {
	f := fakeincus.New(t.TempDir())
	p := incus.NewContainers()
	if vm {
		p = incus.NewVMs()
	}
	p.Connect = func() (incus.Engine, error) { return f, nil }
	return p, f
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c
}

func TestContainerIsMadeOnceWithTheNebulaProfile(t *testing.T) {
	p, f := provisioner(t, false)
	c := ctx(t)
	tok := [16]byte{1}
	req := machine.CreateRequest{Token: tok, Name: "box",
		Labels: map[string]string{machine.LabelMachine: "01"}, Arguments: rk.Values{"cpus": "2", "memory": "1GiB"}}
	got, err := p.Create(c, req, machine.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "box" || got.State != machine.StateRunning {
		t.Fatalf("made %+v", got)
	}
	in, err := f.Instance(c, "box")
	if err != nil {
		t.Fatal(err)
	}
	if in.Config["limits.cpu"] != "2" || in.Config["limits.memory"] != "1GiB" || in.Config["user.rookery-machine"] != "01" {
		t.Fatalf("config %v", in.Config)
	}
	hasNebula := false
	for _, pr := range in.Profiles {
		hasNebula = hasNebula || pr == incus.NebulaProfile
	}
	if !hasNebula {
		t.Fatalf("profiles %v", in.Profiles)
	}
	if prof, err := f.Profile(c, incus.NebulaProfile); err != nil || prof.Devices["tun"]["path"] != "/dev/net/tun" {
		t.Fatalf("the nebula profile: %+v %v", prof, err)
	}
	// The same token makes nothing new; another takes the name in vain.
	again, err := p.Create(c, req, machine.Discard)
	if err != nil || again.ID != "box" || f.Calls["Create"] != 1 {
		t.Fatalf("again: %+v %v (%d creates)", again, err, f.Calls["Create"])
	}
	req.Token = [16]byte{2}
	var me *machine.Error
	if _, err := p.Create(c, req, machine.Discard); !errors.As(err, &me) || me.Reason != "machine.name_taken" {
		t.Fatalf("a taken name: %v", err)
	}
}

func TestOnlyRookerysInstancesAreDestroyed(t *testing.T) {
	p, f := provisioner(t, false)
	c := ctx(t)
	if err := f.Create(c, incus.NewInstance{Name: "theirs", Type: "container", Config: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	var me *machine.Error
	if _, err := p.Destroy(c, machine.Target{ID: "theirs"}, machine.Discard); !errors.As(err, &me) {
		t.Fatalf("destroying an instance Rookery did not make: %v", err)
	}
	if _, err := f.Instance(c, "theirs"); err != nil {
		t.Fatal(err)
	}
}

// TestFeatureConfigDefaults: the offering feature's pool, bridge and image
// are the arguments' defaults, and a machine's own arguments still win.
func TestFeatureConfigDefaults(t *testing.T) {
	p, f := provisioner(t, false)
	p.Config = map[string]any{"pool": "tank", "bridge": "br0", "container_image": "images:debian/13"}
	c := ctx(t)
	d := machine.Defaults(p.Arguments(), rk.Values{})
	if d["image"] != "images:debian/13" || d["pool"] != "tank" || d["network"] != "br0" {
		t.Fatalf("defaults: %v", d)
	}
	if _, err := p.Create(c, machine.CreateRequest{Token: [16]byte{4}, Name: "box", Arguments: rk.Values{}}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if root := f.Device("box", "root"); root["pool"] != "tank" {
		t.Fatalf("the root disk: %v", root)
	}
	if eth0 := f.Device("box", "eth0"); eth0["network"] != "br0" {
		t.Fatalf("the network: %v", eth0)
	}
	// A machine's own arguments override the defaults.
	if _, err := p.Create(c, machine.CreateRequest{Token: [16]byte{5}, Name: "other",
		Arguments: rk.Values{"pool": "other", "network": "other"}}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if root := f.Device("other", "root"); root["pool"] != "other" {
		t.Fatalf("the overridden root disk: %v", root)
	}
	if eth0 := f.Device("other", "eth0"); eth0["network"] != "other" {
		t.Fatalf("the overridden network: %v", eth0)
	}
}

func TestVMFeatureConfigDefaults(t *testing.T) {
	p, f := provisioner(t, true)
	p.Config = map[string]any{"vm_cpus": 4, "vm_memory": "8GiB", "vm_image": "images:debian/13/cloud"}
	d := machine.Defaults(p.Arguments(), rk.Values{})
	if d["image"] != "images:debian/13/cloud" || d["cpus"] != "4" || d["memory"] != "8GiB" {
		t.Fatalf("defaults: %v", d)
	}
	if _, err := p.Create(ctx(t), machine.CreateRequest{Token: [16]byte{6}, Name: "vm1", Arguments: rk.Values{}}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	in, _ := f.Instance(ctx(t), "vm1")
	if in.Config["limits.cpu"] != "4" || in.Config["limits.memory"] != "8GiB" {
		t.Fatalf("vm1: %+v", in)
	}
}

func TestVMHasNoTunDevice(t *testing.T) {
	p, f := provisioner(t, true)
	c := ctx(t)
	if _, err := p.Create(c, machine.CreateRequest{Token: [16]byte{3}, Name: "vm1", Arguments: rk.Values{}}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	in, _ := f.Instance(c, "vm1")
	if in.Type != "virtual-machine" || in.Config["limits.memory"] != "4GiB" {
		t.Fatalf("vm1: %+v", in)
	}
	for _, pr := range in.Profiles {
		if pr == incus.NebulaProfile {
			t.Fatal("a VM has the nebula profile")
		}
	}
}
