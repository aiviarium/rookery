// Package plugins holds the plugins that come with Rookery: their
// folders, embedded so a release carries what it applies, and their
// definitions as the sandbox evaluated them, in definitions/, so a
// machine without Bun has them too. make plugin-definitions writes
// definitions/ again; make exthost-test says when it is stale.
package plugins

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
)

//go:embed backup docker forgejo github gitlab host incus unity workstation definitions
var files embed.FS

// IDs are the built-in plugins' ids.
func IDs() []string {
	ents, err := fs.ReadDir(files, ".")
	if err != nil {
		panic(err)
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && e.Name() != "definitions" {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// Files is a built-in plugin's folder, rooted at its plugin.json.
func Files(id string) (fs.FS, error) {
	if _, err := fs.Stat(files, path.Join(id, "plugin.json")); err != nil {
		return nil, fmt.Errorf("no built-in plugin %s", id)
	}
	return fs.Sub(files, id)
}

// FS is every built-in plugin's folder, one per id.
func FS() fs.FS {
	return filesOnly{files}
}

// Definition is a built-in plugin's evaluated definition, encoded as
// rookery.plugin@2 PluginDefinition.
func Definition(id string) ([]byte, error) {
	return fs.ReadFile(files, DefinitionFile(id))
}

// DefinitionFile is where a built-in plugin's definition is kept, below
// this folder.
func DefinitionFile(id string) string { return "definitions/" + id + ".cbor" }

// filesOnly hides definitions/.
type filesOnly struct{ fs.FS }

func (f filesOnly) Open(name string) (fs.File, error) {
	if name == "definitions" || path.Dir(name) == "definitions" {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return f.FS.Open(name)
}

func (f filesOnly) ReadDir(name string) ([]fs.DirEntry, error) {
	ents, err := fs.ReadDir(f.FS, name)
	if err != nil || name != "." {
		return ents, err
	}
	out := ents[:0:0]
	for _, e := range ents {
		if e.Name() != "definitions" {
			out = append(out, e)
		}
	}
	return out, nil
}
