package profiles

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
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
		"Profiles.get":          session.HandlerFunc(f.get),
		"Profiles.getRevision":  session.HandlerFunc(f.getRevision),
		"Profiles.put":          session.HandlerFunc(f.put),
		"Profiles.restore":      session.HandlerFunc(f.restore),
		"Profiles.check":        session.HandlerFunc(f.check),
		"Profiles.history":      session.HandlerFunc(f.history),
		"Profiles.catalogue":    session.HandlerFunc(f.catalogue),
		"Profiles.setSecret":    session.HandlerFunc(f.setSecret),
		"Profiles.clearSecret":  session.HandlerFunc(f.clearSecret),
		"Profiles.packageSets":  session.HandlerFunc(f.packageSets),
		"Profiles.savePackages": session.HandlerFunc(f.savePackages),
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
	return f.profileOut(ctx, h, r)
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
	return f.profileOut(ctx, h, r)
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
	r, err := f.save(ctx, h, sval.Uint(pp, "base"), p, c, []string{"profile"})
	if err != nil {
		return nil, err
	}
	return f.profileOut(ctx, h, r)
}

// save checks a profile and stores it as the next revision of a host's.
// path is where the profile is in the call, for a problem to name.
func (f *profilesFacet) save(ctx context.Context, h rk.Host, base uint64, p provision.Profile, c rk.Actor, path []string) (Record, error) {
	cat, _, err := f.d.Catalogue(ctx)
	if err != nil {
		return Record{}, err
	}
	if probs := provision.Check(p, cat); len(probs) > 0 {
		return Record{}, f.t.Invalid(append(path, probs[0].Path...), probs[0].Message)
	}
	r, err := f.s.Put(ctx, h, base, p, c.Principal)
	if errors.Is(err, rk.ErrConflict) {
		return Record{}, &session.Error{Code: status.Aborted, Message: strings.TrimPrefix(err.Error(), rk.ErrConflict.Error()+": ")}
	}
	if err != nil {
		return Record{}, err
	}
	facet.Base{D: f.d}.Audit(ctx, facet.Caller{Actor: c}, "profile.save", facet.HostResource(h.ID), rk.Values{"name": h.Name, "revision": r.Revision}, nil)
	return r, nil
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
	return f.profileOut(ctx, h, r)
}

func (f *profilesFacet) setSecret(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	ss, err := f.t.Fields("SetSecret", in)
	if err != nil {
		return nil, err
	}
	ref, err := f.t.Fields("SecretRef", ss["ref"])
	if err != nil {
		return nil, err
	}
	return nil, f.secret(ctx, call, ref, func(h rk.Host, feature, name string, declared []string, by string) error {
		return f.s.SetSecret(ctx, h, feature, name, sval.String(ss, "value"), by, declared)
	})
}

func (f *profilesFacet) clearSecret(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	ref, err := f.t.Fields("SecretRef", in)
	if err != nil {
		return nil, err
	}
	return nil, f.secret(ctx, call, ref, func(h rk.Host, feature, name string, declared []string, _ string) error {
		return f.s.ClearSecret(ctx, h, feature, name, declared)
	})
}

// secret runs a write of one of a feature's declared secrets after
// checking the caller manages the host and the feature declares the name.
func (f *profilesFacet) secret(ctx context.Context, call *session.ServerCall, ref map[string]any, write func(rk.Host, string, string, []string, string) error) error {
	h, err := f.host(ctx, ref["host"])
	if err != nil {
		return err
	}
	c := f.d.Caller(ctx, call)
	if f.d.HostLevel(ctx, h.ID, c) < rk.LevelManage {
		return &session.Error{Code: status.PermissionDenied, Message: "changing " + h.Name + "'s profile needs manage on it"}
	}
	feature, name := sval.String(ref, "feature"), sval.String(ref, "name")
	cat, _, err := f.d.Catalogue(ctx)
	if err != nil {
		return err
	}
	ft, ok := cat.Feature(feature)
	if !ok {
		return f.t.Invalid([]string{"feature"}, "no installed plugin has the feature "+feature)
	}
	declared := make([]string, 0, len(ft.Secrets))
	for _, s := range ft.Secrets {
		declared = append(declared, s.Name)
	}
	err = write(h, feature, name, declared, c.Principal)
	switch {
	case errors.Is(err, rk.ErrInvalid):
		return f.t.Invalid([]string{"feature", "name"}, strings.TrimPrefix(err.Error(), rk.ErrInvalid.Error()+": "))
	case errors.Is(err, rk.ErrPrecondition):
		return &session.Error{Code: status.FailedPrecondition, Message: strings.TrimPrefix(err.Error(), rk.ErrPrecondition.Error()+": ")}
	}
	return err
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
		secrets := []any{}
		for _, s := range ft.Secrets {
			sm := map[string]any{"name": s.Name, "label": s.Label}
			for k, v := range map[string]string{"help": s.Help, "file": s.File} {
				if v != "" {
					sm[k] = v
				}
			}
			secrets = append(secrets, f.t.MustStruct("FeatureSecretInfo", sm))
		}
		fi := map[string]any{"feature": ft.ID, "plugin": ft.Plugin, "label": ft.Label, "types": ts,
			"requires": strs(ft.Requires), "offers": strs(ft.Offers), "facet": fb, "secrets": secrets}
		if ft.Description != "" {
			fi["description"] = ft.Description
		}
		if recommended := f.recommended(ft.ID, ft.Recommended); len(recommended) > 0 {
			rs := []any{}
			for _, x := range recommended {
				rs = append(rs, f.t.Enum("HostType."+x))
			}
			fi["recommended"] = rs
		}
		features = append(features, f.t.MustStruct("FeatureInfo", fi))
	}
	return f.t.Struct("Catalogue", map[string]any{"types": types, "role": role, "features": features})
}

// The features a Docker install recommends for a nest in place of the
// plugins' own choice: its nests run in containers on Docker, where Incus
// can't make machines and the Docker engine can.
const (
	incusServerFeature  = "incus/server"
	dockerEngineFeature = "docker/engine"
)

// recommended are the host types a feature is recommended for, as the
// catalogue says them: the plugin's, except that a Docker install
// recommends the Docker engine for a nest instead of the Incus server.
func (f *profilesFacet) recommended(feature string, types []string) []string {
	if !f.d.Docker {
		return types
	}
	switch feature {
	case incusServerFeature:
		out := []string{}
		for _, t := range types {
			if t != "nest" {
				out = append(out, t)
			}
		}
		return out
	case dockerEngineFeature:
		for _, t := range types {
			if t == "nest" {
				return types
			}
		}
		return append(append([]string(nil), types...), "nest")
	}
	return types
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

// Keep the full values in the draft. The lists only need a short description.
func settingSummary(value any, ann schema.Annotations) string {
	if _, ok := ann["rookery.ui.packages"]; ok {
		if overrides, ok := value.(map[string]any); ok {
			return fmt.Sprintf("%d added · %d excluded", len(ids(overrides["add"])), len(ids(overrides["remove"])))
		}
	}
	switch v := value.(type) {
	case bool:
		if v {
			return "On"
		}
		return "Off"
	case string:
		if v == "" {
			return "Empty"
		}
		return v
	case []any:
		return fmt.Sprintf("%d items", len(v))
	case map[string]any:
		return strings.Join(slices.Sorted(maps.Keys(v)), ", ")
	default:
		return fmt.Sprint(v)
	}
}

func overrideSummary(ft provision.Feature, values map[string]any) string {
	if len(values) == 0 {
		return "Defaults"
	}
	fields := map[string]schema.Annotations{}
	if ft.Facet != nil {
		if cfg := configOf(ft.Facet); cfg != nil {
			for _, fd := range cfg.Fields {
				fields[fd.Name] = fd.Annotations
			}
		}
	}
	var parts []string
	for _, key := range slices.Sorted(maps.Keys(values)) {
		label := plugindef.AnnotationText(fields[key], "sparrow.title")
		if label == "" {
			label = key
		}
		parts = append(parts, label+" "+settingSummary(values[key], fields[key]))
	}
	return strings.Join(parts, " · ")
}

func (f *profilesFacet) roleOverrides(values map[string]any) []any {
	out := []any{}
	for _, fd := range sval.TypeOf(provision.RoleFacet(), "Settings").Fields {
		if val, ok := values[fd.Name]; ok {
			label := plugindef.AnnotationText(fd.Annotations, "sparrow.title")
			if label == "" {
				label = fd.Name
			}
			out = append(out, f.t.MustStruct("RoleOverride", map[string]any{"key": fd.Name, "label": label, "summary": settingSummary(val, fd.Annotations)}))
		}
	}
	return out
}

func (f *profilesFacet) profileOut(ctx context.Context, h rk.Host, r Record) (any, error) {
	features, enabled := []any{}, []any{}
	// A profile must remain readable even when its catalogue is unavailable.
	cat, _, _ := f.d.Catalogue(ctx)
	for _, u := range r.Profile.Features {
		fu := map[string]any{"feature": u.Feature, "config": sval.ValuesOut(f.t, u.Config)}
		names, err := f.s.SecretNames(ctx, h, u.Feature)
		if err != nil {
			return nil, err
		}
		ft, _ := cat.Feature(u.Feature)
		label := ft.Label
		if label == "" {
			label = u.Feature
		}
		summary := map[string]any{"feature": u.Feature, "label": label, "summary": overrideSummary(ft, u.Config)}
		if len(names) > 0 {
			fu["secrets"] = strs(names)
			summary["secrets"] = strs(names)
		}
		enabled = append(enabled, f.t.MustStruct("EnabledFeature", summary))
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
	return f.t.Struct("Profile", map[string]any{"name": h.Name, "host": value.UUID(h.ID), "revision": r.Revision, "type": f.t.Enum("HostType." + typ),
		"overrides": f.roleOverrides(r.Profile.Settings), "enabled": enabled, "features": features, "settings": sval.ValuesOut(f.t, r.Profile.Settings), "updatedAt": r.At, "updatedBy": by})
}
