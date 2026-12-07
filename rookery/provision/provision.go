// Package provision is what an apply is made of (spec: rookery.applying): the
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

	"github.com/aiviarium/rookery/rookery/plugindef"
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
	TypeNest        = "nest"
	TypeWorkstation = "workstation"
)

// TypeInfo is a host type of the catalogue.
type TypeInfo struct {
	Type, Label, Description string
}

// Types are the host types.
func Types() []TypeInfo {
	return []TypeInfo{
		{TypeManaged, "Managed", "Sessions, files, logs and actions. Nothing is applied."},
		{TypeNest, "Nest", "A server that hosts machines, with Incus or Docker."},
		{TypeWorkstation, "Workstation", "A machine people and an agent work on, with a desktop and tools."},
	}
}

// RoleFacet is the facet document that holds the role's own settings,
// the struct Settings: each field a setting, with rookery.ui.* annotations
// like a feature's Config, and rookery.hostTypes for one that only some
// host types take.
func RoleFacet() *schema.Facet {
	roleOnce.Do(func() {
		ws := []any{TypeWorkstation}
		str, boolean := schema.Named(schema.TypeString), schema.Named(schema.TypeBool)
		integer := schema.Named(schema.TypeInt)
		fields := []schema.Field{
			roleField("timezone", str, "Time zone", "The host's time zone, such as Europe/Berlin.", "Etc/UTC", nil),
			roleField("securityUpdates", boolean, "Security updates", "Install Ubuntu's security updates every day, without rebooting.", true, nil),
			roleField("packages", schema.Named(131), "Packages", "More packages to install: apt, npm and pipx ids to add or remove.", map[string]any{"add": []any{}, "remove": []any{}}, nil,
				"rookery.ui.packages", map[string]any{"sources": []any{"apt", "npm", "pipx"}, "defaults": []any{}}),
			roleField("queueTiers", schema.MapOf(str, integer), "Queue tiers", "How many commands of each tier of the heavy-command queue run at once, such as heavy 2 and medium 4. Empty: rookeryd sizes heavy for a quarter of the processors and medium for half.", map[string]any{}, nil),
			roleField("queueMaxTimeout", integer, "Queue's longest timeout", "The longest a queued command may run, in minutes.", int64(120), nil),
			roleField("openRules", schema.List(schema.Named(129)), "Browser sign-in rules", "Where a URL a program on the host asks to open goes, as {match, to}: match is a regular expression and to is desktop or user, and the first match wins. Empty: Rookery sends sign-ins to the user and opens the rest on the desktop.", []any{}, nil),
			roleField("windowRules", schema.List(schema.Named(130)), "Window rules", "The windows the desktop acts on, as rules with a regular expression for the window's class, title or program, an action of dismiss, close, accept or leave, and optional keys and name. The built-in defaults dismiss crash reporters and update notices.", []any{}, nil),
			roleField("agent", str, "Agent account", "The account the agent and sessions run as.", "agent", ws),
			roleField("operator", str, "Operator account", "The account people log in as, with sudo.", "ops", ws),
			roleField("agentPrivileges", str, "Agent's privileges", "What the agent may do as root: everything, install packages, or nothing.", "full", ws,
				"rookery.ui.choices", []any{"full", "limited", "none"}),
			roleField("operatorKeys", str, "Operator's SSH keys", "SSH public keys the operator logs in with, one a line.", "", ws,
				"rookery.ui.multiline", true),
			roleField("agentMemoryHigh", str, "Agent's memory soft limit", "Above this much memory, a percentage of the host's or a size such as 12G, the kernel slows all of the agent's work and reclaims from it.", "85%", ws),
			roleField("agentMemoryMax", str, "Agent's memory hard limit", "The most memory all of the agent's work may use together, a percentage of the host's or a size such as 14G. Past it the kernel ends its processes, not the host's.", "92%", ws),
			roleField("zram", str, "Compressed swap", "Swap in compressed memory (zram): auto adds it to a host with no swap, on always does, off removes its configuration.", "auto", nil,
				"rookery.ui.choices", []any{"auto", "on", "off"}),
		}
		for i := range fields {
			fields[i].Tag = uint64(i)
		}
		openRule := schema.TypeDef{ID: 129, Kind: schema.KindStruct, Name: "OpenRule", Fields: []schema.Field{
			roleField("match", str, "Match", "A regular expression the URL matches.", "", nil),
			roleField("to", str, "Goes to", "Where a matching URL goes: the host's desktop or the user.", "desktop", nil,
				"rookery.ui.choices", []any{"desktop", "user"}),
		}}
		for i := range openRule.Fields {
			openRule.Fields[i].Tag = uint64(i)
		}
		rules := []schema.Field{
			roleField("class", schema.Optional(str), "Class", "A regular expression over the window's WM_CLASS, its instance or its class.", nil, nil),
			roleField("title", schema.Optional(str), "Title", "A regular expression over the window's title.", nil, nil),
			roleField("program", schema.Optional(str), "Program", "A regular expression over the program that owns the window.", nil, nil),
			roleField("action", str, "Action", "What to do with the window.", nil, nil,
				"rookery.ui.choices", []any{"dismiss", "close", "accept", "leave"}),
			roleField("keys", schema.Optional(str), "Keys", "The key chord accept presses: Return when empty.", nil, nil),
			roleField("name", schema.Optional(str), "Name", "What to call the rule in its log and event.", nil, nil),
		}
		for i := range rules {
			rules[i].Tag = uint64(i)
		}
		// The extra packages a profile installs: the same selection a
		// feature's packages() field holds, with no defaults.
		selection := schema.TypeDef{ID: 131, Kind: schema.KindStruct, Name: "PackageSelection", Fields: []schema.Field{
			roleField("add", schema.List(str), "Add", "Package ids to install, such as apt:gimp, npm:@biomejs/biome or pipx:ocrmypdf.", nil, nil),
			roleField("remove", schema.List(str), "Remove", "Package ids the profile adds that are not installed.", nil, nil),
		}}
		for i := range selection.Fields {
			selection.Fields[i].Tag = uint64(i)
		}
		roleFacet = &schema.Facet{Name: "rookery.role", Version: "1.0.0", Types: []schema.TypeDef{
			{ID: 128, Kind: schema.KindStruct, Name: "Settings", Fields: fields, Annotations: schema.Annotations{}},
			openRule,
			{ID: 130, Kind: schema.KindStruct, Name: "WindowRule", Fields: rules, Annotations: schema.Annotations{}},
			selection,
		}}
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

// roleSettings is the role's struct Settings.
func roleSettings() *schema.TypeDef { return &RoleFacet().Types[0] }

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
	// Facet is its Sparrow facet document: its struct Config is what a
	// profile's config of the feature is.
	Facet *schema.Facet
	// Types are the host types it applies to.
	Types []string
	// Recommended are the types it is on by default for, in a new profile.
	Recommended []string
	Requires    []string
	Packages    []string
	Tasks       string
	Script      string
	Units       []string
	Guide       string
	// Offers are the provisioner types it offers once applied on a nest,
	// without the plugin's id.
	Offers []string
	// Secrets are the secrets it declares, kept sealed apart from config.
	Secrets []plugindef.FeatureSecret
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
	// Source is where the accepted code came from; its tasks read it as
	// rookery_plugin_source_*.
	Source Source
}

// Source is the plugin source a plugin was installed from, and the commit
// of it that an admin accepted. A feature's tasks deploy the code of that
// commit and no other, so the commit is never a setting of the feature.
type Source struct {
	// Kind is builtin, folder or git.
	Kind string `json:"kind"`
	// Location is the repository's URL, or the folder's path on the
	// server's machine (a host cannot read that one); "rookery" for the
	// built-in plugins.
	Location string `json:"location"`
	// Commit is the accepted commit: a git commit, or sha256:HEX of a
	// folder's files. The built-in plugins have none, as they come with
	// the release.
	Commit string `json:"commit,omitempty"`
	// Version, Release and SHA256 are those of the release the commit is,
	// for a git source that follows releases: the release's version, the
	// address of its files with a / at its end, and the SHA-256 in hex of
	// each file by name, from its SHA256SUMS as it was when the source was
	// checked.
	Version string            `json:"version,omitempty"`
	Release string            `json:"release,omitempty"`
	SHA256  map[string]string `json:"sha256,omitempty"`
}

// NewPlugin is the plugin of a manifest, its definition and its files.
func NewPlugin(m *plugindef.Manifest, d *plugindef.Definition, files fs.FS) (*Plugin, error) {
	p := &Plugin{ID: m.ID, Version: m.Version, Name: m.Name, Description: m.Description, Files: files, Manifest: m, Definition: d}
	seen := map[string]bool{}
	for _, f := range d.Features {
		if plugindef.ConfigType(f.Facet) == nil {
			return nil, fmt.Errorf("plugin %s: feature %s: its facet has no struct Config", m.ID, f.ID)
		}
		ft := Feature{ID: m.ID + "/" + f.ID, Plugin: m.ID, Name: f.ID, Label: f.Label, Description: f.Description, Facet: f.Facet,
			Types: f.HostTypes, Recommended: f.Recommended, Requires: f.Requires, Packages: f.Packages, Tasks: f.Tasks, Script: f.Script, Units: f.Units, Guide: f.Guide,
			Secrets: f.Secrets}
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
		p.Source = Source{Kind: "builtin", Location: "rookery"}
		out[id] = p
	}
	return out, nil
}

// Catalogue is what a profile can hold: the host types and the
// features. The role's settings are RoleFacet's.
type Catalogue struct {
	Types    []TypeInfo
	Features []Feature
}

// NewCatalogue lists the features of the plugins, by id.
func NewCatalogue(plugins map[string]*Plugin) Catalogue {
	c := Catalogue{Types: Types()}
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
