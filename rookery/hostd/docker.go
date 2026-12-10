//go:build linux

package hostd

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/dockerhost"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// The Docker service: rookery.services' projects and volumes on the
// host's engine, through the docker command (dockerhost). It needs the
// feature docker/engine applied, which installs Docker and Compose.

// DockerFeature is the feature the Docker service needs.
const DockerFeature = "docker/engine"

func (d *Daemon) dockerEngine() *dockerhost.Engine {
	d.dockerOnce.Do(func() {
		r := d.o.Docker
		if r == nil {
			r = dockerhost.ExecRunner{}
		}
		dir := d.layout.Services
		if dir == "" {
			dir = dockerhost.Dir
		}
		d.docker = &dockerhost.Engine{Dir: dir, Runner: r, Now: d.o.Now}
	})
	return d.docker
}

// dockerReady refuses the Docker service on a host without docker/engine.
func (d *Daemon) dockerReady() error {
	_, features := d.hostType()
	if !slices.Contains(features, DockerFeature) {
		return d.precondition("host.no_docker", "docker/engine is not applied on this host",
			"add the feature docker/engine to the host's profile and apply it")
	}
	return nil
}

// dockerError turns dockerhost's errors into the daemon's.
func dockerError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, dockerhost.ErrInvalid):
		return fmt.Errorf("%w: %s", errInvalid, message(err, dockerhost.ErrInvalid))
	case errors.Is(err, dockerhost.ErrNotFound):
		return fmt.Errorf("%w: %s", errNotFound, message(err, dockerhost.ErrNotFound))
	case errors.Is(err, dockerhost.ErrExists):
		return fmt.Errorf("%w: %s", errExists, message(err, dockerhost.ErrExists))
	case errors.Is(err, dockerhost.ErrInUse):
		return fmt.Errorf("%w: %s", errPrecondition, message(err, dockerhost.ErrInUse))
	case errors.Is(err, dockerhost.ErrUnavailable):
		return fmt.Errorf("%w: %s", errPrecondition, message(err, dockerhost.ErrUnavailable))
	case errors.Is(err, dockerhost.ErrFailed):
		return fmt.Errorf("%w: %s", errPrecondition, message(err, dockerhost.ErrFailed))
	}
	return err
}

// logStream sends lines as LogItems.
type logStream struct {
	d    *Daemon
	call *session.ServerCall
	ctx  context.Context
	mu   sync.Mutex
	seq  uint64
	err  error
}

func (l *logStream) send(level, text string, fields map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return
	}
	l.seq++
	item := map[string]any{"seq": l.seq, "at": time.Now().UTC(), "level": l.d.t.Enum("LogLevel." + level), "text": text}
	if fields != nil {
		item["fields"] = sval.ValuesOut(l.d.t, fields)
	}
	l.err = l.call.Send(l.ctx, l.d.t.MustStruct("LogItem", item))
}

// composeLog is docker compose's output: its progress goes to stderr,
// which is not an error by itself.
func (l *logStream) composeLog(_ bool, s string) { l.send("info", s, nil) }

func (d *Daemon) dockerDeploy(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	in, err := d.input(call, "ComposeDeploy")
	if err != nil {
		return nil, err
	}
	if err := d.dockerReady(); err != nil {
		return nil, err
	}
	dep := dockerhost.Deploy{Project: sval.String(in, "project"), Compose: sval.String(in, "compose"), Env: sval.StringMap(in["env"]),
		Name: sval.String(in, "name"), Revision: sval.Uint(in, "revision")}
	dep.Pull, _ = in["pull"].(bool)
	for _, fv := range sval.List(in, "files") {
		f, err := d.t.Fields("ComposeFile", fv)
		if err != nil {
			return nil, err
		}
		content, _ := f["content"].([]byte)
		dep.Files = append(dep.Files, dockerhost.File{Path: sval.String(f, "path"), Content: content, Mode: os.FileMode(sval.Uint(f, "mode") & 0o777)})
	}
	for i := range dep.Files {
		if dep.Files[i].Mode == 0 {
			dep.Files[i].Mode = 0o644
		}
	}
	l := &logStream{d: d, call: call, ctx: ctx}
	if err := d.dockerEngine().Deploy(ctx, dep, l.composeLog); err != nil {
		return nil, dockerError(err)
	}
	return nil, l.err
}

func (d *Daemon) dockerAct(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	in, err := d.input(call, "ComposeAction")
	if err != nil {
		return nil, err
	}
	if err := d.dockerReady(); err != nil {
		return nil, err
	}
	rv, _ := in["removeVolumes"].(bool)
	l := &logStream{d: d, call: call, ctx: ctx}
	if err := d.dockerEngine().Act(ctx, sval.String(in, "project"), d.t.EnumName(in["verb"]), rv, l.composeLog); err != nil {
		return nil, dockerError(err)
	}
	return nil, l.err
}

func (d *Daemon) dockerStatus(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	p, _ := in.(string)
	if err := d.dockerReady(); err != nil {
		return nil, err
	}
	st, err := d.dockerEngine().Status(ctx, p)
	if err != nil {
		return nil, dockerError(err)
	}
	return d.projectOut(st), nil
}

func (d *Daemon) dockerProjects(ctx context.Context, _ *session.ServerCall, _ *caller) (any, error) {
	if err := d.dockerReady(); err != nil {
		return nil, err
	}
	ps, err := d.dockerEngine().Projects(ctx)
	if err != nil {
		return nil, dockerError(err)
	}
	out := []any{}
	for _, p := range ps {
		out = append(out, d.projectOut(p))
	}
	return out, nil
}

func (d *Daemon) projectOut(p dockerhost.Project) value.Struct {
	cs := []any{}
	for _, c := range p.Containers {
		cs = append(cs, d.containerOut(c))
	}
	m := map[string]any{"project": p.Project, "deployed": p.Deployed, "containers": cs}
	if p.Meta != nil {
		m["deployedAt"] = p.Meta.DeployedAt
		if sum, err := hex.DecodeString(p.Meta.SHA256); err == nil && len(sum) > 0 {
			m["sha256"] = sum
		}
		if p.Meta.Name != "" {
			m["name"] = p.Meta.Name
		}
		if p.Meta.Revision != 0 {
			m["revision"] = p.Meta.Revision
		}
	}
	return d.t.MustStruct("ProjectStatus", m)
}

var containerStates = []string{"created", "running", "paused", "restarting", "exited", "dead", "removing"}

func (d *Daemon) containerOut(c dockerhost.Container) value.Struct {
	st := c.State
	if !slices.Contains(containerStates, st) {
		st = "unknown"
	}
	ports := []any{}
	for _, p := range c.Ports {
		pm := map[string]any{"container": p.Container, "protocol": d.t.Enum("Protocol." + p.Protocol)}
		if p.Host != 0 {
			pm["host"] = p.Host
		}
		if p.Address != "" {
			pm["address"] = p.Address
		}
		ports = append(ports, d.t.MustStruct("PublishedPort", pm))
	}
	m := map[string]any{"name": c.Name, "id": c.ID, "service": c.Service, "state": d.t.Enum("ContainerState." + st),
		"health": d.t.Enum("ContainerHealth." + c.Health), "status": c.Status, "image": c.Image, "ports": ports}
	if c.ExitCode != nil {
		m["exitCode"] = int64(*c.ExitCode)
	}
	return d.t.MustStruct("ContainerInfo", m)
}

func (d *Daemon) dockerLogs(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	in, err := d.input(call, "ComposeLogs")
	if err != nil {
		return nil, err
	}
	if err := d.dockerReady(); err != nil {
		return nil, err
	}
	follow, _ := in["follow"].(bool)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	l := &logStream{d: d, call: call, ctx: ctx}
	err = d.dockerEngine().Logs(ctx, sval.String(in, "project"), int(sval.Uint(in, "tail")), follow, sval.String(in, "service"),
		func(container, text string) {
			var fields map[string]any
			if container != "" {
				fields = map[string]any{"container": container}
			}
			l.send("info", text, fields)
			if l.err != nil {
				cancel()
			}
		})
	if l.err != nil {
		return nil, l.err
	}
	return nil, dockerError(err)
}

func (d *Daemon) dockerVolumes(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	in, err := d.input(call, "VolumeQuery")
	if err != nil {
		return nil, err
	}
	if err := d.dockerReady(); err != nil {
		return nil, err
	}
	all, _ := in["all"].(bool)
	sizes, _ := in["sizes"].(bool)
	vs, err := d.dockerEngine().Volumes(ctx, all, sizes)
	if err != nil {
		return nil, dockerError(err)
	}
	out := []any{}
	for _, v := range vs {
		out = append(out, d.volumeOut(v))
	}
	return out, nil
}

func (d *Daemon) dockerVolume(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	name, _ := in.(string)
	if err := d.dockerReady(); err != nil {
		return nil, err
	}
	v, err := d.dockerEngine().Volume(ctx, name)
	if err != nil {
		return nil, dockerError(err)
	}
	return d.volumeOut(v), nil
}

func (d *Daemon) dockerCreateVolume(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	in, err := d.input(call, "VolumeCreate")
	if err != nil {
		return nil, err
	}
	if err := d.dockerReady(); err != nil {
		return nil, err
	}
	v, err := d.dockerEngine().CreateVolume(ctx, sval.String(in, "name"), sval.StringMap(in["labels"]), sval.String(in, "owner"))
	if err != nil {
		return nil, dockerError(err)
	}
	return d.volumeOut(v), nil
}

func (d *Daemon) dockerRemoveVolume(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	name, _ := in.(string)
	if err := d.dockerReady(); err != nil {
		return nil, err
	}
	return nil, dockerError(d.dockerEngine().RemoveVolume(ctx, name))
}

func (d *Daemon) volumeOut(v dockerhost.Volume) value.Struct {
	labels := map[string]any{}
	for k, x := range v.Labels {
		labels[k] = x
	}
	m := map[string]any{"name": v.Name, "driver": v.Driver, "labels": labels, "containers": anyList(v.Containers), "projects": anyList(v.Projects)}
	if v.Mountpoint != "" {
		m["mountpoint"] = v.Mountpoint
	}
	if v.CreatedAt != nil {
		m["createdAt"] = *v.CreatedAt
	}
	if v.SizeBytes != nil {
		m["sizeBytes"] = *v.SizeBytes
	}
	return d.t.MustStruct("DockerVolume", m)
}

func anyList(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}
