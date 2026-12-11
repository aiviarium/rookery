package docker

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/machine"
	machineimage "github.com/aiviarium/rookery/rookery/machine/image"
	"github.com/aiviarium/rookery/rookery/release"
)

// Type is the provisioner's type.
const Type = "docker/container"

// DefaultImage is the machine image (make machine-images NAME=…).
const DefaultImage = "rookery-machine:latest"

// PublishedImage is where a build's machine image is published, tagged as
// release.ImageTag names it.
const PublishedImage = "ghcr.io/aiviarium/rookery-machine"

// labelToken is the label of the token a container was made for.
const labelToken = "rookery-token"

// Provisioner makes Docker containers that become hosts: systemd as PID
// 1, with a cgroup tree of its own, so the host runs rookeryd as a
// service. It uses the nest's own Docker.
type Provisioner struct {
	// Connect makes the engine; nil: the local socket.
	Connect func() (Engine, error)
	Version string
	// Commit is the commit the program was built from, which tags a
	// development build's published machine image.
	Commit string
	// Config is the offering feature's config on this host: its image is
	// the default of the argument, and sysbox makes the machine's runtime
	// sysbox-runc.
	Config map[string]any
}

// New is the docker/container provisioner.
func New() *Provisioner { return &Provisioner{} }

// image is the machine image the offering feature names, or DefaultImage.
func (p *Provisioner) image() string {
	if v := machine.TextOf(p.Config, "image"); v != "" {
		return v
	}
	return DefaultImage
}

// Arguments are what making a machine takes. The offering feature's image,
// network, CPUs and memory are the defaults.
func (p *Provisioner) Arguments() []schema.Field {
	cpus := machine.NumberArg("cpus", "CPUs", "How many CPUs it may use, such as 1.5. Empty sets no limit.", nil)
	if v := machine.TextOf(p.Config, "cpus"); v != "" && v != "0" {
		cpus = machine.UI(cpus, "default", v)
	}
	memory := machine.SizeArg("memory", "Memory", "How much memory it may use. Empty sets no limit.", nil)
	if v := machine.TextOf(p.Config, "memory"); v != "" {
		memory = machine.UI(memory, "default", v)
	}
	network := machine.ChoiceArg("network", "Network", "The Docker network it is on.", "The default bridge", p.networks())
	if v := machine.TextOf(p.Config, "network"); v != "" {
		network = machine.UI(network, "default", v)
	}
	return []schema.Field{
		machine.UI(machine.Arg("image", machine.Text, "Image", "The machine image, which runs systemd; the nest pulls the published one the first time, or builds it.", p.image()), "mono", true),
		machine.UI(cpus, "placeholder", "No limit"),
		machine.UI(memory, "placeholder", "No limit"),
		network,
	}
}

// networks are the nest's Docker networks but host and none, for the
// picker; none when Docker cannot say, and the field takes text.
func (p *Provisioner) networks() []string {
	e, err := p.engine()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ns, err := e.Networks(ctx)
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range ns {
		if n != "host" && n != "none" {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// About says what the provisioner is.
func (p *Provisioner) About() machine.About {
	return machine.About{Label: "Docker container", Version: p.Version,
		Description: "Containers with systemd on the nest's Docker, which join as hosts with no SSH. Unless using Sysbox, systemd and nested Docker need SYS_ADMIN and NET_ADMIN and relaxed security profiles. Use trusted workloads only."}
}

func (p *Provisioner) engine() (Engine, error) {
	if p.Connect != nil {
		return p.Connect()
	}
	return NewClient(DefaultSocket), nil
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
	v, err := e.Version(ctx)
	if err != nil {
		return machine.Health{State: machine.Unreachable, Message: err.Error()}
	}
	h := machine.Health{State: machine.Ready, Details: []machine.Detail{{Label: "Docker", Value: v}}}
	if ok, err := e.HasImage(ctx, p.image()); err == nil && !ok {
		h.Details = append(h.Details, machine.Detail{Label: "Machine image", Value: p.image() + " is missing: make machine-images"})
	}
	return h
}

func cpus(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 {
		return 0, fmt.Errorf("cpus is a number, such as 2")
	}
	return int64(f * 1e9), nil
}

// Size reads a size such as 4GiB, 512MiB, 2g or a number of bytes.
func Size(s string) (int64, error) { return machine.ParseSize(s) }

// Create makes and starts a container. The same token again answers the
// same container.
func (p *Provisioner) Create(ctx context.Context, r machine.CreateRequest, ev machine.Events) (machine.Provisioned, error) {
	args := machine.Defaults(p.Arguments(), r.Arguments)
	network := machine.TextOf(args, "network")
	if network == "host" || strings.HasPrefix(network, "container:") {
		return machine.Provisioned{}, machine.Invalid([]string{"arguments", "network"}, "a machine needs its own network namespace")
	}
	nano, err := cpus(machine.TextOf(args, "cpus"))
	if err != nil {
		return machine.Provisioned{}, machine.Invalid([]string{"arguments", "cpus"}, "%v", err)
	}
	mem, err := Size(machine.TextOf(args, "memory"))
	if err != nil {
		return machine.Provisioned{}, machine.Invalid([]string{"arguments", "memory"}, "%v", err)
	}
	e, err := p.engine()
	if err != nil {
		return machine.Provisioned{}, err
	}
	token := hex.EncodeToString(r.Token[:])
	if c, err := e.Inspect(ctx, r.Name); err == nil {
		if c.Labels[labelToken] != token {
			return machine.Provisioned{}, machine.Precondition("machine.name_taken", "choose another name",
				"Docker has a container %s already that Rookery did not make for this resource", r.Name)
		}
		if err := safeMachine(c); err != nil {
			return machine.Provisioned{}, err
		}
		ev.Log("info", "the container "+r.Name+" is there already")
		if !c.Running() {
			if err := e.Start(ctx, c.ID); err != nil {
				return machine.Provisioned{}, err
			}
		}
		return p.provisioned(ctx, e, c.ID)
	} else if !IsNotFound(err) {
		return machine.Provisioned{}, unavailable(err)
	}
	image := machine.TextOf(args, "image")
	runtime := ""
	profile := machineimage.DockerProfile()
	if machine.BoolOf(p.Config, "sysbox") {
		runtime = "sysbox-runc"
		profile = machineimage.Profile{}
	}
	if ok, err := e.HasImage(ctx, image); err != nil {
		return machine.Provisioned{}, unavailable(err)
	} else if !ok && image == DefaultImage {
		if image, err = p.machineImage(ctx, e, ev); err != nil {
			return machine.Provisioned{}, err
		}
	} else if !ok {
		return machine.Provisioned{}, machine.Precondition("machine.no_image", "pull or build it on the nest, or leave the image empty for the machine image",
			"Docker has no image %s", image)
	}
	labels := map[string]string{labelToken: token}
	for k, v := range r.Labels {
		labels[k] = v
	}
	ev.Log("info", fmt.Sprintf("making the container %s from %s", r.Name, image))
	id, err := e.Create(ctx, NewContainer{Name: r.Name, Image: image, Hostname: r.Name, Labels: labels, CapAdd: profile.CapAdd, SecurityOpt: profile.SecurityOpt, Cmd: profile.Cmd, CgroupnsPrivate: true,
		Tmpfs: []string{"/run", "/run/lock"}, StopSignal: "SIGRTMIN+3", Network: network, NanoCPUs: nano, Memory: mem,
		Runtime: runtime, Restart: "unless-stopped"}) // rookery.machines.machine_power_kept
	if err != nil {
		return machine.Provisioned{}, unavailable(err)
	}
	ev.Progress(1, 2, "starting")
	if err := e.Start(ctx, id); err != nil {
		_ = e.Remove(context.WithoutCancel(ctx), id)
		return machine.Provisioned{}, fmt.Errorf("start %s: %w", r.Name, err)
	}
	ev.Progress(2, 2, "running")
	return p.provisioned(ctx, e, id)
}

// machineImage is the machine image of this build: the one it published,
// pulled the first time, or else built once on the nest from the recipe in
// this program (a build that published none, or a nest that can't reach
// the registry).
func (p *Provisioner) machineImage(ctx context.Context, e Engine, ev machine.Events) (string, error) {
	if tag := release.ImageTag(p.Version, p.Commit); tag != "dev" {
		published := PublishedImage + ":" + tag
		if ok, err := e.HasImage(ctx, published); err != nil {
			return "", unavailable(err)
		} else if ok {
			return published, nil
		}
		ev.Log("info", "pulling the machine image "+published)
		err := e.Pull(ctx, published)
		if err == nil {
			return published, nil
		}
		ev.Log("warn", fmt.Sprintf("can't pull %s (%v); building the machine image on this nest instead", published, err))
	}
	ev.Log("info", "building the machine image "+DefaultImage+" on this nest; this takes a minute or two, once")
	bctx, err := machineimage.Context()
	if err != nil {
		return "", err
	}
	if err := e.Build(ctx, DefaultImage, "machine", bctx, nil); err != nil {
		return "", unavailable(err)
	}
	return DefaultImage, nil
}

func state(s string) string {
	switch s {
	case "running":
		return machine.StateRunning
	case "exited", "created":
		return machine.StateStopped
	case "dead":
		return machine.StateFailed
	case "restarting", "paused", "removing":
		return machine.StatePending
	}
	return machine.StateUnknown
}

func (p *Provisioner) provisioned(ctx context.Context, e Engine, id string) (machine.Provisioned, error) {
	c, err := e.Inspect(ctx, id)
	if err != nil {
		return machine.Provisioned{}, err
	}
	out := machine.Provisioned{ID: c.Name, State: state(c.State)}
	if len(c.Addresses) > 0 {
		out.Address = c.Addresses[0]
	}
	return out, nil
}

func (p *Provisioner) mine(ctx context.Context, e Engine, id string) (Container, error) {
	c, err := e.Inspect(ctx, id)
	if err != nil {
		return c, err
	}
	if c.Labels[labelToken] == "" {
		return c, machine.Precondition("machine.not_rookerys", "leave it, or remove it with docker rm",
			"Rookery did not make the container %s, so it leaves it alone", id)
	}
	return c, nil
}

// Destroy removes a container Rookery made.
func (p *Provisioner) Destroy(ctx context.Context, t machine.Target, ev machine.Events) (machine.Provisioned, error) {
	e, err := p.engine()
	if err != nil {
		return machine.Provisioned{}, err
	}
	c, err := p.mine(ctx, e, t.ID)
	if IsNotFound(err) {
		return machine.Provisioned{ID: t.ID, State: machine.StateGone}, nil
	}
	if err != nil {
		return machine.Provisioned{}, unavailable(err)
	}
	ev.Log("info", "removing the container "+c.Name)
	if err := e.Remove(ctx, c.ID); err != nil && !IsNotFound(err) {
		return machine.Provisioned{}, err
	}
	return machine.Provisioned{ID: t.ID, State: machine.StateGone}, nil
}

// Old containers retain their device permissions across restarts. Allow
// stopping and removing them, but never start them again.
func safeMachine(c Container) error {
	if c.Privileged {
		return machine.Precondition("machine.privileged", "back up its data and recreate the machine", "%s has unrestricted access to the host devices", c.Name)
	}
	return nil
}

// SetPower starts or stops a container.
func (p *Provisioner) SetPower(ctx context.Context, t machine.Target, running bool, ev machine.Events) (machine.Provisioned, error) {
	e, err := p.engine()
	if err != nil {
		return machine.Provisioned{}, err
	}
	c, err := p.mine(ctx, e, t.ID)
	if IsNotFound(err) {
		return machine.Provisioned{}, machine.NotFound(t.ID)
	} else if err != nil {
		return machine.Provisioned{}, unavailable(err)
	}
	if running {
		if err := safeMachine(c); err != nil {
			return machine.Provisioned{}, err
		}
		ev.Log("info", "starting "+c.Name)
		err = e.Start(ctx, c.ID)
	} else {
		ev.Log("info", "stopping "+c.Name)
		err = e.Stop(ctx, c.ID)
	}
	if err != nil {
		return machine.Provisioned{}, err
	}
	return p.provisioned(ctx, e, c.ID)
}

// Status is what a container is doing.
func (p *Provisioner) Status(ctx context.Context, t machine.Target) (machine.Status, error) {
	e, err := p.engine()
	if err != nil {
		return machine.Status{}, err
	}
	c, err := e.Inspect(ctx, t.ID)
	if IsNotFound(err) {
		return machine.Status{Provisioned: machine.Provisioned{ID: t.ID, State: machine.StateGone}}, nil
	}
	if err != nil {
		return machine.Status{}, unavailable(err)
	}
	pv := machine.Provisioned{ID: c.Name, State: state(c.State)}
	if len(c.Addresses) > 0 {
		pv.Address = c.Addresses[0]
	}
	return machine.Status{Provisioned: pv, Details: []machine.Detail{{Label: "Image", Value: c.Image}, {Label: "State", Value: c.State},
		{Label: "Id", Value: c.ID[:min(12, len(c.ID))]}}}, nil
}

// List lists the containers Rookery made with these labels.
func (p *Provisioner) List(ctx context.Context, labels map[string]string) ([]machine.Listed, error) {
	e, err := p.engine()
	if err != nil {
		return nil, err
	}
	want := map[string]string{labelToken: ""}
	for k, v := range labels {
		want[k] = v
	}
	cs, err := e.Containers(ctx, want)
	if err != nil {
		return nil, unavailable(err)
	}
	out := make([]machine.Listed, 0, len(cs))
	for _, x := range cs {
		ls := map[string]string{}
		for k, v := range x.Labels {
			if k != labelToken && strings.HasPrefix(k, "rookery-") {
				ls[k] = v
			}
		}
		out = append(out, machine.Listed{ID: x.Name, Name: x.Name, State: state(x.State), Labels: ls})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Logs is the container's log.
func (p *Provisioner) Logs(ctx context.Context, t machine.Target, tail int, follow bool, line func(string)) error {
	e, err := p.engine()
	if err != nil {
		return err
	}
	if tail <= 0 {
		tail = 100
	}
	w := &lineSink{line: line}
	err = e.Logs(ctx, t.ID, tail, follow, w)
	w.flush()
	if IsNotFound(err) {
		return machine.NotFound(t.ID)
	}
	if err != nil && ctx.Err() == nil {
		return unavailable(err)
	}
	return nil
}

type lineSink struct {
	line func(string)
	buf  []byte
}

func (l *lineSink) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		l.line(string(l.buf[:i]))
		l.buf = l.buf[i+1:]
	}
}

func (l *lineSink) flush() {
	if len(l.buf) > 0 {
		l.line(string(l.buf))
	}
}

// Exec runs a command in a container.
func (p *Provisioner) Exec(ctx context.Context, t machine.Target, cmd []string, stdin []byte, out func(int, []byte)) (int, error) {
	e, err := p.engine()
	if err != nil {
		return -1, err
	}
	if _, err := e.Inspect(ctx, t.ID); IsNotFound(err) {
		return -1, machine.NotFound(t.ID)
	}
	var in io.Reader
	if stdin != nil {
		in = bytes.NewReader(stdin)
	}
	return e.Exec(ctx, t.ID, cmd, in, streamWriter{1, out}, streamWriter{2, out})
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
// Docker API.
func (p *Provisioner) Bootstrap(ctx context.Context, r machine.BootstrapRequest, ev machine.Events) (machine.Provisioned, error) {
	e, err := p.engine()
	if err != nil {
		return machine.Provisioned{}, err
	}
	c, err := p.mine(ctx, e, r.Target.ID)
	if IsNotFound(err) {
		return machine.Provisioned{}, machine.NotFound(r.Target.ID)
	} else if err != nil {
		return machine.Provisioned{}, err
	}
	if err := machine.Bootstrap(ctx, shell{e, c.ID}, r, ev); err != nil {
		return machine.Provisioned{}, err
	}
	return p.provisioned(ctx, e, c.ID)
}

type shell struct {
	e  Engine
	id string
}

func (s shell) Exec(ctx context.Context, cmd []string, stdin []byte, stdout, stderr io.Writer) (int, error) {
	var in io.Reader
	if stdin != nil {
		in = bytes.NewReader(stdin)
	}
	return s.e.Exec(ctx, s.id, cmd, in, stdout, stderr)
}

func (s shell) Push(ctx context.Context, path string, mode os.FileMode, data []byte) error {
	return s.e.Copy(ctx, s.id, path, mode, data)
}

var _ machine.Provisioner = (*Provisioner)(nil)
