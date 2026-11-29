// Package resources is the facet rookery.resources (interface
// rookery.resources@1): what provisioners made, such as the machines of
// hosts. Rookery keeps the records (provisioners.Store) and runs the work
// as jobs (jobs.go); the provisioner, on its node, does it. A machine for
// a host is made, gets the node's own rookery binary and a one-time
// invite through the engine, joins the mesh with rookery host join, and
// is applied with its profile: no SSH anywhere.
package resources

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provisioners"
)

// Name is the facet's name.
const Name = "rookery.resources"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build, Jobs: Jobs}

type resourcesFacet struct {
	d facet.Deps
	t *sval.Types
	s provisioners.Store
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &resourcesFacet{d: d, t: sval.New(conform.Facet(interfaces.Resources, Name)), s: provisioners.Store{P: d.Platform}}
	return conform.Bind(interfaces.Resources, Name, map[string]session.Handler{
		"Resources.list":     session.HandlerFunc(f.list),
		"Resources.get":      session.HandlerFunc(f.get),
		"Resources.plan":     session.HandlerFunc(f.plan),
		"Resources.create":   session.HandlerFunc(f.create),
		"Resources.change":   session.HandlerFunc(f.change),
		"Resources.destroy":  session.HandlerFunc(f.destroy),
		"Resources.setPower": session.HandlerFunc(f.setPower),
		"Resources.refresh":  session.HandlerFunc(f.refresh),
		"Resources.actions":  session.HandlerFunc(f.actions),
		"Resources.act":      session.HandlerFunc(f.act),
		"Resources.logs":     session.HandlerFunc(f.logs),
		"Resources.connect":  session.HandlerFunc(f.connect),
	})
}

func (f *resourcesFacet) level(ctx context.Context, c api.Actor, r provisioners.Resource) api.Level {
	l := provisioners.Level(ctx, f.d, c, provisioners.ResourceURI(r.ID))
	if r.Host != nil {
		// Whoever manages the host manages its machine.
		if h := f.d.HostLevel(ctx, *r.Host, c); h >= api.LevelUse && h > l {
			l = h
		}
	}
	return l
}

func (f *resourcesFacet) info(r provisioners.Resource, level api.Level) value.Struct {
	secrets := []any{}
	for _, b := range r.Secrets {
		secrets = append(secrets, f.t.MustStruct("SecretBinding", map[string]any{"secret": b.Secret, "variable": b.Variable}))
	}
	m := map[string]any{"id": value.UUID(r.ID), "name": r.Name, "kind": r.Kind, "provisioner": value.UUID(r.Provisioner),
		"state": f.t.Enum("ResourceState." + orUnknown(r.State)), "endpoints": machine.EndpointsOut(f.t, r.Endpoints),
		"arguments": sval.ValuesOut(f.t, r.Arguments), "secrets": secrets, "createdAt": r.CreatedAt,
		"level": f.t.Enum("Level." + level.String())}
	if r.Host != nil {
		m["host"] = value.UUID(*r.Host)
	}
	if r.ExternalID != "" {
		m["externalId"] = r.ExternalID
	}
	if r.Address != "" {
		m["address"] = r.Address
	}
	if r.Spec != "" {
		m["spec"] = r.Spec
	}
	if r.CheckedAt != nil {
		m["checkedAt"] = *r.CheckedAt
	}
	if r.Problem != nil {
		m["problem"] = f.t.MustStruct("Failure", map[string]any{"status": r.Problem.Status, "message": r.Problem.Message})
	}
	return f.t.MustStruct("Resource", m)
}

func orUnknown(s string) string {
	switch s {
	case machine.StatePending, machine.StateRunning, machine.StateStopped, machine.StateFailed, machine.StateGone:
		return s
	}
	return machine.StateUnknown
}

func (f *resourcesFacet) list(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	q, err := f.t.Fields("ResourceQuery", in)
	if err != nil {
		return nil, err
	}
	all, err := f.s.Resources(ctx)
	if err != nil {
		return nil, err
	}
	limit := int(sval.Uint(q, "limit"))
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	after, _ := q["after"].([]byte)
	last := ""
	c := f.d.Caller(ctx, call)
	out := []any{}
	page := map[string]any{}
	for _, r := range all {
		k := pageKey(r)
		if len(after) > 0 && k <= string(after) {
			continue
		}
		if p, ok := q["provisioner"].(value.UUID); ok && [16]byte(p) != r.Provisioner {
			continue
		}
		if h, ok := q["host"].(value.UUID); ok && (r.Host == nil || [16]byte(h) != *r.Host) {
			continue
		}
		if k, ok := q["kind"].(string); ok && k != "" && k != r.Kind {
			continue
		}
		l := f.level(ctx, c, r)
		if l < api.LevelView {
			continue
		}
		if len(out) == limit {
			page["next"] = []byte(last)
			break
		}
		out = append(out, f.info(r, l))
		last = k
	}
	page["resources"] = out
	return f.t.Struct("ResourcePage", page)
}

func pageKey(r provisioners.Resource) string { return r.Name + "\x00" + hex.EncodeToString(r.ID[:]) }

// lookup reads a resource id and holds the caller to a level on it.
func (f *resourcesFacet) lookup(ctx context.Context, call *session.ServerCall, v any, need api.Level) (provisioners.Resource, api.Level, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return provisioners.Resource{}, 0, f.t.Invalid([]string{"id"}, "a resource id is a UUID")
	}
	r, err := f.s.GetResource(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return r, 0, f.t.NotFound("resource", hex.EncodeToString(id[:]))
	}
	if err != nil {
		return r, 0, err
	}
	l := f.level(ctx, f.d.Caller(ctx, call), r)
	if l < api.LevelView {
		return r, l, f.t.NotFound("resource", hex.EncodeToString(id[:]))
	}
	if l < need {
		return r, l, f.denied(provisioners.ResourceURI(r.ID), r.Name, need)
	}
	return r, l, nil
}

func (f *resourcesFacet) denied(uri, name string, need api.Level) error {
	return f.t.Error(status.PermissionDenied, "this needs "+need.String()+" on "+name, "denied", "Denied",
		map[string]any{"resource": uri, "need": f.t.Enum("Level." + need.String())})
}

func (f *resourcesFacet) precondition(code status.Code, reason, msg, fix string) error {
	fields := map[string]any{"reason": reason, "message": msg}
	if fix != "" {
		fields["fix"] = fix
	}
	return f.t.Error(code, msg, "precondition", "Precondition", fields)
}

func (f *resourcesFacet) get(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, l, err := f.lookup(ctx, call, in, api.LevelView)
	if err != nil {
		return nil, err
	}
	return f.info(r, l), nil
}

// request is a CreateResource read and checked against its provisioner.
type request struct {
	name      string
	kind      string
	prov      provisioners.Record
	args      api.Values
	spec      string
	secrets   []provisioners.Binding
	host      *newHost
	desc      machine.Description
	kindInfo  machine.Kind
	client    *machine.Client
	config    machine.Config
	callerLvl api.Level
}

type newHost struct {
	name     string
	typ      api.HostType
	features []provision.FeatureUse
	labels   map[string]string
}

func (f *resourcesFacet) read(ctx context.Context, call *session.ServerCall) (*request, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("CreateResource", in)
	if err != nil {
		return nil, err
	}
	r := &request{name: strings.TrimSpace(sval.String(m, "name")), kind: sval.String(m, "kind"), spec: sval.String(m, "spec")}
	if !validName(r.name) {
		return nil, f.t.Invalid([]string{"name"}, "a resource's name is 1 to 63 letters, digits and -, starting with a letter or digit")
	}
	pid, ok := m["provisioner"].(value.UUID)
	if !ok {
		return nil, f.t.Invalid([]string{"provisioner"}, "a provisioner id is a UUID")
	}
	if r.prov, err = f.s.Get(ctx, pid); errors.Is(err, api.ErrNotFound) {
		return nil, f.t.NotFound("provisioner", hex.EncodeToString(pid[:]))
	} else if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	r.callerLvl = provisioners.Level(ctx, f.d, c, provisioners.ProvisionerURI(r.prov.ID))
	if r.callerLvl < api.LevelView {
		return nil, f.t.NotFound("provisioner", hex.EncodeToString(pid[:]))
	}
	if r.args, err = sval.ValuesIn(f.t, m["arguments"]); err != nil {
		return nil, f.t.Invalid([]string{"arguments"}, err.Error())
	}
	for _, b := range sval.List(m, "secrets") {
		bm, _ := f.t.Fields("SecretBinding", b)
		r.secrets = append(r.secrets, provisioners.Binding{Secret: sval.String(bm, "secret"), Variable: sval.String(bm, "variable")})
	}
	if hv, ok := m["host"]; ok && hv != nil {
		hm, err := f.t.Fields("NewHost", hv)
		if err != nil {
			return nil, err
		}
		h := &newHost{name: strings.TrimSpace(sval.String(hm, "name")), typ: api.HostType(f.t.EnumName(hm["type"])), labels: sval.StringMap(hm["labels"])}
		if h.name == "" {
			h.name = r.name
		}
		if !validName(h.name) {
			return nil, f.t.Invalid([]string{"host", "name"}, "a host's name is 1 to 63 letters, digits and -, starting with a letter or digit")
		}
		switch h.typ {
		case api.HostManaged, api.HostNode, api.HostWorkstation:
		default:
			return nil, f.t.Invalid([]string{"host", "type"}, "a host is managed, node or workstation")
		}
		for _, v := range sval.List(hm, "features") {
			if s, _ := v.(string); s != "" {
				h.features = append(h.features, provision.FeatureUse{Feature: s})
			}
		}
		r.host = h
	}
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	if n.Session() == nil || n.Session().PeerFacet(r.prov.Facet) == nil {
		return nil, f.precondition(status.Unavailable, "provisioner.unreachable", r.prov.Name+" is not at the hub: its node is offline or no longer offers it", "")
	}
	r.client = machine.NewClient(n, r.prov.Facet)
	if r.desc, err = r.client.Describe(ctx); err != nil {
		return nil, err
	}
	k, ok := r.desc.Kind(r.kind)
	if !ok {
		return nil, f.t.Invalid([]string{"kind"}, r.prov.Name+" makes no "+r.kind)
	}
	r.kindInfo = k
	if r.host != nil && r.kind != machine.KindMachine {
		return nil, f.t.Invalid([]string{"host"}, "only a machine becomes a host")
	}
	if r.config, err = f.s.Config(ctx, r.prov); err != nil {
		return nil, err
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

func (f *resourcesFacet) planOf(ctx context.Context, r *request) (machine.Plan, error) {
	return r.client.Plan(ctx, machine.PlanRequest{Config: r.config, Kind: r.kind, Name: r.name, Arguments: r.args, Spec: r.spec})
}

func (f *resourcesFacet) plan(ctx context.Context, call *session.ServerCall) (any, error) {
	r, err := f.read(ctx, call)
	if err != nil {
		return nil, err
	}
	p, err := f.planOf(ctx, r)
	if err != nil {
		return nil, err
	}
	if r.host != nil {
		p.Steps = append(p.Steps, machine.PlanStep{Action: "create", What: "host " + r.host.name, Detail: "joins the mesh and is applied as a " + string(r.host.typ)})
	}
	return machine.PlanOut(f.t, p), nil
}

func (f *resourcesFacet) create(ctx context.Context, call *session.ServerCall) (any, error) {
	r, err := f.read(ctx, call)
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	if r.callerLvl < api.LevelUse {
		return nil, f.denied(provisioners.ProvisionerURI(r.prov.ID), r.prov.Name, api.LevelUse)
	}
	all, err := f.s.Resources(ctx)
	if err != nil {
		return nil, err
	}
	for _, x := range all {
		if x.Provisioner == r.prov.ID && strings.EqualFold(x.Name, r.name) {
			return nil, &session.Error{Code: status.AlreadyExists, Message: r.prov.Name + " has a resource named " + r.name}
		}
	}
	p, err := f.planOf(ctx, r)
	if err != nil {
		return nil, err
	}
	if !p.Ready {
		if len(p.Problems) > 0 {
			return nil, f.t.Invalid(p.Problems[0].Path, p.Problems[0].Message)
		}
		return nil, f.t.Invalid(nil, r.prov.Name+" cannot make "+r.name+" as asked")
	}
	args, _ := machine.Arguments(r.kindInfo, r.args)
	res := provisioners.Resource{ID: provisioners.NewID(), Name: r.name, Kind: r.kind, Provisioner: r.prov.ID, State: machine.StatePending,
		Arguments: args, Spec: r.spec, Secrets: r.secrets, CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
	var host *api.Host
	if r.host != nil {
		if !r.kindInfo.Has(machine.CapBootstrap) {
			return nil, f.precondition(status.FailedPrecondition, "resource.no_bootstrap",
				r.prov.Name+" cannot put rookery into its machines; make the machine and join it with a seed (rookery machine seed)", "")
		}
		if f.d.Mesh == nil || f.d.Mesh() == nil {
			return nil, f.precondition(status.FailedPrecondition, "hosts.no_mesh", "this server has no mesh for the machine to join", "")
		}
		if _, err := f.d.Platform.Hosts().GetByName(ctx, r.host.name); err == nil {
			return nil, &session.Error{Code: status.AlreadyExists, Message: "a host named " + r.host.name + " exists"}
		}
		draft := provision.Profile{Type: string(r.host.typ), Features: r.host.features}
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
		x, err := f.d.Platform.Hosts().Create(ctx, api.Host{Name: r.host.name, Type: r.host.typ, Labels: labels})
		if errors.Is(err, api.ErrExists) {
			return nil, &session.Error{Code: status.AlreadyExists, Message: "a host named " + r.host.name + " exists"}
		}
		if err != nil {
			return nil, err
		}
		if len(r.host.features) > 0 {
			if _, err := (profiles.Store{P: f.d.Platform}).Put(ctx, x, 0, draft, c.Principal); err != nil {
				_ = f.d.Platform.Hosts().Remove(ctx, x.ID)
				return nil, err
			}
		}
		host = &x
		id := x.ID
		res.Host = &id
	}
	// The record is there before any worker can start the job.
	err = f.s.PutResource(ctx, res)
	var j api.Job
	if err == nil {
		j, err = f.d.Platform.Jobs().Enqueue(ctx, api.NewJob{Kind: CreateKind, Subject: provisioners.ResourceURI(res.ID), CreatedBy: c.Principal,
			MaxAttempts: 1, Params: api.Values{"resource": hex.EncodeToString(res.ID[:])}})
	}
	if err != nil {
		_ = f.s.DeleteResource(ctx, res.ID)
		if host != nil {
			_ = hosts.Forget(ctx, f.d, host.ID, c.Principal)
		}
		return nil, err
	}
	if !c.Local && strings.HasPrefix(c.Principal, "user:") {
		_ = f.d.Platform.Access().SetOwner(ctx, provisioners.ResourceURI(res.ID), c.Principal)
		if host != nil {
			_ = f.d.Platform.Access().SetOwner(ctx, hosts.Resource(host.ID), c.Principal)
		}
	}
	out := map[string]any{"resource": value.UUID(res.ID), "job": f.jobRef(j)}
	if host != nil {
		out["host"] = value.UUID(host.ID)
	}
	return f.t.Struct("Created", out)
}

func (f *resourcesFacet) jobRef(j api.Job) value.Struct {
	m := map[string]any{"id": value.UUID(j.ID), "kind": j.Kind}
	if j.Subject != "" {
		m["subject"] = j.Subject
	}
	return f.t.MustStruct("JobRef", m)
}

func (f *resourcesFacet) change(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("ChangeResource", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	msg := r.Name + "'s provisioner cannot change it in place; destroy it and make it anew"
	return nil, f.precondition(status.FailedPrecondition, "resource.no_change", msg, "")
}

// busy is the job working on a resource, if one is.
func busy(ctx context.Context, d facet.Deps, id [16]byte) (api.Job, bool) {
	page, err := d.Platform.Jobs().List(ctx, api.JobQuery{Subject: provisioners.ResourceURI(id), States: []api.JobState{api.JobQueued, api.JobRunning}, Limit: 1})
	if err != nil || len(page.Jobs) == 0 {
		return api.Job{}, false
	}
	return page.Jobs[0], true
}

// enqueue starts a job on a resource, unless one works on it.
func (f *resourcesFacet) enqueue(ctx context.Context, call *session.ServerCall, r provisioners.Resource, kind string, params api.Values) (value.Struct, error) {
	if j, ok := busy(ctx, f.d, r.ID); ok {
		return value.Struct{}, f.precondition(status.FailedPrecondition, "resource.busy", r.Name+" has a job running: "+j.Kind, "")
	}
	params["resource"] = hex.EncodeToString(r.ID[:])
	j, err := f.d.Platform.Jobs().Enqueue(ctx, api.NewJob{Kind: kind, Subject: provisioners.ResourceURI(r.ID), CreatedBy: f.d.Caller(ctx, call).Principal,
		MaxAttempts: 1, Params: params})
	if err != nil {
		return value.Struct{}, err
	}
	return f.jobRef(j), nil
}

func (f *resourcesFacet) destroy(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, in, api.LevelManage)
	if err != nil {
		return nil, err
	}
	return f.enqueue(ctx, call, r, DestroyKind, api.Values{})
}

func (f *resourcesFacet) setPower(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("SetPower", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	return f.power(ctx, call, r, f.t.EnumName(m["state"]) == "running")
}

func (f *resourcesFacet) power(ctx context.Context, call *session.ServerCall, r provisioners.Resource, running bool) (value.Struct, error) {
	if k, ok := f.kind(ctx, r); ok && !k.Has(machine.CapPower) {
		return value.Struct{}, f.precondition(status.FailedPrecondition, "resource.no_power", r.Name+" cannot be started or stopped", "")
	}
	return f.enqueue(ctx, call, r, PowerKind, api.Values{"running": running})
}

// kind is what the resource's provisioner says of its kind now.
func (f *resourcesFacet) kind(ctx context.Context, r provisioners.Resource) (machine.Kind, bool) {
	c, _, err := f.client(ctx, r)
	if err != nil {
		return machine.Kind{}, false
	}
	d, err := c.Describe(ctx)
	if err != nil {
		return machine.Kind{}, false
	}
	return d.Kind(r.Kind)
}

// client is the resource's provisioner with its config.
func (f *resourcesFacet) client(ctx context.Context, r provisioners.Resource) (*machine.Client, provisioners.Record, error) {
	return clientOf(ctx, f.d, r)
}

func clientOf(ctx context.Context, d facet.Deps, r provisioners.Resource) (*machine.Client, provisioners.Record, error) {
	s := provisioners.Store{P: d.Platform}
	p, err := s.Get(ctx, r.Provisioner)
	if err != nil {
		return nil, p, err
	}
	n, err := d.HubNode()
	if err != nil {
		return nil, p, err
	}
	if n.Session() == nil || n.Session().PeerFacet(p.Facet) == nil {
		return nil, p, api.Fail(14, "provisioner.unreachable", p.Name+" is not at the hub: its node is offline or no longer offers it")
	}
	return machine.NewClient(n, p.Facet), p, nil
}

func target(ctx context.Context, d facet.Deps, r provisioners.Resource, p provisioners.Record) (machine.Target, error) {
	cfg, err := provisioners.Store{P: d.Platform}.Config(ctx, p)
	return machine.Target{Config: cfg, Kind: r.Kind, ID: r.ExternalID}, err
}

// Refresh asks the provisioner what a resource is doing and stores it.
func Refresh(ctx context.Context, d facet.Deps, r provisioners.Resource) (provisioners.Resource, error) {
	if r.ExternalID == "" {
		return r, nil
	}
	c, p, err := clientOf(ctx, d, r)
	if err != nil {
		return r, err
	}
	t, err := target(ctx, d, r, p)
	if err != nil {
		return r, err
	}
	st, err := c.Status(ctx, t)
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
	return r, provisioners.Store{P: d.Platform}.PutResource(ctx, r)
}

func (f *resourcesFacet) refresh(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, l, err := f.lookup(ctx, call, in, api.LevelView)
	if err != nil {
		return nil, err
	}
	r, err = Refresh(ctx, f.d, r)
	if err != nil {
		return nil, f.wire(err)
	}
	return f.info(r, l), nil
}

// wire keeps a session error and turns a platform failure into one.
func (f *resourcesFacet) wire(err error) error {
	var se *session.Error
	if errors.As(err, &se) {
		return err
	}
	var fe *api.FailureError
	if errors.As(err, &fe) {
		if fe.Failure.Code == 9 || fe.Failure.Code == 14 {
			return f.precondition(status.Code(fe.Failure.Code), fe.Failure.Reason, fe.Failure.Message, "")
		}
		return &session.Error{Code: status.Code(fe.Failure.Code), Message: fe.Failure.Message}
	}
	return err
}

func (f *resourcesFacet) actionList(ctx context.Context, r provisioners.Resource) []any {
	k, known := f.kind(ctx, r)
	working := ""
	if j, ok := busy(ctx, f.d, r.ID); ok {
		working = r.Name + " has a job running: " + j.Kind
	}
	act := func(name, label, desc, level string, changes bool, confirm string, args []provision.Argument, why string) value.Struct {
		m := map[string]any{"name": name, "label": label, "description": desc, "arguments": []any{}, "level": f.t.Enum("Level." + level),
			"changes": changes}
		for _, a := range args {
			m["arguments"] = append(m["arguments"].([]any), machine.ArgumentOut(f.t, a))
		}
		if confirm != "" {
			m["confirm"] = confirm
		}
		if why == "" && changes {
			why = working
		}
		if why == "" && !known {
			why = r.Name + "'s provisioner does not answer"
		}
		if why != "" {
			m["unavailable"] = f.t.MustStruct("Precondition", map[string]any{"reason": "resource.unavailable", "message": why})
		}
		return f.t.MustStruct("ActionInfo", m)
	}
	var out []any
	if !known || k.Has(machine.CapPower) {
		out = append(out,
			act("start", "Start", "Starts it.", "use", true, "", nil, map[bool]string{true: r.Name + " runs"}[r.State == machine.StateRunning]),
			act("stop", "Stop", "Stops it.", "use", true, "", nil, map[bool]string{true: r.Name + " is stopped"}[r.State == machine.StateStopped]))
	}
	if !known || k.Has(machine.CapExec) {
		out = append(out, act("exec", "Run a command", "Runs a command in it as root, through the engine, and answers its output.", "manage", false, "",
			[]provision.Argument{{Name: "command", Label: "Command", Kind: "text", Required: true, Description: "A shell command line, run with sh -c."}}, ""))
	}
	out = append(out, act("refresh", "Refresh", "Asks the provisioner what it is doing now.", "view", false, "", nil, ""),
		act("destroy", "Destroy", "Destroys it and forgets it, with its host.", "manage", true, "Destroy "+r.Name+"? What it holds is lost.", nil, ""))
	return out
}

func (f *resourcesFacet) actions(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, in, api.LevelView)
	if err != nil {
		return nil, err
	}
	return f.actionList(ctx, r), nil
}

// ExecTimeout bounds an exec action.
const ExecTimeout = 2 * time.Minute

func (f *resourcesFacet) act(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("ActRequest", in)
	if err != nil {
		return nil, err
	}
	args, err := sval.ValuesIn(f.t, m["arguments"])
	if err != nil {
		return nil, f.t.Invalid([]string{"arguments"}, err.Error())
	}
	action := sval.String(m, "action")
	need := map[string]api.Level{"start": api.LevelUse, "stop": api.LevelUse, "exec": api.LevelManage, "refresh": api.LevelView,
		"destroy": api.LevelManage}
	lvl, ok := need[action]
	if !ok {
		if _, _, err := f.lookup(ctx, call, m["id"], api.LevelView); err != nil {
			return nil, err
		}
		return nil, f.t.NotFound("action", action)
	}
	r, l, err := f.lookup(ctx, call, m["id"], lvl)
	if err != nil {
		return nil, err
	}
	job := func(j value.Struct, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		return f.t.Union("ActionResult", "job", j)
	}
	switch action {
	case "start", "stop":
		return job(f.power(ctx, call, r, action == "start"))
	case "destroy":
		return job(f.enqueue(ctx, call, r, DestroyKind, api.Values{}))
	case "refresh":
		r, err := Refresh(ctx, f.d, r)
		if err != nil {
			return nil, f.wire(err)
		}
		_ = l
		return f.t.Union("ActionResult", "value", sval.ValueOut(f.t, map[string]any{"state": r.State, "address": r.Address}))
	}
	cmd := machine.Text(args, "command")
	if strings.TrimSpace(cmd) == "" {
		return nil, f.t.Invalid([]string{"arguments", "command"}, "exec needs a command")
	}
	c, p, err := f.client(ctx, r)
	if err != nil {
		return nil, f.wire(err)
	}
	t, err := target(ctx, f.d, r, p)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, ExecTimeout)
	defer cancel()
	var stdout, stderr strings.Builder
	code, err := c.Exec(ctx, t, []string{"sh", "-c", cmd}, nil, func(fd int, b []byte) {
		w := &stdout
		if fd == 2 {
			w = &stderr
		}
		if w.Len() < 1<<20 {
			w.Write(b)
		}
	})
	if err != nil {
		return nil, err
	}
	return f.t.Union("ActionResult", "value", sval.ValueOut(f.t, map[string]any{"exit": int64(code), "stdout": stdout.String(), "stderr": stderr.String()}))
}

func (f *resourcesFacet) logs(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("LogsRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	c, p, err := f.client(ctx, r)
	if err != nil {
		return nil, f.wire(err)
	}
	t, err := target(ctx, f.d, r, p)
	if err != nil {
		return nil, err
	}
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

// connect relays a byte stream to one of the resource's endpoints,
// dialed by the node of its provisioner (Network.dial).
func (f *resourcesFacet) connect(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("ConnectRequest", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], api.LevelUse)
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
	p, err := f.s.Get(ctx, r.Provisioner)
	if err != nil {
		return nil, err
	}
	if p.Node == nil {
		return nil, f.precondition(status.Unavailable, "resource.no_node", p.Name+" is not a node's, so nothing dials its resources", "")
	}
	n, err := f.d.HubNode()
	if err != nil {
		return nil, err
	}
	hostFacet := hosts.NodeID(*p.Node)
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
