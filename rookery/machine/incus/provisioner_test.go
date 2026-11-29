package incus_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/machine/incus/fakeincus"
)

func provisioner(t *testing.T, vm bool) (*incus.Provisioner, *fakeincus.Fake) {
	f := fakeincus.New(t.TempDir())
	p := incus.NewContainers()
	if vm {
		p = incus.NewVMs()
	}
	p.Connect = func(machine.Config) (incus.Engine, error) { return f, nil }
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
	req := machine.CreateRequest{Config: machine.Config{Settings: api.Values{}}, Token: tok, Kind: machine.KindMachine, Name: "box",
		Labels: map[string]string{machine.LabelResource: "01"}, Arguments: api.Values{"cpus": "2", "memory": "1GiB"}}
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
	if in.Config["limits.cpu"] != "2" || in.Config["limits.memory"] != "1GiB" || in.Config["user.rookery-resource"] != "01" {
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
	if _, err := p.Destroy(c, machine.Target{Kind: machine.KindMachine, ID: "theirs"}, machine.Discard); !errors.As(err, &me) {
		t.Fatalf("destroying an instance Rookery did not make: %v", err)
	}
	if _, err := f.Instance(c, "theirs"); err != nil {
		t.Fatal(err)
	}
}

func TestVMTakesItsSeedAndNoTunDevice(t *testing.T) {
	p, f := provisioner(t, true)
	c := ctx(t)
	if !p.Describe().Kinds[0].Has(machine.CapSeed) {
		t.Fatal("a VM takes no seed")
	}
	_, err := p.Create(c, machine.CreateRequest{Config: machine.Config{Settings: api.Values{}}, Token: [16]byte{3}, Kind: machine.KindMachine, Name: "vm1",
		Arguments: api.Values{}, Seed: &machine.Seed{UserData: "#cloud-config\n"}}, machine.Discard)
	if err != nil {
		t.Fatal(err)
	}
	in, _ := f.Instance(c, "vm1")
	if in.Type != "virtual-machine" || in.Config["cloud-init.user-data"] != "#cloud-config\n" {
		t.Fatalf("vm1: %+v", in)
	}
	for _, pr := range in.Profiles {
		if pr == incus.NebulaProfile {
			t.Fatal("a VM has the nebula profile")
		}
	}
}
