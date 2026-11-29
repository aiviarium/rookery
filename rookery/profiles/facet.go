package profiles

import (
	"context"
	"encoding/hex"
	"errors"
	"math"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/provision"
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
	f := &profilesFacet{d: d, s: Store{P: d.Platform}, t: sval.New(conform.Facet(interfaces.Profiles, Name))}
	return conform.Bind(interfaces.Profiles, Name, map[string]session.Handler{
		"Profiles.get":         session.HandlerFunc(f.get),
		"Profiles.getRevision": session.HandlerFunc(f.getRevision),
		"Profiles.put":         session.HandlerFunc(f.put),
		"Profiles.check":       session.HandlerFunc(f.check),
		"Profiles.history":     session.HandlerFunc(f.history),
		"Profiles.catalogue":   session.HandlerFunc(f.catalogue),
	})
}

// host finds a host the caller may view.
func (f *profilesFacet) host(ctx context.Context, v any) (api.Host, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return api.Host{}, f.t.Invalid([]string{"host"}, "a host id is a UUID")
	}
	h, err := f.d.Platform.Hosts().Get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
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
	if errors.Is(err, api.ErrNotFound) {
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
	if f.d.HostLevel(ctx, h.ID, c) < api.LevelManage {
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
	if probs := provision.Check(p, cat); len(probs) > 0 {
		return nil, f.t.Invalid(append([]string{"profile"}, probs[0].Path...), probs[0].Message)
	}
	r, err := f.s.Put(ctx, h, sval.Uint(pp, "base"), p, c.Principal)
	if errors.Is(err, api.ErrConflict) {
		return nil, &session.Error{Code: status.Aborted, Message: strings.TrimPrefix(err.Error(), api.ErrConflict.Error()+": ")}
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
	settings := []any{}
	for _, a := range cat.Settings {
		settings = append(settings, ArgumentOut(f.t, a))
	}
	features := []any{}
	for _, ft := range cat.Features {
		args := []any{}
		for _, a := range ft.Arguments {
			args = append(args, ArgumentOut(f.t, a))
		}
		ts := []any{}
		for _, x := range ft.Types {
			ts = append(ts, f.t.Enum("HostType."+x))
		}
		fi := map[string]any{"feature": ft.ID, "plugin": ft.Plugin, "label": ft.Label, "arguments": args, "types": ts,
			"requires": strs(ft.Requires), "offers": strs(ft.Offers)}
		if ft.Description != "" {
			fi["description"] = ft.Description
		}
		features = append(features, f.t.MustStruct("FeatureInfo", fi))
	}
	return f.t.Struct("Catalogue", map[string]any{"types": types, "settings": settings, "features": features})
}

func strs(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

// ArgumentOut is an Argument of a facet that defines it.
func ArgumentOut(t *sval.Types, a provision.Argument) value.Struct {
	kind := a.Kind
	if kind == "" {
		kind = "text"
	}
	m := map[string]any{"name": a.Name, "label": a.Label, "kind": t.Enum("ArgumentKind." + kind), "required": a.Required}
	if m["label"] == "" {
		m["label"] = a.Name
	}
	if a.Description != "" {
		m["description"] = a.Description
	}
	if a.Default != nil {
		m["default"] = sval.ValueOut(t, a.Default)
	}
	if len(a.Choices) > 0 {
		cs := make([]any, len(a.Choices))
		for i, c := range a.Choices {
			cs[i] = sval.ValueOut(t, c)
		}
		m["choices"] = cs
	}
	return t.MustStruct("Argument", m)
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
		args, err := sval.ValuesIn(f.t, fu["arguments"])
		if err != nil {
			return p, f.t.Invalid([]string{"profile", "features", itoa(i), "arguments"}, err.Error())
		}
		p.Features = append(p.Features, provision.FeatureUse{Feature: sval.String(fu, "feature"), Arguments: args})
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

func (f *profilesFacet) profileOut(h api.Host, r Record) (any, error) {
	features := []any{}
	for _, u := range r.Profile.Features {
		features = append(features, f.t.MustStruct("FeatureUse", map[string]any{"feature": u.Feature, "arguments": sval.ValuesOut(f.t, Normalize(u.Arguments))}))
	}
	by := r.By
	if by == "" {
		by = api.System.Principal
	}
	typ := r.Profile.Type
	if typ == "" {
		typ = string(h.Type)
	}
	return f.t.Struct("Profile", map[string]any{"host": value.UUID(h.ID), "revision": r.Revision, "type": f.t.Enum("HostType." + typ),
		"features": features, "settings": sval.ValuesOut(f.t, Normalize(r.Profile.Settings)), "updatedAt": r.At, "updatedBy": by})
}

// Normalize turns the whole numbers JSON gave back as float64 into int64.
func Normalize(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = normalize(v)
	}
	return out
}

func normalize(v any) any {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			return int64(x)
		}
	case []any:
		l := make([]any, len(x))
		for i, e := range x {
			l[i] = normalize(e)
		}
		return l
	case map[string]any:
		return Normalize(x)
	}
	return v
}
