package profiles

import (
	"context"
	"maps"
	"slices"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	v "github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

const (
	getFeaturesMethod  = 4
	saveFeaturesMethod = 5
	selectionType      = 1028
)

// Presence enables a feature. An empty Config selects its defaults.
func addFeatures(def *schema.Facet, host uint64, put *schema.Method, cat provision.Catalogue, variants []schema.Field) *v.View {
	selection := schema.TypeDef{ID: selectionType, Name: "FeatureSelection", Kind: schema.KindStruct, Fields: slices.Clone(variants)}
	for i := range selection.Fields {
		fd := &selection.Fields[i]
		fd.Type = schema.Optional(fd.Type)
		fd.Flags |= schema.FieldOptional
		fd.Annotations = maps.Clone(fd.Annotations)
		ft, _ := cat.Feature(plugindef.AnnotationText(fd.Annotations, "rookery.feature"))
		types := cbor.AppendArrayHead(nil, len(ft.Types))
		for _, typ := range ft.Types {
			types = cbor.AppendText(types, typ)
		}
		fd.Annotations["rookery.hostTypes"] = types
	}
	def.Types = append(def.Types, selection)
	editor := profileEditor{
		get: getFeaturesMethod, save: saveFeaturesMethod, state: 1029, change: 1030,
		catalogue: true, name: "Features", field: "features", label: "Edit features", icon: "sliders-horizontal",
		confirm: "Save features? Removing a feature also deletes its saved secrets.",
		empty:   "No installed features support this host type.",
	}
	return editor.add(def, host, put, &selection)
}

func (f *configFacet) getFeatures(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	h, err := f.p.host(ctx, in)
	if err != nil {
		return nil, err
	}
	cur, err := f.p.s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	uses := map[string]map[string]any{}
	for _, u := range cur.Profile.Features {
		uses[u.Feature] = u.Config
	}
	selected := map[string]any{}
	for name, id := range f.variants {
		if cfg, ok := uses[id]; ok {
			selected[name] = cfg
		}
	}
	values, err := sval.StructFromPlain(f.t.Facet(), sval.TypeOf(f.t.Facet(), "FeatureSelection"), selected, "features")
	if err != nil {
		return nil, err
	}
	return f.t.Struct("FeaturesState", map[string]any{"type": cur.Profile.Type, "revision": cur.Revision, "features": values, "catalogue": Content(f.t.Facet())})
}

func (f *configFacet) saveFeatures(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	change, err := f.t.Fields("FeaturesChange", in)
	if err != nil {
		return nil, err
	}
	h, err := f.p.host(ctx, change["host"])
	if err != nil {
		return nil, err
	}
	d := f.p.d
	c := d.Caller(ctx, call)
	if d.HostLevel(ctx, h.ID, c) < rk.LevelManage {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "changing " + h.Name + "'s profile needs manage on it"}
	}
	cur, err := f.p.s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	base := sval.Uint(change, "base")
	if base != cur.Revision || sval.String(change, "catalogue") != Content(f.t.Facet()) {
		return nil, &session.Error{Code: status.Aborted, Message: "The profile or catalogue changed. Refresh the profile before saving."}
	}
	cat, _, err := d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	selected, _ := sval.ToPlain(f.t.Facet(), schema.Named(selectionType), change["features"]).(map[string]any)
	if name, ok := unavailableFeature(f.variants, cur.Profile.Type, cat, selected); ok {
		return nil, f.t.Invalid([]string{"features", name}, "This feature is unavailable for the current host type.")
	}
	cur.Profile.Features = mergeFeatures(f.variants, cur.Profile, cat, selected)
	next, err := f.p.save(ctx, h, base, cur.Profile, c, nil)
	if err != nil {
		return nil, err
	}
	return next.Revision, nil
}

func unavailableFeature(variants map[string]string, typ string, cat provision.Catalogue, selected map[string]any) (string, bool) {
	for name := range selected {
		ft, ok := cat.Feature(variants[name])
		if !ok || !ft.ForType(typ) {
			return name, true
		}
	}
	return "", false
}

// Keep the apply order and any features outside this editor. Append new
// selections with dependencies first. The profile check reports missing
// requirements and cycles before anything is stored.
func mergeFeatures(variants map[string]string, p provision.Profile, cat provision.Catalogue, selected map[string]any) []provision.FeatureUse {
	editable := map[string]bool{}
	pending := map[string]provision.FeatureUse{}
	for name, id := range variants {
		ft, ok := cat.Feature(id)
		if !ok || !ft.ForType(p.Type) {
			continue
		}
		editable[id] = true
		if cfg, ok := selected[name].(map[string]any); ok {
			pending[id] = provision.FeatureUse{Feature: id, Config: cfg}
		}
	}
	var out []provision.FeatureUse
	for _, u := range p.Features {
		if !editable[u.Feature] {
			out = append(out, u)
		} else if updated, ok := pending[u.Feature]; ok {
			out = append(out, updated)
			delete(pending, u.Feature)
		}
	}
	var add func(string)
	add = func(id string) {
		u, ok := pending[id]
		if !ok {
			return
		}
		delete(pending, id)
		ft, _ := cat.Feature(id)
		for _, dep := range ft.Requires {
			add(dep)
		}
		out = append(out, u)
	}
	for _, ft := range cat.Features {
		add(ft.ID)
	}
	return out
}
