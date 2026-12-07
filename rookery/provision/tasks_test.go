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

// TestRoleInstallsAndRemovesSelectedPackages: the core role installs a
// feature's selection after its fixed packages and before its tasks, and
// removes only what is in the feature's state file and in no selection.
func TestRoleInstallsAndRemovesSelectedPackages(t *testing.T) {
	read := func(name string) []map[string]any {
		t.Helper()
		b, err := fs.ReadFile(provision.Role(), "roles/rookery/tasks/"+name)
		if err != nil {
			t.Fatal(err)
		}
		var doc any
		if err := yaml.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		return tasks(doc)
	}
	var fixed, include, run, dpkg, install, remove, record, dropped, recipes, removeRecipes, npmMissing, pipxMissing map[string]any
	for _, task := range read("feature.yml") {
		switch task["name"] {
		case "Install the feature's packages":
			fixed = task
		case "Install and remove the feature's selected packages":
			include = task
		case "Run the feature's tasks":
			run = task
		}
	}
	if fixed == nil || include == nil || run == nil {
		t.Fatal("feature.yml does not install the fixed packages, the selection and then the feature's tasks")
	}
	if name := fixed["ansible.builtin.apt"].(map[string]any)["name"]; name != "{{ rookery_feature.fixed_packages }}" {
		t.Errorf("the fixed packages: %v", name)
	}
	if inc := include["ansible.builtin.include_tasks"]; inc != "packages.yml" {
		t.Errorf("the selection's tasks: %v", inc)
	}
	var order []string
	for _, task := range read("feature.yml") {
		switch task["name"] {
		case "Install the feature's packages", "Install and remove the feature's selected packages", "Run the feature's tasks":
			order = append(order, task["name"].(string))
		}
	}
	if len(order) != 3 || order[0] != "Install the feature's packages" || order[1] != "Install and remove the feature's selected packages" || order[2] != "Run the feature's tasks" {
		t.Errorf("feature.yml's order: %v", order)
	}
	for _, task := range read("packages.yml") {
		switch task["name"] {
		case "Ask whether the selected apt packages are installed":
			dpkg = task
		case "Install the selected apt packages":
			install = task
		case "Remove the apt packages that left every selection":
			remove = task
		case "Record what this feature installed":
			record = task
		case "Name what is no longer selected anywhere":
			dropped = task
		case "Run the recipes this feature selects":
			recipes = task
		case "Remove the recipes that left every selection":
			removeRecipes = task
		case "Say npm is missing":
			npmMissing = task
		case "Say pipx is missing":
			pipxMissing = task
		}
	}
	for name, task := range map[string]map[string]any{"dpkg-query": dpkg, "the apt install": install, "the apt removal": remove, "the state file": record,
		"the drop": dropped, "the recipes": recipes, "the recipe removal": removeRecipes, "the npm note": npmMissing, "the pipx note": pipxMissing} {
		if task == nil {
			t.Fatalf("packages.yml has no %s", name)
		}
	}
	if argv, _ := dpkg["ansible.builtin.command"].(map[string]any)["argv"].([]any); len(argv) != 5 || argv[0] != "dpkg-query" {
		t.Errorf("the apt check: %v", dpkg["ansible.builtin.command"])
	}
	if w := whenText(install); !strings.Contains(w, "rookery_packages_apt | length > 0") {
		t.Errorf("the apt install runs only with apt packages: %q", w)
	}
	apt := remove["ansible.builtin.command"].(map[string]any)
	argv, _ := apt["argv"].([]any)
	if len(argv) < 3 || argv[0] != "apt-get" || argv[1] != "remove" || argv[2] != "-y" {
		t.Errorf("the apt removal is apt-get remove -y: %v", argv)
	}
	if w := whenText(remove); w != "" {
		t.Errorf("the removal has a condition: %q", w)
	}
	if loop, _ := remove["loop"].(string); !strings.Contains(loop, "rookery_packages_drop") || !strings.Contains(loop, "^apt:") {
		t.Errorf("the apt removal takes the dropped apt ids: %v", loop)
	}
	if !strings.Contains(fmt.Sprint(dropped["ansible.builtin.set_fact"]), "rookery_all_package_ids") {
		t.Errorf("the drop leaves out every selection: %v", dropped["ansible.builtin.set_fact"])
	}
	copyTask := record["ansible.builtin.copy"].(map[string]any)
	if copyTask["mode"] != "0644" || !strings.Contains(fmt.Sprint(copyTask["dest"]), "rookery_packages_state") || !strings.Contains(fmt.Sprint(copyTask["content"]), "rookery_packages_installed") {
		t.Errorf("the state file: %v", copyTask)
	}
	if inc, _ := recipes["ansible.builtin.include_tasks"].(string); !strings.Contains(inc, "item.recipe") {
		t.Errorf("a recipe's tasks file: %v", recipes["ansible.builtin.include_tasks"])
	}
	if inc, _ := removeRecipes["ansible.builtin.include_tasks"].(string); !strings.Contains(inc, "item.remove") {
		t.Errorf("a recipe's removal tasks file: %v", removeRecipes["ansible.builtin.include_tasks"])
	}
	if !strings.Contains(whenText(npmMissing), "npm_present") || !strings.Contains(whenText(pipxMissing), "pipx_present") {
		t.Errorf("the notes when a manager is missing: %q, %q", whenText(npmMissing), whenText(pipxMissing))
	}
}

// TestRoleExtraPackages: the provision role's own packages are a selection
// too: its apt ids go in with the base packages, and its npm and pipx ones
// with the extra packages.
func TestRoleExtraPackages(t *testing.T) {
	b, err := fs.ReadFile(provision.Role(), "roles/rookery/defaults/main.yml")
	if err != nil {
		t.Fatal(err)
	}
	var defaults map[string]any
	if err := yaml.Unmarshal(b, &defaults); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(defaults["rookery_packages_apt"]); !strings.Contains(got, "rookery_packages.add") || !strings.Contains(got, "^apt:") {
		t.Errorf("the extra apt packages: %v", got)
	}
	b, err = fs.ReadFile(provision.Role(), "roles/rookery/tasks/extra-packages.yml")
	if err != nil {
		t.Fatal(err)
	}
	var doc any
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	var npm, pipx int
	for _, task := range tasks(doc) {
		cmd, ok := task["ansible.builtin.command"].(map[string]any)
		if !ok {
			continue
		}
		argv, _ := cmd["argv"].([]any)
		if len(argv) > 0 && argv[0] == "npm" {
			npm++
		}
		if len(argv) > 0 && argv[0] == "pipx" {
			pipx++
		}
	}
	if npm == 0 || pipx == 0 {
		t.Errorf("extra-packages.yml installs npm (%d) and pipx (%d)", npm, pipx)
	}
}
