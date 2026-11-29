package provision_test

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/provision"

	builtinplugins "github.com/aiviarium/rookery/rookery/plugins"
)

// tasks lists every task in a list of tasks, with blocks opened.
func tasks(node any) []map[string]any {
	var out []map[string]any
	list, _ := node.([]any)
	for _, t := range list {
		m, ok := t.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, m)
		for _, k := range []string{"block", "rescue", "always"} {
			out = append(out, tasks(m[k])...)
		}
	}
	return out
}

// A variable a task registers outranks the vars of a later task with the
// same name, so a task's vars never take the name of a registered result.
func TestNoTaskVarsTakeTheNameOfARegisteredResult(t *testing.T) {
	var files int
	for _, root := range []fs.FS{provision.Role(), builtinplugins.FS()} {
		err := fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || path.Ext(p) != ".yml" || !strings.Contains(p, "tasks/") {
				return err
			}
			b, err := fs.ReadFile(root, p)
			if err != nil {
				return err
			}
			var doc any
			if err := yaml.Unmarshal(b, &doc); err != nil {
				t.Errorf("%s: %v", p, err)
				return nil
			}
			files++
			listed := tasks(doc)
			registered := map[string]bool{}
			for _, task := range listed {
				if r, ok := task["register"].(string); ok {
					registered[r] = true
				}
			}
			for _, task := range listed {
				vars, _ := task["vars"].(map[string]any)
				for name := range vars {
					if registered[name] {
						t.Errorf("%s: %v: vars name %s, which a task registers", p, task["name"], name)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files == 0 {
		t.Fatal("no task files found")
	}
}
