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

	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Types of the provisioners.
const (
	TypeContainer = "incus/container"
	TypeVM        = "incus/vm"
)

// NebulaProfile is the profile every container Rookery makes gets: the
// host's /dev/net/tun, so the machine runs Nebula with a TUN device of its
// own (plan section 6). Virtual machines have their own kernel's TUN and
// cannot take a unix-char device, so they do not get it.
const NebulaProfile = "rookery-nebula"

// The config keys Rookery keeps on an instance.
const (
	keyToken = "user.rookery-token"
	keyLabel = "user."
)

// Provisioner makes Incus containers or virtual machines.
type Provisioner struct {
	vm bool
	// Connect makes the engine for a call's settings; nil: Client.
	Connect func(c machine.Config) (Engine, error)
	// Version is the provisioner's version.
	Version string
}

// NewContainers is the incus/container provisioner.
func NewContainers() *Provisioner { return &Provisioner{} }

// NewVMs is the incus/vm provisioner.
func NewVMs() *Provisioner { return &Provisioner{vm: true} }

func (p *Provisioner) typ() string {
	if p.vm {
		return TypeVM
	}
	return TypeContainer
}

func (p *Provisioner) itype() string {
	if p.vm {
		return VirtualMachine
	}
	return Container
}

// Settings of both.
var settings = []provision.Argument{
	{Name: "socket", Label: "Socket", Description: "Incus's unix socket. Empty finds the local one.", Kind: "path"},
	{Name: "server", Label: "Server", Description: "An HTTPS address of Incus's API, such as https://192.0.2.10:8443, instead of the socket. It takes the client certificate.", Kind: "text"},
	{Name: "project", Label: "Project", Description: "The Incus project Rookery makes its machines in.", Kind: "text", Default: "default"},
}

var secrets = []machine.SecretDecl{
	{Name: "client_cert", Label: "Client certificate", Description: "The certificate Rookery presents to an Incus server reached at its HTTPS address."},
	{Name: "client_key", Label: "Client key", Description: "The client certificate's key."},
	{Name: "server_cert", Label: "Server certificate", Description: "The server's certificate, pinned. Empty trusts the system's roots."},
}

func (p *Provisioner) kind() machine.Kind {
	args := []provision.Argument{
		{Name: "image", Label: "Image", Description: "The image to start from: a local alias such as rookery-machine, or images:ALIAS on images.linuxcontainers.org.", Kind: "text",
			Default: map[bool]string{false: "images:ubuntu/24.04", true: "images:ubuntu/24.04/cloud"}[p.vm]},
		{Name: "cpus", Label: "CPUs", Description: "How many CPUs it may use. Empty sets no limit.", Kind: "text", Default: map[bool]any{false: nil, true: "2"}[p.vm]},
		{Name: "memory", Label: "Memory", Description: "How much memory it may use, such as 4GiB. Empty sets no limit.", Kind: "size", Default: map[bool]any{false: nil, true: "4GiB"}[p.vm]},
		{Name: "disk", Label: "Disk size", Description: "The size of its root disk, such as 20GiB. Empty takes the profile's.", Kind: "size"},
		{Name: "pool", Label: "Storage pool", Description: "The storage pool of its root disk. Empty takes the default profile's.", Kind: "text"},
		{Name: "network", Label: "Network", Description: "The network it is attached to. Empty takes the default profile's.", Kind: "text"},
	}
	caps := []string{machine.CapPower, machine.CapExec, machine.CapLogs, machine.CapBootstrap}
	label, desc := "Machine", "A system container that becomes a host, with Nebula on a TUN device of its own (profile rookery-nebula)."
	if p.vm {
		args = append(args, provision.Argument{Name: "network_config", Label: "Network configuration", Kind: "longText",
			Description: "cloud-init's network configuration (netplan version 2), for a network without DHCP. Empty takes DHCP."})
		caps = append(caps, machine.CapSeed)
		desc = "A KVM guest that becomes a host. Its server needs KVM."
	} else {
		args = append(args, provision.Argument{Name: "nesting", Label: "Nesting", Kind: "boolean", Default: true,
			Description: "Whether containers can run in it, such as Docker's. It also lets the guest's systemd come up unprivileged."})
	}
	return machine.Kind{Kind: machine.KindMachine, Label: label, Description: desc, Arguments: args, Capabilities: caps}
}

// Describe says what the provisioner is.
func (p *Provisioner) Describe() machine.Description {
	d := machine.Description{Type: p.typ(), Version: p.Version, Settings: settings, Secrets: secrets, Kinds: []machine.Kind{p.kind()}}
	if p.vm {
		d.Label, d.Description = "Incus virtual machine", "Virtual machines on an Incus server, made through its API, which join as hosts with no SSH."
	} else {
		d.Label, d.Description = "Incus container", "System containers on an Incus server, made through its API, which join as hosts with no SSH."
	}
	return d
}

func (p *Provisioner) engine(c machine.Config) (Engine, error) {
	if p.Connect != nil {
		return p.Connect(c)
	}
	return New(Options{Socket: c.Setting("socket", ""), Server: c.Setting("server", ""), Project: c.Setting("project", "default"),
		ClientCert: c.Secrets["client_cert"], ClientKey: c.Secrets["client_key"], ServerCert: c.Secrets["server_cert"]})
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
func (p *Provisioner) Check(ctx context.Context, c machine.Config) machine.Health {
	e, err := p.engine(c)
	if err != nil {
		return machine.Health{State: machine.Misconfigured, Message: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s, err := e.Server(ctx)
	if err != nil {
		return machine.Health{State: machine.Unreachable, Message: err.Error()}
	}
	h := machine.Health{State: machine.Ready, Details: []machine.Detail{{Label: "Incus", Value: s.Version},
		{Label: "Drivers", Value: strings.Join(s.Drivers, ", ")}, {Label: "Project", Value: c.Setting("project", "default")}}}
	if p.vm && !contains(s.Drivers, "qemu") {
		// Not set up for them: the node does not offer incus/vm.
		h.State, h.Message = machine.Misconfigured, "this Incus runs no virtual machines: it has no QEMU driver (KVM missing, or virtual_machines off?)"
	}
	if ims, err := e.Images(ctx); err == nil {
		var names []any
		for _, im := range ims {
			if p.vm != (im.Type == VirtualMachine) {
				continue
			}
			for _, a := range im.Aliases {
				names = append(names, a)
			}
		}
		h.Choices = map[string][]any{"image": names}
	}
	if pools, err := e.Pools(ctx); err == nil {
		var names []any
		for _, pl := range pools {
			names = append(names, pl.Name)
		}
		if h.Choices == nil {
			h.Choices = map[string][]any{}
		}
		h.Choices["pool"] = names
	}
	return h
}

// Plan says what create would do.
func (p *Provisioner) Plan(ctx context.Context, r machine.PlanRequest) (machine.Plan, error) {
	k := p.kind()
	if r.Kind != k.Kind {
		return machine.Plan{}, machine.Invalid([]string{"kind"}, "%s makes machines only", p.typ())
	}
	args, probs := machine.Arguments(k, r.Arguments)
	pl := machine.Plan{Ready: len(probs) == 0, Problems: probs}
	if r.ID != "" {
		pl.Steps = append(pl.Steps, machine.PlanStep{Action: "keep", What: "instance " + r.ID})
		return pl, nil
	}
	pl.Steps = append(pl.Steps, machine.PlanStep{Action: "create", What: p.itype() + " " + r.Name, Detail: machine.Text(args, "image")})
	return pl, nil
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
	k := p.kind()
	if r.Kind != k.Kind {
		return machine.Provisioned{}, machine.Invalid([]string{"kind"}, "%s makes machines only", p.typ())
	}
	args, probs := machine.Arguments(k, r.Arguments)
	if len(probs) > 0 {
		return machine.Provisioned{}, &machine.Error{Code: 3, Message: probs[0].Message, Problems: probs}
	}
	e, err := p.engine(r.Config)
	if err != nil {
		return machine.Provisioned{}, machine.Invalid([]string{"settings"}, "%v", err)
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
	if v := machine.Text(args, "cpus"); v != "" {
		cfg["limits.cpu"] = v
	}
	if v := machine.Text(args, "memory"); v != "" {
		cfg["limits.memory"] = v
	}
	if p.vm {
		cfg["security.secureboot"] = "false"
		if r.Seed != nil && r.Seed.UserData != "" {
			cfg["cloud-init.user-data"] = r.Seed.UserData
		}
		if nc := machine.Text(args, "network_config"); nc != "" {
			cfg["cloud-init.network-config"] = nc
		}
	} else if machine.Bool(args, "nesting") {
		cfg["security.nesting"] = "true"
		cfg["security.syscalls.intercept.mknod"] = "true"
		cfg["security.syscalls.intercept.setxattr"] = "true"
	}
	devs := map[string]map[string]string{}
	if pool, disk := machine.Text(args, "pool"), machine.Text(args, "disk"); pool != "" || disk != "" {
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
	if n := machine.Text(args, "network"); n != "" {
		devs["eth0"] = map[string]string{"type": "nic", "network": n, "name": "eth0"}
	}
	profiles := []string{"default"}
	if !p.vm {
		profiles = append(profiles, NebulaProfile)
	}
	image := machine.Text(args, "image")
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
	e, err := p.engine(t.Config)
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
	e, err := p.engine(t.Config)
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
	e, err := p.engine(t.Config)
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
func (p *Provisioner) List(ctx context.Context, c machine.Config, labels map[string]string) ([]machine.Listed, error) {
	e, err := p.engine(c)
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
		out = append(out, machine.Listed{ID: in.Name, Kind: machine.KindMachine, Name: in.Name, State: state(in.Status), Labels: ls})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Logs is the instance's console log.
func (p *Provisioner) Logs(ctx context.Context, t machine.Target, tail int, follow bool, line func(string)) error {
	e, err := p.engine(t.Config)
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
	e, err := p.engine(t.Config)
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
	e, err := p.engine(r.Target.Config)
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
