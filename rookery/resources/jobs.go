package resources

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provisioners"
)

// Job kinds. Each runs once: a job a stopped server left running fails
// as interrupted, and the resource keeps the problem.
const (
	// CreateKind makes a resource; for a host's machine it also puts
	// rookery in, joins it and applies it.
	CreateKind = "resources.create"
	// DestroyKind destroys a resource and forgets it, with its host.
	DestroyKind = hosts.DestroyMachineKind
	// PowerKind starts or stops a resource.
	PowerKind = "resources.power"
)

// Bounds of the work.
const (
	// CreateTimeout bounds making one resource, which may download an
	// image first.
	CreateTimeout = 20 * time.Minute
	// OnlineTimeout bounds waiting for a joined machine's rookeryd at
	// the hub.
	OnlineTimeout = 2 * time.Minute
	// InviteLife is how long a machine's invite works.
	InviteLife = time.Hour
)

// Jobs are the facet's job kinds.
func Jobs(d facet.Deps) []facet.Job {
	w := &worker{d: d, s: provisioners.Store{P: d.Platform}}
	once := api.HandlerOptions{Once: true}
	return []facet.Job{
		{Kind: CreateKind, Handler: api.JobHandlerFunc(w.create), Options: once},
		{Kind: DestroyKind, Handler: api.JobHandlerFunc(w.destroy), Options: once},
		{Kind: PowerKind, Handler: api.JobHandlerFunc(w.power), Options: once},
	}
}

type worker struct {
	d facet.Deps
	s provisioners.Store
}

func (w *worker) load(ctx context.Context, run api.JobRun) (provisioners.Resource, error) {
	s, _ := run.Job().Params["resource"].(string)
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		return provisioners.Resource{}, api.Fail(3, "resources.params", "the job names no resource")
	}
	var id [16]byte
	copy(id[:], b)
	return w.s.GetResource(ctx, id)
}

// events logs a provisioner's events to the job.
type events struct {
	ctx context.Context
	run api.JobRun
}

func (e events) Log(level, text string) {
	if level == "" {
		level = api.LogInfo
	}
	_ = e.run.Log(e.ctx, api.LogLine{Level: level, Text: text})
}

func (e events) Progress(done, total uint64, note string) {
	_ = e.run.Progress(e.ctx, api.Progress{Done: done, Total: total, Note: note})
}

func logf(ctx context.Context, run api.JobRun, level, format string, args ...any) {
	_ = run.Log(ctx, api.LogLine{Level: level, Text: fmt.Sprintf(format, args...)})
}

// settle stores where a resource stands after a job: the problem, if the
// job failed.
func (w *worker) settle(ctx context.Context, r provisioners.Resource, err error) error {
	r.Problem = nil
	if err != nil {
		p := &provisioners.Problem{Status: 13, Message: err.Error()}
		var fe *api.FailureError
		var se *session.Error
		switch {
		case errors.As(err, &fe):
			p.Status, p.Reason = fe.Failure.Code, fe.Failure.Reason
		case errors.As(err, &se):
			p.Status = uint64(se.Code)
		}
		r.Problem = p
	}
	if perr := w.s.PutResource(context.WithoutCancel(ctx), r); perr != nil && err == nil {
		return perr
	}
	return err
}

func (w *worker) create(ctx context.Context, run api.JobRun) (api.Value, error) {
	r, err := w.load(ctx, run)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, CreateTimeout)
	defer cancel()
	out, err := w.make(ctx, run, &r)
	return out, w.settle(ctx, r, err)
}

func (w *worker) make(ctx context.Context, run api.JobRun, r *provisioners.Resource) (api.Value, error) {
	job := run.Job()
	c, p, err := clientOf(ctx, w.d, *r)
	if err != nil {
		return nil, err
	}
	cfg, err := w.s.Config(ctx, p)
	if err != nil {
		return nil, err
	}
	labels := map[string]string{machine.LabelResource: hex.EncodeToString(r.ID[:])}
	var host *api.Host
	if r.Host != nil {
		x, err := w.d.Platform.Hosts().Get(ctx, *r.Host)
		if err != nil {
			return nil, fmt.Errorf("the host of %s: %w", r.Name, err)
		}
		host = &x
		labels[machine.LabelHost] = hex.EncodeToString(x.ID[:])
	}
	env := map[string][]byte{}
	for _, b := range r.Secrets {
		v, err := w.d.Platform.Secrets().Get(ctx, api.SecretKey{Namespace: api.RookeryNamespace, Name: b.Secret})
		if err != nil {
			return nil, api.Fail(9, "resources.secret", "the secret "+b.Secret+" for "+r.Name+": "+err.Error())
		}
		env[b.Variable] = v
	}
	ev := events{ctx: ctx, run: run}
	logf(ctx, run, api.LogInfo, "making %s %s with %s", r.Kind, r.Name, p.Name)
	made, err := c.Create(ctx, machine.CreateRequest{Config: cfg, Token: r.ID, Kind: r.Kind, Name: r.Name, Labels: labels,
		Arguments: r.Arguments, Spec: r.Spec, Environment: env}, ev)
	if err != nil {
		return nil, err
	}
	r.ExternalID, r.State, r.Address, r.Endpoints = made.ID, made.State, made.Address, made.Endpoints
	if err := w.s.PutResource(ctx, *r); err != nil {
		return nil, err
	}
	out := api.Values{"resource": r.Name, "externalId": r.ExternalID}
	if host == nil {
		logf(ctx, run, api.LogInfo, "%s is made", r.Name)
		return out, nil
	}
	mesh := w.d.Mesh
	if mesh == nil || mesh() == nil {
		return nil, api.Fail(9, "hosts.no_mesh", "this server has no mesh for "+host.Name+" to join")
	}
	id := host.ID
	inv, err := mesh().NewInvite(ctx, authority.InviteRequest{Kind: "host", Label: host.Name, Host: &id, Life: InviteLife, By: job.CreatedBy})
	if err != nil {
		return nil, err
	}
	logf(ctx, run, api.LogInfo, "putting rookery into %s and joining it as %s", r.Name, host.Name)
	t := machine.Target{Config: cfg, Kind: r.Kind, ID: r.ExternalID}
	if _, err := c.Bootstrap(ctx, machine.BootstrapRequest{Target: t, Invite: inv.Token, Join: []string{"--name", host.Name}}, nil, ev); err != nil {
		_ = mesh().RevokeInvite(context.WithoutCancel(ctx), inv.ID, job.CreatedBy)
		return nil, err
	}
	if err := w.online(ctx, host.ID); err != nil {
		return nil, api.Fail(14, "resources.not_online", host.Name+" joined but its rookeryd is not at the hub after "+OnlineTimeout.String())
	}
	logf(ctx, run, api.LogInfo, "%s is at the hub", host.Name)
	out["host"] = host.Name
	rec, err := (profiles.Store{P: w.d.Platform}).Current(ctx, *host)
	if err != nil {
		return nil, err
	}
	if !rec.Profile.Applies() {
		return out, nil
	}
	parent := job.ID
	child, err := w.d.Platform.Jobs().Enqueue(ctx, api.NewJob{Kind: hosts.ApplyKind, Subject: hosts.Resource(host.ID), CreatedBy: job.CreatedBy,
		MaxAttempts: 1, Parent: &parent, Params: api.Values{"host": hex.EncodeToString(host.ID[:]), "check": false, "tags": []any{}}})
	if err != nil {
		return nil, err
	}
	logf(ctx, run, api.LogInfo, "applying %s (job %x)", host.Name, child.ID[:4])
	done, err := w.wait(ctx, child.ID)
	if err != nil {
		return nil, err
	}
	if done.State != api.JobSucceeded {
		why := string(done.State)
		if done.Failure != nil {
			why = done.Failure.Message
		}
		return nil, api.Fail(9, "resources.apply_failed", host.Name+" is made and joined, but its apply failed: "+why)
	}
	out["applied"] = true
	logf(ctx, run, api.LogInfo, "%s is made, joined and applied", host.Name)
	return out, nil
}

// online waits for a host's rookeryd at the hub.
func (w *worker) online(ctx context.Context, id [16]byte) error {
	if w.d.Nodes == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, OnlineTimeout)
	defer cancel()
	for {
		if st, _, ok := w.d.Nodes.Node(hosts.NodeID(id)); ok && st == "connected" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// wait waits for a job to end.
func (w *worker) wait(ctx context.Context, id [16]byte) (api.Job, error) {
	changed := w.d.Platform.Jobs().Changed(ctx, id)
	for {
		j, err := w.d.Platform.Jobs().Get(ctx, id)
		if err != nil || j.State.Done() {
			return j, err
		}
		select {
		case <-ctx.Done():
			return j, ctx.Err()
		case <-changed:
		case <-time.After(5 * time.Second):
		}
	}
}

func (w *worker) destroy(ctx context.Context, run api.JobRun) (api.Value, error) {
	r, err := w.load(ctx, run)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, CreateTimeout)
	defer cancel()
	if r.ExternalID != "" {
		c, p, err := clientOf(ctx, w.d, r)
		if err != nil {
			return nil, w.settle(ctx, r, err)
		}
		t, err := target(ctx, w.d, r, p)
		if err != nil {
			return nil, w.settle(ctx, r, err)
		}
		logf(ctx, run, api.LogInfo, "destroying %s %s", r.Kind, r.Name)
		if _, err := c.Destroy(ctx, t, events{ctx: ctx, run: run}); err != nil && !isGone(err) {
			return nil, w.settle(ctx, r, err)
		}
	}
	if r.Host != nil {
		if err := hosts.Forget(ctx, w.d, *r.Host, run.Job().CreatedBy); err != nil {
			return nil, w.settle(ctx, r, err)
		}
		logf(ctx, run, api.LogInfo, "the host of %s is removed", r.Name)
	}
	if err := w.s.DeleteResource(ctx, r.ID); err != nil {
		return nil, err
	}
	_ = w.d.Platform.Access().Forget(ctx, provisioners.ResourceURI(r.ID))
	logf(ctx, run, api.LogInfo, "%s is destroyed", r.Name)
	return api.Values{"resource": r.Name}, nil
}

func isGone(err error) bool {
	var se *session.Error
	return errors.As(err, &se) && se.Code == 5
}

func (w *worker) power(ctx context.Context, run api.JobRun) (api.Value, error) {
	r, err := w.load(ctx, run)
	if err != nil {
		return nil, err
	}
	running, _ := run.Job().Params["running"].(bool)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c, p, err := clientOf(ctx, w.d, r)
	if err != nil {
		return nil, w.settle(ctx, r, err)
	}
	t, err := target(ctx, w.d, r, p)
	if err != nil {
		return nil, w.settle(ctx, r, err)
	}
	logf(ctx, run, api.LogInfo, "%s %s", map[bool]string{true: "starting", false: "stopping"}[running], r.Name)
	got, err := c.SetPower(ctx, t, running, events{ctx: ctx, run: run})
	if err != nil {
		return nil, w.settle(ctx, r, err)
	}
	r.State = got.State
	if got.Address != "" {
		r.Address = got.Address
	}
	return api.Values{"resource": r.Name, "state": r.State}, w.settle(ctx, r, nil)
}
