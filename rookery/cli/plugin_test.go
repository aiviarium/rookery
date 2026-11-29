package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

func TestPluginCommands(t *testing.T) {
	_, e := hubEnv(t, testenv.AdminToken)
	code, out, errOut := run(t, e, "plugin", "list")
	if code != 0 || !strings.Contains(out, "docker") || !strings.Contains(out, "active") {
		t.Fatalf("plugin list: %d %q %s", code, out, errOut)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "shelf", "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"shelf/plugin.json":     `{"id":"shelf","version":"1.0.0","contributes":{"hostFeatures":[{"id":"books","label":"Books","types":["node"],"tasks":"tasks/books.yml"}]}}`,
		"shelf/tasks/books.yml": "---\n- name: Shelve\n  ansible.builtin.debug:\n    msg: books\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// This hub has no rookery.jobs to follow jobs with; the test polls.
	code, out, errOut = run(t, e, "plugin", "source", "add", "folder", dir, "--no-follow")
	if code != 0 || !strings.Contains(out, "plugins.read") {
		t.Fatalf("plugin source add: %d %q %s", code, out, errOut)
	}
	var srcs []sourceJSON
	eventually(t, "the source is read", func() bool {
		_, out, _ := run(t, e, "plugin", "source", "list", "--json")
		return json.Unmarshal([]byte(out), &srcs) == nil && len(srcs) == 2 && len(srcs[1].Plugins) == 1 && srcs[1].Plugins[0] == "shelf"
	})
	if code, out, errOut = run(t, e, "plugin", "install", srcs[1].ID, "shelf", "--no-follow"); code != 0 {
		t.Fatalf("plugin install: %d %q %s", code, out, errOut)
	}
	eventually(t, "shelf is installed", func() bool {
		_, out, _ := run(t, e, "profile", "features")
		return strings.Contains(out, "shelf/books")
	})
	if code, out, _ = run(t, e, "plugin", "disable", "shelf"); code != 0 || !strings.Contains(out, "shelf: disabled") {
		t.Fatalf("plugin disable: %q", out)
	}
	if code, _, errOut = run(t, e, "plugin", "source", "remove", srcs[1].ID); code == 0 || !strings.Contains(errOut, "shelf") {
		t.Fatalf("removing a source in use: %d %s", code, errOut)
	}
	if code, out, _ = run(t, e, "webhook", "list"); code != 0 || !strings.Contains(out, "No webhooks") {
		t.Fatalf("webhook list: %q", out)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 10 s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
