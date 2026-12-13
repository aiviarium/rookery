package profiles

import (
	"context"
	"slices"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

// configFacet is rookery.featureconfig.
type configFacet struct {
	p *profilesFacet
	t *sval.Types
	// variants say which feature each variant of FeatureConfig is.
	variants map[string]string
}

// BuildConfig makes the facet rookery.featureconfig for the features the
// plugins have now. It answers nil when none has a Config.
func BuildConfig(ctx context.Context, d facet.Deps) (*node.Facet, error) {
	cat, _, err := d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	def, variants, err := Definition(cat)
	if def == nil || err != nil {
		return nil, err
	}
	f := &configFacet{p: &profilesFacet{d: d, s: Store{P: d.State}, t: sval.New(conform.Facet(interfaces.Profiles, Name))}, t: sval.New(def), variants: variants}
	b := node.NewFacet(def.Name, def.Version)
	service := b.Service("bind")
	service.RawMethod("FeatureConfig.set", schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit),
		conform.Detailed(f.t, session.HandlerFunc(f.set)), node.MethodID(setFeatureMethod))
	service.RawMethod("FeatureConfig.getRole", schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit),
		conform.Detailed(f.t, session.HandlerFunc(f.getRole)), node.MethodID(getRoleMethod))
	service.RawMethod("FeatureConfig.saveRole", schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit),
		conform.Detailed(f.t, session.HandlerFunc(f.saveRole)), node.MethodID(saveRoleMethod))
	service.RawMethod("FeatureConfig.getFeatures", schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit),
		conform.Detailed(f.t, session.HandlerFunc(f.getFeatures)), node.MethodID(getFeaturesMethod))
	service.RawMethod("FeatureConfig.saveFeatures", schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit),
		conform.Detailed(f.t, session.HandlerFunc(f.saveFeatures)), node.MethodID(saveFeaturesMethod))
	service.RawMethod("FeatureConfig.check", schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit),
		conform.Detailed(f.t, session.HandlerFunc(f.check)), node.MethodID(checkMethod))
	nf, err := b.Build()
	if err != nil {
		return nil, err
	}
	nf.Def = *def
	return nf, nil
}

// set sets one feature's config, given as the variant of the feature in
// FeatureConfig, in the host's profile.
func (f *configFacet) set(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	sf, err := f.t.Fields("SetFeature", in)
	if err != nil {
		return nil, err
	}
	h, err := f.p.host(ctx, sf["host"])
	if err != nil {
		return nil, err
	}
	d := f.p.d
	c := d.Caller(ctx, call)
	if d.HostLevel(ctx, h.ID, c) < rk.LevelManage {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "changing " + h.Name + "'s profile needs manage on it"}
	}
	variant, payload := f.t.Variant("FeatureConfig", sf["config"])
	feature, ok := f.variants[variant]
	if !ok {
		return nil, f.t.Invalid([]string{"config"}, "no feature is installed as "+variant)
	}
	var cfg map[string]any
	for _, v := range sval.TypeOf(f.t.Facet(), "FeatureConfig").Fields {
		if v.Name == variant {
			cfg, _ = sval.ToPlain(f.t.Facet(), v.Type, payload).(map[string]any)
		}
	}
	cur, err := f.p.s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	p := cur.Profile
	p.Features = slices.Clone(p.Features)
	use := provision.FeatureUse{Feature: feature, Config: cfg}
	if i := slices.IndexFunc(p.Features, func(u provision.FeatureUse) bool { return u.Feature == feature }); i >= 0 {
		p.Features[i] = use
	} else {
		p.Features = append(p.Features, use)
	}
	base := cur.Revision
	if b, ok := sf["base"].(uint64); ok {
		base = b
	}
	r, err := f.p.save(ctx, h, base, p, c, []string{"config"})
	if err != nil {
		return nil, err
	}
	return r.Revision, nil
}
