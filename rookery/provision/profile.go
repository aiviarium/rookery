package provision

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

// Profile is what an apply makes of a host: rookery.profiles@1
// ProfileDraft as Go values.
type Profile struct {
	Type     string         `json:"type"`
	Features []FeatureUse   `json:"features"`
	Settings map[string]any `json:"settings"`
}

// FeatureUse is a plugin feature a profile applies, with its config: a
// value of the feature's Config, by field name.
type FeatureUse struct {
	Feature string         `json:"feature"`
	Config  map[string]any `json:"config,omitempty"`
	// Secrets names the feature's declared secrets that have a value. The
	// values are not stored: the store keeps them sealed.
	Secrets []string `json:"secrets,omitempty"`
	// SecretValues holds the values of Secrets for one apply only, put
	// there by the store's Unseal and never stored or returned.
	SecretValues map[string]string `json:"-"`
}

// FeatureIDs are the profile's features, in order.
func (p Profile) FeatureIDs() []string {
	out := make([]string, 0, len(p.Features))
	for _, f := range p.Features {
		out = append(out, f.Feature)
	}
	return out
}

// Applies reports whether a profile of this type is applied at all: a
// managed host only runs rookeryd.
func (p Profile) Applies() bool { return p.Type == TypeNest || p.Type == TypeWorkstation }

// Problem is one thing wrong with a profile.
type Problem struct {
	Path    []string
	Message string
	Code    string
}

func problem(code, msg string, path ...string) Problem {
	return Problem{Path: path, Message: msg, Code: code}
}

var featureName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}/[a-z][a-z0-9_-]*$`)

// Check says what is wrong with a profile against the catalogue; none
// means it can be stored and applied.
func Check(p Profile, c Catalogue) []Problem {
	var out []Problem
	switch p.Type {
	case TypeManaged, TypeNest, TypeWorkstation:
	default:
		out = append(out, problem("invalid", "the type is managed, nest or workstation", "type"))
	}
	if p.Type == TypeManaged && len(p.Features) > 0 {
		out = append(out, problem("invalid", "a managed host has no features: nothing is applied to it; make it a nest or a workstation", "features"))
	}
	st := roleSettings()
	for name := range p.Settings {
		fd := field(st, name)
		if fd == nil {
			continue
		}
		if ts, ok := plugindef.Annotation(fd.Annotations, "rookery.hostTypes"); ok && p.Type != "" && !containsAny(ts, p.Type) {
			out = append(out, problem("invalid", fmt.Sprintf("%s is a setting of %s hosts", name, joinAny(ts)), "settings", name))
		}
	}
	if len(out) == 0 {
		out = append(out, checkConfig(RoleFacet(), st, "the role", p.Settings, []string{"settings"})...)
	}
	for _, name := range []string{"agent", "operator"} {
		if v, ok := p.Settings[name].(string); ok && !account.MatchString(v) {
			out = append(out, problem("invalid", name+" is an account name: lowercase letters, digits, _ and -", "settings", name))
		}
	}
	seen := map[string]int{}
	for i, u := range p.Features {
		at := []string{"features", strconv.Itoa(i)}
		if !featureName.MatchString(u.Feature) {
			out = append(out, problem("invalid", "a feature is named plugin/feature, such as docker/engine", append(at, "feature")...))
			continue
		}
		if _, dup := seen[u.Feature]; dup {
			out = append(out, problem("duplicate", u.Feature+" is listed twice", append(at, "feature")...))
			continue
		}
		seen[u.Feature] = i
		f, ok := c.Feature(u.Feature)
		if !ok {
			out = append(out, problem("not_found", "no installed plugin has the feature "+u.Feature+"; install its plugin with rookery.plugins first", append(at, "feature")...))
			continue
		}
		if p.Type != "" && p.Type != TypeManaged && !f.ForType(p.Type) {
			out = append(out, problem("invalid", fmt.Sprintf("%s is for %s hosts, not for a %s", u.Feature, strings.Join(f.Types, " and "), p.Type), append(at, "feature")...))
		}
		for _, r := range f.Requires {
			if j, ok := seen[r]; !ok || j >= i {
				out = append(out, problem("requires", fmt.Sprintf("%s needs %s listed before it", u.Feature, r), append(at, "feature")...))
			}
		}
		out = append(out, checkConfig(f.Facet, plugindef.ConfigType(f.Facet), u.Feature, u.Config, append(at, "config"))...)
	}
	return out
}

var account = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// checkConfig says what is wrong with values, by field name, of the
// struct st of the facet document f: a field it does not have, one it
// needs that has neither a value nor a default, a value Sparrow's
// encoding of the type refuses, or one not among the field's
// rookery.ui.choices.
func checkConfig(f *schema.Facet, st *schema.TypeDef, what string, v map[string]any, at []string) []Problem {
	var out []Problem
	path := func(p ...string) []string { return append(append([]string(nil), at...), p...) }
	names := make([]string, 0, len(v))
	for k := range v {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if field(st, k) == nil {
			out = append(out, problem("unknown", what+" takes no "+k, path(k)...))
		}
	}
	full := map[string]any{}
	for _, fd := range st.Fields {
		if fd.Removed() {
			continue
		}
		x, ok := v[fd.Name]
		if !ok || x == nil {
			x, ok = plugindef.Annotation(fd.Annotations, "rookery.ui.default")
		}
		if !ok || x == nil {
			if !fd.Optional() && fd.Type.Kind != schema.RefOptional {
				out = append(out, problem("required", what+" needs "+fd.Name, path(fd.Name)...))
			}
			continue
		}
		full[fd.Name] = x
	}
	if len(out) > 0 {
		return out
	}
	if err := plugindef.CheckStruct(f, st.Name, full); err != nil {
		var ve *plugindef.ValueError
		if errors.As(err, &ve) {
			return []Problem{problem("invalid", err.Error(), path(ve.Path...)...)}
		}
		return []Problem{problem("invalid", err.Error(), at...)}
	}
	for _, fd := range st.Fields {
		cs, ok := plugindef.Annotation(fd.Annotations, "rookery.ui.choices")
		x, given := full[fd.Name].(string)
		if !ok || !given || containsAny(cs, x) {
			continue
		}
		out = append(out, problem("invalid", fmt.Sprintf("%s is one of %s", fd.Name, joinAny(cs)), path(fd.Name)...))
	}
	return out
}

// UnknownConfig are the keys of v that struct st has no field for, sorted:
// the fields a profile written before a field was removed still sets.
func UnknownConfig(st *schema.TypeDef, v map[string]any) []string {
	var out []string
	for k := range v {
		if field(st, k) == nil {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// field is a struct's field by name, or nil.
func field(st *schema.TypeDef, name string) *schema.Field {
	for i := range st.Fields {
		if st.Fields[i].Name == name && !st.Fields[i].Removed() {
			return &st.Fields[i]
		}
	}
	return nil
}

func containsAny(l any, s string) bool {
	xs, _ := l.([]any)
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func joinAny(l any) string {
	xs, _ := l.([]any)
	ss := make([]string, len(xs))
	for i, x := range xs {
		ss[i] = fmt.Sprint(x)
	}
	return strings.Join(ss, ", ")
}
