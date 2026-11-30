package services

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
)

// Job kinds. Each runs once: a deploy a stopped server left running
// fails as interrupted, and the service keeps the problem.
const (
	DeployKind = "services.deploy"
	ActKind    = "services.act"
	RemoveKind = "services.remove"
)

// Verbs of ActKind, as the host's ComposeVerb names them.
const (
	Start   = "start"
	Stop    = "stop"
	Restart = "restart"
)

// DeployTimeout bounds a deploy, which may pull images.
const DeployTimeout = 15 * time.Minute

// ActTimeout bounds start, stop, restart and taking a service down.
const ActTimeout = 5 * time.Minute

// Jobs are the facet's job kinds.
func Jobs(d facet.Deps) []facet.Job {
	w := &worker{d: d, s: Store{P: d.Platform}}
	once := api.HandlerOptions{Once: true}
	return []facet.Job{
		{Kind: DeployKind, Handler: api.JobHandlerFunc(w.deploy), Options: once},
		{Kind: ActKind, Handler: api.JobHandlerFunc(w.act), Options: once},
		{Kind: RemoveKind, Handler: api.JobHandlerFunc(w.remove), Options: once},
	}
}

func (f *servicesFacet) jobRef(j api.Job) value.Struct {
	m := map[string]any{"id": value.UUID(j.ID), "kind": j.Kind}
	if j.Subject != "" {
		m["subject"] = j.Subject
	}
	return f.t.MustStruct("JobRef", m)
}

// enqueue starts a job on a service, refusing while another runs.
func (f *servicesFacet) enqueue(ctx context.Context, c api.Actor, r Service, kind string, params api.Values) (any, error) {
	page, err := f.d.Platform.Jobs().List(ctx, api.JobQuery{Subject: URI(r.ID), States: []api.JobState{api.JobQueued, api.JobRunning}, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(page.Jobs) > 0 {
		return nil, f.precondition(status.FailedPrecondition, "services.busy", r.Name+" has a job running: "+page.Jobs[0].Kind,
			"wait for it to end, or cancel it with rookery.jobs")
	}
	params["service"] = hex.EncodeToString(r.ID[:])
	j, err := f.d.Platform.Jobs().Enqueue(ctx, api.NewJob{Kind: kind, Subject: URI(r.ID), CreatedBy: c.Principal, MaxAttempts: 1, Params: params})
	if err != nil {
		return nil, err
	}
	return f.jobRef(j), nil
}

// readyHost checks, before a job, that the service's host can run it.
func (f *servicesFacet) readyHost(ctx context.Context, r Service) error {
	h, err := f.hostOf(ctx, r.Host)
	if err != nil {
		return err
	}
	hc, err := dial(ctx, f.d, h)
	if err != nil {
		return f.wire(err)
	}
	return f.wire(hc.ready(ctx))
}

func (f *servicesFacet) deploy(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("DeployRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	rev := r.Revision
	if v, ok := m["revision"].(uint64); ok && v > 0 {
		rev = v
	}
	pull, _ := m["pull"].(bool)
	return f.startDeploy(ctx, call, r, rev, pull)
}

func (f *servicesFacet) startDeploy(ctx context.Context, call *session.ServerCall, r Service, rev uint64, pull bool) (any, error) {
	if _, err := f.s.Revision(ctx, r.ID, rev); errors.Is(err, api.ErrNotFound) {
		return nil, f.t.NotFound("revision", r.Name+" "+itoa(rev))
	} else if err != nil {
		return nil, err
	}
	if err := f.readyHost(ctx, r); err != nil {
		return nil, err
	}
	return f.enqueue(ctx, f.d.Caller(ctx, call), r, DeployKind, api.Values{"revision": int64(rev), "pull": pull})
}

func (f *servicesFacet) rollback(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("RollbackRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	rev, _ := m["revision"].(uint64)
	if rev == 0 {
		if r.Deployed == nil || r.Deployed.Revision <= 1 {
			return nil, f.precondition(status.FailedPrecondition, "services.no_earlier", r.Name+" has no earlier revision to roll back to", "")
		}
		rev = r.Deployed.Revision - 1
	}
	return f.startDeploy(ctx, call, r, rev, false)
}

func (f *servicesFacet) act(verb string) session.Handler {
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		in, err := call.Input()
		if err != nil {
			return nil, err
		}
		r, _, err := f.lookup(ctx, call, in, api.LevelManage)
		if err != nil {
			return nil, err
		}
		if r.Deployed == nil {
			return nil, f.precondition(status.FailedPrecondition, "services.not_deployed", r.Name+" was never deployed", "deploy it first")
		}
		if err := f.readyHost(ctx, r); err != nil {
			return nil, err
		}
		return f.enqueue(ctx, f.d.Caller(ctx, call), r, ActKind, api.Values{"verb": verb})
	})
}

func (f *servicesFacet) remove(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("RemoveService", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	params := api.Values{}
	if k, ok := m["keepVolumes"].(bool); ok {
		params["keepVolumes"] = k
	}
	return f.enqueue(ctx, f.d.Caller(ctx, call), r, RemoveKind, params)
}

// ---- The work

type worker struct {
	d facet.Deps
	s Store
}

func (w *worker) load(ctx context.Context, run api.JobRun) (Service, error) {
	s, _ := run.Job().Params["service"].(string)
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		return Service{}, api.Fail(3, "services.params", "the job names no service")
	}
	return w.s.Get(ctx, [16]byte(b))
}

func logf(ctx context.Context, run api.JobRun, level, format string, args ...any) {
	_ = run.Log(ctx, api.LogLine{Level: level, Text: fmt.Sprintf(format, args...)})
}

// relay logs a host's lines to the job.
func relay(ctx context.Context, run api.JobRun) func(level, text string, fields map[string]any) error {
	return func(level, text string, _ map[string]any) error {
		return run.Log(ctx, api.LogLine{Level: level, Text: text})
	}
}

// settle records how a job left a service: its problem, and its state.
func (w *worker) settle(ctx context.Context, id [16]byte, err error, f func(*Service)) error {
	ctx = context.WithoutCancel(ctx)
	_, perr := w.s.Update(ctx, id, func(r *Service) error {
		r.Problem = nil
		if err != nil {
			r.Problem = failureOf(err)
		}
		if f != nil {
			f(r)
		}
		return nil
	})
	if err == nil {
		return perr
	}
	return err
}

func failureOf(err error) *Failure {
	p := &Failure{Status: 13, Message: err.Error()}
	var fe *api.FailureError
	var se *session.Error
	switch {
	case errors.As(err, &fe):
		p.Status = fe.Failure.Code
	case errors.As(err, &se):
		p.Status = uint64(se.Code)
	}
	return p
}

// target is what rendering needs of a host.
// The address comes from the mesh's allocations, or from the host itself
// when it has none there: the server's own host holds the control address.
func (w *worker) target(ctx context.Context, r Service, hc *hostConn) Target {
	t := Target{ID: hex.EncodeToString(r.ID[:])}
	if a, err := w.d.Platform.Mesh().Address(ctx, api.MeshOwner{Kind: api.MeshOwnerHost, ID: hex.EncodeToString(r.Host[:])}); err == nil && a.Address.IsValid() {
		t.MeshAddress = a.Address.String()
	} else if hc != nil {
		t.MeshAddress = hc.meshAddress(ctx)
	}
	return t
}

func (w *worker) deploy(ctx context.Context, run api.JobRun) (api.Value, error) {
	r, err := w.load(ctx, run)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, DeployTimeout)
	defer cancel()
	rev := uint64(0)
	if v, ok := run.Job().Params["revision"].(int64); ok {
		rev = uint64(v)
	}
	pull, _ := run.Job().Params["pull"].(bool)
	_ = w.settle(ctx, r.ID, nil, func(x *Service) { x.State = StateDeploying })
	err = w.deployRevision(ctx, run, r, rev, pull)
	ok := err == nil
	return w.result(ctx, run, r, err, func(x *Service) {
		x.Deployed = &Deployed{Revision: rev, At: time.Now().UTC().Truncate(time.Millisecond), OK: ok, Job: run.Job().ID}
	})
}

// result settles a job: its problem, and the state read from the host.
func (w *worker) result(ctx context.Context, run api.JobRun, r Service, err error, f func(*Service)) (api.Value, error) {
	st := StateFailed
	if err == nil {
		st = w.readState(ctx, r)
	}
	serr := w.settle(ctx, r.ID, err, func(x *Service) {
		if f != nil {
			f(x)
		}
		x.State = st
	})
	if serr != nil {
		_ = run.Log(ctx, api.LogLine{Level: api.LogError, Text: serr.Error()})
		return nil, serr
	}
	return api.Values{"service": r.Name, "state": st}, nil
}

func (w *worker) readState(ctx context.Context, r Service) string {
	cur, err := w.s.Get(ctx, r.ID)
	if err != nil {
		return StateUnknown
	}
	s, _, _ := readStatus(ctx, w.d, cur)
	return s
}

func (w *worker) deployRevision(ctx context.Context, run api.JobRun, r Service, rev uint64, pull bool) error {
	h, err := w.d.Platform.Hosts().Get(ctx, r.Host)
	if err != nil {
		return err
	}
	x, err := w.s.Revision(ctx, r.ID, rev)
	if err != nil {
		return err
	}
	hc, err := dial(ctx, w.d, h)
	if err != nil {
		return err
	}
	if err := hc.ready(ctx); err != nil {
		return err
	}
	rd, err := Render(x.Spec, w.target(ctx, r, hc))
	if err != nil {
		return api.Fail(9, "services.render", err.Error())
	}
	env := map[string]any{}
	for _, name := range sortedKeys(rd.Secrets) {
		v, err := w.d.Platform.Secrets().Get(ctx, api.SecretKey{Namespace: SecretNamespace, Name: rd.Secrets[name]})
		if errors.Is(err, api.ErrNotFound) {
			return api.Fail(9, "services.no_secret", fmt.Sprintf("%s takes the secret %s, which is not set in %s", name, rd.Secrets[name], SecretNamespace))
		}
		if err != nil {
			return err
		}
		env[name] = string(v)
	}
	if err := w.ensureVolumes(ctx, run, hc, x.Spec.Volumes()); err != nil {
		return err
	}
	files := []any{}
	for _, f := range rd.Files {
		files = append(files, hc.t.MustStruct("ComposeFile", map[string]any{"path": f.Path, "content": f.Content, "mode": f.Mode}))
	}
	in, err := hc.t.Struct("ComposeDeploy", map[string]any{"project": hex.EncodeToString(r.ID[:]), "compose": rd.Compose, "env": env,
		"files": files, "pull": pull, "name": r.Name, "revision": rev})
	if err != nil {
		return err
	}
	logf(ctx, run, api.LogInfo, "deploying %s revision %d to %s", r.Name, rev, h.Name)
	if err := hc.stream(ctx, "Docker.deploy", in, relay(ctx, run)); err != nil {
		return err
	}
	logf(ctx, run, api.LogInfo, "%s revision %d is up on %s", r.Name, rev, h.Name)
	return nil
}

// ensureVolumes makes the named volumes a spec mounts that the host does
// not have, with the owner a record gives them.
func (w *worker) ensureVolumes(ctx context.Context, run api.JobRun, hc *hostConn, names []string) error {
	if len(names) == 0 {
		return nil
	}
	out, err := hc.call(ctx, "Docker.volumes", hc.t.MustStruct("VolumeQuery", map[string]any{"all": true, "sizes": false}))
	if err != nil {
		return err
	}
	have := map[string]bool{}
	vs, _ := out.([]any)
	for _, v := range vs {
		vf, _ := hc.t.Fields("DockerVolume", v)
		have[sval.String(vf, "name")] = true
	}
	recs, err := w.s.Volumes(ctx, hc.host.ID)
	if err != nil {
		return err
	}
	for _, n := range names {
		if have[n] {
			continue
		}
		rec, ok := recs[n]
		if !ok {
			rec = VolumeRecord{Host: hc.host.ID, Name: n, Keep: true, CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
		}
		vc := map[string]any{"name": n, "labels": map[string]any{}}
		if rec.Owner != "" {
			vc["owner"] = rec.Owner
		}
		if _, err := hc.call(ctx, "Docker.createVolume", hc.t.MustStruct("VolumeCreate", vc)); err != nil {
			return err
		}
		if err := w.s.PutVolume(ctx, rec); err != nil {
			return err
		}
		logf(ctx, run, api.LogInfo, "made the volume %s on %s", n, hc.host.Name)
	}
	return nil
}

func (w *worker) act(ctx context.Context, run api.JobRun) (api.Value, error) {
	r, err := w.load(ctx, run)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, ActTimeout)
	defer cancel()
	verb, _ := run.Job().Params["verb"].(string)
	err = w.compose(ctx, run, r, verb, false)
	return w.result(ctx, run, r, err, nil)
}

// compose runs a ComposeVerb on a service's host.
func (w *worker) compose(ctx context.Context, run api.JobRun, r Service, verb string, removeVolumes bool) error {
	h, err := w.d.Platform.Hosts().Get(ctx, r.Host)
	if err != nil {
		return err
	}
	hc, err := dial(ctx, w.d, h)
	if err != nil {
		return err
	}
	in, err := hc.t.Struct("ComposeAction", map[string]any{"project": hex.EncodeToString(r.ID[:]), "verb": hc.t.Enum("ComposeVerb." + verb),
		"removeVolumes": removeVolumes})
	if err != nil {
		return err
	}
	logf(ctx, run, api.LogInfo, "%s: %s on %s", r.Name, verb, h.Name)
	return hc.stream(ctx, "Docker.act", in, relay(ctx, run))
}

func (w *worker) remove(ctx context.Context, run api.JobRun) (api.Value, error) {
	r, err := w.load(ctx, run)
	if errors.Is(err, api.ErrNotFound) {
		return api.Values{"removed": false}, nil
	}
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, ActTimeout)
	defer cancel()
	h, herr := w.d.Platform.Hosts().Get(ctx, r.Host)
	if errors.Is(herr, api.ErrNotFound) {
		logf(ctx, run, api.LogWarn, "%s's host is gone; forgetting it", r.Name)
		return api.Values{"removed": true}, w.s.Forget(ctx, r.ID)
	}
	if herr != nil {
		return nil, herr
	}
	if r.Deployed != nil {
		if err := w.compose(ctx, run, r, "down", false); err != nil {
			return nil, w.settle(ctx, r.ID, err, nil)
		}
	}
	var keep *bool
	if k, ok := run.Job().Params["keepVolumes"].(bool); ok {
		keep = &k
	}
	if err := w.dropVolumes(ctx, run, r, h, keep); err != nil {
		return nil, w.settle(ctx, r.ID, err, nil)
	}
	if err := w.s.Forget(ctx, r.ID); err != nil {
		return nil, err
	}
	logf(ctx, run, api.LogInfo, "removed %s from %s", r.Name, h.Name)
	return api.Values{"removed": true}, nil
}

// dropVolumes removes the named volumes of a removed service that no
// other service mounts, as keep says, or each volume's record.
func (w *worker) dropVolumes(ctx context.Context, run api.JobRun, r Service, h api.Host, keep *bool) error {
	if keep != nil && *keep {
		return nil
	}
	names := map[string]bool{}
	for _, rv := range []uint64{r.Revision, deployedRev(r)} {
		if rv == 0 {
			continue
		}
		if x, err := w.s.Revision(ctx, r.ID, rv); err == nil {
			for _, n := range x.Spec.Volumes() {
				names[n] = true
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	used, err := mountedBy(ctx, w.s, h.ID)
	if err != nil {
		return err
	}
	recs, err := w.s.Volumes(ctx, h.ID)
	if err != nil {
		return err
	}
	var hc *hostConn
	for _, n := range sortedKeys(names) {
		others := false
		for _, id := range used[n] {
			if id != r.ID {
				others = true
			}
		}
		rec, known := recs[n]
		if others || (keep == nil && (!known || rec.Keep)) {
			logf(ctx, run, api.LogInfo, "keeping the volume %s", n)
			continue
		}
		if hc == nil {
			if hc, err = dial(ctx, w.d, h); err != nil {
				return err
			}
		}
		if _, err := hc.call(ctx, "Docker.removeVolume", n); err != nil && !isNotFound(err) {
			return err
		}
		if err := w.s.ForgetVolume(ctx, h.ID, n); err != nil {
			return err
		}
		logf(ctx, run, api.LogInfo, "removed the volume %s", n)
	}
	return nil
}

func deployedRev(r Service) uint64 {
	if r.Deployed == nil {
		return 0
	}
	return r.Deployed.Revision
}

func isNotFound(err error) bool {
	var fe *api.FailureError
	return errors.As(err, &fe) && fe.Failure.Code == uint64(status.NotFound)
}

// mountedBy says which services' deployed revisions mount each named
// volume of a host.
func mountedBy(ctx context.Context, s Store, host [16]byte) (map[string][][16]byte, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][][16]byte{}
	for _, r := range all {
		if r.Host != host || r.Deployed == nil {
			continue
		}
		x, err := s.Revision(ctx, r.ID, r.Deployed.Revision)
		if err != nil {
			continue
		}
		for _, n := range x.Spec.Volumes() {
			out[n] = append(out[n], r.ID)
		}
	}
	return out, nil
}

// ---- Status, logs and the terminal

// containerState names the interface's container states.
func containerState(s string) string {
	switch s {
	case "created", "running", "paused", "restarting", "exited", "dead", "removing":
		return s
	}
	return "unknown"
}

// stateOf is a service's state from its containers.
func stateOf(r Service, containers []map[string]any, t *sval.Types) string {
	if r.Deployed == nil && len(containers) == 0 {
		return StateDraft
	}
	if len(containers) == 0 {
		if r.Deployed != nil && !r.Deployed.OK {
			return StateFailed
		}
		return StateStopped
	}
	running, stopped, bad := 0, 0, 0
	for _, c := range containers {
		st, health := t.EnumName(c["state"]), t.EnumName(c["health"])
		switch {
		// A health check still starting is not a failure yet.
		case st == "running" && health != "unhealthy":
			running++
		case st == "running":
			bad++
		case st == "exited" || st == "created":
			if code, ok := c["exitCode"].(int64); ok && code != 0 {
				bad++
			} else {
				stopped++
			}
		default:
			bad++
		}
	}
	switch {
	case running == len(containers):
		return StateRunning
	case stopped == len(containers):
		return StateStopped
	case running == 0 && stopped == 0:
		return StateFailed
	}
	return StateDegraded
}

// readStatus reads a service's containers from its host.
func readStatus(ctx context.Context, d facet.Deps, r Service) (string, *hostConn, map[string]any) {
	h, err := d.Platform.Hosts().Get(ctx, r.Host)
	if err != nil {
		return StateUnknown, nil, nil
	}
	hc, err := dial(ctx, d, h)
	if err != nil {
		return StateUnknown, nil, map[string]any{"error": err}
	}
	out, err := hc.call(ctx, "Docker.status", hex.EncodeToString(r.ID[:]))
	if err != nil {
		return StateUnknown, hc, map[string]any{"error": err}
	}
	ps, err := hc.t.Fields("ProjectStatus", out)
	if err != nil {
		return StateUnknown, hc, map[string]any{"error": err}
	}
	var cs []map[string]any
	for _, c := range sval.List(ps, "containers") {
		if cf, err := hc.t.Fields("ContainerInfo", c); err == nil {
			cs = append(cs, cf)
		}
	}
	return stateOf(r, cs, hc.t), hc, map[string]any{"project": ps, "containers": cs}
}

func (f *servicesFacet) status(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, in, api.LevelView)
	if err != nil {
		return nil, err
	}
	busy, _ := f.d.Platform.Jobs().List(ctx, api.JobQuery{Subject: URI(r.ID), States: []api.JobState{api.JobQueued, api.JobRunning}, Limit: 1})
	st, hc, got := readStatus(ctx, f.d, r)
	if len(busy.Jobs) > 0 {
		st = StateDeploying
	}
	m := map[string]any{"id": value.UUID(r.ID), "state": f.t.Enum("ServiceState." + st), "at": time.Now().UTC(), "containers": []any{}}
	if e, ok := got["error"].(error); ok {
		m["problem"] = f.failure(*failureOf(e))
	}
	if ps, ok := got["project"].(map[string]any); ok {
		if at, ok := ps["deployedAt"]; ok && at != nil {
			m["deployedAt"] = at
		}
	}
	reach := (&worker{d: f.d}).target(ctx, r, hc).MeshAddress
	if cs, ok := got["containers"].([]map[string]any); ok && hc != nil {
		var out []any
		for _, c := range cs {
			out = append(out, f.containerOut(hc.t, c, reach))
		}
		if out != nil {
			m["containers"] = out
		}
	}
	if st != StateDeploying && st != StateUnknown && st != r.State {
		_, _ = f.s.Update(ctx, r.ID, func(x *Service) error { x.State = st; return nil })
	}
	return f.t.Struct("ServiceStatus", m)
}

// containerOut is a host's ContainerInfo as the facet's Container.
func (f *servicesFacet) containerOut(ht *sval.Types, c map[string]any, reach string) value.Struct {
	ports := []any{}
	for _, p := range sval.List(c, "ports") {
		pf, err := ht.Fields("PublishedPort", p)
		if err != nil {
			continue
		}
		pm := map[string]any{"container": pf["container"], "protocol": f.t.Enum("Protocol." + orDefault(ht.EnumName(pf["protocol"]), "tcp"))}
		for _, k := range []string{"host", "address"} {
			if v, ok := pf[k]; ok && v != nil {
				pm[k] = v
			}
		}
		if a, _ := pf["address"].(string); a != "" {
			if a == "0.0.0.0" || a == "::" {
				a = reach
			}
			if a != "" {
				pm["reach"] = a
			}
		}
		ports = append(ports, f.t.MustStruct("PublishedPort", pm))
	}
	health := ht.EnumName(c["health"])
	switch health {
	case "none", "starting", "healthy", "unhealthy":
	default:
		health = "none"
	}
	m := map[string]any{"name": sval.String(c, "name"), "id": sval.String(c, "id"), "state": f.t.Enum("ContainerState." + containerState(ht.EnumName(c["state"]))),
		"health": f.t.Enum("ContainerHealth." + health), "status": sval.String(c, "status"), "image": sval.String(c, "image"), "ports": ports}
	if v, ok := c["exitCode"].(int64); ok {
		m["exitCode"] = v
	}
	return f.t.MustStruct("Container", m)
}

func (f *servicesFacet) logs(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("ServiceLogs", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	h, err := f.hostOf(ctx, r.Host)
	if err != nil {
		return nil, err
	}
	hc, err := dial(ctx, f.d, h)
	if err != nil {
		return nil, f.wire(err)
	}
	follow, _ := m["follow"].(bool)
	q := map[string]any{"project": hex.EncodeToString(r.ID[:]), "follow": follow}
	if t, ok := m["tail"].(uint64); ok && t > 0 {
		q["tail"] = t
	}
	var seq uint64
	err = hc.stream(ctx, "Docker.logs", hc.t.MustStruct("ComposeLogs", q), func(level, text string, fields map[string]any) error {
		seq++
		item := map[string]any{"seq": seq, "at": time.Now().UTC(), "level": f.t.Enum("LogLevel." + orDefault(level, "info")), "text": text}
		if len(fields) > 0 {
			item["fields"] = sval.ValuesOut(f.t, fields)
		}
		return call.Send(ctx, f.t.MustStruct("LogItem", item))
	})
	if ctx.Err() != nil {
		return nil, nil
	}
	return nil, f.wire(err)
}

// ShellCommand runs bash in a container when it has it, else sh.
func ShellCommand(container string) []string {
	return []string{"docker", "exec", "-it", container, "sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash || exec sh"}
}

func (f *servicesFacet) terminal(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("TerminalRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	_, hc, got := readStatus(ctx, f.d, r)
	if e, ok := got["error"].(error); ok {
		return nil, f.wire(e)
	}
	cs, _ := got["containers"].([]map[string]any)
	want := sval.String(m, "container")
	name := ""
	for _, c := range cs {
		n := sval.String(c, "name")
		if want != "" && n == want {
			name = n
			break
		}
		if want == "" && hc.t.EnumName(c["state"]) == "running" {
			name = n
			break
		}
	}
	if name == "" {
		msg := r.Name + " has no running container"
		if want != "" {
			msg = r.Name + " has no container " + want
		}
		return nil, f.precondition(status.FailedPrecondition, "services.no_container", msg, "start it, or deploy it")
	}
	cmd := []any{}
	for _, s := range ShellCommand(name) {
		cmd = append(cmd, s)
	}
	return f.t.Struct("TerminalTarget", map[string]any{"host": value.UUID(r.Host), "facet": hc.node, "container": name, "command": cmd})
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func asFailure(err error, fe **api.FailureError) bool { return errors.As(err, fe) }
