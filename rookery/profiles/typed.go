package profiles

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/provision"
)

// The facet that types a feature's config, apart from rookery.profiles: a
// facet's schema may only grow within its major version, while the features
// come and go with the plugins. So a change of plugins that the hub does not
// take as a successor publishes it again under the next major version (Watch),
// and the hash of its content, which tells a change from none, is in the
// annotation ContentAnnotation, not in the version.
const (
	// ConfigName is the facet's name.
	ConfigName = "rookery.featureconfig"
	// ContentAnnotation holds the hash of the facet's content, version apart:
	// two builds with the same plugins publish the same.
	ContentAnnotation = "rookery.content"
	// firstVersion is the version Definition gives, the first major.
	firstVersion      = "1.0.0"
	featureConfigType = 1024 // the union FeatureConfig
	setFeatureType    = 1025 // the struct SetFeature
	configService     = 1
	setFeatureMethod  = 1
	// copiedBase is the first type and sigil ID of what is copied from the
	// features' own facets.
	copiedBase = 2000
	// firstOwn is the first ID of a feature facet's own types and sigils;
	// below it are the library types every facet shares.
	firstOwn = 128
)

// Definition is the facet rookery.featureconfig for the features of a
// catalogue: set accepts the Config of one feature in a host's
// profile, and takes it as a variant of the union FeatureConfig, one for
// each feature that has a Config, typed as that Config, so that a form of
// any client is typed to it. The variants map says which feature each
// variant is, by the variant's name. It answers nil when no feature has a
// Config.
func Definition(cat provision.Catalogue) (*schema.Facet, map[string]string, error) {
	prof := conform.Facet(interfaces.Profiles, Name)
	host := sval.TypeOf(prof, "HostId")
	put := methodOf(prof, "put")
	if host == nil || put == nil {
		return nil, nil, fmt.Errorf("profiles: the interface has no HostId or put")
	}
	def := &schema.Facet{Name: ConfigName, Version: firstVersion, Annotations: schema.Annotations{
		"sparrow.title":    cbor.AppendText(nil, "Feature config"),
		"sparrow.category": cbor.AppendText(nil, "Operations"),
		"sparrow.doc":      cbor.AppendText(nil, "Sets one plugin feature's config in a host's profile, typed as the feature's own. The facet follows the installed plugins."),
	}}
	b := &builder{nextType: copiedBase, nextSigil: copiedBase, names: map[string]bool{host.Name: true}, lib: map[uint64]bool{host.ID: true}}
	variants := map[string]string{}
	var union []schema.Field
	for _, ft := range cat.Features {
		if ft.Facet == nil {
			continue
		}
		cfg := configOf(ft.Facet)
		if cfg == nil {
			continue
		}
		name := variantName(ft.Plugin, ft.Name)
		if _, taken := variants[name]; taken {
			continue
		}
		id, err := b.copyFrom(ft.Facet, cfg.ID, pascal(ft.Plugin)+pascal(ft.Name))
		if err != nil {
			continue // a feature whose Config this facet cannot hold stays with the generic put
		}
		variants[name] = ft.ID
		ann := schema.Annotations{"rookery.feature": cbor.AppendText(nil, ft.ID)}
		if ft.Label != "" {
			ann["sparrow.title"] = cbor.AppendText(nil, ft.Label)
		}
		if ft.Description != "" {
			ann["sparrow.doc"] = cbor.AppendText(nil, ft.Description)
		}
		union = append(union, schema.Field{Tag: uint64(len(union)), Name: name, Type: schema.Named(id), Annotations: ann})
	}
	if len(union) == 0 {
		return nil, nil, nil
	}
	doc := func(s string) schema.Annotations { return schema.Annotations{"sparrow.doc": cbor.AppendText(nil, s)} }
	def.Types = append(append(def.Types, *host), b.added...)
	def.Sigils = b.sigils
	for _, e := range put.Errors {
		if s := prof.Sigil(e); s != nil && def.Sigil(e) == nil {
			def.Sigils = append(def.Sigils, *s)
		}
	}
	def.Types = append(def.Types,
		schema.TypeDef{ID: featureConfigType, Kind: schema.KindUnion, Name: "FeatureConfig", Fields: union,
			Annotations: doc("The configuration of one plugin feature: the variant is the feature, and holds the fields of its config.")},
		schema.TypeDef{ID: setFeatureType, Kind: schema.KindStruct, Name: "SetFeature", Annotations: doc("A feature's config to set in a host's profile."), Fields: []schema.Field{
			{Tag: 0, Name: "host", Type: schema.Named(host.ID), Annotations: doc("The host.")},
			{Tag: 1, Name: "base", Type: schema.Optional(schema.Named(schema.TypeUint)), Flags: schema.FieldOptional,
				Annotations: doc("The revision the change was made from. A stale one fails with aborted. Absent: the current one.")},
			{Tag: 2, Name: "config", Type: schema.Named(featureConfigType),
				Annotations: doc("The feature and its config. The feature's values already in the profile are replaced, and the feature is added when the profile has none. A field left out takes its default.")},
		}})
	ann := doc("Sets one feature's config in a host's profile, in a new revision, and answers the revision. Needs manage on the host.")
	ann["sparrow.effect"] = cbor.AppendText(nil, "update")
	if lv, ok := put.Annotations["sparrow.level"]; ok {
		ann["sparrow.level"] = lv
	}
	def.Services = []schema.Service{{ID: configService, Name: "FeatureConfig", Methods: []schema.Method{{
		ID: setFeatureMethod, Name: "set", Input: schema.Named(setFeatureType), Output: schema.Named(schema.TypeUint),
		Errors: slices.Clone(put.Errors), Annotations: ann}}}}
	role := addRole(def, host.ID, put)
	views, err := viewsiface.AuthoredAnnotation(map[string]*viewsiface.View{"configure": configureView(host.ID), "role": role})
	if err != nil {
		return nil, nil, err
	}
	def.Annotations[viewsiface.Annotation] = views
	def = def.Canonical()
	sum, err := signature(def)
	if err != nil {
		return nil, nil, err
	}
	def.Annotations[ContentAnnotation] = cbor.AppendText(nil, sum)
	probe := *def
	probe.ID = schema.FirstFreeFacetID
	if err := probe.Validate(); err != nil {
		return nil, nil, fmt.Errorf("profiles: the feature config facet: %w", err)
	}
	return def, variants, nil
}

// The catalogue supplies the variants of config. Bind the host once so
// a change from its profile cannot land on a different host.
func configureView(hostType uint64) *viewsiface.View {
	host := viewsiface.Source{Tag: viewsiface.SourceInput, Input: []uint64{}}
	form := viewsiface.Form{
		Command: viewsiface.Command{
			Common: viewsiface.Common{ID: "configure"},
			Call:   &viewsiface.Call{Method: setFeatureMethod, Set: []viewsiface.Assign{{To: []uint64{0}, From: host}}},
			Label:  "Configure feature", Icon: "sliders-horizontal", Emphasis: viewsiface.EmphasisPrimary, Then: profileLink(host),
		},
		Present: viewsiface.PresentInline, Submit: "Save",
		Fields: []viewsiface.FormField{
			{Path: []uint64{2}, Label: "Feature", Help: "Saving replaces this feature's settings. Apply the profile to activate them."},
			{Path: []uint64{1}, Label: "Base revision", Help: "Optional. Set it to prevent overwriting a newer profile."},
		},
	}
	return &viewsiface.View{Title: form.Label, Icon: form.Icon, Input: hostType, Width: viewsiface.WidthMedium, Body: []viewsiface.Element{viewsiface.El(form)}}
}

func profileLink(host viewsiface.Source) *viewsiface.ViewLink {
	return &viewsiface.ViewLink{
		Facet: &viewsiface.Source{Tag: viewsiface.SourceValue, Value: viewsiface.Literal{Tag: viewsiface.LiteralText, Text: Name}},
		View:  "profile", Input: &viewsiface.ViewInput{Set: []viewsiface.Assign{{To: []uint64{}, From: host}}},
	}
}

func methodOf(f *schema.Facet, name string) *schema.Method {
	for i := range f.Services {
		for j := range f.Services[i].Methods {
			if f.Services[i].Methods[j].Name == name {
				return &f.Services[i].Methods[j]
			}
		}
	}
	return nil
}

// configOf is a feature facet's struct Config.
func configOf(f *schema.Facet) *schema.TypeDef {
	for i := range f.Types {
		if f.Types[i].Name == "Config" && f.Types[i].Kind == schema.KindStruct {
			return &f.Types[i]
		}
	}
	return nil
}

// builder copies the types of features' Configs into the facet, with IDs and
// names of their own.
type builder struct {
	nextType, nextSigil uint64
	names               map[string]bool
	// lib are the library types copied, which keep their IDs.
	lib    map[uint64]bool
	added  []schema.TypeDef
	sigils []schema.Sigil
}

// copyFrom copies a type of a feature's facet, and what it reaches, giving
// the types a prefix that tells features' types apart. It answers the copy's
// ID.
func (b *builder) copyFrom(src *schema.Facet, root uint64, prefix string) (uint64, error) {
	remap := map[uint64]uint64{}
	var copyType func(id uint64) (uint64, error)
	var ref func(r schema.TypeRef) (schema.TypeRef, error)
	ref = func(r schema.TypeRef) (schema.TypeRef, error) {
		out := schema.TypeRef{Kind: r.Kind, ID: r.ID}
		if r.Kind == schema.RefNamed {
			n, err := copyType(r.ID)
			if err != nil {
				return out, err
			}
			out.ID = n
		}
		for _, p := range []struct {
			from **schema.TypeRef
			to   **schema.TypeRef
		}{{&r.Elem, &out.Elem}, {&r.Key, &out.Key}} {
			if *p.from == nil {
				continue
			}
			x, err := ref(**p.from)
			if err != nil {
				return out, err
			}
			*p.to = &x
		}
		return out, nil
	}
	copyType = func(id uint64) (uint64, error) {
		if id <= schema.MaxBuiltinType || b.lib[id] {
			return id, nil
		}
		if n, ok := remap[id]; ok {
			return n, nil
		}
		var td *schema.TypeDef
		for i := range src.Types {
			if src.Types[i].ID == id {
				td = &src.Types[i]
			}
		}
		if td == nil {
			return 0, fmt.Errorf("no type %d", id)
		}
		// A library type keeps its ID and name; the feature's own are
		// numbered anew and named apart.
		n, name := id, td.Name
		if id < firstOwn {
			b.lib[id] = true
		} else {
			n = b.nextType
			b.nextType++
			name = prefix + td.Name
			for b.names[name] {
				name += "X"
			}
		}
		remap[id] = n
		b.names[name] = true
		c := schema.TypeDef{ID: n, Kind: td.Kind, Name: name, Flags: td.Flags, Annotations: maps.Clone(td.Annotations)}
		if c.Annotations == nil {
			c.Annotations = schema.Annotations{}
		}
		for _, f := range td.Fields {
			t, err := ref(f.Type)
			if err != nil {
				return 0, err
			}
			// EncodeConfig supplies defaults at the root of a feature.
			// A profile only needs to carry the overrides.
			if id == root && td.Kind == schema.KindStruct && f.Annotations["rookery.ui.default"] != nil {
				f.Flags |= schema.FieldOptional
			}
			f.Type = t
			f.Annotations = maps.Clone(f.Annotations)
			c.Fields = append(c.Fields, f)
		}
		if td.Kind == schema.KindAlias {
			t, err := ref(td.Target)
			if err != nil {
				return 0, err
			}
			c.Target = t
		}
		for _, v := range td.Values {
			for _, s := range src.Sigils {
				if s.ID != v {
					continue
				}
				_, short, _ := strings.Cut(s.Name, ".")
				b.sigils = append(b.sigils, schema.Sigil{ID: b.nextSigil, Name: name + "." + short, Kind: s.Kind, Annotations: maps.Clone(s.Annotations)})
				c.Values = append(c.Values, b.nextSigil)
				b.nextSigil++
			}
		}
		b.added = append(b.added, c)
		return n, nil
	}
	types, sigils, nt, ns := len(b.added), len(b.sigils), b.nextType, b.nextSigil
	lib := maps.Clone(b.lib)
	n, err := copyType(root)
	if err != nil {
		// Not a partial copy: types nothing reaches.
		b.added, b.sigils, b.nextType, b.nextSigil, b.lib = b.added[:types], b.sigils[:sigils], nt, ns, lib
		return 0, err
	}
	return n, nil
}

var nonWord = regexp.MustCompile(`[^A-Za-z0-9]+`)

// pascal joins the words of s, each with its first letter upper case.
func pascal(s string) string {
	var b strings.Builder
	for _, w := range nonWord.Split(s, -1) {
		if w != "" {
			b.WriteString(strings.ToUpper(w[:1]) + w[1:])
		}
	}
	return b.String()
}

// variantName is a feature's variant in FeatureConfig: its plugin and name as
// one word, such as dockerEngine.
func variantName(plugin, feature string) string {
	p := []rune(pascal(plugin) + pascal(feature))
	if len(p) == 0 {
		return "feature"
	}
	p[0] = unicode.ToLower(p[0])
	return string(p)
}

// signature is the hash of a facet's document: two builds with the same one
// publish the same schema.
func signature(f *schema.Facet) (string, error) {
	b, err := f.Encode()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8]), nil
}

// Content is the hash of a feature config facet's content, from its
// ContentAnnotation, or "" for a facet without one.
func Content(f *schema.Facet) string {
	s, _ := cbor.NewDecoder(f.Annotations[ContentAnnotation]).Text()
	return s
}
