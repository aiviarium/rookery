// Package provision is what an apply is made of (plan section 8): the
// Ansible role that rookeryd runs on the host with ansible-playbook -c
// local, the plugins that come with Rookery, the catalogue of what a
// profile can hold, the check of a profile, and the bundle Rookery builds
// for one apply and streams to the host.
//
// The role is in ansible/ and the built-in plugins in builtin/ (made by
// make builtin-plugins from plugins/rookery); both are embedded, so a
// release carries what it applies.
package provision

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
)

//go:embed all:ansible
var role embed.FS

//go:embed all:builtin
var builtin embed.FS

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

// Settings are the role's own settings. Each becomes the variable
// rookery_<name in snake case> of the apply.
func Settings() []Argument {
	ws := []string{TypeWorkstation}
	return []Argument{
		{Name: "timezone", Label: "Time zone", Description: "The host's time zone, such as Europe/Berlin.", Kind: "text", Default: "Etc/UTC"},
		{Name: "securityUpdates", Label: "Security updates", Description: "Install Ubuntu's security updates every day, without rebooting.", Kind: "boolean", Default: true},
		{Name: "packages", Label: "Packages", Description: "More Ubuntu packages to install.", Kind: "list"},
		{Name: "agent", Label: "Agent account", Description: "The account the agent and sessions run as.", Kind: "text", Default: "agent", For: ws},
		{Name: "operator", Label: "Operator account", Description: "The account people log in as, with sudo.", Kind: "text", Default: "ops", For: ws},
		{Name: "agentPrivileges", Label: "Agent's privileges", Description: "What the agent may do as root: everything, install packages, or nothing.",
			Kind: "choice", Default: "full", Choices: []any{"full", "limited", "none"}, For: ws},
		{Name: "operatorKeys", Label: "Operator's SSH keys", Description: "SSH public keys the operator logs in with, one a line.", Kind: "longText", For: ws},
	}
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

// Feature is a host feature of a plugin.
type Feature struct {
	// ID is plugin/feature.
	ID          string
	Plugin      string
	Name        string
	Label       string
	Description string
	Arguments   []Argument
	// Types are the host types it applies to (default workstation).
	Types    []string
	Requires []string
	// Offers are the provisioner types it offers once applied on a node.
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

// Provisioner is a provisioner type a plugin declares.
type Provisioner struct {
	// Type is plugin/id, such as incus/vm.
	Type        string
	ID          string
	Label       string
	Description string
}

// Plugin is a plugin's folder as an apply sees it: its manifest and its
// files.
type Plugin struct {
	ID           string
	Version      string
	Name         string
	Description  string
	Features     []Feature
	Provisioners []Provisioner
	// Halves says it has a host or a client half, or data, which only the
	// plugin runtime (the extension host) installs.
	Halves bool
	// Files are the plugin's files, rooted at its plugin.json.
	Files    fs.FS
	Manifest []byte
}

var pluginID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// ReadPlugin reads a plugin's folder.
func ReadPlugin(files fs.FS) (*Plugin, error) {
	b, err := fs.ReadFile(files, "plugin.json")
	if err != nil {
		return nil, fmt.Errorf("no plugin.json: %w", err)
	}
	var m struct {
		ID, Version, Name, Description string
		Host, Client                   string
		Contributes                    struct {
			HostFeatures []struct {
				ID, Label, Description, Summary string
				Arguments                       []Argument
				Types, Requires, Offers         []string
				Tasks                           string
			} `json:"hostFeatures"`
			Provisioners []struct{ ID, Label, Description string } `json:"provisioners"`
			Collections  json.RawMessage                           `json:"collections"`
		} `json:"contributes"`
		Database json.RawMessage `json:"database"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("plugin.json: %w", err)
	}
	if !pluginID.MatchString(m.ID) || m.ID == "rookery" {
		return nil, fmt.Errorf("plugin.json: the id %q is not lowercase letters, digits and -, starting with a letter", m.ID)
	}
	if m.Version == "" {
		return nil, fmt.Errorf("plugin %s: plugin.json has no version", m.ID)
	}
	p := &Plugin{ID: m.ID, Version: m.Version, Name: m.Name, Description: m.Description, Files: files, Manifest: b,
		Halves: m.Host != "" || m.Client != "" || len(m.Contributes.Collections) > 0 || len(m.Database) > 0}
	if p.Name == "" {
		p.Name = m.ID
	}
	for _, f := range m.Contributes.HostFeatures {
		if !regexp.MustCompile(`^[a-z][a-z0-9_-]*$`).MatchString(f.ID) {
			return nil, fmt.Errorf("plugin %s: the feature id %q is not lowercase letters, digits, - and _", m.ID, f.ID)
		}
		desc := f.Description
		if desc == "" {
			desc = f.Summary
		}
		types := f.Types
		if len(types) == 0 {
			types = []string{TypeWorkstation}
		}
		label := f.Label
		if label == "" {
			label = m.ID + "/" + f.ID
		}
		p.Features = append(p.Features, Feature{ID: m.ID + "/" + f.ID, Plugin: m.ID, Name: f.ID, Label: label, Description: desc,
			Arguments: f.Arguments, Types: types, Requires: f.Requires, Offers: f.Offers})
	}
	for _, pr := range m.Contributes.Provisioners {
		p.Provisioners = append(p.Provisioners, Provisioner{Type: m.ID + "/" + pr.ID, ID: pr.ID, Label: pr.Label, Description: pr.Description})
	}
	return p, nil
}

// Builtin are the plugins that come with Rookery, by id.
func Builtin() (map[string]*Plugin, error) {
	out := map[string]*Plugin{}
	ents, err := fs.ReadDir(builtin, "builtin")
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		sub, err := fs.Sub(builtin, "builtin/"+e.Name())
		if err != nil {
			return nil, err
		}
		p, err := ReadPlugin(sub)
		if err != nil {
			return nil, fmt.Errorf("built-in plugin %s: %w", e.Name(), err)
		}
		out[p.ID] = p
	}
	return out, nil
}

// BuiltinFS is the built-in plugins' folders, one per id.
func BuiltinFS() fs.FS {
	sub, err := fs.Sub(builtin, "builtin")
	if err != nil {
		panic(err)
	}
	return sub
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
