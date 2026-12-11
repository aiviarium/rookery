package machines

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/internal/codes"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Job kinds. Each runs once: a job a stopped server left running fails
// as interrupted, and the machine keeps the problem.
const (
	// CreateKind makes a machine; for a host's machine it also puts
	// rookery in, joins it and applies it.
	CreateKind = store.CreateKind
	// DestroyKind destroys a machine and forgets it, with its host.
	DestroyKind = hosts.DestroyMachineKind
	// PowerKind starts or stops a machine.
	PowerKind = "machines.power"
)

// Bounds of the work.
const (
	// CreateTimeout bounds making one machine, which may download an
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
	w := &worker{d: d, s: store.Store{P: d.State}}
	once := rk.HandlerOptions{Once: true}
	return []facet.Job{
		{Kind: CreateKind, Handler: rk.JobHandlerFunc(w.create), Options: once},
		{Kind: DestroyKind, Handler: rk.JobHandlerFunc(w.destroy), Options: once},
		{Kind: PowerKind, Handler: rk.JobHandlerFunc(w.power), Options: once},
	}
}

type worker struct {
	d facet.Deps
	s store.Store
}

func (w *worker) load(ctx context.Context, run rk.JobRun) (store.Machine, error) {
	s, _ := run.Job().Params["machine"].(string)
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		return store.Machine{}, rk.Fail(3, "machines.params", "the job names no machine")
	}
	var id [16]byte
	copy(id[:], b)
	return w.s.Get(ctx, id)
}

// events logs a provisioner's events to the job.
type events struct {
	ctx context.Context
	run rk.JobRun
}

func (e events) Log(level, text string) {
	if level == "" {
		level = rk.LogInfo
	}
	_ = e.run.Log(e.ctx, rk.LogLine{Level: level, Text: text})
}

func (e events) Progress(done, total uint64, note string) {
	_ = e.run.Progress(e.ctx, rk.Progress{Done: done, Total: total, Note: note})
}

func logf(ctx context.Context, run rk.JobRun, level, format string, args ...any) {
	_ = run.Log(ctx, rk.LogLine{Level: level, Text: fmt.Sprintf(format, args...)})
}

// settle stores where a machine stands after a job: the problem, if the
// job failed, as Rookery's error detail. A failed create or destroy marks
// the machine failed with the work a retry repeats; other work leaves its
// lifecycle as it is.
func (w *worker) settle(ctx context.Context, r store.Machine, work string, err error) error {
	r.Problem = nil
	if err != nil {
		f := codes.Failure(err)
		if f.Fix == "" && work != "" {
			f.Fix = retryFix
		}
		r.Problem = store.ProblemOf(f)
		err = &rk.FailureError{Failure: *f}
		if work != "" {
			r.Lifecycle, r.FailedWork = store.Failed, work
		}
	} else if work == store.Create {
		r.Lifecycle, r.FailedWork = "", ""
	}
	if perr := w.s.Put(context.WithoutCancel(ctx), r); perr != nil && err == nil {
		return perr
	}
	return err
}

// stepFailed logs a failed step's raw error to the job, where the command
// output and the provisioner's own words belong, and answers a failure
// for people (rookery.machines.raw_output_in_log): the provisioner's
// detail when it gave one, else reason and message.
func stepFailed(ctx context.Context, run rk.JobRun, err error, reason, message string) error {
	return failedWith(ctx, run, err, reason, message, retryFix)
}

// retryFix is what to do about a failed create or destroy.
const retryFix = "look at the job's log, then retry the machine or remove it"

func failedWith(ctx context.Context, run rk.JobRun, err error, reason, message, fix string) error {
	logf(ctx, run, rk.LogError, "%s: %v", message, err)
	f := codes.Failure(err)
	out := rk.Failure{Code: f.Code, Reason: reason, Message: message, Retryable: true, Fix: fix}
	if out.Code == 0 || out.Code == 2 || out.Code == 13 {
		out.Code = uint64(status.FailedPrecondition)
	}
	if f.Reason != "" && f.Reason != status.Code(f.Code).String() {
		out.Reason = f.Reason
		if f.Fix != "" {
			out.Fix = f.Fix
		}
	}
	return &rk.FailureError{Failure: out}
}

func (w *worker) create(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	r, err := w.load(ctx, run)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, CreateTimeout)
	defer cancel()
	if r.Lifecycle != store.Creating {
		r.Lifecycle, r.Problem = store.Creating, nil
		if err := w.s.Put(ctx, r); err != nil {
			return nil, err
		}
	}
	out, err := w.make(ctx, run, &r)
	return out, w.settle(ctx, r, store.Create, err)
}

// make makes a machine, and on a retry goes on from where the failed job
// stopped (rookery.machines.retry_skips_done_steps): an engine machine
// that exists is kept, a host that has joined is not joined again, and a
// profile applied at its current revision is not applied again.
func (w *worker) make(ctx context.Context, run rk.JobRun, r *store.Machine) (rk.Value, error) {
	job := run.Job()
	c, err := clientOf(w.d, *r)
	if err != nil {
		return nil, err
	}
	labels := map[string]string{machine.LabelMachine: hex.EncodeToString(r.ID[:])}
	var host *rk.Host
	if r.Host != nil {
		x, err := w.d.State.Hosts().Get(ctx, *r.Host)
		if err != nil {
			return nil, rk.Fail(9, "machine.host_missing", "the host of "+r.Name+" is gone from Rookery: remove the machine and make it again")
		}
		host = &x
		labels[machine.LabelHost] = hex.EncodeToString(x.ID[:])
	}
	ev := events{ctx: ctx, run: run}
	if r.ExternalID != "" {
		st, err := c.Status(ctx, machine.Target{ID: r.ExternalID})
		switch {
		case isGone(err) || err == nil && st.State == machine.StateGone:
			logf(ctx, run, rk.LogInfo, "the engine no longer has %s; making it again", r.Name)
			r.ExternalID = ""
		case err != nil:
			return nil, stepFailed(ctx, run, err, "machine.status_failed", r.Provisioner+" could not say whether "+r.Name+" exists")
		default:
			logf(ctx, run, rk.LogInfo, "%s exists already (%s)", r.Name, st.State)
		}
	}
	if r.ExternalID == "" {
		logf(ctx, run, rk.LogInfo, "making the machine %s with %s", r.Name, r.Provisioner)
		made, err := c.Create(ctx, machine.CreateRequest{Token: r.ID, Name: r.Name, Labels: labels, Arguments: r.Arguments}, ev)
		if err != nil {
			return nil, stepFailed(ctx, run, err, "machine.create_failed", r.Provisioner+" could not make "+r.Name)
		}
		r.ExternalID, r.State, r.Address, r.Endpoints = made.ID, made.State, made.Address, made.Endpoints
		if err := w.s.Put(ctx, *r); err != nil {
			return nil, err
		}
	}
	out := rk.Values{"machine": r.Name, "externalId": r.ExternalID}
	if host == nil {
		logf(ctx, run, rk.LogInfo, "%s is made", r.Name)
		return out, nil
	}
	// A host that ever connected has joined, whether or not it is at the
	// hub now (rookery.machines.retry_skips_done_steps).
	if w.connected(host.ID) || host.LastSeenAt != nil {
		logf(ctx, run, rk.LogInfo, "%s has joined already", host.Name)
	} else {
		if err := w.join(ctx, run, c, *r, *host, ev); err != nil {
			return nil, err
		}
	}
	out["host"] = host.Name
	rec, err := (profiles.Store{P: w.d.State}).Current(ctx, *host)
	if err != nil {
		return nil, err
	}
	if !rec.Profile.Applies() {
		return out, nil
	}
	if a, err := (profiles.Store{P: w.d.State}).Applied(ctx, host.ID); err == nil && a != nil && a.OK && a.Revision == rec.Revision {
		logf(ctx, run, rk.LogInfo, "%s is applied at revision %d already", host.Name, rec.Revision)
		out["applied"] = true
		return out, nil
	}
	parent := job.ID
	child, err := w.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: hosts.ApplyKind, Subject: hosts.Resource(host.ID), CreatedBy: job.CreatedBy,
		MaxAttempts: 1, Parent: &parent, Params: rk.Values{"host": hex.EncodeToString(host.ID[:]), "check": false, "tags": []any{}}})
	if err != nil {
		return nil, err
	}
	logf(ctx, run, rk.LogInfo, "applying %s (job %x)", host.Name, child.ID[:4])
	done, err := w.wait(ctx, child.ID)
	if err != nil {
		return nil, err
	}
	if done.State != rk.JobSucceeded {
		why := string(done.State)
		if done.Failure != nil {
			why = done.Failure.Message
		}
		logf(ctx, run, rk.LogError, "the apply of %s failed: %s", host.Name, why)
		return nil, &rk.FailureError{Failure: rk.Failure{Code: 9, Reason: "machines.apply_failed", Retryable: true,
			Message: host.Name + " is made and joined, but its apply failed",
			Fix:     "rookery job watch " + hex.EncodeToString(child.ID[:]) + " shows why; then retry the machine, or remove it"}}
	}
	out["applied"] = true
	logf(ctx, run, rk.LogInfo, "%s is made, joined and applied", host.Name)
	return out, nil
}

// join puts rookery into the machine with a host invite, has it join as
// its host and waits for its rookeryd at the hub. A failed join revokes the
// invite (rookery.machines.join_failure_revokes): the hub has no way to
// withdraw a token, so what it may have enrolled is removed, and the token
// itself ends in an hour.
func (w *worker) join(ctx context.Context, run rk.JobRun, c *machine.Client, r store.Machine, host rk.Host, ev events) error {
	inv, _, err := hosts.HostInvite(ctx, w.d, host, InviteLife)
	if err != nil {
		return err
	}
	logf(ctx, run, rk.LogInfo, "putting rookery into %s and joining it as %s", r.Name, host.Name)
	t := machine.Target{ID: r.ExternalID}
	if _, err := c.Bootstrap(ctx, machine.BootstrapRequest{Target: t, Invite: inv.String(), Join: []string{"--name", host.Name}}, nil, ev); err != nil {
		if rerr := w.d.State.HubLinks().Remove(ctx, hosts.NodeID(host.ID)); rerr != nil && !errors.Is(rerr, rk.ErrNotFound) {
			logf(ctx, run, rk.LogWarn, "cannot remove what the invite enrolled for %s: %v", host.Name, rerr)
		}
		return stepFailed(ctx, run, err, "machine.join_failed", host.Name+" did not join: rookery host join failed inside the machine")
	}
	if err := w.online(ctx, host.ID); err != nil {
		return &rk.FailureError{Failure: rk.Failure{Code: 14, Reason: "machines.not_online", Retryable: true,
			Message: host.Name + " joined but its rookeryd is not at the hub after " + OnlineTimeout.String(),
			Fix:     "look at the machine's log (rookery machine logs), then retry the machine or remove it"}}
	}
	logf(ctx, run, rk.LogInfo, "%s is at the hub", host.Name)
	return nil
}

// connected reports whether a host's rookeryd is at the hub now.
func (w *worker) connected(id [16]byte) bool {
	if w.d.Nodes == nil {
		return false
	}
	st, _, ok := w.d.Nodes.Node(hosts.NodeID(id))
	return ok && st == "connected"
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
func (w *worker) wait(ctx context.Context, id [16]byte) (rk.Job, error) {
	changed := w.d.State.Jobs().Changed(ctx, id)
	for {
		j, err := w.d.State.Jobs().Get(ctx, id)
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

func (w *worker) destroy(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	r, err := w.load(ctx, run)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, CreateTimeout)
	defer cancel()
	name := DisplayName(ctx, w.d.State, r) // before its host goes
	r.Lifecycle = store.Removing
	if err := w.s.Put(ctx, r); err != nil {
		return nil, err
	}
	if r.ExternalID != "" {
		c, err := clientOf(w.d, r)
		if err != nil {
			return nil, w.settle(ctx, r, store.Destroy, err)
		}
		logf(ctx, run, rk.LogInfo, "destroying the machine %s", name)
		if _, err := c.Destroy(ctx, machine.Target{ID: r.ExternalID}, events{ctx: ctx, run: run}); err != nil && !isGone(err) {
			return nil, w.settle(ctx, r, store.Destroy, stepFailed(ctx, run, err, "machine.destroy_failed", r.Provisioner+" could not destroy "+name))
		}
	}
	if r.Host != nil {
		if err := hosts.Forget(ctx, w.d, *r.Host, run.Job().CreatedBy); err != nil {
			return nil, w.settle(ctx, r, store.Destroy, err)
		}
		logf(ctx, run, rk.LogInfo, "the host of %s is removed", name)
	}
	// Before the record goes, so a retry still finds the machine.
	if err := w.d.ForgetLinks(ctx, store.URI(r.ID)); err != nil {
		return nil, w.settle(ctx, r, store.Destroy, err)
	}
	if err := w.s.Delete(ctx, r.ID); err != nil {
		return nil, err
	}
	_ = w.d.State.Access().Forget(ctx, store.URI(r.ID))
	logf(ctx, run, rk.LogInfo, "%s is destroyed", name)
	return rk.Values{"machine": name}, nil
}

func isGone(err error) bool {
	var se *session.Error
	return errors.As(err, &se) && se.Code == 5
}

func (w *worker) power(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	r, err := w.load(ctx, run)
	if err != nil {
		return nil, err
	}
	running, _ := run.Job().Params["running"].(bool)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c, err := clientOf(w.d, r)
	if err != nil {
		return nil, w.settle(ctx, r, "", err)
	}
	name := DisplayName(ctx, w.d.State, r)
	logf(ctx, run, rk.LogInfo, "%s %s", map[bool]string{true: "starting", false: "stopping"}[running], name)
	got, err := c.SetPower(ctx, machine.Target{ID: r.ExternalID}, running, events{ctx: ctx, run: run})
	if err != nil {
		return nil, w.settle(ctx, r, "", failedWith(ctx, run, err, "machine.power_failed", r.Provisioner+" could not "+map[bool]string{true: "start ", false: "stop "}[running]+name,
			"look at the job's log, then try again"))
	}
	r.State = got.State
	if got.Address != "" {
		r.Address = got.Address
	}
	return rk.Values{"machine": name, "state": r.State}, w.settle(ctx, r, "", nil)
}
