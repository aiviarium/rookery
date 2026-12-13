package profiles

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
)

const (
	checkMethod = 6
	initialType = 1031
)

// rookery.machines.initial_profile. Each variant contains only the options
// for that host type. Copy the fields, keeping the catalogue's config types.
func addInitial(def *schema.Facet, put *schema.Method) {
	selection := def.Type(selectionType)
	role := sval.TypeOf(def, "Settings")
	optional := func(tag uint64, name, title string, ref schema.TypeRef) schema.Field {
		return schema.Field{Tag: tag, Name: name, Type: schema.Optional(ref), Flags: schema.FieldOptional, Annotations: schema.Annotations{"sparrow.title": cbor.AppendText(nil, title)}}
	}
	input := schema.TypeDef{ID: initialType, Name: "InitialProfile", Kind: schema.KindUnion}
	text := schema.Named(schema.TypeString)
	for i, typ := range []string{provision.TypeManaged, provision.TypeNest, provision.TypeWorkstation} {
		id := initialType + 1 + uint64(i)*3
		name := pascal(typ)
		host := schema.TypeDef{ID: id, Name: name + "Profile", Kind: schema.KindStruct}
		for j, group := range []struct {
			source      *schema.TypeDef
			name, title string
		}{{selection, "features", "Features"}, {role, "settings", "Role settings"}} {
			if typ == provision.TypeManaged {
				// Managed hosts run the agent without applying a profile.
				continue
			}
			fields := schema.TypeDef{ID: id + 1 + uint64(j), Name: name + group.source.Name, Kind: schema.KindStruct}
			for _, fd := range group.source.Fields {
				types, limited := plugindef.Annotation(fd.Annotations, "rookery.hostTypes")
				if !limited || slices.Contains(types.([]any), any(typ)) {
					fields.Fields = append(fields.Fields, fd)
				}
			}
			if len(fields.Fields) > 0 {
				def.Types = append(def.Types, fields)
				fd := optional(uint64(j), group.name, group.title, schema.Named(fields.ID))
				if group.source == selection {
					// Show the available features immediately. Every feature is optional.
					fd.Type, fd.Flags = schema.Named(fields.ID), 0
				}
				host.Fields = append(host.Fields, fd)
			}
		}
		host.Fields = append(host.Fields, optional(2, "name", "Host name", text), optional(3, "labels", "Labels", schema.MapOf(text, text)))
		def.Types = append(def.Types, host)
		input.Fields = append(input.Fields, schema.Field{Tag: uint64(i), Name: typ, Type: schema.Named(id)})
	}
	def.Types = append(def.Types, input)
	def.Services[0].Methods = append(def.Services[0].Methods, schema.Method{
		ID: checkMethod, Name: "check", Input: schema.Named(initialType), Output: schema.Named(schema.TypeUnit),
		Flags: schema.MethodIdempotent, Errors: slices.Clone(put.Errors),
		Annotations: schema.Annotations{"sparrow.title": cbor.AppendText(nil, "Check initial profile"), "sparrow.effect": cbor.AppendText(nil, "read"), "sparrow.level": cbor.AppendText(nil, "use")},
	})
}

// Initial validates a machine's map against the same schema as check.
// Missing values use the role and feature defaults.
func Initial(cat provision.Catalogue, typ string, config map[string]any) (provision.Profile, error) {
	def, variants, err := Definition(cat)
	if err != nil {
		return provision.Profile{}, err
	}
	if def == nil {
		return provision.Profile{}, fmt.Errorf("no profile catalogue is available")
	}
	for _, fd := range def.Type(initialType).Fields {
		if fd.Name != typ {
			continue
		}
		if _, set := config["features"]; !set && def.Type(fd.Type.ID).Field(0) != nil {
			defaults := map[string]any{"features": map[string]any{}}
			maps.Copy(defaults, config)
			config = defaults
		}
		v, err := sval.FromPlain(def, fd.Type, config)
		if err != nil {
			return provision.Profile{}, err
		}
		return initialProfile(def, variants, cat, typ, fd.Type, v)
	}
	return provision.Profile{}, fmt.Errorf("unknown profile type %q", typ)
}

func initialProfile(def *schema.Facet, variants map[string]string, cat provision.Catalogue, typ string, ref schema.TypeRef, v any) (provision.Profile, error) {
	fields, _ := sval.ToPlain(def, ref, v).(map[string]any)
	settings, _ := fields["settings"].(map[string]any)
	selected, _ := fields["features"].(map[string]any)
	p := provision.Profile{Type: typ, Settings: settings}
	if name, ok := unavailableFeature(variants, typ, cat, selected); ok {
		return p, fmt.Errorf("feature %q is unavailable for this host type", name)
	}
	p.Features = mergeFeatures(variants, p, cat, selected)
	if problems := provision.Check(p, cat); len(problems) > 0 {
		return p, fmt.Errorf("%s", problems[0].Message)
	}
	return p, nil
}

func (f *configFacet) check(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	typ, body := f.t.Variant("InitialProfile", in)
	cat, _, err := f.p.d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	def := f.t.Facet()
	for _, fd := range def.Type(initialType).Fields {
		if fd.Name == typ {
			if _, err := initialProfile(def, f.variants, cat, typ, fd.Type, body); err != nil {
				return nil, f.t.Invalid([]string{typ}, err.Error())
			}
			return nil, nil
		}
	}
	return nil, f.t.Invalid(nil, "Unknown profile type.")
}
