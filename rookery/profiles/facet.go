package profiles

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.profiles"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

type profilesFacet struct {
	d facet.Deps
	s Store
	t *sval.Types
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &profilesFacet{d: d, s: Store{P: d.State}, t: sval.New(conform.Facet(interfaces.Profiles, Name))}
	return conform.Bind(interfaces.Profiles, Name, map[string]session.Handler{
		"Profiles.get":         session.HandlerFunc(f.get),
		"Profiles.getRevision": session.HandlerFunc(f.getRevision),
		"Profiles.put":         session.HandlerFunc(f.put),
		"Profiles.restore":     session.HandlerFunc(f.restore),
		"Profiles.check":       session.HandlerFunc(f.check),
		"Profiles.history":     session.HandlerFunc(f.history),
		"Profiles.catalogue":   session.HandlerFunc(f.catalogue),
	})
}

// host finds a host the caller may view.
func (f *profilesFacet) host(ctx context.Context, v any) (rk.Host, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return rk.Host{}, f.t.Invalid([]string{"host"}, "a host id is a UUID")
	}
	h, err := f.d.State.Hosts().Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return h, f.t.NotFound("host", hex.EncodeToString(id[:]))
	}
	return h, err
}

func (f *profilesFacet) get(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	h, err := f.host(ctx, in)
	if err != nil {
		return nil, err
	}
	r, err := f.s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	return f.profileOut(h, r)
}

func (f *profilesFacet) getRevision(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	at, err := f.t.Fields("ProfileAt", in)
	if err != nil {
		return nil, err
	}
	h, err := f.host(ctx, at["host"])
	if err != nil {
		return nil, err
	}
	r, err := f.s.Revision(ctx, h, sval.Uint(at, "revision"))
	if errors.Is(err, rk.ErrNotFound) {
		return nil, f.t.NotFound("profile revision", h.Name)
	}
	if err != nil {
		return nil, err
	}
	return f.profileOut(h, r)
}

func (f *profilesFacet) put(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	pp, err := f.t.Fields("PutProfile", in)
	if err != nil {
		return nil, err
	}
	h, err := f.host(ctx, pp["host"])
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	if f.d.HostLevel(ctx, h.ID, c) < rk.LevelManage {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "changing " + h.Name + "'s profile needs manage on it"}
	}
	p, err := f.draftIn(pp["profile"])
	if err != nil {
		return nil, err
	}
	cat, _, err := f.d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	// The secrets of the profile now stand are the ones it had, changed by what
	// this write gives; none of their values is stored with the profile.
	cur, err := f.s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	p, changes, err := provision.SplitSecrets(p, cur.Profile, cat)
	if err != nil {
		return nil, f.t.Invalid([]string{"profile", "features"}, err.Error())
	}
	if probs := provision.Check(p, cat); len(probs) > 0 {
		return nil, f.t.Invalid(append([]string{"profile"}, probs[0].Path...), probs[0].Message)
	}
	r, err := f.s.Put(ctx, h, sval.Uint(pp, "base"), p, c.Principal, changes...)
	if errors.Is(err, rk.ErrConflict) {
		return nil, &session.Error{Code: status.Aborted, Message: strings.TrimPrefix(err.Error(), rk.ErrConflict.Error()+": ")}
	}
	if err != nil {
		return nil, err
	}
	return f.profileOut(h, r)
}

func (f *profilesFacet) restore(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	at, err := f.t.Fields("ProfileAt", in)
	if err != nil {
		return nil, err
	}
	h, err := f.host(ctx, at["host"])
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	if f.d.HostLevel(ctx, h.ID, c) < rk.LevelManage {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "changing " + h.Name + "'s profile needs manage on it"}
	}
	r, err := f.s.Restore(ctx, h, sval.Uint(at, "revision"), c.Principal)
	if errors.Is(err, rk.ErrNotFound) {
		return nil, f.t.NotFound("profile revision", h.Name)
	}
	if errors.Is(err, rk.ErrConflict) {
		return nil, &session.Error{Code: status.Aborted, Message: strings.TrimPrefix(err.Error(), rk.ErrConflict.Error()+": ")}
	}
	if err != nil {
		return nil, err
	}
	return f.profileOut(h, r)
}

func (f *profilesFacet) check(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	cp, err := f.t.Fields("CheckProfile", in)
	if err != nil {
		return nil, err
	}
	if v, ok := cp["host"]; ok && v != nil {
		if _, err := f.host(ctx, v); err != nil {
			return nil, err
		}
	}
	p, err := f.draftIn(cp["profile"])
	if err != nil {
		return nil, err
	}
	cat, _, err := f.d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	// As a write would see it: a secret the host's profile already has counts
	// as given. Nothing is stored, and a value given here is not kept.
	var prev provision.Profile
	if v, ok := cp["host"]; ok && v != nil {
		h, err := f.host(ctx, v)
		if err != nil {
			return nil, err
		}
		cur, err := f.s.Current(ctx, h)
		if err != nil {
			return nil, err
		}
		prev = cur.Profile
	}
	if p, _, err = provision.SplitSecrets(p, prev, cat); err != nil {
		return nil, f.t.Invalid([]string{"profile", "features"}, err.Error())
	}
	out := []any{}
	for _, pr := range provision.Check(p, cat) {
		path := make([]any, len(pr.Path))
		for i, s := range pr.Path {
			path[i] = s
		}
		out = append(out, f.t.MustStruct("Problem", map[string]any{"path": path, "message": pr.Message, "code": pr.Code}))
	}
	return out, nil
}

func (f *profilesFacet) history(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	q, err := f.t.Fields("HistoryRequest", in)
	if err != nil {
		return nil, err
	}
	h, err := f.host(ctx, q["host"])
	if err != nil {
		return nil, err
	}
	rs, err := f.s.History(ctx, h, sval.Uint(q, "before"), int(sval.Uint(q, "limit")))
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, r := range rs {
		out = append(out, f.t.MustStruct("ProfileRevision", map[string]any{"revision": r.Revision, "at": r.At, "by": r.By}))
	}
	return out, nil
}

func (f *profilesFacet) catalogue(ctx context.Context, call *session.ServerCall) (any, error) {
	cat, _, err := f.d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	types := []any{}
	for _, ti := range cat.Types {
		types = append(types, f.t.MustStruct("TypeInfo", map[string]any{"type": f.t.Enum("HostType." + ti.Type), "label": ti.Label, "description": ti.Description}))
	}
	role, err := provision.RoleFacet().Encode()
	if err != nil {
		return nil, err
	}
	features := []any{}
	for _, ft := range cat.Features {
		fb, err := ft.Facet.Encode()
		if err != nil {
			return nil, err
		}
		ts := []any{}
		for _, x := range ft.Types {
			ts = append(ts, f.t.Enum("HostType."+x))
		}
		fi := map[string]any{"feature": ft.ID, "plugin": ft.Plugin, "label": ft.Label, "types": ts,
			"requires": strs(ft.Requires), "offers": strs(ft.Offers), "facet": fb}
		if ft.Description != "" {
			fi["description"] = ft.Description
		}
		if len(ft.Recommended) > 0 {
			rs := []any{}
			for _, x := range ft.Recommended {
				rs = append(rs, f.t.Enum("HostType."+x))
			}
			fi["recommended"] = rs
		}
		features = append(features, f.t.MustStruct("FeatureInfo", fi))
	}
	return f.t.Struct("Catalogue", map[string]any{"types": types, "role": role, "features": features})
}

func strs(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

// draftIn reads a ProfileDraft.
func (f *profilesFacet) draftIn(v any) (provision.Profile, error) {
	d, err := f.t.Fields("ProfileDraft", v)
	if err != nil {
		return provision.Profile{}, err
	}
	p := provision.Profile{Type: f.t.EnumName(d["type"]), Features: []provision.FeatureUse{}}
	if p.Settings, err = sval.ValuesIn(f.t, d["settings"]); err != nil {
		return p, f.t.Invalid([]string{"profile", "settings"}, err.Error())
	}
	for i, u := range sval.List(d, "features") {
		fu, err := f.t.Fields("FeatureUse", u)
		if err != nil {
			return p, err
		}
		cfg, err := sval.ValuesIn(f.t, fu["config"])
		if err != nil {
			return p, f.t.Invalid([]string{"profile", "features", itoa(i), "config"}, err.Error())
		}
		p.Features = append(p.Features, provision.FeatureUse{Feature: sval.String(fu, "feature"), Config: cfg})
	}
	return p, nil
}

func itoa(i int) string {
	const digits = "0123456789"
	if i < 10 {
		return digits[i : i+1]
	}
	return itoa(i/10) + digits[i%10:i%10+1]
}

func (f *profilesFacet) profileOut(h rk.Host, r Record) (any, error) {
	features := []any{}
	for _, u := range r.Profile.Features {
		fu := map[string]any{"feature": u.Feature, "config": sval.ValuesOut(f.t, u.Config)}
		if len(u.Secrets) > 0 {
			fu["secrets"] = strs(u.Secrets)
		}
		features = append(features, f.t.MustStruct("FeatureUse", fu))
	}
	by := r.By
	if by == "" {
		by = rk.System.Principal
	}
	typ := r.Profile.Type
	if typ == "" {
		typ = string(h.Type)
	}
	return f.t.Struct("Profile", map[string]any{"host": value.UUID(h.ID), "revision": r.Revision, "type": f.t.Enum("HostType." + typ),
		"features": features, "settings": sval.ValuesOut(f.t, r.Profile.Settings), "updatedAt": r.At, "updatedBy": by})
}
