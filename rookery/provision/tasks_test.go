package provision_test

import (
	"fmt"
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

// whenText is a task's when, however it is written: one condition or a list.
func whenText(task map[string]any) string {
	switch w := task["when"].(type) {
	case string:
		return w
	case []any:
		var out []string
		for _, x := range w {
			out = append(out, fmt.Sprint(x))
		}
		return strings.Join(out, " and ")
	}
	return ""
}

// TestRoleWritesDeclaredSecretFiles: the role writes a feature's declared
// secrets that name a file before its tasks, owned by the agent and with
// the declared mode, gives only folders in the agent's home to the agent,
// creates a missing folder elsewhere as root 0755, and removes a file whose
// secret has no value.
func TestRoleWritesDeclaredSecretFiles(t *testing.T) {
	b, err := fs.ReadFile(provision.Role(), "roles/rookery/tasks/feature.yml")
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	var dir, stat, outside, file, remove map[string]any
	for _, task := range tasks(doc) {
		switch task["name"] {
		case "Make room for the feature's declared secret files":
			dir = task
		case "Look for declared secret files outside the agent's home":
			stat = task
		case "Make a missing declared secret file's folder outside the agent's home":
			outside = task
		case "Write the feature's declared secrets":
			file = task
		case "Remove the feature's declared secret files that have no value":
			remove = task
		}
	}
	if dir == nil || stat == nil || outside == nil || file == nil || remove == nil {
		t.Fatalf("the role has no secret file tasks")
	}
	if w := whenText(dir); !strings.Contains(w, "startswith('~/')") || !strings.Contains(w, "rookery_home") {
		t.Errorf("the agent's home folder: %q", w)
	}
	if mode := dir["ansible.builtin.file"].(map[string]any)["mode"]; mode != "0700" {
		t.Errorf("the agent's home folder mode: %v", mode)
	}
	if owner := dir["ansible.builtin.file"].(map[string]any)["owner"]; owner != "{{ rookery_user }}" {
		t.Errorf("the agent's home folder owner: %v", owner)
	}
	if w := whenText(outside); !strings.Contains(w, "stat.exists") {
		t.Errorf("the folder elsewhere is made only when missing: %q", w)
	}
	if mode := outside["ansible.builtin.file"].(map[string]any)["mode"]; mode != "0755" {
		t.Errorf("the folder elsewhere's mode: %v", mode)
	}
	if _, ok := outside["ansible.builtin.file"].(map[string]any)["owner"]; ok {
		t.Errorf("the folder elsewhere's owner is changed: %v", outside)
	}
	if mode := file["ansible.builtin.copy"].(map[string]any)["mode"].(string); mode != "{{ item.mode | default('0600') }}" {
		t.Errorf("the file's mode: %q", mode)
	}
	if owner := file["ansible.builtin.copy"].(map[string]any)["owner"].(string); owner != "{{ rookery_user }}" {
		t.Errorf("the file's owner: %q", owner)
	}
	if state := remove["ansible.builtin.file"].(map[string]any)["state"]; state != "absent" {
		t.Errorf("the unset secret's file: %v", remove)
	}
	if w := whenText(remove); !strings.Contains(w, "== ''") {
		t.Errorf("the unset secret's file is removed only without a value: %q", w)
	}
	for _, task := range []map[string]any{dir, stat, file, remove} {
		if task["no_log"] != true || !strings.Contains(whenText(task), "item.file is defined") {
			t.Errorf("task %v: %v", task["name"], task)
		}
	}
	if outside["no_log"] != true {
		t.Errorf("task %v: %v", outside["name"], outside)
	}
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
