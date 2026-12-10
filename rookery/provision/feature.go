package provision

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/rk"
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
	// Packages is what the feature's package selections resolve to, which
	// the core packages role installs and removes.
	Packages []Package
	// PackageFields is each selection's packages by its config field's
	// name, which the feature's tasks read as rookery_<plugin>_<field>.
	PackageFields map[string][]Package
	// Catalogue are the entries the plugin adds to the package catalogue,
	// which name a recipe's tasks files, and CatalogueFile the file in the
	// plugin's folder they were read from.
	Catalogue     []plugindef.PackageEntry
	CatalogueFile string
}

// Package is a package a feature's selection resolves to.
type Package struct {
	// ID is <source>:<name>.
	ID string
	// Source is apt, npm, pipx or recipe, and Name the name within it.
	Source, Name string
	// Recipe is the tasks file in the plugin's folder that installs a
	// recipe, and Remove the file that removes it, when it has one.
	Recipe, Remove string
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
	if len(a.Packages) > 0 {
		ps, err := packageValues(t, a.Packages)
		if err != nil {
			return nil, err
		}
		m["packages"] = ps
	}
	if len(a.PackageFields) > 0 {
		fields := map[string]any{}
		for name, list := range a.PackageFields {
			ps, err := packageValues(t, list)
			if err != nil {
				return nil, err
			}
			fields[name] = ps
		}
		m["packageFields"] = fields
	}
	if a.CatalogueFile != "" {
		m["catalogue"] = a.CatalogueFile
	}
	return t.Struct("AppliedFeature", m)
}

// packageValues are packages as PackageSelection values.
func packageValues(t *sval.Types, ps []Package) ([]any, error) {
	out := make([]any, 0, len(ps))
	for _, p := range ps {
		m := map[string]any{"id": p.ID, "source": p.Source, "name": p.Name}
		if p.Recipe != "" {
			m["recipe"] = p.Recipe
		}
		if p.Remove != "" {
			m["remove"] = p.Remove
		}
		v, err := t.Struct("PackageSelection", m)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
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
		v[fd.Tag] = coerce(f.Facet, fd.Type, x)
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

// coerce turns what a profile holds (JSON gives float64 and maps) into the
// values the encoder takes: integers for a number, and a Struct of tagged
// fields for a named struct.
func coerce(f *schema.Facet, t schema.TypeRef, v any) any {
	switch t.Kind {
	case schema.RefOptional:
		return coerce(f, *t.Elem, v)
	case schema.RefList:
		if l, ok := v.([]any); ok {
			out := make([]any, len(l))
			for i, x := range l {
				out[i] = coerce(f, *t.Elem, x)
			}
			return out
		}
	case schema.RefNamed:
		if td := namedType(f, t.ID); td != nil && td.Kind == schema.KindStruct {
			if m, ok := v.(map[string]any); ok {
				s := value.Struct{}
				for _, fd := range td.Fields {
					if fd.Removed() {
						continue
					}
					if x, ok := m[fd.Name]; ok && x != nil {
						s[fd.Tag] = coerce(f, fd.Type, x)
					}
				}
				return s
			}
		}
		if n, ok := v.(float64); ok && n == math.Trunc(n) {
			switch t.ID {
			case schema.TypeInt:
				return int64(n)
			case schema.TypeUint:
				if n >= 0 {
					return uint64(n)
				}
			}
		}
	}
	return v
}

// namedType is a facet's type by id, or nil.
func namedType(f *schema.Facet, id uint64) *schema.TypeDef {
	for i := range f.Types {
		if f.Types[i].ID == id {
			return &f.Types[i]
		}
	}
	return nil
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

// AllPackageIDsVar is the variable the packages role reads every applied
// feature's package ids from: it removes a package only when no feature
// selects it.
const AllPackageIDsVar = "rookery_all_package_ids"

// resolvePackages works out each package selection of the feature's
// config: its defaults plus what the profile adds minus what it removes,
// in that order. Catalogue is the plugin's entries, which name a
// recipe's tasks files.
func (a *AppliedFeature) resolvePackages() error {
	td := plugindef.ConfigType(a.Feature.Facet)
	if td == nil {
		return nil
	}
	cfg, err := DecodeConfig(a.Feature, a.Config)
	if err != nil {
		return err
	}
	entries := make(map[string]plugindef.PackageEntry, len(a.Catalogue))
	for _, e := range a.Catalogue {
		entries[e.ID] = e
	}
	for _, fd := range td.Fields {
		raw, ok := plugindef.Annotation(fd.Annotations, "rookery.ui.packages")
		if !ok {
			continue
		}
		ann, _ := raw.(map[string]any)
		add, remove := selectionOf(a.Feature.Facet, fd, cfg[fd.Name])
		ids := selection(stringsOf(ann["defaults"]), add, remove)
		list := make([]Package, 0, len(ids))
		for _, id := range ids {
			p, err := packageOf(id, entries)
			if err != nil {
				return fmt.Errorf("feature %s: %w", a.Feature.ID, err)
			}
			list = append(list, p)
		}
		if a.PackageFields == nil {
			a.PackageFields = map[string][]Package{}
		}
		a.PackageFields[fd.Name] = list
		a.Packages = appendPackages(a.Packages, list)
	}
	return nil
}

// selectionOf reads a selection field's decoded value: a struct of add and
// remove, with no value at all for the defaults.
func selectionOf(f *schema.Facet, fd schema.Field, v any) (add, remove []string) {
	m, ok := v.(map[string]any)
	if !ok {
		s, isStruct := v.(value.Struct)
		if !isStruct {
			return nil, nil
		}
		m = map[string]any{}
		if td := namedType(f, fd.Type.ID); td != nil {
			for _, fld := range td.Fields {
				if x, ok := s[fld.Tag]; ok {
					m[fld.Name] = x
				}
			}
		}
	}
	return stringsOf(m["add"]), stringsOf(m["remove"])
}

// selection is the defaults plus what is added minus what is removed, in
// that order, each id once.
func selection(defaults, add, remove []string) []string {
	skip := make(map[string]bool, len(remove))
	for _, id := range remove {
		skip[id] = true
	}
	out := make([]string, 0, len(defaults)+len(add))
	seen := make(map[string]bool, len(defaults)+len(add))
	for _, id := range append(append([]string{}, defaults...), add...) {
		if id == "" || skip[id] || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// packageOf is the package an id names. A recipe must be in the plugin's
// catalogue, which names its tasks files.
func packageOf(id string, entries map[string]plugindef.PackageEntry) (Package, error) {
	source, name := plugindef.PackageID(id)
	if name == "" || !slices.Contains(plugindef.PackageSources, source) {
		return Package{}, fmt.Errorf("the package %s is not <source>:<name> with a source of apt, npm, pipx or recipe: %w", id, rk.ErrInvalid)
	}
	e, known := entries[id]
	if source == "recipe" && (!known || e.Recipe == "") {
		return Package{}, fmt.Errorf("the recipe %s is not in the plugin's catalogue: %w", id, rk.ErrInvalid)
	}
	p := Package{ID: id, Source: source, Name: name}
	if known {
		p.Recipe, p.Remove = e.Recipe, e.Remove
	}
	return p, nil
}

// appendPackages adds the packages of list that are not there yet.
func appendPackages(out, list []Package) []Package {
	seen := make(map[string]bool, len(out)+len(list))
	for _, p := range out {
		seen[p.ID] = true
	}
	for _, p := range list {
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	return out
}

// PackageIDs are the ids of every package the features select, in their
// order, each once.
func PackageIDs(fs []AppliedFeature) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, f := range fs {
		for _, p := range f.Packages {
			if seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			out = append(out, p.ID)
		}
	}
	return out
}

// packageList is packages as the role reads them.
func packageList(ps []Package) []any {
	out := make([]any, 0, len(ps))
	for _, p := range ps {
		m := map[string]any{"id": p.ID, "source": p.Source, "name": p.Name}
		if p.Recipe != "" {
			m["recipe"] = p.Recipe
		}
		if p.Remove != "" {
			m["remove"] = p.Remove
		}
		out = append(out, m)
	}
	return out
}

// PackagesIn reads PackageSelection values, as an AppliedFeature
// carries them.
func PackagesIn(t *sval.Types, list []any) ([]Package, error) {
	out := make([]Package, 0, len(list))
	for _, x := range list {
		m, err := t.Fields("PackageSelection", x)
		if err != nil {
			return nil, err
		}
		out = append(out, Package{ID: sval.String(m, "id"), Source: sval.String(m, "source"), Name: sval.String(m, "name"),
			Recipe: sval.String(m, "recipe"), Remove: sval.String(m, "remove")})
	}
	return out, nil
}

// stringsOf are the strings of a decoded list.
func stringsOf(v any) []string {
	if l, ok := v.([]string); ok {
		return l
	}
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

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
		// A package selection's field reads the resolved list, not what
		// the profile adds and removes.
		for name, list := range a.PackageFields {
			vars[prefix+name] = packageList(list)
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
		out = append(out, map[string]any{"id": a.ID(), "plugin": a.Plugin,
			"packages": packageList(a.Packages), "fixed_packages": toAny(f.Packages),
			"catalogue": a.CatalogueFile,
			"tasks":     f.Tasks, "script": f.Script, "guide": f.Guide, "vars": vars, "secrets": secrets})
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
