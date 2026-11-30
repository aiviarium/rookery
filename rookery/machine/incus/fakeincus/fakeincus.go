// Package fakeincus is a fake of the part of Incus's API the provisioner
// uses (incus.Engine), in memory. An instance is a folder; its commands run
// on this machine (machine/fakeexec) unless Hook takes them. The contract
// in machine/enginetest holds it to what a real Incus does.
package fakeincus

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"

	"github.com/aiviarium/rookery/rookery/machine/fakeexec"
	"github.com/aiviarium/rookery/rookery/machine/incus"
)

// Fake is an Incus.
type Fake struct {
	// Dir holds the instances' folders.
	Dir string
	// Hook takes commands before they run.
	Hook fakeexec.Hook
	// Aliases are the local images; nil: any alias is there.
	Aliases []string
	// Address is the address each instance gets, by name; else 10.99.0.N.
	Address func(name string) string

	mu        sync.Mutex
	instances map[string]*instance
	profiles  map[string]incus.Profile
	n         int
	// Calls counts calls by method, for tests.
	Calls map[string]int
}

type instance struct {
	incus.Instance
	devices map[string]map[string]string
	root    fakeexec.Root
	addr    string
	console []byte
}

// New makes a fake with its instances under dir.
func New(dir string) *Fake {
	return &Fake{Dir: dir, instances: map[string]*instance{}, profiles: map[string]incus.Profile{
		"default": {Name: "default", Config: map[string]string{}, Devices: map[string]map[string]string{}}}, Calls: map[string]int{}}
}

func (f *Fake) count(m string) { f.Calls[m]++ }

func notFound(what string) error { return fmt.Errorf("incus: %s: %w", what, incus.ErrNotFound) }

// Server is the fake's version.
func (f *Fake) Server(ctx context.Context) (incus.Server, error) {
	return incus.Server{Version: "7.5.1-fake", Drivers: []string{"lxc", "qemu"}, Project: "default"}, nil
}

// Instances lists them.
func (f *Fake) Instances(ctx context.Context) ([]incus.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count("Instances")
	out := []incus.Instance{}
	for _, i := range f.instances {
		out = append(out, i.copy())
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, nil
}

func (i *instance) copy() incus.Instance {
	c := i.Instance
	c.Config = map[string]string{}
	for k, v := range i.Config {
		c.Config[k] = v
	}
	c.Profiles = append([]string{}, i.Profiles...)
	return c
}

// Instance is one.
func (f *Fake) Instance(ctx context.Context, name string) (incus.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i, ok := f.instances[name]
	if !ok {
		return incus.Instance{}, notFound("no instance " + name)
	}
	return i.copy(), nil
}

// Device is an instance's device, for tests.
func (f *Fake) Device(name, dev string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i, ok := f.instances[name]; ok {
		if d, ok := i.devices[dev]; ok {
			return d
		}
		for _, p := range i.Profiles {
			if d, ok := f.profiles[p].Devices[dev]; ok {
				return d
			}
		}
	}
	return nil
}

// Create makes an instance, stopped.
func (f *Fake) Create(ctx context.Context, n incus.NewInstance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count("Create")
	if _, ok := f.instances[n.Name]; ok {
		return fmt.Errorf("incus: Instance %q already exists", n.Name)
	}
	if n.Source.Server == "" && f.Aliases != nil && !contains(f.Aliases, n.Source.Alias) {
		return notFound("Image " + n.Source.Alias)
	}
	for _, p := range n.Profiles {
		if _, ok := f.profiles[p]; !ok {
			return notFound("Profile " + p)
		}
		if n.Type == incus.VirtualMachine {
			for _, d := range f.profiles[p].Devices {
				if d["type"] == "unix-char" {
					return fmt.Errorf("incus: unix-char devices are for containers only")
				}
			}
		}
	}
	f.n++
	dir := fmt.Sprintf("%s/%s", f.Dir, n.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cfg := map[string]string{}
	for k, v := range n.Config {
		cfg[k] = v
	}
	addr := fmt.Sprintf("10.99.0.%d", f.n+1)
	if f.Address != nil {
		addr = f.Address(n.Name)
	}
	f.instances[n.Name] = &instance{Instance: incus.Instance{Name: n.Name, Type: n.Type, Status: "Stopped", Description: n.Description,
		Config: cfg, Profiles: append([]string{}, n.Profiles...)}, devices: n.Devices, root: fakeexec.Root(dir), addr: addr,
		console: []byte("booting " + n.Name + "\n")}
	return nil
}

// SetState starts or stops one.
func (f *Fake) SetState(ctx context.Context, name, action string, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count("SetState." + action)
	i, ok := f.instances[name]
	if !ok {
		return notFound("no instance " + name)
	}
	switch action {
	case "start":
		i.Status = "Running"
		i.console = append(i.console, "started\n"...)
	case "stop":
		i.Status = "Stopped"
	default:
		return fmt.Errorf("incus: no action %s", action)
	}
	return nil
}

// Delete removes a stopped one.
func (f *Fake) Delete(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count("Delete")
	i, ok := f.instances[name]
	if !ok {
		return notFound("no instance " + name)
	}
	if i.Status == "Running" {
		return fmt.Errorf("incus: The instance is running, stop it first")
	}
	delete(f.instances, name)
	return os.RemoveAll(string(i.root))
}

// State is its state.
func (f *Fake) State(ctx context.Context, name string) (incus.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i, ok := f.instances[name]
	if !ok {
		return incus.State{}, notFound("no instance " + name)
	}
	st := incus.State{Status: i.Status}
	if i.Status == "Running" {
		st.Addresses = []string{i.addr}
	}
	return st, nil
}

// Exec runs a command.
func (f *Fake) Exec(ctx context.Context, name string, cmd []string, x incus.ExecIO) (int, error) {
	f.mu.Lock()
	f.count("Exec")
	i, ok := f.instances[name]
	running := ok && i.Status == "Running"
	f.mu.Unlock()
	if !ok {
		return -1, notFound("no instance " + name)
	}
	if !running {
		return -1, fmt.Errorf("incus: Instance is not running")
	}
	return i.root.Run(ctx, name, f.Hook, cmd, x.Stdin, x.Stdout, x.Stderr)
}

// Push writes a file into one.
func (f *Fake) Push(ctx context.Context, name, path string, mode os.FileMode, data io.Reader) error {
	f.mu.Lock()
	f.count("Push")
	i, ok := f.instances[name]
	f.mu.Unlock()
	if !ok {
		return notFound("no instance " + name)
	}
	return i.root.Write(path, mode, data)
}

// Root is an instance's folder, for tests.
func (f *Fake) Root(name string) fakeexec.Root {
	f.mu.Lock()
	defer f.mu.Unlock()
	if i, ok := f.instances[name]; ok {
		return i.root
	}
	return ""
}

// Profile is one profile.
func (f *Fake) Profile(ctx context.Context, name string) (incus.Profile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.profiles[name]
	if !ok {
		return incus.Profile{}, notFound("Profile " + name)
	}
	return p, nil
}

// CreateProfile makes one.
func (f *Fake) CreateProfile(ctx context.Context, p incus.Profile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count("CreateProfile")
	if _, ok := f.profiles[p.Name]; ok {
		return fmt.Errorf("incus: Profile %q already exists", p.Name)
	}
	f.profiles[p.Name] = p
	return nil
}

// Images are the fake's images.
func (f *Fake) Images(ctx context.Context) ([]incus.Image, error) {
	var out []incus.Image
	for _, a := range f.Aliases {
		out = append(out, incus.Image{Fingerprint: "f-" + a, Aliases: []string{a}, Type: "container"})
	}
	return out, nil
}

// Pools is one pool, default.
func (f *Fake) Pools(ctx context.Context) ([]incus.Pool, error) {
	return []incus.Pool{{Name: "default", Driver: "dir"}}, nil
}

// Networks is one managed bridge, incusbr0.
func (f *Fake) Networks(ctx context.Context) ([]incus.Network, error) {
	return []incus.Network{{Name: "incusbr0", Type: "bridge", Managed: true}}, nil
}

// Console is its console log.
func (f *Fake) Console(ctx context.Context, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i, ok := f.instances[name]
	if !ok {
		return "", notFound("no instance " + name)
	}
	return string(i.console), nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

var _ incus.Engine = (*Fake)(nil)
