package plugindef

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// PackageEntry is a package a plugin adds to the catalogue: its id, its
// name for people and, for a recipe, the tasks files that install and
// remove it.
type PackageEntry struct {
	// ID is <source>:<name>, such as apt:gimp or recipe:workstation/firefox.
	ID string `json:"id"`
	// Label is a short name for people.
	Label string `json:"label"`
	// Description says what it is, in one line.
	Description string `json:"description"`
	// Group is the catalogue group, such as browsers.
	Group string `json:"group"`
	// Size is its approximate installed size in bytes, when known.
	Size int64 `json:"size,omitempty"`
	// Recipe is the tasks file in the plugin's folder that installs a
	// recipe entry.
	Recipe string `json:"recipe,omitempty"`
	// Remove is the tasks file in the plugin's folder that removes it,
	// when it has one.
	Remove string `json:"remove,omitempty"`
}

// PackageSources are the sources a package id may have.
var PackageSources = []string{"apt", "npm", "pipx", "recipe"}

// PackageID splits a package id into its source and its name.
func PackageID(id string) (source, name string) {
	source, name, _ = strings.Cut(id, ":")
	return source, name
}

// checkPackageEntry says what is wrong with a package entry, or nil.
// plugin, when set, is the plugin's id, which a recipe's id names.
func checkPackageEntry(e PackageEntry, plugin string) error {
	source, name := PackageID(e.ID)
	switch {
	case e.ID == "" || name == "":
		return fmt.Errorf("the package id %q is not <source>:<name>", e.ID)
	case !slices.Contains(PackageSources, source):
		return fmt.Errorf("the package id %s is from apt, npm, pipx or recipe, not %s", e.ID, source)
	case source == "recipe" && e.Recipe == "":
		return fmt.Errorf("the package %s is a recipe, so its entry names its tasks file", e.ID)
	case source != "recipe" && e.Recipe != "":
		return fmt.Errorf("the package %s is not a recipe, so its entry names no tasks file", e.ID)
	}
	if e.Recipe != "" && !inFolder(e.Recipe) {
		return fmt.Errorf("the tasks file %q of %s is not a file in the plugin's folder", e.Recipe, e.ID)
	}
	if e.Remove != "" && !inFolder(e.Remove) {
		return fmt.Errorf("the removal tasks file %q of %s is not a file in the plugin's folder", e.Remove, e.ID)
	}
	if plugin != "" && source == "recipe" {
		want := "recipe:" + plugin + "/"
		if !strings.HasPrefix(e.ID, want) || len(e.ID) == len(want) {
			return fmt.Errorf("the recipe %s is not recipe:%s/<name>", e.ID, plugin)
		}
	}
	return nil
}

// parseCatalogue reads a plugin's catalogue file: {"entries": [...]}.
func parseCatalogue(b []byte) ([]PackageEntry, error) {
	var file struct {
		Entries []PackageEntry `json:"entries"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, e := range file.Entries {
		if seen[e.ID] {
			return nil, fmt.Errorf("two entries are %s", e.ID)
		}
		seen[e.ID] = true
	}
	return file.Entries, nil
}

// catalogueIn reads the catalogue of an evaluated definition value
// (rookery.plugins@2 PluginDefinition) and checks its entries.
func catalogueIn(t *sval.Types, v any) (string, []PackageEntry, error) {
	m, err := t.Fields("PackageCatalogue", v)
	if err != nil {
		return "", nil, err
	}
	file := sval.String(m, "file")
	if !inFolder(file) {
		return "", nil, fmt.Errorf("the catalogue %q is not a file in the plugin's folder", file)
	}
	var entries []PackageEntry
	for _, x := range sval.List(m, "entries") {
		em, err := t.Fields("PackageEntry", x)
		if err != nil {
			return "", nil, err
		}
		e := PackageEntry{ID: sval.String(em, "id"), Label: sval.String(em, "label"),
			Description: sval.String(em, "description"), Group: sval.String(em, "group"),
			Recipe: sval.String(em, "recipe"), Remove: sval.String(em, "remove")}
		switch size := em["size"].(type) {
		case uint64:
			e.Size = int64(size)
		case int64:
			e.Size = size
		}
		if err := checkPackageEntry(e, ""); err != nil {
			return "", nil, err
		}
		entries = append(entries, e)
	}
	return file, entries, nil
}

// Value is an entry as a PackageEntry value of a facet that has
// rookery.plugins@2's library types.
func (e PackageEntry) Value(t *sval.Types) (any, error) {
	m := map[string]any{"id": e.ID, "label": e.Label, "description": e.Description, "group": e.Group}
	if e.Size > 0 {
		m["size"] = e.Size
	}
	if e.Recipe != "" {
		m["recipe"] = e.Recipe
	}
	if e.Remove != "" {
		m["remove"] = e.Remove
	}
	return t.Struct("PackageEntry", m)
}

// CatalogueValue is the catalogue as a PackageCatalogue value.
func CatalogueValue(t *sval.Types, file string, entries []PackageEntry) (any, error) {
	list := make([]any, 0, len(entries))
	for _, e := range entries {
		v, err := e.Value(t)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return t.Struct("PackageCatalogue", map[string]any{"file": file, "entries": list})
}

// ReadCatalogue fills the catalogue of an evaluated definition value
// (rookery.plugins@2 PluginDefinition) from its file in the plugin's
// folder: the definition names the file, as it may not read it, and the
// entries are kept in the definition so they are reviewed with it.
func ReadCatalogue(t *sval.Types, def any, folder fs.FS, plugin string) (any, error) {
	m, err := t.Fields("PluginDefinition", def)
	if err != nil {
		return nil, err
	}
	raw, ok := m["catalogue"]
	if !ok || raw == nil {
		return def, nil
	}
	fm, err := t.Fields("PackageCatalogue", raw)
	if err != nil {
		return nil, err
	}
	file := sval.String(fm, "file")
	if !inFolder(file) {
		return nil, fmt.Errorf("the catalogue %q is not a file in the plugin's folder", file)
	}
	b, err := fs.ReadFile(folder, filepath.ToSlash(filepath.Clean(file)))
	if err != nil {
		return nil, fmt.Errorf("the catalogue %s: %w", file, err)
	}
	entries, err := parseCatalogue(bytes.Clone(b))
	if err != nil {
		return nil, fmt.Errorf("the catalogue %s: %v", file, err)
	}
	for i := range entries {
		if err := checkPackageEntry(entries[i], plugin); err != nil {
			return nil, fmt.Errorf("the catalogue %s: %w", file, err)
		}
		for _, p := range []string{entries[i].Recipe, entries[i].Remove} {
			if p == "" {
				continue
			}
			if _, err := fs.Stat(folder, filepath.ToSlash(filepath.Clean(p))); err != nil {
				return nil, fmt.Errorf("the catalogue %s: %s names %s, which the plugin lacks", file, entries[i].ID, p)
			}
		}
	}
	cat, err := CatalogueValue(t, file, entries)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{}
	for k, v := range m {
		fields[k] = v
	}
	fields["catalogue"] = cat
	return t.Struct("PluginDefinition", fields)
}
