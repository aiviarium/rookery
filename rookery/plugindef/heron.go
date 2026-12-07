package plugindef

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/heron/library"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/plugin"
	"github.com/aiviarium/rookery/rookery/rk"
)

// DefinitionFile is the file a plugin's definition is read from, at the
// root of its folder.
const DefinitionFile = "plugin.heron"

// InvalidReason is the reason Rookery refuses a definition that doesn't
// check or doesn't hold together.
const InvalidReason = "plugins.invalid"

// EvaluationTimeout bounds one evaluation of a definition, and one run of
// a scripted migration step.
const EvaluationTimeout = 10 * time.Second

// maxErrors is how many of a definition's errors a refusal shows.
const maxErrors = 20

// Evaluation is what evaluating a plugin's definition gives.
type Evaluation struct {
	Manifest   *Manifest
	Definition *Definition
	// Warnings are the definition's warnings and the configuration
	// members a reviewer should look at, in words.
	Warnings []string
	// Steps are its migration steps, in the order written.
	Steps []MigrationStep
}

// MigrationStep is a step of a plugin that carries a feature's stored
// values to its version.
type MigrationStep struct {
	// Kind is rename, drop, setDefault or scripted.
	Kind    string
	Feature string
	// Before is the version from which it no longer applies, or "".
	Before string
	// From and To are a rename's keys; Keys a drop's; Key and Value a
	// setDefault's; Task the path of a scripted step's task.
	From, To string
	Keys     []string
	Key      string
	Value    any
	Task     string
}

// Words is the step as a review shows it.
func (s MigrationStep) Words() string {
	var w string
	switch s.Kind {
	case "rename":
		w = fmt.Sprintf("%s: moves %s to %s", s.Feature, s.From, s.To)
	case "drop":
		w = fmt.Sprintf("%s: removes %s", s.Feature, strings.Join(s.Keys, ", "))
	case "setDefault":
		b, _ := json.Marshal(s.Value)
		w = fmt.Sprintf("%s: sets %s to %s where it's missing", s.Feature, s.Key, b)
	default:
		w = fmt.Sprintf("%s: runs the task %s", s.Feature, s.Task)
	}
	if s.Before != "" {
		w += ", for values from before " + s.Before
	}
	return w
}

// TypeScriptReason is the reason Rookery refuses a plugin whose folder
// holds only a definition of an earlier format.
const TypeScriptReason = "plugins.definition_format"

// TypeScriptMessage says why the plugin id's plugin.ts isn't read.
func TypeScriptMessage(id string) string {
	return id + ": plugin.ts definitions are no longer read. Write the definition as plugin.heron in the rookery/plugin kinds."
}

// TypeScriptError is the refusal of a plugin written in TypeScript.
func TypeScriptError(id string) error {
	return rk.Fail(uint64(status.InvalidArgument), TypeScriptReason, TypeScriptMessage(id))
}

// Format says which definition a plugin's folder holds: "heron" for
// plugin.heron, "typescript" for plugin.ts or plugin.json without it, or
// "" for neither.
func Format(has func(name string) bool) string {
	switch {
	case has(DefinitionFile):
		return "heron"
	case has("plugin.ts") || has("plugin.json"):
		return "typescript"
	}
	return ""
}

// TypeScriptID is the id a plugin written in TypeScript is listed by: the
// one its plugin.json gives, or else its folder's name.
func TypeScriptID(manifest []byte, folder string) string {
	var m struct{ ID string }
	if json.Unmarshal(manifest, &m) == nil && ValidID(m.ID) == nil {
		return m.ID
	}
	return folder
}

var pluginNode = regexp.MustCompile(`(?m)^([a-z][a-z0-9_]*)\s*:\s*plugin\s*\(`)

// HeronID is the id plugin.heron's plugin node names, read without
// evaluating it, so a source's plugins are listed cheaply; "" when it names
// none. Evaluating the definition checks it again.
func HeronID(src []byte) string {
	m := pluginNode.FindSubmatch(src)
	if m == nil {
		return ""
	}
	return idOf(string(m[1]))
}

func idOf(name string) string { return strings.ReplaceAll(name, "_", "-") }

var kindsImport = regexp.MustCompile(`git\+https://github\.com/aiviarium/rookery//rookery/plugin@v(\d+)`)

// Evaluate checks and evaluates the definition of the plugin whose folder
// is fsys, in this process with Heron's library: no program starts, and
// the definition reaches nothing but its folder and the plugin kinds.
func Evaluate(ctx context.Context, fsys fs.FS) (*Evaluation, error) {
	src, err := fs.ReadFile(fsys, DefinitionFile)
	if err != nil {
		return nil, fmt.Errorf("the plugin's %s: %v: %w", DefinitionFile, err, rk.ErrInvalid)
	}
	ctx, cancel := context.WithTimeout(ctx, EvaluationTimeout)
	defer cancel()
	t, err := check(ctx, fsys)
	if err != nil {
		return nil, err
	}
	var errs []library.Diagnostic
	var warnings []string
	for _, d := range t.Diagnostics {
		switch d.Severity {
		case library.Error:
			errs = append(errs, d)
		case library.Warning:
			warnings = append(warnings, fmt.Sprintf("%s:%d: %s", d.File, d.Line, d.Message))
		}
	}
	var roots []*library.Node
	for _, n := range t.Nodes {
		if isKind(n, "plugin") {
			roots = append(roots, n)
		}
	}
	if len(errs) > 0 {
		// A plugin written for a newer Rookery says so, rather than
		// listing kinds this release lacks.
		for _, m := range kindsImport.FindAllSubmatch(src, -1) {
			if v, _ := strconv.Atoi(string(m[1])); v != plugin.Major {
				return nil, fmt.Errorf("the plugin imports version %d of the plugin kinds, and this Rookery carries version %d: %w", v, plugin.Major, ErrIncompatibleRookery)
			}
		}
		if len(roots) == 1 {
			if m, err := manifestOf(roots[0]); err == nil {
				if err := m.CheckRookery(); err != nil {
					return nil, err
				}
			}
		}
		return nil, definitionErrors(errs)
	}
	switch len(roots) {
	case 0:
		return nil, invalid("%s declares no plugin node", DefinitionFile)
	case 1:
	default:
		return nil, invalid("%s declares %d plugin nodes, and a definition has one", DefinitionFile, len(roots))
	}
	root := roots[0]
	m, err := manifestOf(root)
	if err != nil {
		return nil, err
	}
	if err := m.CheckRookery(); err != nil {
		return nil, err
	}
	ev := &Evaluation{Manifest: m, Warnings: warnings}
	d := &Definition{}
	for _, n := range root.Children {
		if !isKind(n, "feature") {
			continue
		}
		f, w, err := featureOf(ctx, t, m, n)
		if err != nil {
			return nil, fmt.Errorf("plugin %s: %v: %w", m.ID, err, rk.ErrInvalid)
		}
		ev.Warnings = append(ev.Warnings, w...)
		d.Features = append(d.Features, f)
	}
	for _, n := range root.Children {
		switch {
		case isKind(n, "rename"), isKind(n, "drop"), isKind(n, "setDefault"), isKind(n, "scripted"):
			s, err := stepOf(t, d, n)
			if err != nil {
				return nil, fmt.Errorf("plugin %s: %v: %w", m.ID, err, rk.ErrInvalid)
			}
			ev.Steps = append(ev.Steps, s)
		}
	}
	d.Migrates = len(ev.Steps) > 0
	for _, f := range strs(listArg(root, "interfaces")) {
		d.Interfaces = append(d.Interfaces, InterfaceDoc{File: f})
	}
	d.CatalogueFile = stringArg(root, "catalogue")
	if d, err = complete(d, fsys, m.ID); err != nil {
		return nil, err
	}
	if err := m.CheckDefinition(d); err != nil {
		return nil, err
	}
	if m.Entry.Client != "" {
		if _, err := fs.Stat(fsys, m.Entry.Client); err != nil {
			return nil, fmt.Errorf("plugin %s: its client module %s is missing from its folder: %w", m.ID, m.Entry.Client, rk.ErrInvalid)
		}
	}
	ev.Definition = d
	return ev, nil
}

// check reads the definition with the plugin kinds and nothing else.
func check(ctx context.Context, fsys fs.FS) (*library.Tree, error) {
	t, err := library.Check(ctx, library.Options{
		Files: fsys, Entry: DefinitionFile,
		Packages: map[string]fs.FS{plugin.Import: plugin.FS()},
		Std:      plugin.Std,
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, invalid("evaluating the definition ran out of time after %s", EvaluationTimeout)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%v: %w", err, rk.ErrInvalid)
	}
	return t, nil
}

// invalid is a refusal as plugins.invalid, which is rk.ErrInvalid too.
func invalid(format string, a ...any) error {
	return invalidError{rk.Fail(uint64(status.InvalidArgument), InvalidReason, fmt.Sprintf(format, a...))}
}

type invalidError struct{ error }

func (e invalidError) Unwrap() []error { return []error{e.error, rk.ErrInvalid} }

func definitionErrors(errs []library.Diagnostic) error {
	lines := []string{fmt.Sprintf("%s doesn't check:", DefinitionFile)}
	for i, d := range errs {
		if i == maxErrors {
			lines = append(lines, fmt.Sprintf("and %d more", len(errs)-maxErrors))
			break
		}
		lines = append(lines, fmt.Sprintf("%s:%d: %s", d.File, d.Line, d.Message))
	}
	return invalid("%s", strings.Join(lines, "\n"))
}

// isKind reports whether a node is of the plugin kind named kind.
func isKind(n *library.Node, kind string) bool {
	return n.Kind == kind && n.KindPackage == plugin.Name
}

func stringArg(n *library.Node, name string) string {
	s, _ := n.Args[name].(string)
	return s
}

func listArg(n *library.Node, name string) []any {
	l, _ := n.Args[name].([]any)
	return l
}

func boolArg(n *library.Node, name string) bool {
	b, _ := n.Args[name].(bool)
	return b
}

var permissionValues = map[string]string{
	"machines_apply": "machines:apply", "jobs": "jobs", "secrets_read": "secrets:read", "hosts_view": "hosts:view",
}

// manifestOf reads a plugin's metadata from its plugin node.
func manifestOf(n *library.Node) (*Manifest, error) {
	id := idOf(n.Name)
	if len(id) > 40 {
		return nil, invalid("the plugin's id %s is over 40 characters", id)
	}
	if err := ValidID(id); err != nil {
		return nil, err
	}
	m := &Manifest{ID: id, Name: stringArg(n, "name"), Version: stringArg(n, "version"), Description: prose(n.Doc),
		Icon: stringArg(n, "icon"), License: stringArg(n, "license"), Entry: Entry{Definition: DefinitionFile, Client: stringArg(n, "client")}}
	if r, ok := n.Args["requires"].(map[string]any); ok {
		m.Requires.Rookery, _ = r["rookery"].(string)
		m.Requires.Capabilities = strs(asList(r["capabilities"]))
		if ps, ok := r["plugins"].(map[string]any); ok && len(ps) > 0 {
			m.Requires.Plugins = map[string]string{}
			for k, v := range ps {
				s, _ := v.(string)
				m.Requires.Plugins[k] = s
			}
		}
	}
	for _, p := range strs(listArg(n, "permissions")) {
		m.Permissions = append(m.Permissions, permissionValues[p])
	}
	if c := m.Entry.Client; c != "" && !strings.HasSuffix(c, ".js") && !strings.HasSuffix(c, ".mjs") {
		return nil, invalid("plugin %s: its client module %s isn't a .js or .mjs file", id, c)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	// The metadata is kept as a manifest, as plugins of the earlier
	// format kept theirs, so the record of either reads the same.
	return ParseManifestSyntax(raw)
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// configFlagged are the names of configuration members a review marks.
var configFlagged = regexp.MustCompile(`^(version|commit|tag|ref)$|_(version|token|key|password)$`)

// featureOf reads a feature node: its metadata, its children and its facet.
func featureOf(ctx context.Context, t *library.Tree, m *Manifest, n *library.Node) (Feature, []string, error) {
	f := Feature{ID: idOf(n.Name), Label: stringArg(n, "label"), Description: prose(n.Doc),
		HostTypes: strs(listArg(n, "host_types")), Recommended: strs(listArg(n, "recommended")),
		Requires: strs(listArg(n, "requires")), Packages: strs(listArg(n, "packages")), Tasks: stringArg(n, "tasks"),
		Script: stringArg(n, "script"), Units: strs(listArg(n, "units")), Guide: stringArg(n, "guide")}
	if len(f.ID) > 40 {
		return Feature{}, nil, fmt.Errorf("the feature id %s is over 40 characters", f.ID)
	}
	if !featureID.MatchString(f.ID) {
		return Feature{}, nil, fmt.Errorf("the feature id %q is not lowercase letters, digits, - and _", f.ID)
	}
	if len(f.HostTypes) == 0 {
		f.HostTypes = []string{"workstation"}
	}
	for _, r := range f.Recommended {
		if !slices.Contains(f.HostTypes, r) {
			return Feature{}, nil, fmt.Errorf("feature %s: it is recommended for a %s, which is not one of its host types", f.ID, r)
		}
	}
	config := &desc{kind: "struct", name: "Config"}
	var warnings []string
	var methods []methodDesc
	roles := map[string]string{}
	for _, c := range n.Children {
		switch {
		case c.Name == "Config":
			if c.Kind != "type" {
				return Feature{}, nil, fmt.Errorf("feature %s: Config is of kind %q, not a record type, and a feature's configuration is a record", f.ID, c.Kind)
			}
			fields, w, err := configFields(ctx, t, f.ID, c)
			if err != nil {
				return Feature{}, nil, err
			}
			config.fields, warnings = fields, w
		case isKind(c, "action"):
			md, err := actionOf(ctx, t, f.ID, c, roles)
			if err != nil {
				return Feature{}, nil, err
			}
			methods = append(methods, md)
		case isKind(c, "secret"):
			mode := stringArg(c, "mode")
			f.Secrets = append(f.Secrets, FeatureSecret{Name: c.Name, Label: stringArg(c, "label"), Help: prose(c.Doc), File: stringArg(c, "file"), Mode: mode})
		case isKind(c, "port"):
			num, _ := c.Args["number"].(int64)
			if num < 0 {
				num = 0
			}
			f.Ports = append(f.Ports, Port{Port: uint64(num), Name: idOf(c.Name), Label: stringArg(c, "label"), Protocol: stringArg(c, "protocol")})
		case isKind(c, "offer"):
			f.Offers = append(f.Offers, Offer{Type: c.Name, Label: stringArg(c, "label"), Description: prose(c.Doc)})
		case isKind(c, "daemon"):
			if f.Service != nil {
				return Feature{}, nil, fmt.Errorf("feature %s declares two daemons, and a feature has at most one", f.ID)
			}
			f.Service = &Service{Command: strs(listArg(c, "command")), Account: stringArg(c, "account"),
				Facets: strs(listArg(c, "facets")), Uses: strs(listArg(c, "uses"))}
			if f.Service.Account == "" {
				f.Service.Account = "agent"
			}
		}
	}
	fac, err := compileFacet(m.ID+"."+f.ID, m.Version, config, methods)
	if err != nil {
		return Feature{}, nil, err
	}
	f.Facet = fac
	// The definition's checks of what it read, as for any definition.
	t2, c := DefinitionTypes()
	_ = c
	v, err := f.Value(t2)
	if err != nil {
		return Feature{}, nil, err
	}
	checked, err := FeatureIn(t2, v)
	if err != nil {
		return Feature{}, nil, err
	}
	return checked, warnings, nil
}

// configFields reads a feature's Config: each member as a field, with its
// help, default, label, choices and group as annotations.
func configFields(ctx context.Context, t *library.Tree, feature string, n *library.Node) ([]fieldDesc, []string, error) {
	var out []fieldDesc
	var warnings []string
	for _, mem := range t.Members(ctx, n) {
		fd, err := memberField(ctx, t, mem)
		if err != nil {
			return nil, nil, fmt.Errorf("feature %s: Config.%s: %v", feature, mem.Name, err)
		}
		if configFlagged.MatchString(mem.Name) {
			warnings = append(warnings, fmt.Sprintf("feature %s: the configuration member %s may name a version or a credential, which a feature's configuration doesn't hold", feature, mem.Name))
		}
		out = append(out, fd)
	}
	return out, warnings, nil
}

// memberField is a Config member or an action's parameter as a struct field.
func memberField(ctx context.Context, t *library.Tree, mem library.Member) (fieldDesc, error) {
	ann := map[string]any{}
	if prose(mem.Doc) != "" {
		ann["rookery.ui.help"] = prose(mem.Doc)
	}
	var packages map[string]any
	for _, a := range mem.Annotations {
		if a.Package != plugin.Name {
			continue
		}
		switch a.Name {
		case "label":
			ann["rookery.ui.label"] = a.Args["text"]
		case "group":
			ann["rookery.ui.group"] = a.Args["name"]
		case "choices":
			switch v := a.Args["values"].(type) {
			case library.Ref:
				p := string(v)
				ann["rookery.ui.choices"] = methodNameOf(p[strings.LastIndexByte(p, '.')+1:])
			case []any:
				ann["rookery.ui.choices"] = v
			default:
				return fieldDesc{}, errors.New("its choices are neither a list of values nor an action")
			}
		case "packages":
			packages = map[string]any{"sources": asList(a.Args["sources"]), "defaults": asList(a.Args["defaults"])}
			if g := asList(a.Args["groups"]); len(g) > 0 {
				packages["groups"] = g
			}
		}
	}
	isPackages := mem.Type.Name == "Packages" && mem.Type.Package == plugin.Name
	if isPackages {
		if packages == nil {
			return fieldDesc{}, errors.New("a member of type Packages needs @packages, which gives its sources and defaults")
		}
		ann["rookery.ui.packages"] = packages
		ann["rookery.ui.default"] = map[string]any{"add": []any{}, "remove": []any{}}
		d := &desc{kind: "struct", fields: []fieldDesc{{name: "add", d: listOf(descString)}, {name: "remove", d: listOf(descString)}}}
		return fieldDesc{name: mem.Name, d: d, ann: ann}, nil
	} else if packages != nil {
		return fieldDesc{}, errors.New("@packages goes on a member of type Packages")
	}
	if mem.HasDefault && mem.Default != nil {
		ann["rookery.ui.default"] = mem.Default
	}
	d, err := descOf(ctx, t, mem.Type, 0)
	if err != nil {
		return fieldDesc{}, err
	}
	if mem.Optional {
		d = &desc{kind: "optional", of: d}
	}
	return fieldDesc{name: mem.Name, d: d, ann: ann}, nil
}

// descOf maps a Heron type to a type of the facet, as Heron maps a record
// type for Sparrow.
func descOf(ctx context.Context, t *library.Tree, ty library.Type, depth int) (*desc, error) {
	if depth > 16 {
		return nil, errors.New("its type nests too deep")
	}
	if ty.Package == "" && ty.Path == "" {
		switch ty.Name {
		case "Bool":
			return descBool, nil
		case "Int":
			return descInt, nil
		case "Float":
			return descFloat, nil
		case "String":
			return descString, nil
		case "Any":
			return descValue, nil
		case "List", "Set":
			if len(ty.Args) == 1 {
				e, err := descOf(ctx, t, ty.Args[0], depth+1)
				return listOf(e), err
			}
		case "Map":
			if len(ty.Args) == 2 && ty.Args[0].Name == "String" {
				e, err := descOf(ctx, t, ty.Args[1], depth+1)
				return &desc{kind: "map", of: e}, err
			}
		}
		return nil, fmt.Errorf("a value of type %s doesn't fit in Sparrow", typeText(ty))
	}
	if len(ty.Variants) > 0 {
		return &desc{kind: "enum", name: ty.Name, values: ty.Variants}, nil
	}
	if ty.Record {
		d := &desc{kind: "struct", name: ty.Name}
		for _, mem := range t.TypeMembers(ctx, ty) {
			fd, err := memberField(ctx, t, mem)
			if err != nil {
				return nil, fmt.Errorf("%s.%s: %v", ty.Name, mem.Name, err)
			}
			d.fields = append(d.fields, fd)
		}
		return d, nil
	}
	return nil, fmt.Errorf("a value of type %s doesn't fit in Sparrow", typeText(ty))
}

func typeText(ty library.Type) string {
	if ty.Name == "" {
		return "of a union or a type parameter"
	}
	if len(ty.Args) == 0 {
		return ty.Name
	}
	var as []string
	for _, a := range ty.Args {
		as = append(as, typeText(a))
	}
	return ty.Name + "(" + strings.Join(as, ", ") + ")"
}

// methodNameOf is an action's method name: its node's name in lower camel
// case.
func methodNameOf(name string) string {
	parts := strings.Split(name, "_")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}

// actionOf reads an action node as a method of the feature's facet.
func actionOf(ctx context.Context, t *library.Tree, feature string, n *library.Node, roles map[string]string) (methodDesc, error) {
	name := methodNameOf(n.Name)
	account := stringArg(n, "account")
	if account == "" {
		account = "agent"
	}
	result, role := stringArg(n, "result"), methodNameOf(stringArg(n, "role"))
	terminal, job := boolArg(n, "terminal"), boolArg(n, "job")
	switch {
	case result != "" && terminal:
		return methodDesc{}, fmt.Errorf("action %s: a result and a terminal cannot be used together", name)
	case job && (result != "" || terminal):
		return methodDesc{}, fmt.Errorf("action %s: a job cannot have a result or a terminal", name)
	}
	if role != "" {
		if other, ok := roles[role]; ok {
			return methodDesc{}, fmt.Errorf("feature %s: the actions %s and %s both have the role %s", feature, other, name, role)
		}
		roles[role] = name
		if (role == "status" || role == "account") && result != "status" {
			return methodDesc{}, fmt.Errorf("action %s: the %s role needs the status result", name, role)
		}
	}
	ann := map[string]any{"rookery.ui.label": stringArg(n, "label"), "rookery.account": account}
	if c := stringArg(n, "confirm"); c != "" {
		ann["rookery.confirm"] = c
	}
	if result != "" {
		ann["rookery.ui.result"] = result
	}
	if role != "" {
		ann["rookery.role"] = role
	}
	if job {
		ann["rookery.job"] = true
	}
	if boolArg(n, "hidden") {
		ann["rookery.ui.hidden"] = true
	}
	if g := stringArg(n, "group"); g != "" {
		ann["rookery.ui.group"] = g
	}
	input := &desc{kind: "struct"}
	for _, p := range n.Params {
		fd, err := memberField(ctx, t, p)
		if err != nil {
			return methodDesc{}, fmt.Errorf("action %s: %s: %v", name, p.Name, err)
		}
		input.fields = append(input.fields, fd)
	}
	md := methodDesc{name: name, input: input, output: descString, stream: !terminal, bytes: terminal, level: "use", doc: prose(n.Doc), ann: ann}
	if result != "" {
		md.output, md.stream = resultDescs[result], false
	}
	if account == "root" {
		md.level = "manage"
	}
	return md, nil
}

// stepOf reads a migration step node.
func stepOf(t *library.Tree, d *Definition, n *library.Node) (MigrationStep, error) {
	s := MigrationStep{Kind: n.Kind, Before: stringArg(n, "before")}
	target, _ := n.Args["target"].(library.Ref)
	tn := t.Node(string(target))
	if tn == nil || !isKind(tn, "feature") {
		return s, fmt.Errorf("the migration step %s names no feature of the plugin", n.Name)
	}
	s.Feature = idOf(tn.Name)
	if _, ok := d.Feature(s.Feature); !ok {
		return s, fmt.Errorf("the migration step %s names no feature of the plugin", n.Name)
	}
	if s.Before != "" {
		if _, err := semver(s.Before); err != nil {
			return s, fmt.Errorf("the migration step %s: before: %v", n.Name, err)
		}
	}
	switch n.Kind {
	case "rename":
		s.From, s.To = stringArg(n, "from"), stringArg(n, "to")
	case "drop":
		s.Keys = strs(listArg(n, "keys"))
	case "setDefault":
		s.Key, s.Value = stringArg(n, "key"), n.Args["value"]
	case "scripted":
		task, _ := n.Args["task"].(library.Ref)
		s.Task = string(task)
		if err := checkScripted(t, s.Task); err != nil {
			return s, fmt.Errorf("the migration step %s: %v", n.Name, err)
		}
	}
	return s, nil
}

// checkScripted checks that a scripted step names a task taking feature,
// from and config and returning a map.
func checkScripted(t *library.Tree, path string) error {
	n := t.Node(path)
	if n == nil || n.Kind != "task" || n.KindPackage != "std/core" {
		return fmt.Errorf("%s is not a task", path)
	}
	want := []struct{ name, typ string }{{"feature", "String"}, {"from", "String"}, {"config", "Map"}}
	ok := len(n.Params) == len(want)
	for i := 0; ok && i < len(want); i++ {
		ok = n.Params[i].Name == want[i].name && n.Params[i].Type.Name == want[i].typ
	}
	if ok {
		ty := n.Params[2].Type
		ok = len(ty.Args) == 2 && ty.Args[0].Name == "String" && ty.Args[1].Name == "Any"
	}
	returns, _ := n.Args["returns"].(string)
	if !ok || !strings.HasPrefix(returns, "Map") {
		return fmt.Errorf("the task %s doesn't take feature: String, from: String and config: Map(String, Any) and return a map", path)
	}
	return nil
}

// complete reads the files a definition names, its interface documents and
// its catalogue, into it, and checks it as a stored definition is checked.
func complete(d *Definition, fsys fs.FS, id string) (*Definition, error) {
	if _, err := d.Encode(); err != nil {
		return nil, fmt.Errorf("plugin %s: %v: %w", id, err, rk.ErrInvalid)
	}
	t, c := DefinitionTypes()
	v, err := d.Value()
	if err != nil {
		return nil, err
	}
	if v, err = ReadInterfaces(t, v, fsys); err != nil {
		return nil, fmt.Errorf("plugin %s: %v: %w", id, err, rk.ErrInvalid)
	}
	if v, err = ReadCatalogue(t, v, fsys, id); err != nil {
		return nil, fmt.Errorf("plugin %s: %v: %w", id, err, rk.ErrInvalid)
	}
	b, err := c.Encode(TypeOf(t, "PluginDefinition"), v)
	if err != nil {
		return nil, err
	}
	out, err := DecodeDefinition(b)
	if err != nil {
		return nil, fmt.Errorf("plugin %s: %w", id, err)
	}
	return out, nil
}

// prose is a doc comment as one line per paragraph: the lines of a
// paragraph joined with spaces, and paragraphs apart by a blank line.
func prose(doc string) string {
	var paras []string
	for _, p := range strings.Split(strings.TrimSpace(doc), "\n\n") {
		if p = strings.Join(strings.Fields(p), " "); p != "" {
			paras = append(paras, p)
		}
	}
	return strings.Join(paras, "\n\n")
}
