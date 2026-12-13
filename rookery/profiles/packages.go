package profiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/catalogue"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

// A set edits one package field. Its owner is the role or an enabled feature.
// Keep the field's map so a save cannot replace any other configuration.
type packageSet struct {
	key, label, name               string
	values                         map[string]any
	sources, defaults, add, remove []string
	choices                        []catalogue.Entry
}

func (f *profilesFacet) selections(ctx context.Context, p *provision.Profile) ([]packageSet, error) {
	if !p.Applies() {
		return nil, nil
	}
	cat, plugins, err := f.d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	entries := catalogue.Merge(catalogue.Core(), catalogue.PluginEntries(plugins))
	var sets []packageSet
	appendSets := func(owner, label string, td *schema.TypeDef, values *map[string]any, recipes []plugindef.PackageEntry) {
		if td == nil {
			return
		}
		start := len(sets)
		for _, fd := range td.Fields {
			raw, ok := plugindef.Annotation(fd.Annotations, "rookery.ui.packages")
			if !ok {
				continue
			}
			ann, _ := raw.(map[string]any)
			if *values == nil {
				*values = map[string]any{}
			}
			field := plugindef.AnnotationText(fd.Annotations, "sparrow.title")
			if field == "" {
				field = fd.Name
			}
			stored, _ := (*values)[fd.Name].(map[string]any)
			set := packageSet{
				key: owner + "/" + fd.Name, label: label + " · " + field, name: fd.Name, values: *values,
				sources: ids(ann["sources"]), defaults: ids(ann["defaults"]),
				add: ids(stored["add"]), remove: ids(stored["remove"]),
			}
			set.options(entries, recipes, ids(ann["groups"]))
			sets = append(sets, set)
		}
		if len(sets) == start+1 {
			sets[start].label = label
		}
	}
	p.Settings = provision.MigrateSettings(p.Settings)
	appendSets("role", "Host", sval.TypeOf(provision.RoleFacet(), "Settings"), &p.Settings, nil)
	for i := range p.Features {
		u := &p.Features[i]
		ft, ok := cat.Feature(u.Feature)
		if !ok || ft.Facet == nil {
			continue
		}
		var recipes []plugindef.PackageEntry
		if pl := plugins[ft.Plugin]; pl != nil && pl.Definition != nil {
			recipes = pl.Definition.Catalogue
		}
		appendSets(ft.ID, ft.Label, plugindef.ConfigType(ft.Facet), &u.Config, recipes)
	}
	return sets, nil
}

// Preserve choices outside the curated list. A recipe belongs to its plugin.
func (s *packageSet) options(entries []catalogue.Entry, recipes []plugindef.PackageEntry, groups []string) {
	seen := map[string]bool{}
	for _, e := range catalogue.Match(entries, "", "", s.sources) {
		src, _ := plugindef.PackageID(e.ID)
		if src == "recipe" && !slices.ContainsFunc(recipes, func(r plugindef.PackageEntry) bool { return r.ID == e.ID && r.Recipe != "" }) {
			continue
		}
		if len(groups) > 0 && !slices.Contains(groups, e.Group) {
			continue
		}
		s.choices = append(s.choices, e)
		seen[e.ID] = true
	}
	for _, id := range slices.Concat(s.defaults, s.add) {
		if !seen[id] {
			_, name := plugindef.PackageID(id)
			s.choices = append(s.choices, catalogue.Entry{ID: id, Label: name})
			seen[id] = true
		}
	}
}

func ids(v any) []string {
	if list, ok := v.([]string); ok {
		return list
	}
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if id, ok := x.(string); ok {
			out = append(out, id)
		}
	}
	return out
}

func (s packageSet) fingerprint() string {
	data, _ := json.Marshal([]any{s.key, s.sources, s.defaults, s.choices})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (f *profilesFacet) packageSets(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	h, err := f.host(ctx, in)
	if err != nil {
		return nil, err
	}
	cur, err := f.s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	sets, err := f.selections(ctx, &cur.Profile)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(sets))
	for _, s := range sets {
		selected := provision.SelectedPackages(s.defaults, s.add, s.remove)
		choices := make([]any, 0, len(s.choices))
		for _, e := range s.choices {
			label := e.Label
			def := slices.Contains(s.defaults, e.ID)
			if def {
				label += " · Default"
			}
			choices = append(choices, f.t.MustStruct("PackageChoice", map[string]any{"id": e.ID, "label": label, "description": e.Description, "defaultOn": def}))
		}
		summary := "No packages selected"
		if len(selected) > 0 {
			summary = strings.Join(selected, ", ")
		}
		if len(selected) > 4 {
			summary = fmt.Sprintf("%d selected · %s …", len(selected), strings.Join(selected[:3], ", "))
		}
		if strings.HasPrefix(s.key, "role/") {
			summary += " · Host extras are not tracked for uninstall."
		}
		out = append(out, f.t.MustStruct("PackageSet", map[string]any{"key": s.key, "label": s.label, "revision": cur.Revision, "catalogue": s.fingerprint(), "summary": summary,
			"selected": strs(selected), "available": choices, "apt": slices.Contains(s.sources, "apt"), "npm": slices.Contains(s.sources, "npm"), "pipx": slices.Contains(s.sources, "pipx")}))
	}
	return out, nil
}

func (f *profilesFacet) savePackages(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	change, err := f.t.Fields("PackageChange", in)
	if err != nil {
		return nil, err
	}
	h, err := f.host(ctx, change["host"])
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	if f.d.HostLevel(ctx, h.ID, c) < rk.LevelManage {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "changing " + h.Name + "'s profile needs manage on it"}
	}
	cur, err := f.s.Current(ctx, h)
	if err != nil {
		return nil, err
	}
	base := sval.Uint(change, "base")
	stale := &session.Error{Code: status.Aborted, Message: "The profile or catalogue changed. Refresh the profile before saving."}
	if cur.Revision != base {
		return nil, stale
	}
	sets, err := f.selections(ctx, &cur.Profile)
	if err != nil {
		return nil, err
	}
	for _, s := range sets {
		if s.key != change["key"] {
			continue
		}
		if s.fingerprint() != change["catalogue"] {
			return nil, stale
		}
		if err := s.update(f.t, change); err != nil {
			return nil, err
		}
		next, err := f.save(ctx, h, base, cur.Profile, c, nil)
		if err != nil {
			return nil, err
		}
		return next.Revision, nil
	}
	return nil, f.t.Invalid([]string{"key"}, "Choose a package field from this profile.")
}

var packageNames = map[string]*regexp.Regexp{
	"apt":  regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*(:[a-z0-9-]+)?$`),
	"npm":  regexp.MustCompile(`^(@[a-zA-Z0-9][a-zA-Z0-9._-]*/)?[a-zA-Z0-9][a-zA-Z0-9._-]*$`),
	"pipx": regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`),
}

func (s packageSet) update(t *sval.Types, change map[string]any) error {
	selected := ids(change["selected"])
	if _, supplied := change["selected"]; !supplied {
		selected = provision.SelectedPackages(s.defaults, s.add, s.remove)
	}
	for _, id := range selected {
		if !slices.ContainsFunc(s.choices, func(e catalogue.Entry) bool { return e.ID == id }) {
			return t.Invalid([]string{"selected"}, "Choose an available package or enter its name under its source.")
		}
	}
	for _, src := range []string{"apt", "npm", "pipx"} {
		for _, name := range ids(change[src]) {
			if !slices.Contains(s.sources, src) || !packageNames[src].MatchString(name) {
				return t.Invalid([]string{src}, "Enter a valid "+src+" package name without a source or version.")
			}
			selected = append(selected, src+":"+name)
		}
	}
	// Keep unchanged overrides, including exclusions for former defaults.
	var add, remove []string
	for _, id := range s.add {
		if slices.Contains(selected, id) || slices.Contains(s.remove, id) {
			add = append(add, id)
		}
	}
	for _, id := range selected {
		if !slices.Contains(s.defaults, id) && !slices.Contains(add, id) {
			add = append(add, id)
		}
	}
	for _, id := range slices.Concat(s.remove, s.defaults) {
		if !slices.Contains(selected, id) && !slices.Contains(remove, id) {
			remove = append(remove, id)
		}
	}
	if len(add) == 0 && len(remove) == 0 {
		delete(s.values, s.name)
	} else {
		s.values[s.name] = map[string]any{"add": strs(add), "remove": strs(remove)}
	}
	return nil
}
