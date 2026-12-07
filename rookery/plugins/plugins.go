// Package plugins holds the plugins that come with Rookery: their
// folders, embedded so a release carries what it applies, each evaluated
// from its plugin.heron in this process the first time it's asked for.
package plugins

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"sync"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

//go:embed backup docker forgejo github gitlab host incus unity workstation
var files embed.FS

// IDs are the built-in plugins' ids.
func IDs() []string {
	ents, err := fs.ReadDir(files, ".")
	if err != nil {
		panic(err)
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// Files is a built-in plugin's folder, rooted at its plugin.heron.
func Files(id string) (fs.FS, error) {
	if _, err := fs.Stat(files, path.Join(id, plugindef.DefinitionFile)); err != nil {
		return nil, fmt.Errorf("no built-in plugin %s", id)
	}
	return fs.Sub(files, id)
}

// FS is every built-in plugin's folder, one per id.
func FS() fs.FS { return files }

type evaluation struct {
	once sync.Once
	ev   *plugindef.Evaluation
	err  error
}

var evaluations sync.Map // id → *evaluation

// Evaluated is a built-in plugin's plugin.heron as evaluated, once per
// process.
func Evaluated(id string) (*plugindef.Evaluation, error) {
	v, _ := evaluations.LoadOrStore(id, &evaluation{})
	e := v.(*evaluation)
	e.once.Do(func() {
		fsys, err := Files(id)
		if err != nil {
			e.err = err
			return
		}
		e.ev, e.err = plugindef.Evaluate(context.Background(), fsys)
		if e.err != nil {
			e.err = fmt.Errorf("built-in plugin %s: %w", id, e.err)
		}
	})
	return e.ev, e.err
}
