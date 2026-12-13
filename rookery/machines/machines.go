// Package machines is the facet rookery.machines (interface
// rookery.machines@1): the machines provisioners made, such as the
// machines of hosts. Rookery keeps the records (machines/store), each
// with the provisioner facet that holds it, and runs the work as jobs
// (jobs.go); the provisioner, on its nest, does it. A machine for a host
// is made, gets the nest's own rookery binary and a host invite
// through the engine, joins the hub with rookery host join, and is
// applied with its profile: no SSH anywhere.
package machines

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provisioners"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.machines"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build, Jobs: Jobs}

type machinesFacet struct {
	d facet.Deps
	t *sval.Types
	s store.Store
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &machinesFacet{d: d, t: sval.New(conform.Facet(interfaces.Machines, Name)), s: store.Store{P: d.State}}
	return conform.Bind(interfaces.Machines, Name, map[string]session.Handler{
		"Machines.list":          session.HandlerFunc(f.list),
		"Machines.ofProvisioner": session.HandlerFunc(f.ofProvisioner),
		"Machines.get":           session.HandlerFunc(f.get),
		"Machines.create":        session.HandlerFunc(f.create),
		"Machines.destroy":       session.HandlerFunc(f.destroy),
		"Machines.setPower":      session.HandlerFunc(f.setPower),
		"Machines.refresh":       session.HandlerFunc(f.refresh),
		"Machines.exec":          session.HandlerFunc(f.exec),
		"Machines.logs":          session.HandlerFunc(f.logs),
		"Machines.connect":       session.HandlerFunc(f.connect),
		"Machines.retry":         session.HandlerFunc(f.retry),
	})
}

// level is a caller's level on a machine: manage on the local socket,
// what the caller's groups give on rookery.machines, the grants on the
// machine, and whatever the caller holds on its host.
func (f *machinesFacet) level(ctx context.Context, c rk.Actor, r store.Machine) rk.Level {
	if c.Local {
		return rk.LevelManage
	}
	l := hubctl.RoleLevel(c.Groups, Name)
	if g, err := f.d.AccessLevel(ctx, c, store.URI(r.ID)); err == nil && g > l {
		l = g
	}
	if r.Host != nil {
		// Whoever manages the host manages its machine.
		if h := f.d.HostLevel(ctx, *r.Host, c); h >= rk.LevelUse && h > l {
			l = h
		}
	}
	return l
}

// shown is a machine as callers see it: named after its host, when it
// has one. The record keeps the name it was made with, which is the
// engine's; a host can be renamed after, and ids, not names, tie the two.
// Only for showing: a shown record is never stored.
func (f *machinesFacet) shown(ctx context.Context, r store.Machine) store.Machine {
	r.Name = DisplayName(ctx, f.d.State, r)
	return r
}

// DisplayName is a machine's name for people: its host's current name
// when it has a host, else the name it was made with.
func DisplayName(ctx context.Context, p rk.State, r store.Machine) string {
	if r.Host != nil {
		if h, err := p.Hosts().Get(ctx, *r.Host); err == nil && h.Name != "" {
			return h.Name
		}
	}
	return r.Name
}

func (f *machinesFacet) info(ctx context.Context, c rk.Actor, r store.Machine, level rk.Level) value.Struct {
	r = f.shown(ctx, r)
	args := sval.ValuesOut(f.t, r.Arguments)
	if args == nil {
		args = map[string]any{}
	}
	state, problem := store.Standing(ctx, f.d.State, r)
	m := map[string]any{"id": value.UUID(r.ID), "name": r.Name, "provisioner": r.Provisioner,
		"state": f.t.Enum("MachineState." + orUnknown(state)), "endpoints": machine.EndpointsOut(f.t, r.Endpoints),
		"arguments": args, "createdAt": r.CreatedAt,
		"level": f.t.Enum("Level." + level.String()), "uri": store.URI(r.ID)}
	if r.Host != nil {
		m["host"] = value.UUID(*r.Host)
	}
	if r.ExternalID != "" {
		m["externalId"] = r.ExternalID
	}
	if r.Address != "" {
		m["address"] = r.Address
	}
	if r.CheckedAt != nil {
		m["checkedAt"] = *r.CheckedAt
	}
	if problem != nil {
		m["problem"] = facet.FailureValue(f.t, problem.Failure())
	}
	// A space the caller may not view is left out, and a failure to read them leaves the record whole.
	if spaces, err := f.d.SpacesOf(ctx, c, store.URI(r.ID)); err == nil && len(spaces) > 0 {
		ids := make([]any, len(spaces))
		for i, id := range spaces {
			ids[i] = value.UUID(id)
		}
		m["spaces"] = ids
	}
	return f.t.MustStruct("Machine", m)
}

func orUnknown(s string) string {
	switch s {
	case machine.StatePending, machine.StateRunning, machine.StateStopped, machine.StateFailed, machine.StateGone,
		store.Creating, store.Removing:
		return s
	}
	return machine.StateUnknown
}

func (f *machinesFacet) list(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	q, err := f.t.Fields("MachineQuery", in)
	if err != nil {
		return nil, err
	}
	return f.page(ctx, call, q)
}

// ofProvisioner is the first page of list for one provisioner's machines.
func (f *machinesFacet) ofProvisioner(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	name, _ := in.(string)
	return f.page(ctx, call, map[string]any{"provisioner": name})
}

// page is the machines a query selects that the caller may view.
func (f *machinesFacet) page(ctx context.Context, call *session.ServerCall, q map[string]any) (any, error) {
	all, err := f.s.List(ctx)
	if err != nil {
		return nil, err
	}
	limit := int(sval.Uint(q, "limit"))
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	after, _ := q["after"].([]byte)
	// Pages go by the names callers see, which follow hosts' renames.
	for i := range all {
		all[i] = f.shown(ctx, all[i])
	}
	sort.Slice(all, func(i, j int) bool { return pageKey(all[i]) < pageKey(all[j]) })
	last := ""
	c := f.d.Caller(ctx, call)
	var only map[[16]byte]bool
	if space, ok := q["space"].(value.UUID); ok {
		var err error
		if only, err = f.d.LinkedIDs(ctx, c, space, "machine"); errors.Is(err, rk.ErrNotFound) {
			return nil, f.t.NotFound("space", hex.EncodeToString(space[:]))
		} else if err != nil {
			return nil, err
		}
	}
	out := []any{}
	page := map[string]any{}
	for _, r := range all {
		k := pageKey(r)
		if len(after) > 0 && k <= string(after) {
			continue
		}
		if p, ok := q["provisioner"].(string); ok && p != "" && p != r.Provisioner {
			continue
		}
		if h, ok := q["host"].(value.UUID); ok && (r.Host == nil || [16]byte(h) != *r.Host) {
			continue
		}
		if only != nil && !only[r.ID] {
			continue
		}
		l := f.level(ctx, c, r)
		if l < rk.LevelView {
			continue
		}
		if len(out) == limit {
			page["next"] = []byte(last)
			break
		}
		out = append(out, f.info(ctx, c, r, l))
		last = k
	}
	page["machines"] = out
	return f.t.Struct("MachinePage", page)
}

func pageKey(r store.Machine) string { return r.Name + "\x00" + hex.EncodeToString(r.ID[:]) }

// lookup reads a machine id and holds the caller to a level on it.
func (f *machinesFacet) lookup(ctx context.Context, call *session.ServerCall, v any, need rk.Level) (store.Machine, rk.Level, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return store.Machine{}, 0, f.t.Invalid([]string{"id"}, "a machine id is a UUID")
	}
	r, err := f.s.Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return r, 0, f.t.NotFound("machine", hex.EncodeToString(id[:]))
	}
	if err != nil {
		return r, 0, err
	}
	l := f.level(ctx, f.d.Caller(ctx, call), r)
	if l < rk.LevelView {
		return r, l, f.t.NotFound("machine", hex.EncodeToString(id[:]))
	}
	if l < need {
		return r, l, f.denied(store.URI(r.ID), DisplayName(ctx, f.d.State, r), need)
	}
	return r, l, nil
}

func (f *machinesFacet) denied(uri, name string, need rk.Level) error {
	return f.t.Error(status.PermissionDenied, "this needs "+need.String()+" on "+name, "denied", "Denied",
		map[string]any{"resource": uri, "need": f.t.Enum("Level." + need.String())})
}

func (f *machinesFacet) precondition(code status.Code, reason, msg, fix string) error {
	return f.t.Detailed(code, sval.Detail{Reason: reason, Message: msg, Fix: fix, Retryable: conform.Retryable(code)})
}

func (f *machinesFacet) get(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, l, err := f.lookup(ctx, call, in, rk.LevelView)
	if err != nil {
		return nil, err
	}
	return f.info(ctx, f.d.Caller(ctx, call), r, l), nil
}

// request is a CreateMachine read and checked against its provisioner.
type request struct {
	name      string
	facet     string
	args      rk.Values
	host      *newHost
	space     *[16]byte
	client    *machine.Client
	callerLvl rk.Level
}

type newHost struct {
	name     string
	typ      rk.HostType
	features []provision.FeatureUse
	settings map[string]any
	labels   map[string]string
}

func (f *machinesFacet) read(ctx context.Context, call *session.ServerCall) (*request, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("CreateMachine", in)
	if err != nil {
		return nil, err
	}
	r := &request{name: strings.TrimSpace(sval.String(m, "name")), facet: sval.String(m, "provisioner")}
	if !validName(r.name) {
		return nil, f.t.Invalid([]string{"name"}, "a machine's name is 1 to 63 letters, digits and -, starting with a letter or digit")
	}
	c := f.d.Caller(ctx, call)
	r.callerLvl = provisioners.Level(ctx, f.d, c, r.facet)
	if r.callerLvl < rk.LevelView {
		return nil, f.t.NotFound("provisioner", r.facet)
	}
	if r.args, err = sval.ValuesIn(f.t, m["arguments"]); err != nil {
		return nil, f.t.Invalid([]string{"arguments"}, err.Error())
	}
	if id, ok := m["space"].(value.UUID); ok {
		r.space = (*[16]byte)(&id)
	}
	if m["profile"] != nil {
		if m["host"] != nil {
			return nil, f.t.Invalid([]string{"profile"}, "Choose a profile or supply a host, not both.")
		}
		typ := f.t.EnumName(m["profile"])
		config, err := sval.ValuesIn(f.t, m["configuration"])
		if err != nil {
			return nil, f.t.Invalid([]string{"configuration"}, err.Error())
		}
		cat, _, err := f.d.Catalogue(ctx)
		if err != nil {
			return nil, err
		}
		draft, err := profiles.Initial(cat, typ, config)
		if err != nil {
			return nil, f.t.Invalid([]string{"configuration"}, err.Error())
		}
		h := &newHost{name: strings.TrimSpace(sval.String(config, "name")), typ: rk.HostType(typ), labels: sval.StringMap(config["labels"]), features: draft.Features, settings: draft.Settings}
		if h.name == "" {
			h.name = r.name
		}
		if !validName(h.name) {
			return nil, f.t.Invalid([]string{"configuration", "name"}, "Use 1 to 63 letters, digits or hyphens, starting with a letter or digit.")
		}
		r.host = h
	} else if m["configuration"] != nil {
		return nil, f.t.Invalid([]string{"configuration"}, "Choose a profile before configuring a host.")
	} else if hv, ok := m["host"]; ok && hv != nil {
		hm, err := f.t.Fields("NewHost", hv)
		if err != nil {
			return nil, err
		}
		h := &newHost{name: strings.TrimSpace(sval.String(hm, "name")), typ: rk.HostType(f.t.EnumName(hm["type"])), labels: sval.StringMap(hm["labels"])}
		if h.name == "" {
			h.name = r.name
		}
		if !validName(h.name) {
			return nil, f.t.Invalid([]string{"host", "name"}, "a host's name is 1 to 63 letters, digits and -, starting with a letter or digit")
		}
		switch h.typ {
		case rk.HostManaged, rk.HostNest, rk.HostWorkstation:
		default:
			return nil, f.t.Invalid([]string{"host", "type"}, "a host is managed, nest or workstation")
		}
		for _, v := range sval.List(hm, "features") {
			if s, _ := v.(string); s != "" {
				h.features = append(h.features, provision.FeatureUse{Feature: s})
			}
		}
		for i, v := range sval.List(hm, "featureUses") {
			fu, err := f.t.Fields("FeatureUse", v)
			if err != nil {
				return nil, err
			}
			cfg, err := sval.ValuesIn(f.t, fu["config"])
			if err != nil {
				return nil, f.t.Invalid([]string{"host", "featureUses", strconv.Itoa(i), "config"}, err.Error())
			}
			if s := sval.String(fu, "feature"); s != "" {
				h.features = append(h.features, provision.FeatureUse{Feature: s, Config: cfg})
			}
		}
		r.host = h
	}
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	if n.Session() == nil || n.Session().PeerFacet(r.facet) == nil {
		return nil, f.precondition(status.Unavailable, "provisioner.unreachable", r.facet+" is not at the hub: its nest is offline or no longer offers it", "")
	}
	r.client = machine.NewClient(n, r.facet)
	// The arguments are checked against the provisioner's types now, so a
	// wrong one fails the call rather than the job.
	if _, err := machine.Arguments(r.client.Definition(), r.args); err != nil {
		var me *machine.Error
		if errors.As(err, &me) && me.Code == 9 {
			return nil, f.precondition(status.FailedPrecondition, me.Reason, me.Message, "")
		}
		return nil, f.t.Invalid([]string{"arguments"}, err.Error())
	}
	return r, nil
}

func validName(s string) bool {
	if s == "" || len(s) > 63 || s[0] == '-' {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-'
		if !ok {
			return false
		}
	}
	return true
}

// Link under the caller's own rights, exactly as Spaces.link does
// (rookery.machines.create_in_space). A failed link must not start a job.
func (f *machinesFacet) link(ctx context.Context, c rk.Actor, space [16]byte, uri string) error {
	if f.d.Spaces == nil {
		return f.t.NotFound("space", hex.EncodeToString(space[:]))
	}
	_, err := f.d.Spaces.LinkSpace(ctx, c, data.NewLink{Space: space, URI: uri})
	switch {
	case errors.Is(err, rk.ErrNotFound):
		return f.t.NotFound("space", hex.EncodeToString(space[:]))
	case errors.Is(err, rk.ErrDenied):
		return f.denied("space://"+hex.EncodeToString(space[:]), "the space", rk.LevelManage)
	}
	return err
}

func (f *machinesFacet) create(ctx context.Context, call *session.ServerCall) (any, error) {
	r, err := f.read(ctx, call)
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	if r.callerLvl < rk.LevelUse {
		return nil, f.denied(r.facet, r.facet, rk.LevelUse)
	}
	all, err := f.s.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, x := range all {
		if x.Provisioner == r.facet && strings.EqualFold(x.Name, r.name) {
			return nil, &session.Error{Code: status.AlreadyExists, Message: r.facet + " has a machine named " + r.name}
		}
	}
	res := store.Machine{ID: store.NewID(), Name: r.name, Provisioner: r.facet, State: machine.StatePending,
		Arguments: r.args, CreatedAt: time.Now().UTC().Truncate(time.Millisecond), Lifecycle: store.Creating}
	var host *rk.Host
	if r.host != nil {
		if f.d.EdgeURL == "" {
			return nil, f.precondition(status.FailedPrecondition, "hosts.no_edge", "this server has no edge address for the machine's host to join", "set the edge address with `rookery server edge ADDRESS`")
		}
		if _, err := f.d.State.Hosts().GetByName(ctx, r.host.name); err == nil {
			return nil, &session.Error{Code: status.AlreadyExists, Message: "a host named " + r.host.name + " exists"}
		}
		draft := provision.Profile{Type: string(r.host.typ), Features: r.host.features, Settings: r.host.settings}
		if len(r.host.features) > 0 {
			cat, _, err := f.d.Catalogue(ctx)
			if err != nil {
				return nil, err
			}
			if probs := provision.Check(draft, cat); len(probs) > 0 {
				return nil, f.t.Invalid(append([]string{"host"}, probs[0].Path...), probs[0].Message)
			}
		}
		labels := map[string]string{}
		for k, v := range r.host.labels {
			labels[k] = v
		}
		x, err := f.d.State.Hosts().Create(ctx, rk.Host{Name: r.host.name, Type: r.host.typ, Labels: labels})
		if errors.Is(err, rk.ErrExists) {
			return nil, &session.Error{Code: status.AlreadyExists, Message: "a host named " + r.host.name + " exists"}
		}
		if err != nil {
			return nil, err
		}
		if len(r.host.features) > 0 || len(r.host.settings) > 0 {
			if _, err := (profiles.Store{P: f.d.State}).Put(ctx, x, 0, draft, c.Principal); err != nil {
				_ = f.d.State.Hosts().Remove(ctx, x.ID)
				return nil, err
			}
		}
		host = &x
		id := x.ID
		res.Host = &id
	}
	// The record and its link are there before any worker can start the job.
	err = f.s.Put(ctx, res)
	if err == nil && r.space != nil {
		err = f.link(ctx, c, *r.space, store.URI(res.ID))
	}
	var j rk.Job
	if err == nil {
		j, err = f.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: CreateKind, Subject: store.URI(res.ID), CreatedBy: c.Principal,
			MaxAttempts: 1, Params: rk.Values{"machine": hex.EncodeToString(res.ID[:])}})
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if r.space != nil {
			_ = f.d.ForgetLinks(cleanup, store.URI(res.ID))
		}
		_ = f.s.Delete(cleanup, res.ID)
		if host != nil {
			_ = hosts.Forget(cleanup, f.d, host.ID, c.Principal)
		}
		return nil, err
	}
	if !c.Local && strings.HasPrefix(c.Principal, "user:") {
		_ = f.d.State.Access().SetOwner(ctx, store.URI(res.ID), c.Principal)
		if host != nil {
			_ = f.d.State.Access().SetOwner(ctx, hosts.Resource(host.ID), c.Principal)
		}
	}
	out := map[string]any{"machine": value.UUID(res.ID), "job": f.jobRef(j)}
	if host != nil {
		out["host"] = value.UUID(host.ID)
	}
	return f.t.Struct("Created", out)
}

func (f *machinesFacet) jobRef(j rk.Job) value.Struct {
	m := map[string]any{"id": value.UUID(j.ID), "kind": j.Kind}
	if j.Subject != "" {
		m["subject"] = j.Subject
	}
	return f.t.MustStruct("JobRef", m)
}

// busy is the job working on a machine, if one is.
func busy(ctx context.Context, d facet.Deps, id [16]byte) (rk.Job, bool) {
	page, err := d.State.Jobs().List(ctx, rk.JobQuery{Subject: store.URI(id), States: []rk.JobState{rk.JobQueued, rk.JobRunning}, Limit: 1})
	if err != nil || len(page.Jobs) == 0 {
		return rk.Job{}, false
	}
	return page.Jobs[0], true
}

// enqueue starts a job on a machine, unless one works on it.
func (f *machinesFacet) enqueue(ctx context.Context, call *session.ServerCall, r store.Machine, kind string, params rk.Values) (value.Struct, error) {
	if j, ok := busy(ctx, f.d, r.ID); ok {
		return value.Struct{}, f.precondition(status.FailedPrecondition, "machine.busy", r.Name+" has a job running: "+j.Kind, "")
	}
	params["machine"] = hex.EncodeToString(r.ID[:])
	j, err := f.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: kind, Subject: store.URI(r.ID), CreatedBy: f.d.Caller(ctx, call).Principal,
		MaxAttempts: 1, Params: params})
	if err != nil {
		return value.Struct{}, err
	}
	return f.jobRef(j), nil
}

func (f *machinesFacet) destroy(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, in, rk.LevelManage)
	if err != nil {
		return nil, err
	}
	return f.enqueue(ctx, call, r, DestroyKind, rk.Values{})
}

// retry repeats the failed work of a failed machine as a job
// (rookery.machines.machine_retry): making it again, or destroying it again.
func (f *machinesFacet) retry(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, in, rk.LevelManage)
	if err != nil {
		return nil, err
	}
	name := DisplayName(ctx, f.d.State, r)
	if j, ok := busy(ctx, f.d, r.ID); ok {
		return nil, f.precondition(status.FailedPrecondition, "machine.busy", name+" has a job running: "+j.Kind, "wait for the job to end")
	}
	kind := store.RetryWork(r)
	if kind == "" {
		return nil, f.precondition(status.FailedPrecondition, "machine.not_failed", name+" has not failed, so there is nothing to retry", "")
	}
	return f.enqueue(ctx, call, r, kind, rk.Values{})
}

func (f *machinesFacet) setPower(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("SetPower", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], rk.LevelUse)
	if err != nil {
		return nil, err
	}
	return f.power(ctx, call, r, f.t.EnumName(m["state"]) == "running")
}

func (f *machinesFacet) power(ctx context.Context, call *session.ServerCall, r store.Machine, running bool) (value.Struct, error) {
	return f.enqueue(ctx, call, r, PowerKind, rk.Values{"running": running})
}

func clientOf(d facet.Deps, r store.Machine) (*machine.Client, error) {
	n, err := d.HubNode()
	if err != nil {
		return nil, err
	}
	if n.Session() == nil || n.Session().PeerFacet(r.Provisioner) == nil {
		return nil, rk.Fail(14, "provisioner.unreachable", r.Provisioner+" is not at the hub: its nest is offline or no longer offers it")
	}
	return machine.NewClient(n, r.Provisioner), nil
}

// Refresh asks the provisioner what a machine is doing and stores it.
func Refresh(ctx context.Context, d facet.Deps, r store.Machine) (store.Machine, error) {
	if r.ExternalID == "" {
		return r, nil
	}
	c, err := clientOf(d, r)
	if err != nil {
		return r, err
	}
	st, err := c.Status(ctx, machine.Target{ID: r.ExternalID})
	if err != nil {
		return r, err
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	r.State, r.CheckedAt = st.State, &now
	if st.Address != "" {
		r.Address = st.Address
	}
	if st.Endpoints != nil {
		r.Endpoints = st.Endpoints
	}
	return r, store.Store{P: d.State}.Put(ctx, r)
}

func (f *machinesFacet) refresh(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, l, err := f.lookup(ctx, call, in, rk.LevelView)
	if err != nil {
		return nil, err
	}
	r, err = Refresh(ctx, f.d, r)
	if err != nil {
		return nil, f.wire(err)
	}
	return f.info(ctx, f.d.Caller(ctx, call), r, l), nil
}

// wire keeps a session error and turns a platform failure into one.
func (f *machinesFacet) wire(err error) error {
	var se *session.Error
	if errors.As(err, &se) {
		return err
	}
	var fe *rk.FailureError
	if errors.As(err, &fe) {
		x := fe.Failure
		if x.Reason == "" {
			return &session.Error{Code: status.Code(x.Code), Message: x.Message}
		}
		return f.t.Detailed(status.Code(x.Code), sval.Detail{Reason: x.Reason, Message: x.Message, Fix: x.Fix, Retryable: x.Retryable})
	}
	return err
}

// ExecTimeout bounds exec.
const ExecTimeout = 2 * time.Minute

func (f *machinesFacet) exec(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("ExecRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], rk.LevelManage)
	if err != nil {
		return nil, err
	}
	var cmd []string
	for _, x := range sval.List(m, "command") {
		s, _ := x.(string)
		cmd = append(cmd, s)
	}
	if len(cmd) == 0 || cmd[0] == "" {
		return nil, f.t.Invalid([]string{"command"}, "exec needs a command")
	}
	c, err := clientOf(f.d, r)
	if err != nil {
		return nil, f.wire(err)
	}
	ctx, cancel := context.WithTimeout(ctx, ExecTimeout)
	defer cancel()
	var stdout, stderr []byte
	code, err := c.Exec(ctx, machine.Target{ID: r.ExternalID}, cmd, nil, func(fd int, b []byte) {
		w := &stdout
		if fd == 2 {
			w = &stderr
		}
		if len(*w) < 1<<20 {
			*w = append(*w, b...)
		}
	})
	if err != nil {
		return nil, err
	}
	if stdout == nil {
		stdout = []byte{}
	}
	if stderr == nil {
		stderr = []byte{}
	}
	return f.t.Struct("ExecResult", map[string]any{"exit": int64(code), "stdout": stdout, "stderr": stderr,
		"stdoutText": sval.Text(stdout), "stderrText": sval.Text(stderr)})
}

func (f *machinesFacet) logs(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("LogsRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], rk.LevelUse)
	if err != nil {
		return nil, err
	}
	c, err := clientOf(f.d, r)
	if err != nil {
		return nil, f.wire(err)
	}
	t := machine.Target{ID: r.ExternalID}
	follow, _ := m["follow"].(bool)
	var seq uint64
	var sendErr error
	err = c.Logs(ctx, t, int(sval.Uint(m, "tail")), follow, func(line string) {
		if sendErr != nil {
			return
		}
		seq++
		sendErr = call.Send(ctx, f.t.MustStruct("LogItem", map[string]any{"seq": seq, "at": time.Now().UTC(), "level": f.t.Enum("LogLevel.info"), "text": line}))
	})
	if sendErr != nil {
		return nil, sendErr
	}
	if err != nil && ctx.Err() == nil {
		return nil, err
	}
	return nil, nil
}

// connect relays a byte stream to one of the machine's endpoints,
// dialed by the nest of its provisioner (Network.dial).
func (f *machinesFacet) connect(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("ConnectRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], rk.LevelUse)
	if err != nil {
		return nil, err
	}
	want := sval.String(m, "endpoint")
	var ep *machine.Endpoint
	for i, e := range r.Endpoints {
		if e.Name == want || strconv.FormatUint(e.Port, 10) == want {
			ep = &r.Endpoints[i]
			break
		}
	}
	if ep == nil && r.Address != "" {
		if port, err := strconv.ParseUint(want, 10, 16); err == nil && port > 0 {
			ep = &machine.Endpoint{Name: want, Address: r.Address, Port: port, Protocol: "tcp"}
		}
	}
	if ep == nil {
		return nil, f.t.NotFound("endpoint", r.Name+" "+want)
	}
	if ep.Protocol != "" && ep.Protocol != "tcp" {
		return nil, f.t.Invalid([]string{"endpoint"}, "only TCP endpoints are connected")
	}
	node := provisioners.NodeOf(r.Provisioner)
	if node == nil {
		return nil, f.precondition(status.Unavailable, "machine.no_node", r.Provisioner+" is not a nest's, so nothing dials its machines", "")
	}
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	hostFacet := hosts.NodeID(*node)
	ht := sval.New(conform.Facet(interfaces.Host, hostFacet))
	cc, err := n.Open(ctx, hostFacet, "Network.dial", ht.MustStruct("EndpointDial", map[string]any{"address": ep.Address, "port": ep.Port,
		"data": value.Token(1)}), bulk.CallOptions())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if tok, ok := m["data"].(value.Token); ok {
		go func() {
			w := cc.Writer(ctx, 1)
			r := call.Reader(uint64(tok))
			buf := make([]byte, 32<<10)
			for {
				k, err := r.ReadContext(ctx, buf)
				if k > 0 {
					if _, werr := w.Write(buf[:k]); werr != nil {
						cancel()
						return
					}
				}
				if err != nil {
					_ = w.Close()
					return
				}
			}
		}()
	}
	out := call.Writer(ctx, 0)
	src := cc.Reader(0)
	buf := make([]byte, 32<<10)
	for {
		k, rerr := src.ReadContext(ctx, buf)
		if k > 0 {
			if _, err := out.Write(buf[:k]); err != nil {
				return nil, err
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			if werr := cc.Wait(ctx); werr != nil {
				return nil, werr
			}
			return nil, rerr
		}
	}
	if err := cc.Wait(ctx); err != nil {
		return nil, err
	}
	return nil, out.Close()
}
