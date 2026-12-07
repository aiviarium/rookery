package plugindef

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/rookery/rookery/rk"
)

// ReadDir reads the plugin in the folder dir: it refuses a link that
// leaves the folder before reading any file, refuses a definition of the
// earlier format, and evaluates plugin.heron through a root that holds
// every read inside the folder.
func ReadDir(ctx context.Context, dir string) (*Evaluation, error) {
	real, err := realDir(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := RefuseTypeScript(root.FS(), filepath.Base(real)); err != nil {
		return nil, err
	}
	return Evaluate(ctx, root.FS())
}

// MigrateDir carries a feature's stored values to the version of the
// plugin in the folder dir, as Migrate does.
func MigrateDir(ctx context.Context, dir, feature, from string, config map[string]any) (map[string]any, error) {
	real, err := realDir(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return Migrate(ctx, root.FS(), feature, from, config)
}

// RefuseTypeScript refuses a plugin folder that holds plugin.ts or
// plugin.json and lacks plugin.heron, by the id its plugin.json gives or
// else by the folder's name.
func RefuseTypeScript(fsys fs.FS, folder string) error {
	has := func(name string) bool { _, err := fs.Stat(fsys, name); return err == nil }
	if Format(has) != "typescript" {
		return nil
	}
	b, _ := fs.ReadFile(fsys, "plugin.json")
	return TypeScriptError(TypeScriptID(b, folder))
}

// Metadata reads a plugin's metadata from its plugin node without
// refusing it for an unmet requirement or for errors elsewhere in the
// definition, so a source check can list a plugin written for a newer
// Rookery. It calls none of the definition's tasks.
func Metadata(ctx context.Context, fsys fs.FS) (*Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, EvaluationTimeout)
	defer cancel()
	t, err := check(ctx, fsys)
	if err != nil {
		return nil, err
	}
	var root []*Manifest
	for _, n := range t.Nodes {
		if !isKind(n, "plugin") {
			continue
		}
		m, err := manifestOf(n)
		if err != nil {
			return nil, err
		}
		root = append(root, m)
	}
	if len(root) != 1 {
		return nil, invalid("%s declares %d plugin nodes, and a definition has one", DefinitionFile, len(root))
	}
	return root[0], nil
}

// realDir resolves dir, and refuses a link in it that resolves outside it.
func realDir(dir string) (string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("the plugin's folder: %v: %w", err, rk.ErrInvalid)
	}
	if real, err = filepath.Abs(real); err != nil {
		return "", err
	}
	return real, CheckTree(real)
}

// CheckTree refuses a folder with a link that leads nowhere or out of it.
func CheckTree(dir string) error {
	var bad error
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			bad = fmt.Errorf("%s is a link that leads nowhere: %w", rel(dir, p), rk.ErrInvalid)
			return filepath.SkipAll
		}
		if !within(dir, r) {
			bad = fmt.Errorf("%s is a link that leads outside the plugin's folder: %w", rel(dir, p), rk.ErrInvalid)
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return err
	}
	return bad
}

func rel(dir, p string) string {
	if r, err := filepath.Rel(dir, p); err == nil {
		return r
	}
	return p
}

func within(dir, p string) bool {
	r, err := filepath.Rel(dir, p)
	return err == nil && r != ".." && !strings.HasPrefix(r, "../") && !filepath.IsAbs(r)
}
