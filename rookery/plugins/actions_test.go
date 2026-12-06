package plugins_test

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/plugins"
)

// TestBuiltinActions runs every built-in action's script with fake CLIs
// on PATH: a result action must print one JSON document of its method's
// type, and every other action must exit 0.
func TestBuiltinActions(t *testing.T) {
	for _, id := range plugins.IDs() {
		b, err := plugins.Definition(id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		d, err := plugindef.DecodeDefinition(b)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		files, err := plugins.Files(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range d.Features {
			for _, m := range f.Actions() {
				name := id + "/" + f.ID + "." + m.Name
				t.Run(name, func(t *testing.T) {
					out, err := runAction(t, id, files, f, m)
					if err != nil {
						t.Fatalf("%s: %v\n%s", name, err, out)
					}
					kind := plugindef.AnnotationText(m.Annotations, "rookery.ui.result")
					if kind == "" {
						return
					}
					var plain any
					dec := json.NewDecoder(strings.NewReader(out))
					if err := dec.Decode(&plain); err != nil {
						t.Fatalf("%s: its output is not one JSON document: %v\n%s", name, err, out)
					}
					var extra any
					if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
						t.Fatalf("%s: it printed more than one JSON document\n%s", name, out)
					}
					if _, err := sval.FromPlain(f.Facet, m.Output, plain); err != nil {
						t.Fatalf("%s: its %s result does not decode: %v\n%s", name, kind, err, out)
					}
				})
			}
		}
	}
}

// actionTestArgs are an action's name and the arguments its input takes
// in the test.
func actionTestArgs(id, feature, action string) []string {
	args := []string{action}
	switch id + "/" + feature + "." + action {
	case "backup/restic.restore":
		args = append(args, "latest")
	case "host/storage.cleanup":
		args = append(args, "false")
	}
	return args
}

// runAction runs one action's script in a temporary account, with the
// test's fake CLIs first on PATH.
func runAction(t *testing.T, id string, files fs.FS, f plugindef.Feature, m schema.Method) (string, error) {
	t.Helper()
	script, err := fs.ReadFile(files, f.Script)
	if err != nil {
		return "", err
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	for _, d := range []string{home, filepath.Join(home, ".config", "rookery-backup"), filepath.Join(home, ".plastic4"),
		filepath.Join(dir, "state"), filepath.Join(dir, "etc"), filepath.Join(dir, "tmp")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "rookery-backup", "password"), []byte("test\n"), 0o600); err != nil {
		return "", err
	}
	conf := "AGENT_HOME=" + home + "\nREPOSITORY=local:" + filepath.Join(dir, "repo") + "\n" +
		"KEEP_DAILY=7\nKEEP_WEEKLY=4\nKEEP_MONTHLY=6\nPATHS=(" + home + ")\n"
	if err := os.WriteFile(filepath.Join(dir, "backup.conf"), []byte(conf), 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(home, ".plastic4", "client.conf"), []byte("WorkingMode=SSH\nServer=example.test:8087\n"), 0o600); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "action")
	if err := os.WriteFile(path, script, 0o755); err != nil {
		return "", err
	}
	cmd := exec.Command(path, actionTestArgs(id, f.ID, m.Name)...)
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"ROOKERY_AGENT=agent",
		"ROOKERY_AGENT_HOME="+home,
		"ROOKERY_BACKUP_CONF="+filepath.Join(dir, "backup.conf"),
		"ROOKERY_BACKUP_STATE="+filepath.Join(dir, "state"),
		"ROOKERY_ETC="+filepath.Join(dir, "etc"),
		"ROOKERY_TMP_DIRS="+filepath.Join(dir, "tmp"),
		"PATH="+filepath.Join("testdata", "bin")+":"+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
