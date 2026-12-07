package provision

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
)

// AppliedFeature is a feature as Apply.apply carries it to the host: its
// plugin, the feature as the plugin's stored definition has it, and the
// profile's value of its Config, encoded, with every default filled in.
type AppliedFeature struct {
	Plugin, Version string
	Feature         plugindef.Feature
	Config          []byte
	// Interfaces are the canonical interface documents the plugin
	// declares, for a feature with a service: the host's node brings them
	// to the hub with the service's facets.
	Interfaces [][]byte
}

// Value is the feature as an AppliedFeature of rookery.host@1, whose
// types t are.
func (a AppliedFeature) Value(t *sval.Types) (value.Struct, error) {
	def, err := a.Feature.Value(t)
	if err != nil {
		return nil, err
	}
	m := map[string]any{"plugin": a.Plugin, "version": a.Version, "definition": def, "config": a.Config}
	if len(a.Interfaces) > 0 {
		docs := make([]any, len(a.Interfaces))
		for i, d := range a.Interfaces {
			docs[i] = d
		}
		m["interfaces"] = docs
	}
	return t.Struct("AppliedFeature", m)
}

// Values are features as AppliedFeature values.
func Values(t *sval.Types, fs []AppliedFeature) ([]any, error) {
	out := make([]any, 0, len(fs))
	for _, a := range fs {
		v, err := a.Value(t)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ID is plugin/feature.
func (a AppliedFeature) ID() string { return a.Plugin + "/" + a.Feature.ID }

// configRef is the reference to a feature's Config.
func configRef(f *schema.Facet) (schema.TypeRef, *schema.TypeDef, error) {
	td := plugindef.ConfigType(f)
	if td == nil {
		return schema.TypeRef{}, nil, fmt.Errorf("the feature's facet has no struct Config")
	}
	return schema.Named(td.ID), td, nil
}

// EncodeConfig encodes a profile's config of a feature as a value of
// its Config, with the defaults of the fields it leaves out.
func EncodeConfig(f plugindef.Feature, config map[string]any) ([]byte, error) {
	ref, td, err := configRef(f.Facet)
	if err != nil {
		return nil, err
	}
	c, err := codec(f)
	if err != nil {
		return nil, err
	}
	v := value.Struct{}
	for _, fd := range td.Fields {
		if fd.Removed() {
			continue
		}
		x, ok := config[fd.Name]
		if !ok || x == nil {
			x, ok = plugindef.Annotation(fd.Annotations, "rookery.ui.default")
		}
		if !ok || x == nil {
			continue
		}
		v[fd.Tag] = coerce(fd.Type, x)
	}
	b, err := c.Encode(ref, v)
	if err != nil {
		return nil, fmt.Errorf("feature %s: its config: %w", f.ID, err)
	}
	return b, nil
}

// codec is the value codec of a feature's facet.
func codec(f plugindef.Feature) (*value.Codec, error) {
	fc := *f.Facet
	if fc.ID == 0 {
		fc.ID = 16
	}
	c, err := value.New(&fc)
	if err != nil {
		return nil, fmt.Errorf("feature %s: its facet: %w", f.ID, err)
	}
	return c, nil
}

// coerce turns the numbers a profile holds (JSON gives float64) into the
// integers a field takes.
func coerce(t schema.TypeRef, v any) any {
	switch t.Kind {
	case schema.RefOptional:
		return coerce(*t.Elem, v)
	case schema.RefList:
		if l, ok := v.([]any); ok {
			out := make([]any, len(l))
			for i, x := range l {
				out[i] = coerce(*t.Elem, x)
			}
			return out
		}
	case schema.RefNamed:
		if f, ok := v.(float64); ok && f == math.Trunc(f) {
			switch t.ID {
			case schema.TypeInt:
				return int64(f)
			case schema.TypeUint:
				if f >= 0 {
					return uint64(f)
				}
			}
		}
	}
	return v
}

// DecodeConfig reads a feature's encoded Config by field name.
func DecodeConfig(f plugindef.Feature, b []byte) (map[string]any, error) {
	ref, td, err := configRef(f.Facet)
	if err != nil {
		return nil, err
	}
	c, err := codec(f)
	if err != nil {
		return nil, err
	}
	v, err := c.Decode(ref, b)
	if err != nil {
		return nil, fmt.Errorf("feature %s: its config: %w", f.ID, err)
	}
	s, _ := v.(value.Struct)
	out := map[string]any{}
	for _, fd := range td.Fields {
		x, ok := s[fd.Tag]
		if !ok || fd.Removed() {
			continue
		}
		out[fd.Name] = x
	}
	return out, nil
}

// FeaturesVar is the variable the role reads the features from, in the
// vars rookeryd writes beside the bundle's (LocalVarsFile).
const FeaturesVar = "rookery_features"

// RoleFeatures are the features as the role reads them from rookeryd, in
// the profile's order: what the definition says to install and run, the
// config as variables rookery_<plugin>_<field>, and the secrets it
// declares, whose values the apply's vars carry. The role reads nothing
// else of a feature.
func RoleFeatures(fs []AppliedFeature) ([]any, error) {
	out := make([]any, 0, len(fs))
	for _, a := range fs {
		cfg, err := DecodeConfig(a.Feature, a.Config)
		if err != nil {
			return nil, err
		}
		prefix := "rookery_" + strings.ReplaceAll(a.Plugin, "-", "_") + "_"
		vars := map[string]any{}
		names := make([]string, 0, len(cfg))
		for k := range cfg {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			vars[prefix+k] = plainValue(cfg[k])
		}
		f := a.Feature
		secrets := make([]any, 0, len(f.Secrets))
		for _, s := range f.Secrets {
			sm := map[string]any{"name": s.Name, "label": s.Label, "mode": s.Mode}
			for k, v := range map[string]string{"help": s.Help, "file": s.File} {
				if v != "" {
					sm[k] = v
				}
			}
			secrets = append(secrets, sm)
		}
		out = append(out, map[string]any{"id": a.ID(), "plugin": a.Plugin, "packages": toAny(f.Packages),
			"tasks": f.Tasks, "script": f.Script, "guide": f.Guide, "vars": vars, "secrets": secrets})
	}
	return out, nil
}

// plainValue is a decoded value as JSON writes it for Ansible.
func plainValue(v any) any {
	if l, ok := v.([]any); ok {
		out := make([]any, len(l))
		for i, x := range l {
			out[i] = plainValue(x)
		}
		return out
	}
	return v
}

// ScriptPath is where the role installs a feature's script, which its
// actions run.
func ScriptPath(feature string) string {
	return "/usr/local/lib/rookery/features/" + strings.ReplaceAll(feature, "/", "-")
}
