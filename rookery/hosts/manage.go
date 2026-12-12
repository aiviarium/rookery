package hosts

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/rk"
)

// RemoveKind removes a host with everything Rookery keeps for it (Forget).
const RemoveKind = "hosts.remove"

// DestroyMachineKind is the job that destroys a machine and removes its
// host: rookery.machines' destroy job, which is machines.DestroyKind.
const DestroyMachineKind = store.DestroyKind

// WatchEvery is how often Hosts.watch looks again without a change to the
// desired state, for hosts that come online or go offline.
const WatchEvery = 2 * time.Second

// hostArg reads a host id and finds the host.
func (h *hostsFacet) hostArg(ctx context.Context, v any) (rk.Host, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return rk.Host{}, h.t.Invalid([]string{"id"}, "a host id is a UUID")
	}
	x, err := h.d.State.Hosts().Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return x, h.t.NotFound("host", hex.EncodeToString(id[:]))
	}
	return x, err
}

// update is Hosts.update: a new name or new labels.
func (h *hostsFacet) update(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("HostUpdate", in)
	if err != nil {
		return nil, err
	}
	x, err := h.hostArg(ctx, r["id"])
	if err != nil {
		return nil, err
	}
	c := h.d.Caller(ctx, call)
	if h.level(ctx, x, c) < rk.LevelManage {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "changing " + x.Name + " needs manage on it"}
	}
	if n, ok := r["name"].(string); ok {
		n = strings.TrimSpace(n)
		if !validName(n) {
			return nil, h.t.Invalid([]string{"name"}, "a host's name is 1 to 63 letters, digits and -, starting with a letter or digit")
		}
		x.Name = n
	}
	if l, ok := r["labels"]; ok && l != nil {
		x.Labels = sval.StringMap(l)
	}
	x, err = h.d.State.Hosts().Update(ctx, x)
	if errors.Is(err, rk.ErrExists) {
		return nil, &session.Error{Code: status.AlreadyExists, Message: "a host named " + x.Name + " exists"}
	}
	if err != nil {
		return nil, err
	}
	h.audit(ctx, c, "host.update", x, nil)
	return h.info(ctx, x, c), nil
}

// audit records a change to a host in rookery.audit, which an
// administrator reads to say who changed what (rookery.platform.audit.host_changes_audited).
func (h *hostsFacet) audit(ctx context.Context, c rk.Actor, action string, x rk.Host, details rk.Values) {
	if details == nil {
		details = rk.Values{}
	}
	details["name"] = x.Name
	facet.Base{D: h.d}.Audit(ctx, facet.Caller{Actor: c}, action, Resource(x.ID), details, nil)
}

// machineOf is the machine a host is, if one is.
func (h *hostsFacet) machineOf(ctx context.Context, id [16]byte) (*store.Machine, error) {
	return store.Store{P: h.d.State}.OfHost(ctx, id)
}

// remove is Hosts.remove, as a job. With destroyMachine, a host a
// provisioner made goes with its machine, as rookery.machines' destroy
// does it; without, the machine stays and no longer has a host.
func (h *hostsFacet) remove(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("RemoveHost", in)
	if err != nil {
		return nil, err
	}
	x, err := h.hostArg(ctx, r["id"])
	if err != nil {
		return nil, err
	}
	c := h.d.Caller(ctx, call)
	if h.level(ctx, x, c) < rk.LevelManage {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "removing " + x.Name + " needs manage on it"}
	}
	kind, subject, params := RemoveKind, Resource(x.ID), rk.Values{"host": hex.EncodeToString(x.ID[:])}
	if destroy, _ := r["destroyMachine"].(bool); destroy {
		res, err := h.machineOf(ctx, x.ID)
		if err != nil {
			return nil, err
		}
		if res != nil {
			kind, subject, params = DestroyMachineKind, store.URI(res.ID), rk.Values{"machine": hex.EncodeToString(res.ID[:])}
		}
	}
	page, err := h.d.State.Jobs().List(ctx, rk.JobQuery{Subject: subject, States: []rk.JobState{rk.JobQueued, rk.JobRunning}, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(page.Jobs) > 0 {
		msg := x.Name + " has a job running: " + page.Jobs[0].Kind
		return nil, h.t.Error(status.FailedPrecondition, msg, "precondition", "Precondition",
			map[string]any{"reason": "hosts.busy", "message": msg, "fix": "wait for it to end, or cancel it"})
	}
	j, err := h.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: kind, Subject: subject, CreatedBy: c.Principal, MaxAttempts: 1, Params: params})
	if err != nil {
		return nil, err
	}
	h.audit(ctx, c, "host.remove", x, rk.Values{"job": j.ID})
	return h.jobRef(j), nil
}

// remove is the remove job: a machine that holds the host keeps
// running without it, then the host goes.
func (a *applier) remove(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	id, err := hostParam(job.Params)
	if err != nil {
		return nil, err
	}
	x, err := a.d.State.Hosts().Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return rk.Values{"removed": false}, nil
	}
	if err != nil {
		return nil, err
	}
	ps := store.Store{P: a.d.State}
	rs, err := ps.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if r.Host != nil && *r.Host == id {
			r.Host = nil
			if err := ps.Put(ctx, r); err != nil {
				return nil, err
			}
			_ = run.Log(ctx, rk.LogLine{Level: rk.LogInfo, Text: fmt.Sprintf("%s's machine %s stays, without a host", x.Name, r.Name)})
		}
	}
	if err := Forget(ctx, a.d, id, job.CreatedBy); err != nil {
		return nil, err
	}
	_ = run.Log(ctx, rk.LogLine{Level: rk.LogInfo, Text: x.Name + " is removed"})
	return rk.Values{"removed": true, "host": x.Name}, nil
}

// watch is Hosts.watch: every host the call asks for as it is, synced,
// then each change, until the caller ends the call. It looks again when
// the desired state changes and every WatchEvery, for hosts' states.
func (h *hostsFacet) watch(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("WatchHosts", in)
	if err != nil {
		return nil, err
	}
	want := map[[16]byte]bool{}
	for _, v := range sval.List(r, "ids") {
		if id, ok := v.(value.UUID); ok {
			want[id] = true
		}
	}
	c := h.d.Caller(ctx, call)
	changes := h.d.State.Changes().Subscribe(ctx)
	tick := time.NewTicker(WatchEvery)
	defer tick.Stop()
	sent := map[[16]byte]string{}
	for first := true; ; first = false {
		now := map[[16]byte]bool{}
		q := rk.HostQuery{Limit: 1000}
		for {
			page, err := h.d.State.Hosts().List(ctx, q)
			if err != nil {
				if ctx.Err() != nil {
					return nil, nil
				}
				return nil, err
			}
			for _, x := range page.Hosts {
				if len(want) > 0 && !want[x.ID] {
					continue
				}
				now[x.ID] = true
				f := h.infoFields(ctx, x, c)
				// When a connected host was last seen moves all the time.
				key := fmt.Sprint(f["name"], f["type"], f["state"], f["labels"], f["profileRevision"], f["applied"], f["level"],
					f["version"], f["build"], f["behind"], f["quarantined"], f["capabilities"], f["terminalReady"], f["desktopReady"], f["problem"], f["machine"], f["spaces"])
				if sent[x.ID] == key {
					continue
				}
				sent[x.ID] = key
				if err := call.Send(ctx, h.t.MustUnion("HostEvent", "changed", h.t.MustStruct("HostInfo", f))); err != nil {
					return nil, nil
				}
			}
			if page.Next == "" {
				break
			}
			q.After = page.Next
		}
		for id := range sent {
			if !now[id] {
				delete(sent, id)
				if err := call.Send(ctx, h.t.MustUnion("HostEvent", "removed", value.UUID(id))); err != nil {
					return nil, nil
				}
			}
		}
		if first {
			if err := call.Send(ctx, h.t.MustUnion("HostEvent", "synced", nil)); err != nil {
				return nil, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, nil
		case <-changes:
		case <-tick.C:
		}
	}
}
