// Package jobsfacet is the facet rookery.jobs (interface rookery.jobs@1):
// the jobs Rookery keeps, as the people who made them or may view their
// subject see them. Leases are fenced locks in the namespace of their caller.
package jobsfacet

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/rk"
)

type jobsFacet struct{ facet.Base }

// Name is the facet's name.
const Name = "rookery.jobs"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &jobsFacet{facet.NewBase(d, interfaces.Jobs, Name)}
	return f.Bind(map[string]facet.Handler{
		"Jobs.get":       f.get,
		"Jobs.list":      f.list,
		"Jobs.watch":     f.watch,
		"Jobs.log":       f.log,
		"Jobs.cancel":    f.cancel,
		"Jobs.retry":     f.retry,
		"Jobs.enqueue":   f.enqueue,
		"Leases.acquire": f.acquire,
		"Leases.renew":   f.renew,
		"Leases.release": f.release,
		"Leases.inspect": f.inspect,
	})
}

// progressOut is progress as the core type Progress; nil for none.
func (f *jobsFacet) progressOut(p *rk.Progress) any {
	if p == nil {
		return nil
	}
	m := map[string]any{"done": p.Done}
	if p.Total > 0 {
		m["total"] = p.Total
	}
	if p.Note != "" {
		m["note"] = p.Note
	}
	return f.Struct("Progress", m)
}

// logLevel is a log level's sigil; one this side does not know is info.
func (f *jobsFacet) logLevel(l string) uint64 {
	if id, ok := f.T.Sigil("LogLevel." + l); ok {
		return id
	}
	return f.T.Enum("LogLevel.info")
}

// stepOut is a step as the core type Step.
func (f *jobsFacet) stepOut(s rk.Step) value.Struct {
	return f.Struct("Step", map[string]any{
		"id": s.ID, "ordinal": s.Ordinal, "name": s.Name, "state": f.T.Enum("StepState." + string(s.State)),
		"summary": facet.Opt(s.Summary), "startedAt": facet.OptTime(s.StartedAt), "endedAt": facet.OptTime(s.EndedAt),
	})
}

// stepsOut is steps as the core type Step, in order.
func (f *jobsFacet) stepsOut(steps []rk.Step) []any {
	out := make([]any, len(steps))
	for i, s := range steps {
		out[i] = f.stepOut(s)
	}
	return out
}

func (f *jobsFacet) jobOut(j rk.Job, level rk.Level) value.Struct {
	m := map[string]any{
		"id": value.UUID(j.ID), "kind": j.Kind, "subject": facet.Opt(j.Subject), "state": f.T.Enum("JobState." + string(j.State)),
		"params": f.ValuesOut(j.Params), "failure": f.FailureOut(j.Failure), "progress": f.progressOut(j.Progress),
		"steps": f.stepsOut(j.Steps), "canControl": level >= rk.LevelManage,
		"attempt": uint64(j.Attempt), "maxAttempts": uint64(j.MaxAttempts), "cancelRequested": j.CancelRequested,
		"logSize": j.LogSize, "createdAt": j.CreatedAt, "createdBy": j.CreatedBy,
		"runAt": facet.OptTime(j.RunAt), "startedAt": facet.OptTime(j.StartedAt), "finishedAt": facet.OptTime(j.FinishedAt),
	}
	if j.State == rk.JobSucceeded {
		m["result"] = f.ValueOut(j.Result)
	}
	if j.Parent != nil {
		m["parent"] = value.UUID(*j.Parent)
	}
	return f.Struct("Job", m)
}

func (f *jobsFacet) refOut(j rk.Job) value.Struct {
	return f.Struct("JobRef", map[string]any{"id": value.UUID(j.ID), "kind": j.Kind, "subject": facet.Opt(j.Subject)})
}

func (f *jobsFacet) logItemOut(it rk.LogItem) value.Struct {
	m := map[string]any{"seq": it.Seq, "at": it.At, "level": f.logLevel(it.Level), "text": it.Text}
	if len(it.Fields) > 0 {
		m["fields"] = f.ValuesOut(it.Fields)
	}
	if it.Step != "" {
		m["step"] = it.Step
	}
	return f.Struct("LogItem", m)
}

// A job's maker and administrators control it. Other callers need
// view on its subject to see it and manage to retry or cancel it.
func (f *jobsFacet) access(ctx context.Context, c facet.Caller, j rk.Job) (rk.Level, error) {
	if c.Admin || c.Principal != "" && j.CreatedBy == c.Principal {
		return rk.LevelManage, nil
	}
	if j.Subject == "" {
		return rk.LevelNone, nil
	}
	return f.Level(ctx, c, j.Subject)
}

func (f *jobsFacet) notFound(id [16]byte) error {
	return f.T.NotFound("job", hex.EncodeToString(id[:]))
}

// visible gets a job the caller may see; not_found for others, so as not
// to tell what exists.
func (f *jobsFacet) visible(ctx context.Context, c facet.Caller, id [16]byte) (rk.Job, rk.Level, error) {
	j, err := f.D.State.Jobs().Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return j, rk.LevelNone, f.notFound(id)
	}
	if err != nil {
		return j, rk.LevelNone, err
	}
	level, err := f.access(ctx, c, j)
	if err == nil && level < rk.LevelView {
		err = f.notFound(id)
	}
	return j, level, err
}

func (f *jobsFacet) idInput(call *session.ServerCall) ([16]byte, error) {
	in, err := call.Input()
	if err != nil {
		return [16]byte{}, err
	}
	id, ok := facet.UUIDIn(in)
	if !ok {
		return id, facet.Invalid("a job id is a UUID")
	}
	return id, nil
}

func (f *jobsFacet) get(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	id, err := f.idInput(call)
	if err != nil {
		return nil, err
	}
	j, level, err := f.visible(ctx, c, id)
	if err != nil {
		return nil, err
	}
	return f.jobOut(j, level), nil
}

func (f *jobsFacet) list(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "JobQuery")
	if err != nil {
		return nil, err
	}
	q := rk.JobQuery{Kinds: facet.Strings(sval.List(in, "kinds")), Subject: sval.String(in, "subject"),
		CreatedBy: sval.String(in, "createdBy"), Limit: int(sval.Uint(in, "limit")), After: facet.CursorIn(in["after"])}
	for _, s := range sval.List(in, "states") {
		q.States = append(q.States, rk.JobState(f.T.EnumName(s)))
	}
	if p, ok := facet.UUIDIn(in["parent"]); ok {
		q.Parent = &p
	}
	if in["space"] != nil {
		space, ok := facet.UUIDIn(in["space"])
		if !ok {
			return nil, facet.Invalid("a space id is a UUID")
		}
		q.Subjects, err = f.D.SpaceSubjects(ctx, c.Actor, space)
		if errors.Is(err, rk.ErrNotFound) {
			return nil, f.T.NotFound("space", hex.EncodeToString(space[:]))
		}
		if err != nil {
			return nil, err
		}
	}
	jobs := []any{}
	for {
		page, err := f.D.State.Jobs().List(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, j := range page.Jobs {
			level, err := f.access(ctx, c, j)
			if err != nil {
				return nil, err
			}
			if level >= rk.LevelView {
				jobs = append(jobs, f.jobOut(j, level))
			}
		}
		if q.Subjects == nil || len(jobs) > 0 || page.Next == "" {
			return f.Struct("JobPage", map[string]any{"jobs": jobs, "next": facet.CursorOut(page.Next)}), nil
		}
		// Skip empty pages only inside the space, never scan all jobs.
		q.After = page.Next
	}
}

func (f *jobsFacet) event(variant string, v any) value.Union {
	return f.T.MustUnion("JobEvent", variant, v)
}

func (f *jobsFacet) watch(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "WatchJob")
	if err != nil {
		return nil, err
	}
	id, ok := facet.UUIDIn(in["id"])
	if !ok {
		return nil, facet.Invalid("a job id is a UUID")
	}
	withLog := in["log"] == true
	after := sval.Uint(in, "after")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Subscribe before the first read, so no change falls between.
	changed := f.D.State.Jobs().Changed(ctx, id)
	var grants <-chan struct{}
	if !c.Admin {
		grants = f.D.State.Changes().Subscribe(ctx)
	}
	j, level, err := f.visible(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if err := call.Send(ctx, f.event("state", f.jobOut(j, level))); err != nil {
		return nil, err
	}
	// Every step the attempt has goes right after the first state, so a
	// client can draw them before it reads on.
	for _, s := range j.Steps {
		if err := call.Send(ctx, f.event("step", f.stepOut(s))); err != nil {
			return nil, err
		}
	}
	last := j
	for {
		if withLog {
			for {
				items, err := f.D.State.Jobs().Log(ctx, id, after, 500)
				if err != nil {
					return nil, err
				}
				if len(items) == 0 {
					break
				}
				current, err := f.access(ctx, c, j)
				if err != nil {
					return nil, err
				}
				if current < rk.LevelView {
					return nil, f.notFound(id)
				}
				for _, it := range items {
					if err := call.Send(ctx, f.event("log", f.logItemOut(it))); err != nil {
						return nil, err
					}
					after = it.Seq
				}
				if len(items) < 500 {
					break
				}
			}
		}
		if j.State.Done() {
			return nil, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		case <-grants:
		}
		previous := level
		if j, level, err = f.visible(ctx, c, id); err != nil {
			return nil, err
		}
		if level != previous || j.State != last.State || j.Attempt != last.Attempt || j.CancelRequested != last.CancelRequested {
			if err := call.Send(ctx, f.event("state", f.jobOut(j, level))); err != nil {
				return nil, err
			}
		} else if j.Progress != nil && (last.Progress == nil || *j.Progress != *last.Progress) {
			if err := call.Send(ctx, f.event("progress", f.progressOut(j.Progress))); err != nil {
				return nil, err
			}
		}
		for _, s := range changedSteps(last.Steps, j.Steps) {
			if err := call.Send(ctx, f.event("step", f.stepOut(s))); err != nil {
				return nil, err
			}
		}
		last = j
	}
}

// changedSteps are the steps in cur that prev lacks or that changed.
func changedSteps(prev, cur []rk.Step) []rk.Step {
	was := make(map[string]rk.Step, len(prev))
	for _, s := range prev {
		was[s.ID] = s
	}
	var out []rk.Step
	for _, s := range cur {
		if p, ok := was[s.ID]; !ok || !sameStep(p, s) {
			out = append(out, s)
		}
	}
	return out
}

// sameStep compares steps by value: a read makes new time pointers, so the
// struct is not comparable as it is.
func sameStep(a, b rk.Step) bool {
	return a.ID == b.ID && a.Ordinal == b.Ordinal && a.Name == b.Name && a.State == b.State && a.Summary == b.Summary &&
		sameTime(a.StartedAt, b.StartedAt) && sameTime(a.EndedAt, b.EndedAt)
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func (f *jobsFacet) log(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "LogRequest")
	if err != nil {
		return nil, err
	}
	id, ok := facet.UUIDIn(in["id"])
	if !ok {
		return nil, facet.Invalid("a job id is a UUID")
	}
	j, _, err := f.visible(ctx, c, id)
	if err != nil {
		return nil, err
	}
	limit := int(min(sval.Uint(in, "limit"), 1000))
	items, err := f.D.State.Jobs().Log(ctx, id, sval.Uint(in, "after"), limit)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(items))
	for i, it := range items {
		out[i] = f.logItemOut(it)
	}
	return f.Struct("LogPage", map[string]any{"items": out, "state": f.T.Enum("JobState." + string(j.State))}), nil
}

func (f *jobsFacet) managed(ctx context.Context, call *session.ServerCall, c facet.Caller) (rk.Job, error) {
	id, err := f.idInput(call)
	if err != nil {
		return rk.Job{}, err
	}
	j, level, err := f.visible(ctx, c, id)
	if err != nil {
		return j, err
	}
	if level < rk.LevelManage {
		return j, f.Denied(j.Subject, rk.LevelManage)
	}
	return j, nil
}

func (f *jobsFacet) cancel(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	j, err := f.managed(ctx, call, c)
	if err != nil {
		return nil, err
	}
	j, err = f.D.State.Jobs().Cancel(ctx, j.ID)
	if err != nil {
		return nil, err
	}
	return f.jobOut(j, rk.LevelManage), nil
}

func (f *jobsFacet) retry(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	j, err := f.managed(ctx, call, c)
	if err != nil {
		return nil, err
	}
	j, err = f.D.State.Jobs().Retry(ctx, j.ID, c.Principal)
	if err != nil {
		return nil, err
	}
	return f.refOut(j), nil
}

func (f *jobsFacet) enqueue(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "Enqueue")
	if err != nil {
		return nil, err
	}
	n := rk.NewJob{Kind: sval.String(in, "kind"), Subject: sval.String(in, "subject"),
		IdempotencyKey: sval.String(in, "idempotencyKey"), RunAt: facet.TimeIn(in["runAt"]),
		MaxAttempts: int(min(sval.Uint(in, "maxAttempts"), 1000)), CreatedBy: c.Principal}
	if err := c.Own("job kind", n.Kind); err != nil {
		return nil, err
	}
	if n.Params, err = f.ValuesIn(in["params"]); err != nil {
		return nil, err
	}
	if n.Subject != "" {
		if err := f.Need(ctx, c, n.Subject, rk.LevelUse); err != nil {
			return nil, err
		}
	}
	j, err := f.D.State.Jobs().Enqueue(ctx, n)
	if err != nil {
		return nil, err
	}
	return f.refOut(j), nil
}

// ---- leases

// namespace is the prefix of the names a caller owns: an administrator's
// is every name, a node's is its id and a person's is user.<id>.
func namespace(c facet.Caller) string {
	if c.Admin {
		return ""
	}
	if id, ok := strings.CutPrefix(c.Principal, "node:"); ok {
		return id
	}
	return api.UserNamespace(c.Principal)
}

// own checks that a lease's name is in the caller's namespace.
func own(c facet.Caller, name string) error {
	if name == "" {
		return session.Errorf(status.InvalidArgument, "the lease has no name")
	}
	ns := namespace(c)
	if ns == "" || strings.HasPrefix(name, ns+".") {
		return nil
	}
	return session.Errorf(status.PermissionDenied, "lease %q is not in %s's namespace, %s.*", name, c.Principal, ns)
}

// holderOf is how a lease's holder is kept: the caller's principal, then
// the holder it names, so only the caller renews or releases it.
func holderOf(c facet.Caller, holder string) string { return c.Principal + "/" + holder }

func (f *jobsFacet) leaseOut(l rk.FencedLease) value.Struct {
	return f.Struct("Lease", map[string]any{"name": l.Name, "holder": l.Holder, "fence": l.Fence, "expiresAt": l.ExpiresAt})
}

func leaseTTL(ms uint64) (time.Duration, error) {
	if ms == 0 {
		return 0, facet.Invalid("a lease lasts at least a millisecond")
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func (f *jobsFacet) acquire(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "LeaseRequest")
	if err != nil {
		return nil, err
	}
	name := sval.String(in, "name")
	if err := own(c, name); err != nil {
		return nil, err
	}
	ttl, err := leaseTTL(sval.Uint(in, "ttlMs"))
	if err != nil {
		return nil, err
	}
	l, err := f.D.State.Leases().Acquire(ctx, name, holderOf(c, sval.String(in, "holder")), ttl)
	if err != nil {
		return nil, err
	}
	return f.leaseOut(l), nil
}

// held is the caller's lease at a fence, or nil.
func (f *jobsFacet) held(ctx context.Context, c facet.Caller, name string, fence uint64) (*rk.FencedLease, error) {
	if err := own(c, name); err != nil {
		return nil, err
	}
	l, err := f.D.State.Leases().Inspect(ctx, name)
	if err != nil {
		return nil, err
	}
	if l == nil || l.Fence != fence || !strings.HasPrefix(l.Holder, c.Principal+"/") {
		return nil, nil
	}
	return l, nil
}

func (f *jobsFacet) renew(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "LeaseRenew")
	if err != nil {
		return nil, err
	}
	name, fence := sval.String(in, "name"), sval.Uint(in, "fence")
	ttl, err := leaseTTL(sval.Uint(in, "ttlMs"))
	if err != nil {
		return nil, err
	}
	l, err := f.held(ctx, c, name, fence)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, session.Errorf(status.Aborted, "lease %s at fence %d is not the caller's any more", name, fence)
	}
	nl, err := f.D.State.Leases().Renew(ctx, name, l.Holder, fence, ttl)
	if err != nil {
		return nil, err
	}
	return f.leaseOut(nl), nil
}

func (f *jobsFacet) release(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "LeaseRelease")
	if err != nil {
		return nil, err
	}
	name, fence := sval.String(in, "name"), sval.Uint(in, "fence")
	l, err := f.held(ctx, c, name, fence)
	if err != nil || l == nil {
		return nil, err
	}
	return nil, f.D.State.Leases().Release(ctx, name, l.Holder, fence)
}

func (f *jobsFacet) inspect(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	name, _ := in.(string)
	if err := own(c, name); err != nil {
		return nil, err
	}
	l, err := f.D.State.Leases().Inspect(ctx, name)
	if err != nil {
		return nil, err
	}
	m := map[string]any{"name": name}
	if l != nil {
		m["lease"] = f.leaseOut(*l)
	}
	return f.Struct("LeaseState", m), nil
}
