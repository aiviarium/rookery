package docker_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/docker/fakedocker"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
)

func TestMachineIsAHeadlessSystemdContainer(t *testing.T) {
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
	if len(n.Devices) != 0 || strings.Join(n.CapAdd, ",") != "SYS_ADMIN,NET_ADMIN" || !n.CgroupnsPrivate || n.StopSignal != "SIGRTMIN+3" || n.Memory != 512<<20 || n.Labels[machine.LabelMachine] != "01" || n.Hostname != "dock" ||
		n.Restart != "unless-stopped" {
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

type legacy struct{ docker.Engine }

func (l legacy) Inspect(ctx context.Context, id string) (docker.Container, error) {
	c, err := l.Engine.Inspect(ctx, id)
	c.Privileged = true
	return c, err
}

func TestRefuseLegacyMachine(t *testing.T) {
	ctx := context.Background()
	f := fakedocker.New(t.TempDir())
	p := docker.New()
	p.Connect = func() (docker.Engine, error) { return legacy{f}, nil }
	req := machine.CreateRequest{Name: "old", Token: [16]byte{1}}
	c, err := p.Create(ctx, req, machine.Discard)
	if err != nil {
		t.Fatal(err)
	}
	target := machine.Target{ID: c.ID}
	if _, err = p.SetPower(ctx, target, false, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err = p.SetPower(ctx, target, true, machine.Discard); err == nil {
		t.Fatal("started privileged machine")
	}
	if _, err = p.Create(ctx, req, machine.Discard); err == nil {
		t.Fatal("adopted privileged machine")
	}
	if got, err := f.Inspect(ctx, c.ID); err != nil || got.Running() {
		t.Fatalf("machine restarted: %+v %v", got, err)
	}
	for _, network := range []string{"host", "container:other"} {
		if _, err = p.Create(ctx, machine.CreateRequest{Name: "other", Arguments: rk.Values{"network": network}}, machine.Discard); err == nil {
			t.Fatal(network)
		}
	}
}

func TestSysboxNeedsNoExtraCapabilities(t *testing.T) {
	f := fakedocker.New(t.TempDir())
	f.Images = []string{docker.DefaultImage}
	p := docker.New()
	p.Connect = func() (docker.Engine, error) { return f, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := p.Create(ctx, machine.CreateRequest{Token: [16]byte{9}, Name: "runc", Arguments: rk.Values{}}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if n := f.Made["runc"]; len(n.Cmd) != 3 || n.Runtime != "" {
		t.Fatalf("the default runtime: %+v", n)
	}
	p.Config = map[string]any{"sysbox": true}
	if _, err := p.Create(ctx, machine.CreateRequest{Token: [16]byte{10}, Name: "sysbox", Arguments: rk.Values{}}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if n := f.Made["sysbox"]; len(n.CapAdd)+len(n.Cmd)+len(n.SecurityOpt) != 0 || n.Runtime != "sysbox-runc" {
		t.Fatalf("the sysbox runtime: %+v", n)
	}
}

// TestFeatureConfigDefaults: the offering feature's image, network, CPUs
// and memory are the defaults, and sysbox makes the machine's runtime
// sysbox-runc.
func TestFeatureConfigDefaults(t *testing.T) {
	f := fakedocker.New(t.TempDir())
	f.Images = []string{"studio-machine:1"}
	p := docker.New()
	p.Connect = func() (docker.Engine, error) { return f, nil }
	p.Config = map[string]any{"image": "studio-machine:1", "sysbox": true, "network": "rookery", "cpus": 3, "memory": "6GiB"}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if d := machine.Defaults(p.Arguments(), rk.Values{}); d["image"] != "studio-machine:1" || d["network"] != "rookery" ||
		d["cpus"] != "3" || d["memory"] != "6GiB" {
		t.Fatalf("defaults: %v", d)
	}
	if _, err := p.Create(ctx, machine.CreateRequest{Token: [16]byte{7}, Name: "dock", Arguments: rk.Values{}}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if n := f.Made["dock"]; n.Image != "studio-machine:1" || n.Runtime != "sysbox-runc" || n.Network != "rookery" ||
		n.NanoCPUs != 3e9 || n.Memory != 6<<30 {
		t.Fatalf("asked for %+v", n)
	}
	// A machine's own arguments still win.
	f.Images = append(f.Images, "other:2")
	args := rk.Values{"image": "other:2", "network": "bridge", "cpus": "1", "memory": "1GiB"}
	if _, err := p.Create(ctx, machine.CreateRequest{Token: [16]byte{8}, Name: "other", Arguments: args}, machine.Discard); err != nil {
		t.Fatal(err)
	}
	if n := f.Made["other"]; n.Image != "other:2" || n.Network != "bridge" || n.NanoCPUs != 1e9 || n.Memory != 1<<30 {
		t.Fatalf("the overridden arguments: %+v", n)
	}
	// Zero CPUs and empty memory set no limit.
	p.Config = map[string]any{"cpus": 0, "memory": ""}
	if d := machine.Defaults(p.Arguments(), rk.Values{}); d["cpus"] != nil || d["memory"] != nil {
		t.Fatalf("no-limit defaults: %v", d)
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

// TestTheNestPullsThePublishedMachineImage: a build that published its
// machine image starts machines from it, and builds it only when the pull
// fails.
func TestTheNestPullsThePublishedMachineImage(t *testing.T) {
	published := docker.PublishedImage + ":1.2.3"
	for _, c := range []struct {
		name     string
		registry []string
		image    string
	}{
		{"published", []string{published}, published},
		{"unreachable", nil, docker.DefaultImage},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := fakedocker.New(t.TempDir())
			f.Images, f.Registry = []string{}, c.registry
			p := docker.New()
			p.Version = "v1.2.3"
			p.Connect = func() (docker.Engine, error) { return f, nil }
			req := machine.CreateRequest{Name: "dock", Token: [16]byte{1}, Arguments: rk.Values{"image": docker.DefaultImage},
				Labels: map[string]string{machine.LabelMachine: "01"}}
			if _, err := p.Create(context.Background(), req, machine.Discard); err != nil {
				t.Fatal(err)
			}
			if got := f.Made["dock"].Image; got != c.image {
				t.Fatalf("made from %s, want %s (pulled %v, built %v)", got, c.image, f.Pulled, f.Built)
			}
			if built := len(f.Built) > 0; built != (c.image == docker.DefaultImage) {
				t.Fatalf("built %v", f.Built)
			}
		})
	}
}

func TestImageTag(t *testing.T) {
	for _, c := range [][3]string{{"v1.2.3", "", "1.2.3"}, {"1.2.3-rc.1", "", "1.2.3-rc.1"}, {"dev", "0123456789abcdef", "dev-0123456789ab"}, {"", "", "dev"}} {
		if got := release.ImageTag(c[0], c[1]); got != c[2] {
			t.Errorf("ImageTag(%q, %q) = %s, want %s", c[0], c[1], got, c[2])
		}
	}
}
