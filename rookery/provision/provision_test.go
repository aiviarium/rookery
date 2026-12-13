package provision_test

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
)

func builtin(t *testing.T) map[string]*provision.Plugin {
	t.Helper()
	p, err := provision.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBuiltin(t *testing.T) {
	c := provision.NewCatalogue(builtin(t))
	f, ok := c.Feature("incus/server")
	if !ok || !f.ForType(provision.TypeNest) || f.ForType(provision.TypeWorkstation) || len(f.Offers) != 2 {
		t.Fatalf("incus/server: %+v", f)
	}
	if f, ok := c.Feature("github/cli"); !ok || !f.ForType(provision.TypeWorkstation) {
		t.Fatalf("github/cli: %+v", f)
	}
	// The workstation plugin's features.
	for _, id := range []string{"workstation/desktop", "workstation/toolchains", "workstation/applications", "workstation/ide"} {
		if f, ok := c.Feature(id); !ok || !f.ForType(provision.TypeWorkstation) || f.ForType(provision.TypeNest) {
			t.Errorf("%s: %+v", id, f)
		}
	}
	for _, id := range []string{"host/physical", "host/cockpit"} {
		if f, ok := c.Feature(id); !ok || !f.ForType(provision.TypeWorkstation) || !f.ForType(provision.TypeNest) {
			t.Errorf("%s: %+v", id, f)
		}
	}
	p := provision.Profile{Type: "workstation", Features: []provision.FeatureUse{{Feature: "workstation/desktop"}, {Feature: "workstation/toolchains", Config: map[string]any{"jvm": false}},
		{Feature: "workstation/applications"}, {Feature: "host/physical", Config: map[string]any{"laptop": "yes"}}, {Feature: "host/cockpit"}}}
	b, err := provision.Build(p, 1, builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	rf, err := provision.RoleFeatures(b.Features)
	if err != nil {
		t.Fatal(err)
	}
	role := map[string]map[string]any{}
	for _, x := range rf {
		m := x.(map[string]any)
		role[m["id"].(string)] = m
	}
	if a := role["host/physical"]["vars"].(map[string]any); a["rookery_host_laptop"] != "yes" || a["rookery_host_lid_suspends_on_battery"] != false || a["rookery_host_login"] != true {
		t.Fatalf("host/physical: %v", a)
	}
	if a := role["workstation/toolchains"]["vars"].(map[string]any); a["rookery_workstation_jvm"] != false || a["rookery_workstation_web"] != true {
		t.Fatalf("workstation/toolchains: %v", a)
	}
	if d := role["host/cockpit"]; d["tasks"] != "tasks/cockpit.yml" || d["plugin"] != "host" {
		t.Fatalf("host/cockpit: %v", d)
	}
	if b.Features[4].ID() != "host/cockpit" || len(b.Features[4].Feature.Units) != 1 {
		t.Fatalf("the bundle's features: %+v", b.Features)
	}
	if probs := provision.Check(provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "host/physical", Config: map[string]any{"laptop": "maybe"}}}}, c); len(probs) == 0 {
		t.Fatal("laptop: maybe was taken")
	}
}

// TestWorkspaceIDE covers the profile and bundle of workspace_ide. It
// must also work on its own, without the desktop or toolchain features.
func TestWorkspaceIDE(t *testing.T) {
	p := provision.Profile{Type: "workstation", Features: []provision.FeatureUse{{
		Feature: "workstation/ide", Config: map[string]any{"workspace": "projects/notes", "hub": "https://hub.example.com"},
	}}}
	b, err := provision.Build(p, 1, builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	rf, err := provision.RoleFeatures(b.Features)
	if err != nil {
		t.Fatal(err)
	}
	if len(rf) != 1 {
		t.Fatalf("got %d features, want just the IDE", len(rf))
	}
	ide := rf[0].(map[string]any)
	cfg := ide["vars"].(map[string]any)
	if ide["tasks"] != "tasks/ide.yml" || cfg["rookery_workstation_workspace"] != "projects/notes" || cfg["rookery_workstation_hub"] != "https://hub.example.com" {
		t.Fatalf("IDE role: %v", ide)
	}
}

// TestDeclaredSecretsReachTheRole: a feature's declared secrets reach the
// role as declarations with their files, and the apply's vars as
// rookery_<plugin>_<name>, never in the feature's config.
func TestDeclaredSecretsReachTheRole(t *testing.T) {
	p := provision.Profile{Type: "workstation", Features: []provision.FeatureUse{{Feature: "backup/restic",
		Config: map[string]any{"repository": "rclone:b2:made-up/laptop"}, Secrets: []string{"password"},
		SecretValues: map[string]string{"password": "made-up-password"}}}}
	b, err := provision.Build(p, 1, builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	rf, err := provision.RoleFeatures(b.Features)
	if err != nil {
		t.Fatal(err)
	}
	backup := rf[0].(map[string]any)
	secrets, _ := backup["secrets"].([]any)
	if len(secrets) != 2 {
		t.Fatalf("backup's secrets: %v", secrets)
	}
	password := secrets[0].(map[string]any)
	if password["name"] != "password" || password["file"] != "~/.config/rookery-backup/password" || password["mode"] != "0600" {
		t.Fatalf("password: %v", password)
	}
	if v := backup["vars"].(map[string]any); v["rookery_backup_password"] != nil {
		t.Fatalf("the secret is in the feature's config: %v", v)
	}
	if v := provision.Vars(p, 1); v["rookery_backup_password"] != "made-up-password" {
		t.Fatalf("the apply's vars: %v", v)
	}
}

func TestCheck(t *testing.T) {
	c := provision.NewCatalogue(builtin(t))
	for _, tc := range []struct {
		p    provision.Profile
		code string
	}{
		{provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "docker/engine"}}}, ""},
		{provision.Profile{Type: "workstation", Settings: map[string]any{"agent": "bot", "agentPrivileges": "limited"}}, ""},
		{provision.Profile{Type: "workstation", Settings: map[string]any{"windowRules": []any{
			map[string]any{"class": "(?i)^apport", "action": "dismiss", "name": "crash-reporter"},
			map[string]any{"title": "Unlock the keyring", "action": "accept", "keys": "Return"},
		}}}, ""},
		{provision.Profile{Type: "server"}, "invalid"},
		{provision.Profile{Type: "managed", Features: []provision.FeatureUse{{Feature: "docker/engine"}}}, "invalid"},
		{provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "nope/thing"}}}, "not_found"},
		{provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "Docker"}}}, "invalid"},
		{provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "docker/engine"}, {Feature: "docker/engine"}}}, "duplicate"},
		{provision.Profile{Type: "workstation", Features: []provision.FeatureUse{{Feature: "incus/server"}}}, "invalid"},
		{provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "docker/engine", Config: map[string]any{"color": "red"}}}}, "unknown"},
		{provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "incus/server", Config: map[string]any{"pool_driver": "ntfs"}}}}, "invalid"},
		{provision.Profile{Type: "nest", Settings: map[string]any{"agent": "bot"}}, "invalid"},
		{provision.Profile{Type: "workstation", Settings: map[string]any{"agent": "Bad Name"}}, "invalid"},
		{provision.Profile{Type: "nest", Settings: map[string]any{"securityUpdates": "yes"}}, "invalid"},
		{provision.Profile{Type: "nest", Settings: map[string]any{"colour": "x"}}, "unknown"},
	} {
		probs := provision.Check(tc.p, c)
		got := ""
		if len(probs) > 0 {
			got = probs[0].Code
		}
		if got != tc.code {
			t.Errorf("%+v: %v, want %q", tc.p, probs, tc.code)
		}
	}
	// The dropped fields are named for the warning.
	st := plugindef.ConfigType(c.Features[0].Facet)
	if names := provision.UnknownConfig(st, map[string]any{"color": "red"}); len(names) != 1 || names[0] != "color" {
		t.Fatalf("unknown fields: %v", names)
	}
}

// TestBuildDropsRemovedFields: an apply of a profile stored before a field
// was removed drops the field and goes ahead, while a write is still
// checked strictly.
func TestBuildDropsRemovedFields(t *testing.T) {
	p := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "docker/engine",
		Config: map[string]any{"sysbox": true, "sysbox_version": "old"}}}}
	b, err := provision.Build(p, 1, builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	features, err := provision.RoleFeatures(b.Features)
	if err != nil {
		t.Fatal(err)
	}
	if vars, _ := features[0].(map[string]any)["vars"].(map[string]any); vars["rookery_docker_sysbox_version"] != nil {
		t.Fatalf("the dropped field is in the feature's vars: %v", vars)
	}
}

func TestBundle(t *testing.T) {
	p := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "incus/server", Config: map[string]any{"pool": "tank"}}},
		Settings: map[string]any{"timezone": "Europe/Berlin"}}
	a, err := provision.Build(p, 7, builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	b, err := provision.Build(p, 7, builtin(t))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Data, b.Data) {
		t.Fatal("the same profile gave two bundles")
	}
	if a.Vars["rookery_timezone"] != "Europe/Berlin" || a.Vars["rookery_security_updates"] != true {
		t.Fatalf("vars: %v", a.Vars)
	}
	if a.Vars["rookery_agent_memory_high"] != "85%" || a.Vars["rookery_agent_memory_max"] != "92%" || a.Vars["rookery_zram"] != "auto" {
		t.Fatalf("memory vars: %v", a.Vars)
	}
	args, err := provision.DecodeConfig(a.Features[0].Feature, a.Features[0].Config)
	if err != nil || args["pool"] != "tank" || args["bridge"] != "incusbr0" {
		t.Fatalf("feature config with defaults: %v %v", args, err)
	}
	files := map[string]string{}
	modes := map[string]int64{}
	err = provision.Unpack(bytes.NewReader(a.Data), a.SHA256[:], func(name string, mode int64, r io.Reader) error {
		bb, err := io.ReadAll(r)
		files[name] = string(bb)
		modes[name] = mode
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if modes[provision.VarsFile] != 0o600 {
		t.Errorf("vars.json, which carries the secrets, is %o", modes[provision.VarsFile])
	}
	for _, f := range []string{"apply.yml", "ansible.cfg", "vars.json", "roles/rookery/tasks/main.yml", "plugins/incus/plugin.spar", "plugins/incus/tasks/server.yml"} {
		if _, ok := files[f]; !ok {
			t.Errorf("the bundle has no %s", f)
		}
	}
	if _, ok := files["plugins/docker/plugin.spar"]; ok {
		t.Error("the bundle holds a plugin the profile does not use")
	}
	other := a.SHA256
	other[0] ^= 1
	if err := provision.Unpack(bytes.NewReader(a.Data), other[:], func(string, int64, io.Reader) error { return nil }); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("a wrong SHA-256: %v", err)
	}
	if _, err := provision.Build(provision.Profile{Type: "managed"}, 1, builtin(t)); err == nil {
		t.Fatal("a managed host's bundle")
	}
}

// The bundle says where each plugin's code was accepted from, so that its
// tasks deploy that commit; a newer commit changes the bundle's hash even
// when the plugin's folder stays the same.
func TestBundleSources(t *testing.T) {
	p := provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "incus/server"}}}
	plugins := builtin(t)
	a, err := provision.Build(p, 1, plugins)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"incus": provision.Source{Kind: "builtin", Location: "rookery"}}
	if !reflect.DeepEqual(a.Vars[provision.SourcesVar], want) {
		t.Fatalf("the sources of the built-in plugins: %v", a.Vars[provision.SourcesVar])
	}
	plugins["incus"].Source = provision.Source{Kind: "git", Location: "https://git.example/tools.git", Commit: strings.Repeat("a", 40),
		Version: "1.2.0", Release: "https://git.example/tools/releases/v1.2.0/", SHA256: map[string]string{"tools-linux-amd64": strings.Repeat("c", 64)}}
	b, err := provision.Build(p, 1, plugins)
	if err != nil {
		t.Fatal(err)
	}
	plugins["incus"].Source.Commit = strings.Repeat("b", 40)
	c, err := provision.Build(p, 1, plugins)
	if err != nil {
		t.Fatal(err)
	}
	if a.SHA256 == b.SHA256 || b.SHA256 == c.SHA256 {
		t.Fatal("a plugin's source or commit changed and the bundle did not")
	}
	var vars struct {
		Sources map[string]map[string]any `json:"rookery_plugin_sources"`
	}
	err = provision.Unpack(bytes.NewReader(b.Data), b.SHA256[:], func(name string, _ int64, r io.Reader) error {
		bb, err := io.ReadAll(r)
		if name == provision.VarsFile {
			err = json.Unmarshal(bb, &vars)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := vars.Sources["incus"]; got["kind"] != "git" || got["location"] != "https://git.example/tools.git" || got["commit"] != strings.Repeat("a", 40) ||
		got["version"] != "1.2.0" || got["release"] != "https://git.example/tools/releases/v1.2.0/" ||
		!reflect.DeepEqual(got["sha256"], map[string]any{"tools-linux-amd64": strings.Repeat("c", 64)}) {
		t.Fatalf("vars.json: %v", vars.Sources)
	}
	if _, ok := vars.Sources["docker"]; ok {
		t.Fatal("the sources of plugins the profile does not use")
	}
}

func TestVar(t *testing.T) {
	if v := provision.Var("agentPrivileges"); v != "rookery_agent_privileges" {
		t.Fatal(v)
	}
}

func TestParseEvent(t *testing.T) {
	if e, err := provision.ParseEvent([]byte(`{"play":"p","task":"t","status":"changed","ms":5}`)); err != nil || e.Status != "changed" {
		t.Fatal(e, err)
	}
	if _, err := provision.ParseEvent([]byte(`{"task":"t","status":"weird"}`)); err == nil {
		t.Fatal("an unknown status")
	}
	var got []provision.Event
	provision.ReadEvents(strings.NewReader("{\"task\":\"a\",\"status\":\"ok\"}\nnot json\n{\"end\":true,\"ok\":true}\n"), func(e provision.Event) { got = append(got, e) })
	if len(got) != 2 || !got[1].End {
		t.Fatal(got)
	}
}
