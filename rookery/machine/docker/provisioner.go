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

	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Type is the provisioner's type.
const Type = "docker/container"

// DefaultImage is the machine image (make machine-images NAME=…).
const DefaultImage = "rookery-machine:latest"

// labelToken is the label of the token a container was made for.
const labelToken = "rookery-token"

// Provisioner makes Docker containers that become hosts: systemd as PID
// 1, privileged, with a cgroup tree of its own, so the host runs Nebula
// and rookeryd as services.
type Provisioner struct {
	// Connect makes the engine for a call's settings; nil: Client.
	Connect func(c machine.Config) (Engine, error)
	Version string
}

// New is the docker/container provisioner.
func New() *Provisioner { return &Provisioner{} }

func kind() machine.Kind {
	return machine.Kind{Kind: machine.KindMachine, Label: "Machine",
		Description: "A privileged container with systemd from the machine image, which becomes a host with Nebula of its own. Root in it is root on the Docker host.",
		Arguments: []provision.Argument{
			{Name: "image", Label: "Image", Description: "The machine image, which runs systemd: make machine-images builds it.", Kind: "text", Default: DefaultImage},
			{Name: "cpus", Label: "CPUs", Description: "How many CPUs it may use, such as 2. Empty sets no limit.", Kind: "text"},
			{Name: "memory", Label: "Memory", Description: "How much memory it may use, such as 4GiB. Empty sets no limit.", Kind: "size"},
			{Name: "network", Label: "Network", Description: "The Docker network it is on. Empty takes the default bridge.", Kind: "text"},
		},
		Capabilities: []string{machine.CapPower, machine.CapExec, machine.CapLogs, machine.CapBootstrap}}
}

// Describe says what the provisioner is.
func (p *Provisioner) Describe() machine.Description {
	return machine.Description{Type: Type, Label: "Docker container", Version: p.Version,
		Description: "Containers on a Docker engine, made through its API, which join as hosts with no SSH.",
		Settings:    []provision.Argument{{Name: "socket", Label: "Socket", Description: "Docker's unix socket.", Kind: "path", Default: DefaultSocket}},
		Secrets:     []machine.SecretDecl{}, Kinds: []machine.Kind{kind()}}
}

func (p *Provisioner) engine(c machine.Config) (Engine, error) {
	if p.Connect != nil {
		return p.Connect(c)
	}
	return NewClient(c.Setting("socket", DefaultSocket)), nil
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
	v, err := e.Version(ctx)
	if err != nil {
		return machine.Health{State: machine.Unreachable, Message: err.Error()}
	}
	h := machine.Health{State: machine.Ready, Details: []machine.Detail{{Label: "Docker", Value: v}}}
	if ok, err := e.HasImage(ctx, DefaultImage); err == nil && !ok {
		h.Details = append(h.Details, machine.Detail{Label: "Machine image", Value: DefaultImage + " is missing: make machine-images"})
	}
	return h
}

// Plan says what create would do.
func (p *Provisioner) Plan(ctx context.Context, r machine.PlanRequest) (machine.Plan, error) {
	k := kind()
	if r.Kind != k.Kind {
		return machine.Plan{}, machine.Invalid([]string{"kind"}, "%s makes machines only", Type)
	}
	args, probs := machine.Arguments(k, r.Arguments)
	pl := machine.Plan{Ready: len(probs) == 0, Problems: probs}
	pl.Steps = append(pl.Steps, machine.PlanStep{Action: "create", What: "container " + r.Name, Detail: machine.Text(args, "image")})
	return pl, nil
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

// Size reads a size such as 4GiB, 512MiB or 2g.
func Size(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	t := strings.ToLower(strings.TrimSpace(s))
	mult := int64(1)
	for _, u := range []struct {
		suffix string
		m      int64
	}{{"kib", 1 << 10}, {"mib", 1 << 20}, {"gib", 1 << 30}, {"tib", 1 << 40}, {"kb", 1e3}, {"mb", 1e6}, {"gb", 1e9}, {"k", 1 << 10}, {"m", 1 << 20}, {"g", 1 << 30}, {"b", 1}} {
		if strings.HasSuffix(t, u.suffix) {
			t, mult = strings.TrimSuffix(t, u.suffix), u.m
			break
		}
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%q is no size, such as 4GiB", s)
	}
	return int64(n * float64(mult)), nil
}

// Create makes and starts a container. The same token again answers the
// same container.
func (p *Provisioner) Create(ctx context.Context, r machine.CreateRequest, ev machine.Events) (machine.Provisioned, error) {
	k := kind()
	if r.Kind != k.Kind {
		return machine.Provisioned{}, machine.Invalid([]string{"kind"}, "%s makes machines only", Type)
	}
	args, probs := machine.Arguments(k, r.Arguments)
	if len(probs) > 0 {
		return machine.Provisioned{}, &machine.Error{Code: 3, Message: probs[0].Message, Problems: probs}
	}
	nano, err := cpus(machine.Text(args, "cpus"))
	if err != nil {
		return machine.Provisioned{}, machine.Invalid([]string{"arguments", "cpus"}, "%v", err)
	}
	mem, err := Size(machine.Text(args, "memory"))
	if err != nil {
		return machine.Provisioned{}, machine.Invalid([]string{"arguments", "memory"}, "%v", err)
	}
	e, err := p.engine(r.Config)
	if err != nil {
		return machine.Provisioned{}, err
	}
	token := hex.EncodeToString(r.Token[:])
	if c, err := e.Inspect(ctx, r.Name); err == nil {
		if c.Labels[labelToken] != token {
			return machine.Provisioned{}, machine.Precondition("machine.name_taken", "choose another name",
				"Docker has a container %s already that Rookery did not make for this resource", r.Name)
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
	image := machine.Text(args, "image")
	if ok, err := e.HasImage(ctx, image); err != nil {
		return machine.Provisioned{}, unavailable(err)
	} else if !ok {
		return machine.Provisioned{}, machine.Precondition("machine.no_image", "build it with make machine-images, or name another image",
			"Docker has no image %s", image)
	}
	labels := map[string]string{labelToken: token}
	for k, v := range r.Labels {
		labels[k] = v
	}
	ev.Log("info", fmt.Sprintf("making the container %s from %s", r.Name, image))
	id, err := e.Create(ctx, NewContainer{Name: r.Name, Image: image, Hostname: r.Name, Labels: labels, Privileged: true, CgroupnsPrivate: true,
		Tmpfs: []string{"/run", "/run/lock"}, StopSignal: "SIGRTMIN+3", Network: machine.Text(args, "network"), NanoCPUs: nano, Memory: mem})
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
	e, err := p.engine(t.Config)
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

// SetPower starts or stops a container.
func (p *Provisioner) SetPower(ctx context.Context, t machine.Target, running bool, ev machine.Events) (machine.Provisioned, error) {
	e, err := p.engine(t.Config)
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
	e, err := p.engine(t.Config)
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
func (p *Provisioner) List(ctx context.Context, c machine.Config, labels map[string]string) ([]machine.Listed, error) {
	e, err := p.engine(c)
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
		out = append(out, machine.Listed{ID: x.Name, Kind: machine.KindMachine, Name: x.Name, State: state(x.State), Labels: ls})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Logs is the container's log.
func (p *Provisioner) Logs(ctx context.Context, t machine.Target, tail int, follow bool, line func(string)) error {
	e, err := p.engine(t.Config)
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
	e, err := p.engine(t.Config)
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
	e, err := p.engine(r.Target.Config)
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
