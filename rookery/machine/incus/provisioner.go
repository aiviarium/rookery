package incus

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/machine"
)

// Types of the provisioners.
const (
	TypeContainer = "incus/container"
	TypeVM        = "incus/vm"
)

// NebulaProfile is the profile every container Rookery makes gets: the
// host's /dev/net/tun, so the machine runs Nebula with a TUN device of its
// own (spec: rookery.mesh). Virtual machines have their own kernel's TUN and
// cannot take a unix-char device, so they do not get it.
const NebulaProfile = "rookery-nebula"

// The config keys Rookery keeps on an instance.
const (
	keyToken = "user.rookery-token"
	keyLabel = "user."
)

// Provisioner makes Incus containers or virtual machines on the nest's
// own Incus, in its default project.
type Provisioner struct {
	vm bool
	// Connect makes the engine; nil: Socket.
	Connect func() (Engine, error)
	// Socket is the Incus socket; empty: the local one.
	Socket string
	// Version is the provisioner's version.
	Version string
	// Config is the offering feature's config on this host: its pool,
	// bridge and images are the defaults of the arguments.
	Config map[string]any
}

// NewContainers is the incus/container provisioner.
func NewContainers() *Provisioner { return &Provisioner{} }

// VMSocketEnv names the Incus socket the incus/vm provisioner uses when
// it is not the nest's own: a nest in a container cannot boot VMs, so its
// unit can point this at an Incus that can (the e2e does).
const VMSocketEnv = "ROOKERY_INCUS_VM_SOCKET"

// NewVMs is the incus/vm provisioner.
func NewVMs() *Provisioner { return &Provisioner{vm: true, Socket: os.Getenv(VMSocketEnv)} }

func (p *Provisioner) itype() string {
	if p.vm {
		return VirtualMachine
	}
	return Container
}

// Arguments are what making a machine takes. The offering feature's config
// on this host gives the pool, the bridge and the images their defaults.
func (p *Provisioner) Arguments() []schema.Field {
	image := map[bool]string{false: "images:ubuntu/24.04", true: "images:ubuntu/24.04/cloud"}[p.vm]
	imageConfig := map[bool]string{false: "container_image", true: "vm_image"}[p.vm]
	if v := machine.TextOf(p.Config, imageConfig); v != "" {
		image = v
	}
	var cpus, memory any
	if p.vm {
		cpus, memory = "2", "4GiB"
		if v := machine.TextOf(p.Config, "vm_cpus"); v != "" {
			cpus = v
		}
		if v := machine.TextOf(p.Config, "vm_memory"); v != "" {
			memory = v
		}
	}
	pools, networks := p.choices()
	pool := machine.ChoiceArg("pool", "Storage pool", "The storage pool of its root disk.", "The default profile's", pools)
	if v := machine.TextOf(p.Config, "pool"); v != "" {
		pool = machine.UI(pool, "default", v)
	}
	network := machine.ChoiceArg("network", "Network", "The network it is attached to.", "The default profile's", networks)
	if v := machine.TextOf(p.Config, "bridge"); v != "" {
		network = machine.UI(network, "default", v)
	}
	args := []schema.Field{
		machine.UI(machine.Arg("image", machine.Text, "Image", "The image to start from: a local alias such as rookery-machine, or images:ALIAS on images.linuxcontainers.org.", image), "mono", true),
		machine.UI(machine.UI(machine.UI(machine.NumberArg("cpus", "CPUs", "How many CPUs it may use. Empty sets no limit.", cpus), "min", 1), "step", 1), "placeholder", "No limit"),
		machine.UI(machine.SizeArg("memory", "Memory", "How much memory it may use. Empty sets no limit.", memory), "placeholder", "No limit"),
		machine.UI(machine.SizeArg("disk", "Disk size", "The size of its root disk. Empty takes the profile's.", nil), "placeholder", "The profile's"),
		pool,
		network,
	}
	if p.vm {
		return append(args, machine.Arg("network_config", machine.Text, "Network configuration",
			"cloud-init's network configuration (netplan version 2), for a network without DHCP. Empty takes DHCP.", nil))
	}
	return append(args, machine.Arg("nesting", machine.Boolean, "Nesting",
		"Whether containers can run in it, such as Docker's. It also lets the guest's systemd come up unprivileged.", true))
}

// choices are the nest's storage pools and managed networks, for the
// pickers; none when Incus cannot say, and the fields take text.
func (p *Provisioner) choices() (pools, networks []string) {
	e, err := p.engine()
	if err != nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if ps, err := e.Pools(ctx); err == nil {
		for _, x := range ps {
			pools = append(pools, x.Name)
		}
	}
	if ns, err := e.Networks(ctx); err == nil {
		for _, x := range ns {
			if x.Managed {
				networks = append(networks, x.Name)
			}
		}
	}
	sort.Strings(pools)
	sort.Strings(networks)
	return pools, networks
}

// About says what the provisioner is.
func (p *Provisioner) About() machine.About {
	if p.vm {
		return machine.About{Label: "Incus virtual machine", Version: p.Version,
			Description: "KVM guests on the nest's Incus, which join as hosts with no SSH. The nest needs KVM."}
	}
	return machine.About{Label: "Incus container", Version: p.Version,
		Description: "System containers on the nest's Incus, which join as hosts with no SSH, with Nebula on a TUN device of their own (profile rookery-nebula)."}
}

func (p *Provisioner) engine() (Engine, error) {
	if p.Connect != nil {
		return p.Connect()
	}
	return New(Options{Socket: p.Socket, Project: "default"})
}

func unavailable(err error) error {
	var me *machine.Error
	if errors.As(err, &me) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if strings.Contains(err.Error(), "does not answer") {
		return machine.Unavailable("%v", err)
	}
	return err
}

// Check asks the engine whether it can be used.
func (p *Provisioner) Check(ctx context.Context) machine.Health {
	e, err := p.engine()
	if err != nil {
		return machine.Health{State: machine.Unreachable, Message: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s, err := e.Server(ctx)
	if err != nil {
		return machine.Health{State: machine.Unreachable, Message: err.Error()}
	}
	h := machine.Health{State: machine.Ready, Details: []machine.Detail{{Label: "Incus", Value: s.Version},
		{Label: "Drivers", Value: strings.Join(s.Drivers, ", ")}}}
	if p.vm && !contains(s.Drivers, "qemu") {
		h.State, h.Message = machine.Degraded, "this Incus runs no virtual machines: it has no QEMU driver (KVM missing?)"
	}
	return h
}

// source reads an image argument.
func source(image string) Source {
	if rest, ok := strings.CutPrefix(image, "images:"); ok {
		return Source{Alias: rest, Server: "https://images.linuxcontainers.org", Protocol: "simplestreams"}
	}
	return Source{Alias: image}
}

func (p *Provisioner) ensureProfile(ctx context.Context, e Engine) error {
	if p.vm {
		return nil
	}
	if _, err := e.Profile(ctx, NebulaProfile); err == nil {
		return nil
	} else if !IsNotFound(err) {
		return err
	}
	err := e.CreateProfile(ctx, Profile{Name: NebulaProfile, Description: "Rookery: /dev/net/tun for Nebula",
		Devices: map[string]map[string]string{"tun": {"type": "unix-char", "source": "/dev/net/tun", "path": "/dev/net/tun"}}})
	if err != nil && strings.Contains(err.Error(), "already exists") {
		return nil
	}
	return err
}

// Create makes and starts an instance. The same token again answers the
// same instance.
func (p *Provisioner) Create(ctx context.Context, r machine.CreateRequest, ev machine.Events) (machine.Provisioned, error) {
	args := machine.Defaults(p.Arguments(), r.Arguments)
	e, err := p.engine()
	if err != nil {
		return machine.Provisioned{}, machine.Unavailable("%v", err)
	}
	token := hex.EncodeToString(r.Token[:])
	if in, err := e.Instance(ctx, r.Name); err == nil {
		if in.Config[keyToken] != token {
			return machine.Provisioned{}, machine.Precondition("machine.name_taken", "choose another name",
				"Incus has an instance %s already that Rookery did not make for this resource", r.Name)
		}
		ev.Log("info", "the instance "+r.Name+" is there already")
		if !in.Running() {
			if err := e.SetState(ctx, r.Name, "start", false); err != nil {
				return machine.Provisioned{}, err
			}
		}
		return p.provisioned(ctx, e, r.Name)
	} else if !IsNotFound(err) {
		return machine.Provisioned{}, unavailable(err)
	}
	if err := p.ensureProfile(ctx, e); err != nil {
		return machine.Provisioned{}, fmt.Errorf("the profile %s: %w", NebulaProfile, err)
	}
	cfg := map[string]string{keyToken: token}
	for k, v := range r.Labels {
		cfg[keyLabel+k] = v
	}
	if v := machine.TextOf(args, "cpus"); v != "" {
		cfg["limits.cpu"] = v
	}
	if v := machine.SizeText(args, "memory"); v != "" {
		cfg["limits.memory"] = v
	}
	if p.vm {
		cfg["security.secureboot"] = "false"
		if nc := machine.TextOf(args, "network_config"); nc != "" {
			cfg["cloud-init.network-config"] = nc
		}
	} else if machine.BoolOf(args, "nesting") {
		cfg["security.nesting"] = "true"
		cfg["security.syscalls.intercept.mknod"] = "true"
		cfg["security.syscalls.intercept.setxattr"] = "true"
	}
	devs := map[string]map[string]string{}
	if pool, disk := machine.TextOf(args, "pool"), machine.SizeText(args, "disk"); pool != "" || disk != "" {
		d := map[string]string{"type": "disk", "path": "/"}
		if pool == "" {
			pool = "default"
		}
		d["pool"] = pool
		if disk != "" {
			d["size"] = disk
		}
		devs["root"] = d
	}
	if n := machine.TextOf(args, "network"); n != "" {
		devs["eth0"] = map[string]string{"type": "nic", "network": n, "name": "eth0"}
	}
	profiles := []string{"default"}
	if !p.vm {
		profiles = append(profiles, NebulaProfile)
	}
	image := machine.TextOf(args, "image")
	ev.Log("info", fmt.Sprintf("making the %s %s from %s", p.itype(), r.Name, image))
	err = e.Create(ctx, NewInstance{Name: r.Name, Type: p.itype(), Description: "Made by Rookery", Source: source(image), Config: cfg,
		Devices: devs, Profiles: profiles})
	if err != nil {
		if IsNotFound(err) {
			return machine.Provisioned{}, machine.Precondition("machine.no_image", "make it with make machine-images, or name another image",
				"Incus has no image %s: %v", image, err)
		}
		return machine.Provisioned{}, unavailable(err)
	}
	ev.Progress(1, 2, "starting")
	if err := e.SetState(ctx, r.Name, "start", false); err != nil {
		_ = e.Delete(context.WithoutCancel(ctx), r.Name)
		return machine.Provisioned{}, fmt.Errorf("start %s: %w", r.Name, err)
	}
	ev.Progress(2, 2, "running")
	return p.provisioned(ctx, e, r.Name)
}

func (p *Provisioner) provisioned(ctx context.Context, e Engine, name string) (machine.Provisioned, error) {
	st, err := e.State(ctx, name)
	if err != nil {
		return machine.Provisioned{}, err
	}
	out := machine.Provisioned{ID: name, State: state(st.Status)}
	if len(st.Addresses) > 0 {
		out.Address = st.Addresses[0]
	}
	return out, nil
}

func state(s string) string {
	switch s {
	case "Running":
		return machine.StateRunning
	case "Stopped":
		return machine.StateStopped
	case "Error":
		return machine.StateFailed
	case "Starting", "Stopping", "Freezing", "Frozen":
		return machine.StatePending
	}
	return machine.StateUnknown
}

// mine finds an instance Rookery made.
func (p *Provisioner) mine(ctx context.Context, e Engine, name string) (Instance, error) {
	in, err := e.Instance(ctx, name)
	if err != nil {
		return in, err
	}
	if in.Config[keyToken] == "" {
		return in, machine.Precondition("machine.not_rookerys", "leave it, or remove it with incus delete",
			"Rookery did not make the instance %s, so it leaves it alone", name)
	}
	return in, nil
}

// Destroy stops and deletes an instance Rookery made.
func (p *Provisioner) Destroy(ctx context.Context, t machine.Target, ev machine.Events) (machine.Provisioned, error) {
	e, err := p.engine()
	if err != nil {
		return machine.Provisioned{}, err
	}
	in, err := p.mine(ctx, e, t.ID)
	if IsNotFound(err) {
		return machine.Provisioned{ID: t.ID, State: machine.StateGone}, nil
	}
	if err != nil {
		return machine.Provisioned{}, unavailable(err)
	}
	if in.Running() {
		ev.Log("info", "stopping "+t.ID)
		if err := e.SetState(ctx, t.ID, "stop", true); err != nil && !IsNotFound(err) {
			return machine.Provisioned{}, err
		}
	}
	ev.Log("info", "deleting "+t.ID)
	if err := e.Delete(ctx, t.ID); err != nil && !IsNotFound(err) {
		return machine.Provisioned{}, err
	}
	return machine.Provisioned{ID: t.ID, State: machine.StateGone}, nil
}

// SetPower starts or stops an instance.
func (p *Provisioner) SetPower(ctx context.Context, t machine.Target, running bool, ev machine.Events) (machine.Provisioned, error) {
	e, err := p.engine()
	if err != nil {
		return machine.Provisioned{}, err
	}
	if _, err := p.mine(ctx, e, t.ID); IsNotFound(err) {
		return machine.Provisioned{}, machine.NotFound(t.ID)
	} else if err != nil {
		return machine.Provisioned{}, unavailable(err)
	}
	action := map[bool]string{true: "start", false: "stop"}[running]
	ev.Log("info", action+" "+t.ID)
	if err := e.SetState(ctx, t.ID, action, false); err != nil && !strings.Contains(err.Error(), "already") {
		return machine.Provisioned{}, err
	}
	return p.provisioned(ctx, e, t.ID)
}

// Status is what an instance is doing.
func (p *Provisioner) Status(ctx context.Context, t machine.Target) (machine.Status, error) {
	e, err := p.engine()
	if err != nil {
		return machine.Status{}, err
	}
	in, err := e.Instance(ctx, t.ID)
	if IsNotFound(err) {
		return machine.Status{Provisioned: machine.Provisioned{ID: t.ID, State: machine.StateGone}}, nil
	}
	if err != nil {
		return machine.Status{}, unavailable(err)
	}
	pv, err := p.provisioned(ctx, e, t.ID)
	if err != nil {
		return machine.Status{}, err
	}
	return machine.Status{Provisioned: pv, Details: []machine.Detail{{Label: "Type", Value: in.Type}, {Label: "Status", Value: in.Status},
		{Label: "Profiles", Value: strings.Join(in.Profiles, ", ")}}}, nil
}

// List lists the instances Rookery made with these labels.
func (p *Provisioner) List(ctx context.Context, labels map[string]string) ([]machine.Listed, error) {
	e, err := p.engine()
	if err != nil {
		return nil, err
	}
	all, err := e.Instances(ctx)
	if err != nil {
		return nil, unavailable(err)
	}
	var out []machine.Listed
next:
	for _, in := range all {
		if in.Config[keyToken] == "" || in.Type != p.itype() {
			continue
		}
		ls := map[string]string{}
		for k, v := range in.Config {
			if l, ok := strings.CutPrefix(k, keyLabel); ok && k != keyToken {
				ls[l] = v
			}
		}
		for k, v := range labels {
			if ls[k] != v {
				continue next
			}
		}
		out = append(out, machine.Listed{ID: in.Name, Name: in.Name, State: state(in.Status), Labels: ls})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Logs is the instance's console log.
func (p *Provisioner) Logs(ctx context.Context, t machine.Target, tail int, follow bool, line func(string)) error {
	e, err := p.engine()
	if err != nil {
		return err
	}
	text, err := e.Console(ctx, t.ID)
	if IsNotFound(err) {
		return machine.NotFound(t.ID)
	}
	if err != nil {
		return unavailable(err)
	}
	for _, l := range machine.Tail(text, tail) {
		line(l)
	}
	seen := len(text)
	for follow {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
		text, err := e.Console(ctx, t.ID)
		if err != nil {
			return nil
		}
		if len(text) > seen {
			for _, l := range machine.Tail(text[seen:], 0) {
				line(l)
			}
			seen = len(text)
		}
	}
	return nil
}

// Exec runs a command in an instance.
func (p *Provisioner) Exec(ctx context.Context, t machine.Target, cmd []string, stdin []byte, out func(int, []byte)) (int, error) {
	e, err := p.engine()
	if err != nil {
		return -1, err
	}
	if _, err := e.Instance(ctx, t.ID); IsNotFound(err) {
		return -1, machine.NotFound(t.ID)
	}
	x := ExecIO{Stdout: streamWriter{1, out}, Stderr: streamWriter{2, out}}
	if stdin != nil {
		x.Stdin = bytes.NewReader(stdin)
	}
	return e.Exec(ctx, t.ID, cmd, x)
}

type streamWriter struct {
	n   int
	out func(int, []byte)
}

func (w streamWriter) Write(p []byte) (int, error) {
	w.out(w.n, append([]byte{}, p...))
	return len(p), nil
}

// Bootstrap pushes the binary and runs rookery host join through the
// Incus API.
func (p *Provisioner) Bootstrap(ctx context.Context, r machine.BootstrapRequest, ev machine.Events) (machine.Provisioned, error) {
	e, err := p.engine()
	if err != nil {
		return machine.Provisioned{}, err
	}
	if _, err := p.mine(ctx, e, r.Target.ID); IsNotFound(err) {
		return machine.Provisioned{}, machine.NotFound(r.Target.ID)
	} else if err != nil {
		return machine.Provisioned{}, err
	}
	if err := machine.Bootstrap(ctx, shell{e, r.Target.ID}, r, ev); err != nil {
		return machine.Provisioned{}, err
	}
	return p.provisioned(ctx, e, r.Target.ID)
}

type shell struct {
	e    Engine
	name string
}

func (s shell) Exec(ctx context.Context, cmd []string, stdin []byte, stdout, stderr io.Writer) (int, error) {
	x := ExecIO{Stdout: stdout, Stderr: stderr}
	if stdin != nil {
		x.Stdin = bytes.NewReader(stdin)
	}
	return s.e.Exec(ctx, s.name, cmd, x)
}

func (s shell) Push(ctx context.Context, path string, mode os.FileMode, data []byte) error {
	return s.e.Push(ctx, s.name, path, mode, bytes.NewReader(data))
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

var _ machine.Provisioner = (*Provisioner)(nil)
