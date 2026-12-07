package docker_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/docker/fakedocker"
	"github.com/aiviarium/rookery/rookery/rk"
)

func TestMachineIsAPrivilegedSystemdContainer(t *testing.T) {
	f := fakedocker.New(t.TempDir())
	f.Images = []string{docker.DefaultImage}
	p := docker.New()
	p.Connect = func() (docker.Engine, error) { return f, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req := machine.CreateRequest{Token: [16]byte{1}, Name: "dock",
		Labels: map[string]string{machine.LabelMachine: "01"}, Arguments: rk.Values{"memory": "512MiB"}}
	got, err := p.Create(ctx, req, machine.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != machine.StateRunning {
		t.Fatalf("made %+v", got)
	}
	n := f.Made["dock"]
	if !n.Privileged || !n.CgroupnsPrivate || n.StopSignal != "SIGRTMIN+3" || n.Memory != 512<<20 || n.Labels[machine.LabelMachine] != "01" || n.Hostname != "dock" {
		t.Fatalf("asked for %+v", n)
	}
	if again, err := p.Create(ctx, req, machine.Discard); err != nil || again.ID != got.ID {
		t.Fatalf("again: %+v %v", again, err)
	}
	req.Token = [16]byte{2}
	var me *machine.Error
	if _, err := p.Create(ctx, req, machine.Discard); !errors.As(err, &me) || me.Reason != "machine.name_taken" {
		t.Fatalf("a taken name: %v", err)
	}
	req.Name, req.Arguments = "other", rk.Values{"image": "nowhere:1"}
	if _, err := p.Create(ctx, req, machine.Discard); !errors.As(err, &me) || me.Reason != "machine.no_image" {
		t.Fatalf("a missing image: %v", err)
	}
	if _, err := p.Destroy(ctx, machine.Target{ID: got.ID}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if l, _ := p.List(ctx, map[string]string{machine.LabelMachine: "01"}); len(l) != 0 {
		t.Fatalf("left %v", l)
	}
}

// TestFeatureConfigDefaults: the offering feature's image is the default,
// and sysbox makes the machine's runtime sysbox-runc.
func TestFeatureConfigDefaults(t *testing.T) {
	f := fakedocker.New(t.TempDir())
	f.Images = []string{"studio-machine:1"}
	p := docker.New()
	p.Connect = func() (docker.Engine, error) { return f, nil }
	p.Config = map[string]any{"image": "studio-machine:1", "sysbox": true}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if d := machine.Defaults(p.Arguments(), rk.Values{}); d["image"] != "studio-machine:1" {
		t.Fatalf("defaults: %v", d)
	}
	if _, err := p.Create(ctx, machine.CreateRequest{Token: [16]byte{7}, Name: "dock", Arguments: rk.Values{}}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if n := f.Made["dock"]; n.Image != "studio-machine:1" || n.Runtime != "sysbox-runc" {
		t.Fatalf("asked for %+v", n)
	}
	// A machine's own image still wins.
	f.Images = append(f.Images, "other:2")
	if _, err := p.Create(ctx, machine.CreateRequest{Token: [16]byte{8}, Name: "other", Arguments: rk.Values{"image": "other:2"}}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if n := f.Made["other"]; n.Image != "other:2" {
		t.Fatalf("the overridden image: %+v", n)
	}
}

func TestTheNestBuildsTheMachineImage(t *testing.T) {
	f := fakedocker.New(t.TempDir())
	f.Images = []string{}
	p := docker.New()
	p.Connect = func() (docker.Engine, error) { return f, nil }
	req := machine.CreateRequest{Name: "dock", Token: [16]byte{1}, Arguments: rk.Values{"image": docker.DefaultImage},
		Labels: map[string]string{machine.LabelMachine: "01"}}
	if _, err := p.Create(context.Background(), req, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if len(f.Built) != 1 || f.Built[0] != docker.DefaultImage {
		t.Fatalf("built %v", f.Built)
	}
}
