package services

import (
	"context"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.services"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build, Jobs: Jobs}

type servicesFacet struct {
	d facet.Deps
	t *sval.Types
	s Store
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &servicesFacet{d: d, t: sval.New(conform.Facet(interfaces.Services, Name)), s: Store{P: d.State}}
	return conform.Bind(interfaces.Services, Name, map[string]session.Handler{
		"Services.list":      session.HandlerFunc(f.list),
		"Services.get":       session.HandlerFunc(f.get),
		"Services.service":   session.HandlerFunc(f.get),
		"Services.create":    session.HandlerFunc(f.create),
		"Services.update":    session.HandlerFunc(f.update),
		"Services.put":       session.HandlerFunc(f.put),
		"Services.revision":  session.HandlerFunc(f.revision),
		"Services.revisions": session.HandlerFunc(f.revisions),
		"Services.remove":    session.HandlerFunc(f.remove),
		"Services.hosts":     session.HandlerFunc(f.hosts),
		"Deploys.deploy":     session.HandlerFunc(f.deploy),
		"Deploys.rollback":   session.HandlerFunc(f.rollback),
		"Deploys.start":      f.act(Start),
		"Deploys.stop":       f.act(Stop),
		"Deploys.restart":    f.act(Restart),
		"Deploys.status":     session.HandlerFunc(f.status),
		"Deploys.logs":       session.HandlerFunc(f.logs),
		"Deploys.terminal":   session.HandlerFunc(f.terminal),
		"Volumes.list":       session.HandlerFunc(f.volumeList),
		"Volumes.get":        session.HandlerFunc(f.volumeGet),
		"Volumes.create":     session.HandlerFunc(f.volumeCreate),
		"Volumes.update":     session.HandlerFunc(f.volumeUpdate),
		"Volumes.remove":     session.HandlerFunc(f.volumeRemove),
		"Volumes.prune":      session.HandlerFunc(f.volumePrune),
	})
}

// facetLevel is what the caller's groups give on rookery.services.
func (f *servicesFacet) facetLevel(c rk.Actor) rk.Level {
	if c.Local {
		return rk.LevelManage
	}
	return hubctl.RoleLevel(c.Groups, Name)
}

// hostLevel is the caller's level on a host, counted only from use up:
// everyone who reaches a facet may view a host.
func (f *servicesFacet) hostLevel(ctx context.Context, c rk.Actor, host [16]byte) rk.Level {
	if l := f.d.HostLevel(ctx, host, c); l >= rk.LevelUse {
		return l
	}
	return rk.LevelNone
}

// level is a caller's level on a service: what the caller's groups give
// on rookery.services, the grants on service://<id>, and what the caller
// holds on its host.
func (f *servicesFacet) level(ctx context.Context, c rk.Actor, r Service) rk.Level {
	l := f.facetLevel(c)
	if g, err := f.d.AccessLevel(ctx, c, URI(r.ID)); err == nil && g > l {
		l = g
	}
	return max(l, f.hostLevel(ctx, c, r.Host))
}

func (f *servicesFacet) denied(uri, name string, need rk.Level) error {
	return f.t.Error(status.PermissionDenied, "this needs "+need.String()+" on "+name, "denied", "Denied",
		map[string]any{"resource": uri, "need": f.t.Enum("Level." + need.String())})
}

func (f *servicesFacet) precondition(code status.Code, reason, msg, fix string) error {
	fields := map[string]any{"reason": reason, "message": msg}
	if fix != "" {
		fields["fix"] = fix
	}
	return f.t.Error(code, msg, "precondition", "Precondition", fields)
}

// wire keeps a session error and turns a platform failure into one.
func (f *servicesFacet) wire(err error) error {
	var se *session.Error
	if err == nil || errors.As(err, &se) {
		return err
	}
	var fe *rk.FailureError
	if errors.As(err, &fe) {
		if fe.Failure.Code == 9 || fe.Failure.Code == 14 {
			return f.precondition(status.Code(fe.Failure.Code), fe.Failure.Reason, fe.Failure.Message, "")
		}
		return &session.Error{Code: status.Code(fe.Failure.Code), Message: fe.Failure.Message}
	}
	if errors.Is(err, rk.ErrConflict) {
		return &session.Error{Code: status.Aborted, Message: strings.TrimPrefix(err.Error(), rk.ErrConflict.Error()+": ")}
	}
	return err
}

// lookup reads a service id and holds the caller to a level on it. A
// service the caller may not view is not found.
func (f *servicesFacet) lookup(ctx context.Context, call *session.ServerCall, v any, need rk.Level) (Service, rk.Level, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return Service{}, 0, f.t.Invalid([]string{"id"}, "a service id is a UUID")
	}
	r, err := f.s.Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return r, 0, f.t.NotFound("service", hex.EncodeToString(id[:]))
	}
	if err != nil {
		return r, 0, err
	}
	l := f.level(ctx, f.d.Caller(ctx, call), r)
	if l < rk.LevelView {
		return r, l, f.t.NotFound("service", hex.EncodeToString(id[:]))
	}
	if l < need {
		return r, l, f.denied(URI(r.ID), r.Name, need)
	}
	return r, l, nil
}

// hostOf finds a service's host.
func (f *servicesFacet) hostOf(ctx context.Context, id [16]byte) (rk.Host, error) {
	h, err := f.d.State.Hosts().Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return h, f.t.NotFound("host", hex.EncodeToString(id[:]))
	}
	return h, err
}

func (f *servicesFacet) info(r Service, l rk.Level) value.Struct {
	m := map[string]any{"id": value.UUID(r.ID), "name": r.Name, "host": value.UUID(r.Host), "revision": r.Revision,
		"state": f.t.Enum("ServiceState." + knownState(r.State)), "image": r.Image, "createdAt": r.CreatedAt, "updatedAt": r.UpdatedAt,
		"level": f.t.Enum("Level." + l.String())}
	if r.Deployed != nil {
		dm := map[string]any{"revision": r.Deployed.Revision, "at": r.Deployed.At, "ok": r.Deployed.OK}
		if r.Deployed.Job != ([16]byte{}) {
			dm["job"] = value.UUID(r.Deployed.Job)
		}
		m["deployed"] = f.t.MustStruct("Deployed", dm)
	}
	if r.Problem != nil {
		m["problem"] = f.failure(*r.Problem)
	}
	return f.t.MustStruct("Service", m)
}

func (f *servicesFacet) failure(p Failure) value.Struct {
	return f.t.MustStruct("Failure", map[string]any{"status": p.Status, "message": p.Message})
}

func knownState(s string) string {
	switch s {
	case StateDraft, StateDeploying, StateRunning, StateStopped, StateDegraded, StateFailed:
		return s
	}
	return StateUnknown
}

func (f *servicesFacet) list(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	q, err := f.t.Fields("ServiceQuery", in)
	if err != nil {
		return nil, err
	}
	all, err := f.s.List(ctx)
	if err != nil {
		return nil, err
	}
	limit := int(sval.Uint(q, "limit"))
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	after, _ := q["after"].([]byte)
	host, byHost := q["host"].(value.UUID)
	text := strings.ToLower(sval.String(q, "text"))
	c := f.d.Caller(ctx, call)
	out := []any{}
	page := map[string]any{}
	last := ""
	for _, r := range all {
		k := pageKey(r)
		if len(after) > 0 && k <= string(after) {
			continue
		}
		if byHost && [16]byte(host) != r.Host {
			continue
		}
		if text != "" && !strings.Contains(strings.ToLower(r.Name), text) {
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
		out = append(out, f.info(r, l))
		last = k
	}
	page["services"] = out
	return f.t.Struct("ServicePage", page)
}

func (f *servicesFacet) get(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, l, err := f.lookup(ctx, call, in, rk.LevelView)
	if err != nil {
		return nil, err
	}
	return f.info(r, l), nil
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// nameFree checks a name is not another service's on the host.
func (f *servicesFacet) nameFree(ctx context.Context, host [16]byte, name string, self [16]byte) error {
	all, err := f.s.List(ctx)
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.Host == host && r.Name == name && r.ID != self {
			return &session.Error{Code: status.AlreadyExists, Message: "the host has a service named " + name}
		}
	}
	return nil
}

// specIn reads and checks a spec.
func (f *servicesFacet) specIn(v any) (Spec, error) {
	s, err := SpecIn(f.t, v)
	if err != nil {
		return s, f.t.Invalid([]string{"spec"}, err.Error())
	}
	if probs := Check(s); len(probs) > 0 {
		return s, f.t.Invalid(append([]string{"spec"}, probs[0].Path...), probs[0].Message)
	}
	return s, nil
}

func (f *servicesFacet) create(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("CreateService", in)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(sval.String(m, "name"))
	if !nameRe.MatchString(name) {
		return nil, f.t.Invalid([]string{"name"}, "a service's name is 1 to 63 lowercase letters, digits and -, starting with a letter or digit")
	}
	hid, ok := m["host"].(value.UUID)
	if !ok {
		return nil, f.t.Invalid([]string{"host"}, "a host id is a UUID")
	}
	h, err := f.hostOf(ctx, hid)
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	if max(f.facetLevel(c), f.hostLevel(ctx, c, h.ID)) < rk.LevelManage {
		return nil, f.denied("host://"+hex.EncodeToString(h.ID[:]), h.Name, rk.LevelManage)
	}
	spec, err := f.specIn(m["spec"])
	if err != nil {
		return nil, err
	}
	if err := f.nameFree(ctx, h.ID, name, [16]byte{}); err != nil {
		return nil, err
	}
	r, _, err := f.s.Create(ctx, name, h.ID, spec, c.Principal)
	if err != nil {
		return nil, err
	}
	f.audit(ctx, c, "services.create", r, nil)
	return f.info(r, f.level(ctx, c, r)), nil
}

func (f *servicesFacet) update(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("ServiceUpdate", in)
	if err != nil {
		return nil, err
	}
	r, l, err := f.lookup(ctx, call, m["id"], rk.LevelManage)
	if err != nil {
		return nil, err
	}
	if n, ok := m["name"].(string); ok {
		n = strings.TrimSpace(n)
		if !nameRe.MatchString(n) {
			return nil, f.t.Invalid([]string{"name"}, "a service's name is 1 to 63 lowercase letters, digits and -, starting with a letter or digit")
		}
		if err := f.nameFree(ctx, r.Host, n, r.ID); err != nil {
			return nil, err
		}
		r, err = f.s.Update(ctx, r.ID, func(x *Service) error {
			x.Name, x.UpdatedAt = n, time.Now().UTC().Truncate(time.Millisecond)
			return nil
		})
		if err != nil {
			return nil, f.wire(err)
		}
		f.audit(ctx, f.d.Caller(ctx, call), "services.rename", r, nil)
	}
	return f.info(r, l), nil
}

func (f *servicesFacet) put(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("PutSpec", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], rk.LevelManage)
	if err != nil {
		return nil, err
	}
	spec, err := f.specIn(m["spec"])
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	rev, err := f.s.Put(ctx, r.ID, sval.Uint(m, "base"), spec, c.Principal, sval.String(m, "note"))
	if err != nil {
		return nil, f.wire(err)
	}
	f.audit(ctx, c, "services.put", r, rk.Values{"revision": int64(rev.Revision)})
	return f.revisionOut(r.ID, rev)
}

func (f *servicesFacet) revisionOut(id [16]byte, rev Revision) (any, error) {
	spec, err := rev.Spec.Value(f.t)
	if err != nil {
		return nil, err
	}
	by := rev.By
	if by == "" {
		by = rk.System.Principal
	}
	m := map[string]any{"service": value.UUID(id), "revision": rev.Revision, "spec": spec, "at": rev.At, "by": by}
	if rev.Note != "" {
		m["note"] = rev.Note
	}
	return f.t.Struct("Revision", m)
}

func (f *servicesFacet) revision(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("RevisionAt", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], rk.LevelView)
	if err != nil {
		return nil, err
	}
	rev, err := f.s.Revision(ctx, r.ID, sval.Uint(m, "revision"))
	if errors.Is(err, rk.ErrNotFound) {
		return nil, f.t.NotFound("revision", r.Name+" "+itoa(sval.Uint(m, "revision")))
	}
	if err != nil {
		return nil, err
	}
	return f.revisionOut(r.ID, rev)
}

func (f *servicesFacet) revisions(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("RevisionQuery", in)
	if err != nil {
		return nil, err
	}
	r, _, err := f.lookup(ctx, call, m["id"], rk.LevelView)
	if err != nil {
		return nil, err
	}
	revs, err := f.s.Revisions(ctx, r.ID, sval.Uint(m, "before"), int(sval.Uint(m, "limit")))
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, rev := range revs {
		v, err := f.revisionOut(r.ID, rev)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func itoa(u uint64) string {
	if u == 0 {
		return "0"
	}
	var b []byte
	for u > 0 {
		b = append([]byte{byte('0' + u%10)}, b...)
		u /= 10
	}
	return string(b)
}

// audit records a change.
func (f *servicesFacet) audit(ctx context.Context, c rk.Actor, action string, r Service, details rk.Values) {
	if details == nil {
		details = rk.Values{}
	}
	details["name"] = r.Name
	_, _ = f.d.State.Audit().Record(ctx, rk.AuditEntry{Actor: c.Principal, Action: action, Subject: URI(r.ID), Details: details})
}

// hosts are the hosts whose profile holds docker/engine that the caller
// manages, from Rookery's records, so an offline host is there too.
func (f *servicesFacet) hosts(ctx context.Context, call *session.ServerCall) (any, error) {
	c := f.d.Caller(ctx, call)
	ps := profiles.Store{P: f.d.State}
	out := []any{}
	q := rk.HostQuery{Limit: 1000}
	for {
		page, err := f.d.State.Hosts().List(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, h := range page.Hosts {
			l := max(f.facetLevel(c), f.hostLevel(ctx, c, h.ID))
			if l < rk.LevelManage {
				continue
			}
			rec, err := ps.Current(ctx, h)
			if err != nil || !slices.Contains(rec.Profile.FeatureIDs(), DockerFeature) {
				continue
			}
			out = append(out, f.t.MustStruct("ServiceHost", map[string]any{"host": value.UUID(h.ID), "name": h.Name, "level": f.t.Enum("Level." + l.String())}))
		}
		if page.Next == "" {
			return out, nil
		}
		q.After = page.Next
	}
}
