package provision

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Profile is what an apply makes of a host: rookery.profiles@1
// ProfileDraft as Go values.
type Profile struct {
	Type     string         `json:"type"`
	Features []FeatureUse   `json:"features"`
	Settings map[string]any `json:"settings"`
}

// FeatureUse is a plugin feature a profile applies, with its arguments.
type FeatureUse struct {
	Feature   string         `json:"feature"`
	Arguments map[string]any `json:"arguments,omitempty"`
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
func (p Profile) Applies() bool { return p.Type == TypeNode || p.Type == TypeWorkstation }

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
	case TypeManaged, TypeNode, TypeWorkstation:
	default:
		out = append(out, problem("invalid", "the type is managed, node or workstation", "type"))
	}
	if p.Type == TypeManaged && len(p.Features) > 0 {
		out = append(out, problem("invalid", "a managed host has no features: nothing is applied to it; make it a node or a workstation", "features"))
	}
	for name, v := range p.Settings {
		a, ok := setting(name)
		if !ok {
			out = append(out, problem("unknown", "the role has no setting "+name, "settings", name))
			continue
		}
		if len(a.For) > 0 && p.Type != "" && !contains(a.For, p.Type) {
			out = append(out, problem("invalid", fmt.Sprintf("%s is a setting of %s hosts", name, strings.Join(a.For, " and ")), "settings", name))
			continue
		}
		if msg := checkValue(a, v); msg != "" {
			out = append(out, problem("invalid", msg, "settings", name))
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
		for name, v := range u.Arguments {
			a, ok := argument(f.Arguments, name)
			if !ok {
				out = append(out, problem("unknown", u.Feature+" takes no argument "+name, append(at, "arguments", name)...))
				continue
			}
			if msg := checkValue(a, v); msg != "" {
				out = append(out, problem("invalid", msg, append(at, "arguments", name)...))
			}
		}
		for _, a := range f.Arguments {
			if _, given := u.Arguments[a.Name]; a.Required && !given && a.Default == nil {
				out = append(out, problem("required", u.Feature+" needs "+a.Name, append(at, "arguments", a.Name)...))
			}
		}
	}
	return out
}

func argument(as []Argument, name string) (Argument, bool) {
	for _, a := range as {
		if a.Name == name {
			return a, true
		}
	}
	return Argument{}, false
}

var account = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// checkValue says what is wrong with a value of an argument.
func checkValue(a Argument, v any) string {
	if v == nil {
		return ""
	}
	switch a.Kind {
	case "boolean":
		if _, ok := v.(bool); !ok {
			return a.Name + " is true or false"
		}
	case "number":
		switch v.(type) {
		case int64, float64, int, uint64:
		default:
			return a.Name + " is a number"
		}
	case "list":
		l, ok := v.([]any)
		if !ok {
			return a.Name + " is a list of text"
		}
		for _, e := range l {
			if s, ok := e.(string); !ok || s == "" {
				return a.Name + " is a list of text"
			}
		}
	case "choice":
		for _, c := range a.Choices {
			if c == v {
				return ""
			}
		}
		return fmt.Sprintf("%s is one of %v", a.Name, a.Choices)
	default:
		if _, ok := v.(string); !ok {
			return a.Name + " is text"
		}
	}
	if (a.Name == "agent" || a.Name == "operator") && !account.MatchString(v.(string)) {
		return a.Name + " is an account name: lowercase letters, digits, _ and -"
	}
	return ""
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
