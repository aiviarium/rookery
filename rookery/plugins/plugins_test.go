package plugins_test

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/exthost"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/plugins"
)

// TestDefinitions checks each built-in plugin's stored definition against
// its manifest and its files.
func TestDefinitions(t *testing.T) {
	if len(plugins.IDs()) != 9 {
		t.Fatalf("built-in plugins: %v", plugins.IDs())
	}
	for _, id := range plugins.IDs() {
		files, err := plugins.Files(id)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := fs.ReadFile(files, "plugin.json")
		if err != nil {
			t.Fatal(err)
		}
		m, err := plugindef.ParseManifest(raw)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if m.ID != id {
			t.Fatalf("%s: plugin.json says %s", id, m.ID)
		}
		b, err := plugins.Definition(id)
		if err != nil {
			t.Fatalf("%s: %v; run make plugin-definitions", id, err)
		}
		d, err := plugindef.DecodeDefinition(b)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if err := m.CheckDefinition(d); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if len(d.Features) == 0 {
			t.Fatalf("%s has no features", id)
		}
		for _, e := range d.Catalogue {
			for _, p := range []string{e.Recipe, e.Remove} {
				if p == "" {
					continue
				}
				if _, err := fs.Stat(files, p); err != nil {
					t.Errorf("%s's catalogue names %s for %s, which the plugin lacks", id, p, e.ID)
				}
			}
			if e.ID != "" && e.Group == "" {
				t.Errorf("%s's catalogue entry %s is in no group", id, e.ID)
			}
		}
		for _, f := range d.Features {
			for _, p := range []string{f.Tasks, f.Script, f.Guide} {
				if p == "" {
					continue
				}
				if _, err := fs.Stat(files, p); err != nil {
					t.Errorf("%s/%s names %s, which the plugin lacks", id, f.ID, p)
				}
			}
			if f.Script == "" && len(f.Actions()) > 0 {
				t.Errorf("%s/%s has actions and no script", id, f.ID)
			}
		}
	}
	if _, err := fs.Stat(plugins.FS(), "definitions"); err == nil {
		t.Fatal("FS shows definitions/")
	}
	if _, err := fs.Stat(plugins.FS(), "docker/plugin.ts"); err != nil {
		t.Fatal(err)
	}
}

// TestFeatureTokensNeverInArgv checks the GitLab and Forgejo features pass
// their token on standard input or into the CLI's own config, never in an
// argument, and hide the task that carries it from the log.
func TestFeatureTokensNeverInArgv(t *testing.T) {
	for id, token := range map[string]string{"github": "rookery_github_token", "gitlab": "rookery_gitlab_token", "forgejo": "rookery_forgejo_token"} {
		files, err := plugins.Files(id)
		if err != nil {
			t.Fatal(err)
		}
		b, err := fs.ReadFile(files, "tasks/install.yml")
		if err != nil {
			t.Fatal(err)
		}
		var doc any
		if err := yaml.Unmarshal(b, &doc); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		var walk func(v any, noLog bool)
		walk = func(v any, noLog bool) {
			switch v := v.(type) {
			case map[string]any:
				hidden, _ := v["no_log"].(bool)
				if argv, ok := v["argv"].([]any); ok {
					for _, a := range argv {
						if s, ok := a.(string); ok && strings.Contains(s, token) {
							t.Errorf("%s: the token is an argument: %q", id, s)
						}
					}
				}
				for k, x := range v {
					// A condition names the variable, never its value.
					if k == "when" || k == "changed_when" || k == "failed_when" || k == "name" {
						continue
					}
					walk(x, noLog || hidden)
				}
			case []any:
				for _, x := range v {
					walk(x, noLog)
				}
			case string:
				if strings.Contains(v, token) && !noLog {
					t.Errorf("%s: a value carries the token without no_log", id)
				}
			}
		}
		walk(doc, false)
	}
}

// TestDockerNetworkTask checks the docker feature makes the bridge network
// a new machine joins, and keeps one that is there.
func TestDockerNetworkTask(t *testing.T) {
	files, err := plugins.Files("docker")
	if err != nil {
		t.Fatal(err)
	}
	b, err := fs.ReadFile(files, "tasks/engine.yml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{
		"docker, network, inspect",
		"docker, network, create, --driver, bridge",
		"{{ rookery_docker_network }}",
		"(rookery_docker_network | default('')) | length > 0",
		"rookery_start_services | bool",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("docker/tasks/engine.yml lacks %q", want)
		}
	}
}

// TestBackupSecrets checks the backup feature declares its repository
// password and rclone configuration apart from config, with the files the
// apply writes them to (secrets_sealed, secrets_not_returned,
// secrets_delivered, secrets_as_files).
func TestBackupSecrets(t *testing.T) {
	b, err := plugins.Definition("backup")
	if err != nil {
		t.Fatal(err)
	}
	d, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := d.Feature("restic")
	if !ok {
		t.Fatal("the backup plugin has no restic feature")
	}
	want := []plugindef.FeatureSecret{
		{Name: "password", Label: "Repository password", Help: "restic's repository password.", File: "~/.config/rookery-backup/password", Mode: "0600"},
		{Name: "rclone_config", Label: "rclone configuration", Help: "The contents of rclone.conf for the repository's remote.", File: "~/.config/rclone/rclone.conf", Mode: "0600"},
	}
	if !slices.Equal(f.Secrets, want) {
		t.Errorf("the restic secrets: %+v, want %+v", f.Secrets, want)
	}
	td := plugindef.ConfigType(f.Facet)
	if td == nil {
		t.Fatal("the restic feature has no config")
	}
	for _, fd := range td.Fields {
		if fd.Name == "password" || fd.Name == "rclone_config" {
			t.Errorf("%s is still a config field", fd.Name)
		}
	}
}

// TestConfigScope: feature config names no version and no package list:
// Unity's editor follows a release stream, Node follows mise's lts when web
// is on, and Cockpit's packages are the feature's own.
func TestConfigScope(t *testing.T) {
	definition := func(id string) *plugindef.Definition {
		t.Helper()
		b, err := plugins.Definition(id)
		if err != nil {
			t.Fatal(err)
		}
		d, err := plugindef.DecodeDefinition(b)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	fields := func(id, feature string) map[string]bool {
		t.Helper()
		f, ok := definition(id).Feature(feature)
		if !ok {
			t.Fatalf("%s has no %s", id, feature)
		}
		out := map[string]bool{}
		for _, fd := range plugindef.ConfigType(f.Facet).Fields {
			out[fd.Name] = true
		}
		return out
	}
	editor := fields("unity", "editor")
	if editor["editor_version"] || !editor["stream"] {
		t.Errorf("unity/editor's fields: %v", editor)
	}
	if fields("workstation", "toolchains")["node_versions"] {
		t.Error("workstation/toolchains still takes Node versions")
	}
	host := definition("host")
	cockpit, ok := host.Feature("cockpit")
	if !ok || len(cockpit.Packages) != 0 {
		t.Fatalf("host/cockpit: %+v", cockpit)
	}
	for _, fd := range plugindef.ConfigType(cockpit.Facet).Fields {
		if fd.Name == "packages" {
			t.Error("host/cockpit still takes a package list")
		}
	}
	// Its package list is the task's, which installs a missing one by name
	// instead of failing the whole apply.
	b, err := fs.ReadFile(plugins.FS(), "host/tasks/cockpit.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cockpit", "cockpit-storaged", "cockpit-packagekit", "cockpit-files"} {
		if !strings.Contains(string(b), "'"+name+"'") {
			t.Errorf("host/tasks/cockpit.yml has no %s", name)
		}
	}
}

// TestWorkstationPorts checks the ports the workstation's desktops
// declare, which are all Network.connect reaches on a workstation.
func TestWorkstationPorts(t *testing.T) {
	b, err := plugins.Definition("workstation")
	if err != nil {
		t.Fatal(err)
	}
	d, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]plugindef.Port{
		"desktop": {{Port: 5901, Name: "vnc", Label: "Shared desktop (VNC)", Protocol: "vnc"},
			{Port: 6080, Name: "novnc", Label: "Shared desktop in a browser (noVNC)", Protocol: "http"}},
		"remote-desktop": {{Port: 3389, Name: "rdp", Label: "Remote desktop (RDP)", Protocol: "rdp"}},
		"toolchains":     nil,
		"applications":   nil,
	}
	for _, f := range d.Features {
		w, ok := want[f.ID]
		if !ok {
			t.Errorf("an unexpected feature %s", f.ID)
			continue
		}
		if fmt.Sprint(f.Ports) != fmt.Sprint(w) {
			t.Errorf("%s declares %v, want %v", f.ID, f.Ports, w)
		}
	}
	rd, ok := d.Feature("remote-desktop")
	if !ok || rd.Tasks != "tasks/remote-desktop.yml" || len(rd.HostTypes) != 1 || rd.HostTypes[0] != "workstation" {
		t.Fatalf("remote-desktop: %+v", rd)
	}
	// What its tasks run is in the plugin.
	files, _ := plugins.Files("workstation")
	tasks, err := fs.ReadFile(files, rd.Tasks)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"files/rdp-session.sh", "files/rdp-credential.sh"} {
		if _, err := fs.Stat(files, s); err != nil {
			t.Error(err)
		}
	}
	// xrdp is bound to the loopback, and the password is the host's own.
	for _, s := range []string{"port=tcp://127.0.0.1:3389", "ListenAddress=127.0.0.1", "pam_pwdfile.so", "AllowRootLogin=false"} {
		if !strings.Contains(string(tasks), s) {
			t.Errorf("tasks/remote-desktop.yml lacks %q", s)
		}
	}
}

// TestPortsAreChecked refuses a definition whose ports are not ones.
func TestPortsAreChecked(t *testing.T) {
	b, err := plugins.Definition("workstation")
	if err != nil {
		t.Fatal(err)
	}
	d, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := d.Feature("remote-desktop")
	for _, p := range [][]plugindef.Port{
		{{Port: 0, Name: "rdp", Label: "x"}},
		{{Port: 70000, Name: "rdp", Label: "x"}},
		{{Port: 3389, Name: "RDP", Label: "x"}},
		{{Port: 3389, Name: "rdp", Label: "x", Protocol: "ssh"}},
		{{Port: 3389, Name: "rdp", Label: "x"}, {Port: 3390, Name: "rdp", Label: "y"}},
	} {
		g := f
		g.Ports = p
		enc, err := plugindef.EncodeFeature(g)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := plugindef.DecodeFeature(enc); err == nil {
			t.Errorf("ports %v were taken", p)
		}
	}
	g := f
	g.Ports = []plugindef.Port{{Port: 8080, Name: "web", Label: "Web"}}
	enc, _ := plugindef.EncodeFeature(g)
	if h, err := plugindef.DecodeFeature(enc); err != nil || h.Ports[0].Protocol != "tcp" {
		t.Fatalf("a port without a protocol: %v %v", h.Ports, err)
	}
}

// The features a new profile has on by default, per host type.
func TestRecommended(t *testing.T) {
	got := map[string][]string{}
	for _, id := range plugins.IDs() {
		b, err := plugins.Definition(id)
		if err != nil {
			t.Fatal(err)
		}
		d, err := plugindef.DecodeDefinition(b)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range d.Features {
			for _, r := range f.Recommended {
				got[r] = append(got[r], id+"/"+f.ID)
			}
		}
	}
	want := map[string][]string{
		"managed":     {"host/storage"},
		"nest":        {"host/storage", "incus/server"},
		"workstation": {"github/cli", "host/storage", "workstation/desktop", "workstation/toolchains", "workstation/applications"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("recommended %v, want %v", got, want)
	}

	// A feature is recommended only for a type it takes.
	b, _ := plugins.Definition("incus")
	d, _ := plugindef.DecodeDefinition(b)
	f, _ := d.Feature("server")
	f.Recommended = []string{"workstation"}
	enc, err := plugindef.EncodeFeature(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plugindef.DecodeFeature(enc); err == nil {
		t.Error("a feature recommended for a type it does not take was taken")
	}
}

// TestWorkstationMigrate: an applications config from before the package
// selection becomes one: what its programs added and removed, and the
// browsers it turned off.
func TestWorkstationMigrate(t *testing.T) {
	bun, err := exthost.FindBun()
	if err != nil {
		t.Skip(err)
	}
	dir, err := filepath.Abs("workstation")
	if err != nil {
		t.Fatal(err)
	}
	s := pluginmanager.Sandbox{Bun: bun, Dir: t.TempDir()}
	ctx := context.Background()
	m, _, err := s.Read(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Migrate(ctx, dir, m, "applications", "0.11.0", map[string]any{
		"programs": []any{"mousepad", "krita"},
		"firefox":  false,
	})
	if err != nil {
		t.Fatal(err)
	}
	packages, _ := got["packages"].(map[string]any)
	if packages == nil {
		t.Fatalf("the migrated config: %v", got)
	}
	add, _ := packages["add"].([]any)
	remove, _ := packages["remove"].([]any)
	if len(add) != 1 || add[0] != "apt:krita" {
		t.Errorf("what the programs added: %v", add)
	}
	for _, want := range []string{"apt:gimp", "apt:libreoffice-impress", "recipe:workstation/firefox"} {
		if !slices.Contains(remove, any(want)) {
			t.Errorf("%s is not removed: %v", want, remove)
		}
	}
	if slices.Contains(remove, any("apt:mousepad")) || slices.Contains(remove, any("recipe:workstation/playwright")) {
		t.Errorf("a kept program or the browser still on is removed: %v", remove)
	}
	for _, old := range []string{"programs", "firefox", "playwright"} {
		if _, ok := got[old]; ok {
			t.Errorf("the old field %s is still there: %v", old, got)
		}
	}
	// A config with no old field passes through.
	same := map[string]any{"packages": map[string]any{"add": []any{"apt:krita"}, "remove": []any{}}}
	got, err = s.Migrate(ctx, dir, m, "applications", "0.11.0", same)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(same) {
		t.Errorf("a new config changed: %v", got)
	}
}
