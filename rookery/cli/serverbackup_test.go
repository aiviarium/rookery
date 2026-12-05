package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/serve"
)

func TestServerBackupWritesAFile(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.StateDir = filepath.Join(dir, "serve")
		o.Backup = &facet.Backup{ServerFile: file("server.json", "{}"), SecretKeyFile: file("seal.key", "k"), BootstrapFile: file("boot", "b"), HubKeyFile: file("hub.key", "h")}
	})
	out := filepath.Join(t.TempDir(), "backup.tar.gz")
	code, stdout, stderr := run(t, e, "server", "backup", "--out", out)
	if code != 0 || !strings.Contains(stdout, "wrote "+out) || !strings.Contains(stderr, "offline CA") {
		t.Fatalf("%d\n%s\n%s", code, stdout, stderr)
	}
	fi, err := os.Stat(out)
	if err != nil || fi.Mode().Perm() != 0o600 || fi.Size() == 0 {
		t.Fatalf("the file: %v %v", fi, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(out), ".backup*")); len(left) > 0 {
		t.Fatalf("left over: %v", left)
	}
	// It is never written over a file.
	before, _ := os.ReadFile(out)
	if code, _, stderr = run(t, e, "server", "backup", "--out", out); code == 0 || !strings.Contains(stderr, "exists") {
		t.Fatalf("again: %d %s", code, stderr)
	}
	if after, _ := os.ReadFile(out); string(after) != string(before) {
		t.Fatal("the existing file was changed")
	}
	if code, _, _ = run(t, e, "server", "backup"); code != 2 {
		t.Fatalf("without --out: %d", code)
	}
}

func TestServerBackupRefusedForMembers(t *testing.T) {
	_, e := hubEnv(t, testenv.MemberToken)
	out := filepath.Join(t.TempDir(), "backup.tar.gz")
	if code, _, _ := run(t, e, "server", "backup", "--out", out); code == 0 {
		t.Fatal("a member made a backup")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("a file was written")
	}
}
