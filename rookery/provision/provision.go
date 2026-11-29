// Package provision is what an apply is made of (plan section 8): the
// Ansible role that rookeryd runs on the host with ansible-playbook -c
// local, the plugins that come with Rookery, the catalogue of what a
// profile can hold, the check of a profile, and the bundle Rookery builds
// for one apply and streams to the host.
//
// The role is in ansible/, embedded, and the built-in plugins in
// rookery/plugins, so a release carries what it applies.
package provision

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"

	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"

	builtin "github.com/aiviarium/rookery/rookery/plugins"
)

//go:embed all:ansible
var role embed.FS

// Role is the Ansible playbook and role, rooted at the playbook.
func Role() fs.FS {
	sub, err := fs.Sub(role, "ansible")
	if err != nil {
		panic(err)
	}
	return sub
}

// Host types an apply knows.
const (
	TypeManaged     = "managed"
	TypeNode        = "node"
	TypeWorkstation = "workstation"
)

// TypeInfo is a host type of the catalogue.
type TypeInfo struct {
	Type, Label, Description string
}

// Types are the host types.
func Types() []TypeInfo {
	return []TypeInfo{
		{TypeManaged, "Managed", "rookeryd and box only: sessions, files, units, logs, actions and secrets. Nothing is applied."},
		{TypeNode, "Node", "A server with no desktop or people's accounts: the base system and its plugin features, such as engines that host machines."},
		{TypeWorkstation, "Workstation", "A machine people and an agent work on: their accounts, what they work with, and the plugin features."},
	}
}

// Argument is a value a setting, a feature or a provisioner takes, as
// rookery.profiles@1 Argument describes it.
type Argument struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	// Kind is text, longText, secret, number, boolean, choice, size, path
	// or list.
	Kind     string `json:"kind"`
	Required bool   `json:"required,omitempty"`
	Default  any    `json:"default,omitempty"`
	Choices  []any  `json:"choices,omitempty"`
	// For is the host types a role setting applies to; empty: every one.
	For []string `json:"-"`
}

// RoleFacet is the facet document that holds the role's own settings,
// the struct Settings: each field a setting, with rookery.ui.* annotations
// like a feature's Config, and rookery.hostTypes for one that only some
// host types take.
func RoleFacet() *schema.Facet {
	roleOnce.Do(func() {
		ws := []any{TypeWorkstation}
		str, boolean := schema.Named(schema.TypeString), schema.Named(schema.TypeBool)
		fields := []schema.Field{
			roleField("timezone", str, "Time zone", "The host's time zone, such as Europe/Berlin.", "Etc/UTC", nil),
			roleField("securityUpdates", boolean, "Security updates", "Install Ubuntu's security updates every day, without rebooting.", true, nil),
			roleField("packages", schema.List(str), "Packages", "More Ubuntu packages to install.", []any{}, nil),
			roleField("agent", str, "Agent account", "The account the agent and sessions run as.", "agent", ws),
			roleField("operator", str, "Operator account", "The account people log in as, with sudo.", "ops", ws),
			roleField("agentPrivileges", str, "Agent's privileges", "What the agent may do as root: everything, install packages, or nothing.", "full", ws,
				"rookery.ui.choices", []any{"full", "limited", "none"}),
			roleField("operatorKeys", str, "Operator's SSH keys", "SSH public keys the operator logs in with, one a line.", "", ws,
				"rookery.ui.multiline", true),
		}
		for i := range fields {
			fields[i].Tag = uint64(i)
		}
		roleFacet = &schema.Facet{Name: "rookery.role", Version: "1.0.0",
			Types: []schema.TypeDef{{ID: 128, Kind: schema.KindStruct, Name: "Settings", Fields: fields, Annotations: schema.Annotations{}}}}
	})
	return roleFacet
}

var (
	roleOnce  sync.Once
	roleFacet *schema.Facet
)

func roleField(name string, t schema.TypeRef, label, help string, def any, hostTypes []any, more ...any) schema.Field {
	f := plugindef.ConfigField(name, t, label, def)
	add := func(k string, v any) {
		b, err := cbor.AppendValue(nil, v)
		if err != nil {
			panic(err)
		}
		f.Annotations[k] = b
	}
	add("rookery.ui.help", help)
	if hostTypes != nil {
		add("rookery.hostTypes", hostTypes)
	}
	for i := 0; i+1 < len(more); i += 2 {
		add(more[i].(string), more[i+1])
	}
	return f
}

// Settings are the role's own settings, the fields of RoleFacet's
// Settings. Each becomes the variable rookery_<name in snake case> of the
// apply.
func Settings() []Argument {
	f := RoleFacet()
	as, err := fieldArguments(&f.Types[0])
	if err != nil {
		panic(err)
	}
	for i, fd := range f.Types[0].Fields {
		if v, ok := plugindef.Annotation(fd.Annotations, "rookery.hostTypes"); ok {
			for _, t := range v.([]any) {
				as[i].For = append(as[i].For, t.(string))
			}
		}
	}
	return as
}

// setting finds a role setting.
func setting(name string) (Argument, bool) {
	for _, a := range Settings() {
		if a.Name == name {
			return a, true
		}
	}
	return Argument{}, false
}

// Var is the Ansible variable of a role setting: rookery_ and its name in
// snake case.
func Var(name string) string {
	var b strings.Builder
	b.WriteString("rookery_")
	for i, r := range name {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Feature is a host feature of a plugin, as its definition declares it.
type Feature struct {
	// ID is plugin/feature.
	ID          string
	Plugin      string
	Name        string
	Label       string
	Description string
	// Arguments are the fields of its Config, the values a profile gives
	// it.
	Arguments []Argument
	// Types are the host types it applies to.
	Types    []string
	Requires []string
	Packages []string
	Tasks    string
	Script   string
	Units    []string
	Guide    string
	// Offers are the provisioner types it offers once applied on a node,
	// without the plugin's id.
	Offers []string
}

// ForType reports whether the feature applies to a host type.
func (f Feature) ForType(t string) bool {
	for _, x := range f.Types {
		if x == t {
			return true
		}
	}
	return false
}

// Provisioner is a provisioner type a plugin's feature offers.
type Provisioner struct {
	// Type is plugin/id, such as incus/vm.
	Type        string
	ID          string
	Label       string
	Description string
}

// Plugin is a plugin as an apply sees it: its manifest, its definition
// and its files.
type Plugin struct {
	ID           string
	Version      string
	Name         string
	Description  string
	Features     []Feature
	Provisioners []Provisioner
	// Files are the plugin's files, rooted at its plugin.json.
	Files      fs.FS
	Manifest   *plugindef.Manifest
	Definition *plugindef.Definition
}

// NewPlugin is the plugin of a manifest, its definition and its files.
func NewPlugin(m *plugindef.Manifest, d *plugindef.Definition, files fs.FS) (*Plugin, error) {
	p := &Plugin{ID: m.ID, Version: m.Version, Name: m.Name, Description: m.Description, Files: files, Manifest: m, Definition: d}
	seen := map[string]bool{}
	for _, f := range d.Features {
		args, err := Arguments(f.Facet)
		if err != nil {
			return nil, fmt.Errorf("plugin %s: feature %s: %w", m.ID, f.ID, err)
		}
		ft := Feature{ID: m.ID + "/" + f.ID, Plugin: m.ID, Name: f.ID, Label: f.Label, Description: f.Description, Arguments: args,
			Types: f.HostTypes, Requires: f.Requires, Packages: f.Packages, Tasks: f.Tasks, Script: f.Script, Units: f.Units, Guide: f.Guide}
		for _, o := range f.Offers {
			ft.Offers = append(ft.Offers, o.Type)
			if !seen[o.Type] {
				seen[o.Type] = true
				p.Provisioners = append(p.Provisioners, Provisioner{Type: m.ID + "/" + o.Type, ID: o.Type, Label: o.Label, Description: o.Description})
			}
		}
		p.Features = append(p.Features, ft)
	}
	return p, nil
}

// Arguments are the fields of a feature's Config as arguments: a string
// with rookery.ui.choices is a choice, with rookery.ui.secret a secret; a
// field without a default and not optional is required.
func Arguments(f *schema.Facet) ([]Argument, error) {
	cfg := plugindef.ConfigType(f)
	if cfg == nil {
		return nil, fmt.Errorf("the facet has no Config")
	}
	return fieldArguments(cfg)
}

// fieldArguments are a struct's fields as arguments.
func fieldArguments(cfg *schema.TypeDef) ([]Argument, error) {
	var out []Argument
	for _, fd := range cfg.Fields {
		if fd.Removed() {
			continue
		}
		t := fd.Type
		opt := fd.Optional()
		if t.Kind == schema.RefOptional {
			t, opt = *t.Elem, true
		}
		a := Argument{Name: fd.Name, Label: plugindef.AnnotationText(fd.Annotations, "rookery.ui.label"),
			Description: plugindef.AnnotationText(fd.Annotations, "rookery.ui.help")}
		if a.Label == "" {
			a.Label = fd.Name
		}
		if v, ok := plugindef.Annotation(fd.Annotations, "rookery.ui.default"); ok {
			a.Default = v
		}
		a.Required = !opt && a.Default == nil
		switch {
		case t.Kind == schema.RefList && t.Elem.Kind == schema.RefNamed && t.Elem.ID == schema.TypeString:
			a.Kind = "list"
		case t.Kind != schema.RefNamed:
			return nil, fmt.Errorf("config %s: a config field is a string, a number, a bool or a list of strings", fd.Name)
		case t.ID == schema.TypeBool:
			a.Kind = "boolean"
		case t.ID == schema.TypeInt || t.ID == schema.TypeUint || t.ID == schema.TypeFloat64:
			a.Kind = "number"
		case t.ID == schema.TypeString:
			a.Kind = "text"
			if b, _ := plugindef.Annotation(fd.Annotations, "rookery.ui.multiline"); b == true {
				a.Kind = "longText"
			}
			if b, _ := plugindef.Annotation(fd.Annotations, "rookery.ui.secret"); b == true {
				a.Kind = "secret"
			}
			if l, ok := plugindef.Annotation(fd.Annotations, "rookery.ui.choices"); ok {
				if cs, ok := l.([]any); ok {
					a.Kind, a.Choices = "choice", cs
				}
			}
		default:
			return nil, fmt.Errorf("config %s: a config field is a string, a number, a bool or a list of strings", fd.Name)
		}
		out = append(out, a)
	}
	return out, nil
}

// Builtin are the plugins that come with Rookery, by id.
func Builtin() (map[string]*Plugin, error) {
	out := map[string]*Plugin{}
	for _, id := range builtin.IDs() {
		files, err := builtin.Files(id)
		if err != nil {
			return nil, err
		}
		raw, err := fs.ReadFile(files, "plugin.json")
		if err != nil {
			return nil, err
		}
		m, err := plugindef.ParseManifest(raw)
		if err != nil {
			return nil, fmt.Errorf("built-in plugin %s: %w", id, err)
		}
		b, err := builtin.Definition(id)
		if err != nil {
			return nil, fmt.Errorf("built-in plugin %s: %w", id, err)
		}
		d, err := plugindef.DecodeDefinition(b)
		if err != nil {
			return nil, fmt.Errorf("built-in plugin %s: %w", id, err)
		}
		p, err := NewPlugin(m, d, files)
		if err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, nil
}

// Catalogue is what a profile can hold.
type Catalogue struct {
	Types    []TypeInfo
	Settings []Argument
	Features []Feature
}

// NewCatalogue lists the features of the plugins, by id.
func NewCatalogue(plugins map[string]*Plugin) Catalogue {
	c := Catalogue{Types: Types(), Settings: Settings()}
	for _, p := range plugins {
		c.Features = append(c.Features, p.Features...)
	}
	sort.Slice(c.Features, func(i, j int) bool { return c.Features[i].ID < c.Features[j].ID })
	return c
}

// Feature finds a feature.
func (c Catalogue) Feature(id string) (Feature, bool) {
	for _, f := range c.Features {
		if f.ID == id {
			return f, true
		}
	}
	return Feature{}, false
}
