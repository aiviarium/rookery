package plugindef

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Definition is what a plugin's plugin.ts evaluates to, as Go reads it:
// rookery.plugin@2 PluginDefinition. Encoded is the value as the sandbox
// encoded it, which Rookery stores and hands on.
type Definition struct {
	Features []Feature
	Migrates bool
	// Interfaces are the interface documents its services implement. They
	// go to a host with the features that have a service, and the host's
	// node brings them to the hub with the service's facets.
	Interfaces []InterfaceDoc
	// CatalogueFile is the file in the plugin's folder that holds its
	// package catalogue, and Catalogue its entries, read when the plugin
	// is evaluated.
	CatalogueFile string
	Catalogue     []PackageEntry
	// PlatformParts are what plugin.ts still declares of the parts the
	// platform kept for plugins (collections, settings, spaceKinds,
	// migrateData), as the sandbox found them. Rookery refuses such a
	// plugin; see PlatformPartsProblem. They are not in Encoded.
	PlatformParts []string

	Encoded []byte
}

// PlatformPartsReason is the reason Rookery refuses a plugin whose
// plugin.ts still declares platform parts.
const PlatformPartsReason = "plugins.platform_parts"

// PlatformPartsProblem says why Rookery refuses the definition for the
// platform parts it declares, or "".
func (d *Definition) PlatformPartsProblem() string {
	if len(d.PlatformParts) == 0 {
		return ""
	}
	return fmt.Sprintf("it declares %s, which Rookery no longer keeps for plugins (%s)", strings.Join(d.PlatformParts, ", "), PlatformPartsReason)
}

// Feature is a host feature of a definition.
type Feature struct {
	ID          string
	Label       string
	Description string
	HostTypes   []string
	// Recommended are the host types it is on by default for, in a new
	// profile: some of HostTypes.
	Recommended []string
	Requires    []string
	Packages    []string
	Tasks       string
	Script      string
	Units       []string
	Guide       string
	Offers      []Offer
	// Ports are the ports on the host's loopback its services listen on,
	// which Network.connect reaches.
	Ports []Port
	// Facet is the feature's facet document: the struct type Config and
	// the service Actions.
	Facet *schema.Facet
	// Secrets are the secrets it declares, kept sealed apart from config
	// and delivered with the apply.
	Secrets []FeatureSecret
	// Service is the program rookeryd keeps running for it, or nil.
	Service *Service
}

// FeatureSecret is a secret a feature declares.
type FeatureSecret struct {
	Name, Label, Help, File, Mode string
}

// Offer is a provisioner type a feature offers.
type Offer struct {
	Type, Label, Description string
}

// Port is a port on the host's loopback a feature declares. Protocol is
// rdp, vnc, http or tcp.
type Port struct {
	Port                  uint64
	Name, Label, Protocol string
}

var (
	portName          = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	protocols         = map[string]bool{"rdp": true, "vnc": true, "http": true, "tcp": true}
	secretName        = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	secretMode        = regexp.MustCompile(`^0[0-7]{3}$`)
	maxFeatureSecrets = 20
)

var (
	sandboxOnce  sync.Once
	sandboxTypes *sval.Types
	sandboxCodec *value.Codec
)

// SandboxTypes are the types of rookery.plugin, the sandbox's interface.
func SandboxTypes() (*sval.Types, *value.Codec) {
	sandboxOnce.Do(func() {
		f := conform.Facet(interfaces.Plugin, "rookery.plugin")
		f.ID = 16
		sandboxTypes = sval.New(f)
		c, err := value.New(f)
		if err != nil {
			panic(err)
		}
		sandboxCodec = c
	})
	return sandboxTypes, sandboxCodec
}

// TypeOf is a reference to a type of rookery.plugin by name.
func TypeOf(t *sval.Types, name string) schema.TypeRef {
	for _, td := range t.Facet().Types {
		if td.Name == name {
			return schema.Named(td.ID)
		}
	}
	panic("plugins: rookery.plugin has no type " + name)
}

var featureID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)

// DecodeDefinition reads an encoded definition and checks it.
func DecodeDefinition(b []byte) (*Definition, error) {
	t, c := SandboxTypes()
	v, err := c.Decode(TypeOf(t, "PluginDefinition"), b)
	if err != nil {
		return nil, fmt.Errorf("the definition: %v: %w", err, rk.ErrInvalid)
	}
	d, err := definitionIn(t, v)
	if err != nil {
		return nil, fmt.Errorf("the definition: %v: %w", err, rk.ErrInvalid)
	}
	d.Encoded = append([]byte(nil), b...)
	return d, nil
}

func strs(l []any) []string {
	out := make([]string, 0, len(l))
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func definitionIn(t *sval.Types, v any) (*Definition, error) {
	m, err := t.Fields("PluginDefinition", v)
	if err != nil {
		return nil, err
	}
	d := &Definition{}
	d.Migrates, _ = m["migrates"].(bool)
	seen := map[string]bool{}
	for _, x := range sval.List(m, "features") {
		f, err := FeatureIn(t, x)
		if err != nil {
			return nil, err
		}
		if seen[f.ID] {
			return nil, fmt.Errorf("two features are named %s", f.ID)
		}
		seen[f.ID] = true
		d.Features = append(d.Features, f)
	}
	// A secret's task variable is named for the plugin and the secret only,
	// and a config field of the same name would be stored in the clear, so
	// neither may repeat across the plugin's features.
	secretOwners := map[string]string{}
	for _, f := range d.Features {
		for _, s := range f.Secrets {
			if owner, ok := secretOwners[s.Name]; ok {
				return nil, fmt.Errorf("the features %s and %s both declare the secret %s", owner, f.ID, s.Name)
			}
			secretOwners[s.Name] = f.ID
		}
	}
	for _, f := range d.Features {
		for _, fd := range ConfigType(f.Facet).Fields {
			if fd.Removed() {
				continue
			}
			if owner, ok := secretOwners[fd.Name]; ok {
				return nil, fmt.Errorf("the secret %s of %s is a config field of %s", fd.Name, owner, f.ID)
			}
		}
	}
	if d.Interfaces, err = interfacesIn(t, sval.List(m, "interfaces")); err != nil {
		return nil, err
	}
	if raw, ok := m["catalogue"]; ok && raw != nil {
		if d.CatalogueFile, d.Catalogue, err = catalogueIn(t, raw); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// FeatureIn reads a FeatureDefinition value of a facet that has
// rookery.plugin@2's library types, such as rookery.host@1's, and checks it.
func FeatureIn(t *sval.Types, v any) (Feature, error) {
	fm, err := t.Fields("FeatureDefinition", v)
	if err != nil {
		return Feature{}, err
	}
	f := Feature{ID: sval.String(fm, "id"), Label: sval.String(fm, "label"), Description: sval.String(fm, "description"),
		Requires: strs(sval.List(fm, "requires")), Packages: strs(sval.List(fm, "packages")), Tasks: sval.String(fm, "tasks"),
		Script: sval.String(fm, "script"), Units: strs(sval.List(fm, "units")), Guide: sval.String(fm, "guide")}
	if !featureID.MatchString(f.ID) {
		return Feature{}, fmt.Errorf("the feature id %q is not lowercase letters, digits, - and _", f.ID)
	}
	for _, h := range sval.List(fm, "hostTypes") {
		f.HostTypes = append(f.HostTypes, t.EnumName(h))
	}
	for _, h := range sval.List(fm, "recommended") {
		r := t.EnumName(h)
		if !slices.Contains(f.HostTypes, r) {
			return Feature{}, fmt.Errorf("feature %s: it is recommended for a %s, which is not one of its host types", f.ID, r)
		}
		f.Recommended = append(f.Recommended, r)
	}
	for _, o := range sval.List(fm, "offers") {
		om, err := t.Fields("Offer", o)
		if err != nil {
			return Feature{}, err
		}
		f.Offers = append(f.Offers, Offer{Type: sval.String(om, "type"), Label: sval.String(om, "label"), Description: sval.String(om, "description")})
	}
	names := map[string]bool{}
	for _, x := range sval.List(fm, "ports") {
		pm, err := t.Fields("PortDefinition", x)
		if err != nil {
			return Feature{}, err
		}
		p := Port{Port: sval.Uint(pm, "port"), Name: sval.String(pm, "name"), Label: sval.String(pm, "label"), Protocol: sval.String(pm, "protocol")}
		if p.Protocol == "" {
			p.Protocol = "tcp"
		}
		switch {
		case p.Port < 1 || p.Port > 65535:
			return Feature{}, fmt.Errorf("feature %s: the port %d is not from 1 to 65535", f.ID, p.Port)
		case !portName.MatchString(p.Name):
			return Feature{}, fmt.Errorf("feature %s: the port name %q is not lowercase letters, digits and -", f.ID, p.Name)
		case names[p.Name]:
			return Feature{}, fmt.Errorf("feature %s: two ports are named %s", f.ID, p.Name)
		case !protocols[p.Protocol]:
			return Feature{}, fmt.Errorf("feature %s: the port %s speaks %q, not rdp, vnc, http or tcp", f.ID, p.Name, p.Protocol)
		}
		names[p.Name] = true
		f.Ports = append(f.Ports, p)
	}
	b, _ := fm["facet"].([]byte)
	fac, err := schema.DecodeFacet(b)
	if err != nil {
		return Feature{}, fmt.Errorf("feature %s: its facet: %v", f.ID, err)
	}
	f.Facet = fac
	cfg := ConfigType(fac)
	if cfg == nil {
		return Feature{}, fmt.Errorf("feature %s: its facet has no struct Config", f.ID)
	}
	for _, fd := range cfg.Fields {
		if fd.Removed() {
			continue
		}
		if b, _ := Annotation(fd.Annotations, "rookery.ui.secret"); b == true {
			return Feature{}, fmt.Errorf("feature %s: a secret is declared under secrets, not in config: %s", f.ID, fd.Name)
		}
	}
	secretNames := map[string]bool{}
	for _, x := range sval.List(fm, "secrets") {
		sm, err := t.Fields("FeatureSecret", x)
		if err != nil {
			return Feature{}, err
		}
		s := FeatureSecret{Name: sval.String(sm, "name"), Label: sval.String(sm, "label"), Help: sval.String(sm, "help"),
			File: sval.String(sm, "file"), Mode: sval.String(sm, "mode")}
		switch {
		case !secretName.MatchString(s.Name):
			return Feature{}, fmt.Errorf("feature %s: the secret name %q is not lowercase letters, digits and _", f.ID, s.Name)
		case secretNames[s.Name]:
			return Feature{}, fmt.Errorf("feature %s: two secrets are named %s", f.ID, s.Name)
		case s.Label == "":
			return Feature{}, fmt.Errorf("feature %s: the secret %s has no label", f.ID, s.Name)
		case s.Mode == "":
			s.Mode = "0600"
		case !secretMode.MatchString(s.Mode):
			return Feature{}, fmt.Errorf("feature %s: the mode of the secret %s is %q, not four octal digits", f.ID, s.Name, s.Mode)
		}
		secretNames[s.Name] = true
		f.Secrets = append(f.Secrets, s)
	}
	if len(f.Secrets) > maxFeatureSecrets {
		return Feature{}, fmt.Errorf("feature %s: it declares %d secrets, at most %d", f.ID, len(f.Secrets), maxFeatureSecrets)
	}
	if f.Service, err = serviceIn(t, f.ID, fm["service"]); err != nil {
		return Feature{}, err
	}
	return f, nil
}

// Value is the feature as a FeatureDefinition value of a facet that has
// rookery.plugin@2's library types.
func (f Feature) Value(t *sval.Types) (value.Struct, error) {
	fb, err := f.Facet.Encode()
	if err != nil {
		return nil, fmt.Errorf("feature %s: %w", f.ID, err)
	}
	types := []any{}
	for _, h := range f.HostTypes {
		types = append(types, t.Enum("HostType."+h))
	}
	offers := []any{}
	for _, o := range f.Offers {
		om := map[string]any{"type": o.Type, "label": o.Label}
		if o.Description != "" {
			om["description"] = o.Description
		}
		offers = append(offers, t.MustStruct("Offer", om))
	}
	fm := map[string]any{"id": f.ID, "label": f.Label, "hostTypes": types, "requires": anys(f.Requires),
		"packages": anys(f.Packages), "units": anys(f.Units), "offers": offers, "facet": fb}
	if len(f.Recommended) > 0 {
		rs := []any{}
		for _, h := range f.Recommended {
			rs = append(rs, t.Enum("HostType."+h))
		}
		fm["recommended"] = rs
	}
	if len(f.Secrets) > 0 {
		secrets := []any{}
		for _, s := range f.Secrets {
			sm := map[string]any{"name": s.Name, "label": s.Label}
			for k, v := range map[string]string{"help": s.Help, "file": s.File, "mode": s.Mode} {
				if v != "" {
					sm[k] = v
				}
			}
			secrets = append(secrets, t.MustStruct("FeatureSecret", sm))
		}
		fm["secrets"] = secrets
	}
	if len(f.Ports) > 0 {
		ports := []any{}
		for _, p := range f.Ports {
			pm := map[string]any{"port": p.Port, "name": p.Name, "label": p.Label}
			if p.Protocol != "" {
				pm["protocol"] = p.Protocol
			}
			ports = append(ports, t.MustStruct("PortDefinition", pm))
		}
		fm["ports"] = ports
	}
	for k, v := range map[string]string{"description": f.Description, "tasks": f.Tasks, "script": f.Script, "guide": f.Guide} {
		if v != "" {
			fm[k] = v
		}
	}
	if f.Service != nil {
		sv, err := f.Service.value(t)
		if err != nil {
			return nil, fmt.Errorf("feature %s: %w", f.ID, err)
		}
		fm["service"] = sv
	}
	return t.Struct("FeatureDefinition", fm)
}

// Value is the definition as a value of rookery.plugin's (and
// rookery.plugins's) PluginDefinition, for a facet's output.
func (d *Definition) Value() (any, error) {
	t, c := SandboxTypes()
	return c.Decode(TypeOf(t, "PluginDefinition"), d.Encoded)
}

// Feature finds a feature by id.
func (d *Definition) Feature(id string) (Feature, bool) {
	for _, f := range d.Features {
		if f.ID == id {
			return f, true
		}
	}
	return Feature{}, false
}

// ConfigType is the struct Config of a feature's facet, or nil.
func ConfigType(f *schema.Facet) *schema.TypeDef {
	for i := range f.Types {
		if f.Types[i].Name == "Config" && f.Types[i].Kind == schema.KindStruct {
			return &f.Types[i]
		}
	}
	return nil
}

// Actions are the methods of a feature's service Actions.
func (f Feature) Actions() []schema.Method {
	for _, s := range f.Facet.Services {
		if s.Name == "Actions" {
			return s.Methods
		}
	}
	return nil
}

// Annotation reads a CBOR annotation as a Go value (text, bool, numbers,
// lists, maps); ok is false when it is absent or does not decode.
func Annotation(a schema.Annotations, key string) (any, bool) {
	raw, ok := a[key]
	if !ok {
		return nil, false
	}
	v, err := cbor.Decode(raw, cbor.Options{})
	if err != nil {
		return nil, false
	}
	return plain(v), true
}

// plain turns a CBOR tree into the values a profile holds: int64 for
// integers, []any and map[string]any.
func plain(v any) any {
	switch x := v.(type) {
	case uint64:
		if x <= 1<<63-1 {
			return int64(x)
		}
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	case cbor.Map:
		out := map[string]any{}
		for _, p := range x {
			if k, ok := p.Key.(string); ok {
				out[k] = plain(p.Value)
			}
		}
		return out
	}
	return v
}

// AnnotationText is a text annotation, or "".
func AnnotationText(a schema.Annotations, key string) string {
	v, _ := Annotation(a, key)
	s, _ := v.(string)
	return s
}

// Provisioners are the provisioner types the features offer, as
// plugin/type, sorted.
func (d *Definition) Provisioners(plugin string) []string {
	var out []string
	for _, f := range d.Features {
		for _, o := range f.Offers {
			out = append(out, plugin+"/"+o.Type)
		}
	}
	sort.Strings(out)
	return out
}

// Encode encodes a definition written in Go, such as a fake's, and sets
// Encoded.
func (d *Definition) Encode() ([]byte, error) {
	t, c := SandboxTypes()
	features := []any{}
	for _, f := range d.Features {
		fs, err := f.Value(t)
		if err != nil {
			return nil, err
		}
		features = append(features, fs)
	}
	m := map[string]any{"features": features, "migrates": d.Migrates}
	if len(d.Interfaces) > 0 {
		docs := []any{}
		for _, i := range d.Interfaces {
			docs = append(docs, t.MustStruct("InterfaceDocument", map[string]any{"file": i.File, "document": i.Document}))
		}
		m["interfaces"] = docs
	}
	if d.CatalogueFile != "" || len(d.Catalogue) > 0 {
		cat, err := CatalogueValue(t, d.CatalogueFile, d.Catalogue)
		if err != nil {
			return nil, err
		}
		m["catalogue"] = cat
	}
	v, err := t.Struct("PluginDefinition", m)
	if err != nil {
		return nil, err
	}
	b, err := c.Encode(TypeOf(t, "PluginDefinition"), v)
	if err != nil {
		return nil, err
	}
	d.Encoded = b
	return b, nil
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// ConfigField is a field of a feature's Config with rookery.ui.label and,
// unless def is nil, rookery.ui.default, for definitions written in Go.
func ConfigField(name string, t schema.TypeRef, label string, def any) schema.Field {
	a := schema.Annotations{"rookery.ui.label": cbor.AppendText(nil, label)}
	if def != nil {
		b, err := cbor.AppendValue(nil, def)
		if err != nil {
			panic(err)
		}
		a["rookery.ui.default"] = b
	}
	return schema.Field{Name: name, Type: t, Annotations: a}
}

// FeatureFacet is a feature's facet with Config of the fields and no
// actions, for definitions written in Go.
func FeatureFacet(name, version string, fields ...schema.Field) *schema.Facet {
	for i := range fields {
		fields[i].Tag = uint64(i)
	}
	return &schema.Facet{Name: name, Version: version,
		Types: []schema.TypeDef{{ID: 128, Kind: schema.KindStruct, Name: "Config", Fields: fields, Annotations: schema.Annotations{}}}}
}

// DefinitionOf reads a PluginDefinition value, such as a field of
// rookery.plugins's PluginInfo or PluginReview, which share its types.
func DefinitionOf(v any) (*Definition, error) {
	t, c := SandboxTypes()
	b, err := c.Encode(TypeOf(t, "PluginDefinition"), v)
	if err != nil {
		return nil, err
	}
	return DecodeDefinition(b)
}

// EncodeFeature encodes a feature as rookery.plugin's FeatureDefinition.
func EncodeFeature(f Feature) ([]byte, error) {
	t, c := SandboxTypes()
	v, err := f.Value(t)
	if err != nil {
		return nil, err
	}
	return c.Encode(TypeOf(t, "FeatureDefinition"), v)
}

// DecodeFeature reads a feature EncodeFeature encoded.
func DecodeFeature(b []byte) (Feature, error) {
	t, c := SandboxTypes()
	v, err := c.Decode(TypeOf(t, "FeatureDefinition"), b)
	if err != nil {
		return Feature{}, err
	}
	return FeatureIn(t, v)
}
