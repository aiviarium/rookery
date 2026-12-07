// Package plugindef is what a plugin declares: its plugin.heron, read in
// this process with Heron's library into its metadata (a manifest, kept as
// plugin.json was) and its definition (rookery.plugins@2 PluginDefinition).
// Both are data, which the domain reads too.
package plugindef

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/aiviarium/rookery/rookery/rk"
)

// APIVersion is the version of Rookery's plugin API, which a manifest's
// requires.rookery is a range of.
const APIVersion = "1.6.0"

// ErrIncompatibleRookery reports that a plugin manifest requires a newer
// Rookery plugin API version or capability than this release supports.
var ErrIncompatibleRookery = fmt.Errorf("%w: incompatible rookery", rk.ErrPrecondition)

// Capabilities lists the optional/versioned Rookery plugin capabilities this
// release provides, which a plugin's requires.capabilities may require.
var Capabilities = map[string]bool{
	"plugin-sources":  true, // rookery_plugin_source_kind / _location / _commit feature vars
	"plugin-releases": true, // rookery_plugin_source_version / _release / _sha256 for sources that follow releases
	"service-uses":    true, // a service definition's uses: hub interfaces rookeryd lets the service call
}

// Manifest is a plugin's metadata, as plugin.json held it for plugins of
// the earlier format. Raw is its JSON, which a record keeps.
type Manifest struct {
	// Schema names the JSON Schema, for editors.
	Schema      string `json:"$schema,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	// Icon is a Lucide icon name, such as container, for clients to draw.
	Icon        string   `json:"icon,omitempty"`
	License     string   `json:"license,omitempty"`
	Requires    Requires `json:"requires"`
	Entry       Entry    `json:"entry"`
	Permissions []string `json:"permissions,omitempty"`

	Raw []byte `json:"-"`
}

// Requires are the version ranges and capabilities a plugin needs.
type Requires struct {
	// Rookery is a range of APIVersion; "" takes any.
	Rookery string `json:"rookery,omitempty"`
	// Capabilities names Rookery capabilities this plugin needs, such as
	// plugin-sources.
	Capabilities []string `json:"capabilities,omitempty"`
	// Plugins are other plugins by id, each with a range of versions.
	Plugins map[string]string `json:"plugins,omitempty"`
}

// Entry are a plugin's entry points, relative to its folder.
type Entry struct {
	Definition string `json:"definition"`
	// Server is the server half a plugin.ts definition could declare. A
	// record installed with one still reads, and the half doesn't run
	// (ServerHalfMessage).
	Server string `json:"server,omitempty"`
	Client string `json:"client,omitempty"`
}

// ServerHalfMessage says why the server half of the installed plugin id,
// from an earlier format, doesn't run.
func ServerHalfMessage(id string) string {
	return id + " has a server half, and Rookery no longer runs plugin code on the server"
}

// Permissions a manifest may ask for, each in plain words for the review.
// The three server-half permissions stay for manifests stored before no
// plugin code ran on the server: a definition can't ask for them now.
var Permissions = map[string]string{
	"machines:apply": "run its features as root on the hosts whose profiles list them",
	"jobs":           "run jobs of its own kinds",
	"secrets:read":   "read the secrets it is given",
	"hosts:view":     "see the hosts and their state",
}

var (
	pluginID     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)
	capabilityID = regexp.MustCompile(`^[a-z][a-z0-9._:-]{0,63}$`)
	semverish    = regexp.MustCompile(`^\d+\.\d+\.\d+([-+][0-9A-Za-z.+-]*)?$`)
)

// ValidID checks a plugin id: lowercase letters, digits and -, starting
// with a letter, at most 40 long. "rookery" is Rookery's own.
func ValidID(id string) error {
	if !pluginID.MatchString(id) || id == "rookery" {
		return fmt.Errorf("plugin id %q: lowercase letters, digits and -, starting with a letter: %w", id, rk.ErrInvalid)
	}
	return nil
}

// ParseManifestSyntax reads and validates plugin.json's structure, entry
// paths, permissions and requirement syntax without checking whether this
// Rookery satisfies requires.rookery or requires.capabilities.
func ParseManifestSyntax(b []byte) (*Manifest, error) {
	m := &Manifest{}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(m); err != nil {
		return nil, fmt.Errorf("plugin.json: %v: %w", err, rk.ErrInvalid)
	}
	if d.More() {
		return nil, fmt.Errorf("plugin.json: more than one JSON value: %w", rk.ErrInvalid)
	}
	m.Raw = b
	if err := ValidID(m.ID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(m.Name) == "" {
		return nil, fmt.Errorf("plugin %s: plugin.json has no name: %w", m.ID, rk.ErrInvalid)
	}
	if m.Entry.Definition == "" {
		return nil, fmt.Errorf("plugin %s: plugin.json has no entry.definition: %w", m.ID, rk.ErrInvalid)
	}
	for _, p := range m.Permissions {
		if _, ok := Permissions[p]; !ok {
			return nil, fmt.Errorf("plugin %s: %q is not a permission: %w", m.ID, p, rk.ErrInvalid)
		}
	}
	if !semverish.MatchString(m.Version) {
		return nil, fmt.Errorf("plugin %s: version %q is not a semantic version: %w", m.ID, m.Version, rk.ErrInvalid)
	}
	for _, e := range []string{m.Entry.Definition, m.Entry.Server, m.Entry.Client} {
		if e != "" && (filepath.IsAbs(e) || strings.HasPrefix(filepath.Clean(e), "..")) {
			return nil, fmt.Errorf("plugin %s: entry %q is outside its folder: %w", m.ID, e, rk.ErrInvalid)
		}
	}
	if m.Requires.Rookery != "" {
		if _, err := InRange(APIVersion, m.Requires.Rookery); err != nil {
			return nil, fmt.Errorf("plugin %s: requires.rookery: %v: %w", m.ID, err, rk.ErrInvalid)
		}
	}
	seenCaps := map[string]bool{}
	for _, c := range m.Requires.Capabilities {
		if !capabilityID.MatchString(c) {
			return nil, fmt.Errorf("plugin %s: requires.capabilities: %q is not a capability name: %w", m.ID, c, rk.ErrInvalid)
		}
		if seenCaps[c] {
			return nil, fmt.Errorf("plugin %s: requires.capabilities names %q twice: %w", m.ID, c, rk.ErrInvalid)
		}
		seenCaps[c] = true
	}
	for id, r := range m.Requires.Plugins {
		if err := ValidID(id); err != nil {
			return nil, fmt.Errorf("plugin %s: requires.plugins: %w", m.ID, err)
		}
		if _, err := InRange("0.0.0", r); err != nil {
			return nil, fmt.Errorf("plugin %s: requires.plugins.%s: %v: %w", m.ID, id, err, rk.ErrInvalid)
		}
	}
	return m, nil
}

// CheckRookery verifies that this Rookery satisfies the manifest's required
// Rookery plugin API range and capabilities, returning an error wrapping
// ErrIncompatibleRookery (and rk.ErrPrecondition) if not.
func (m *Manifest) CheckRookery() error {
	var problems []string
	if m.Requires.Rookery != "" {
		ok, err := InRange(APIVersion, m.Requires.Rookery)
		if err != nil {
			return fmt.Errorf("plugin %s: requires.rookery: %v: %w", m.ID, err, rk.ErrInvalid)
		}
		if !ok {
			problems = append(problems, fmt.Sprintf("plugin %s needs Rookery's plugin API %s, and this Rookery has %s", m.ID, m.Requires.Rookery, APIVersion))
		}
	}
	var missing []string
	for _, c := range m.Requires.Capabilities {
		if !Capabilities[c] {
			missing = append(missing, c)
		}
	}
	if len(missing) == 1 {
		problems = append(problems, fmt.Sprintf("plugin %s requires Rookery capability %q, which this Rookery does not support", m.ID, missing[0]))
	} else if len(missing) > 1 {
		problems = append(problems, fmt.Sprintf("plugin %s requires Rookery capabilities %s, which this Rookery does not support", m.ID, strings.Join(missing, ", ")))
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s: %w", strings.Join(problems, "; "), ErrIncompatibleRookery)
	}
	return nil
}

// ParseManifest reads and checks plugin.json: no unknown fields, an id,
// a name, a version, a definition, known permissions, and compatible Rookery
// requirements.
func ParseManifest(b []byte) (*Manifest, error) {
	m, err := ParseManifestSyntax(b)
	if err != nil {
		return nil, err
	}
	if err := m.CheckRookery(); err != nil {
		return nil, err
	}
	return m, nil
}

// Allows reports whether the manifest asks for a permission.
func (m *Manifest) Allows(p string) bool {
	for _, x := range m.Permissions {
		if x == p {
			return true
		}
	}
	return false
}

// CheckDefinition checks a definition against its manifest: what it
// contributes needs the permission for it.
func (m *Manifest) CheckDefinition(d *Definition) error {
	need := func(p, what string) error {
		if !m.Allows(p) {
			return fmt.Errorf("plugin %s has %s, which needs the permission %s in plugin.json: %w", m.ID, what, p, rk.ErrInvalid)
		}
		return nil
	}
	if len(d.Features) > 0 {
		if err := need("machines:apply", "host features"); err != nil {
			return err
		}
	}
	for _, f := range d.Features {
		for _, r := range f.Requires {
			p, _, ok := strings.Cut(r, "/")
			if !ok {
				return fmt.Errorf("plugin %s: feature %s requires %q, which is not plugin/feature: %w", m.ID, f.ID, r, rk.ErrInvalid)
			}
			if _, dep := m.Requires.Plugins[p]; p != m.ID && !dep {
				return fmt.Errorf("plugin %s: feature %s requires %s of a plugin requires.plugins does not name: %w", m.ID, f.ID, r, rk.ErrInvalid)
			}
		}
	}
	return nil
}

// InRange reports whether version is in rng: comparators (>=, >, <=, <,
// =, ^ or ~ before a version) separated by spaces, or *, all of which
// hold.
func InRange(version, rng string) (bool, error) {
	v, err := semver(version)
	if err != nil {
		return false, err
	}
	fields := strings.Fields(rng)
	if len(fields) == 0 {
		return false, fmt.Errorf("the range %q is empty", rng)
	}
	for _, c := range fields {
		if c == "*" {
			continue
		}
		op := c[:len(c)-len(strings.TrimLeft(c, "<>=^~"))]
		w, err := semver(strings.TrimPrefix(c, op))
		if err != nil {
			return false, fmt.Errorf("the range %q: %v", rng, err)
		}
		cmp := compare(v, w)
		var ok bool
		switch op {
		case ">=":
			ok = cmp >= 0
		case ">":
			ok = cmp > 0
		case "<=":
			ok = cmp <= 0
		case "<":
			ok = cmp < 0
		case "=", "":
			ok = cmp == 0
		case "^":
			ok = cmp >= 0 && (v[0] == w[0] && (w[0] > 0 || v[1] == w[1]))
		case "~":
			ok = cmp >= 0 && v[0] == w[0] && v[1] == w[1]
		default:
			return false, fmt.Errorf("the range %q: %q is not a comparator", rng, c)
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func semver(s string) ([3]int, error) {
	var out [3]int
	core, _, _ := strings.Cut(strings.SplitN(s, "+", 2)[0], "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, fmt.Errorf("%q is not a version such as 1.2.3", s)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, fmt.Errorf("%q is not a version such as 1.2.3", s)
		}
		out[i] = n
	}
	return out, nil
}

func compare(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}
