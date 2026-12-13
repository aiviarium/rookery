package plugins_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/plugins"
)

// TestWorkspaceBuild runs the installer with fake tools. A failed
// revision must not replace the running IDE or count as a good build.
func TestWorkspaceBuild(t *testing.T) {
	files, err := plugins.Files("workstation")
	if err != nil {
		t.Fatal(err)
	}
	pin, err := fs.ReadFile(files, "files/sparrow.rev")
	if err != nil {
		t.Fatal(err)
	}
	rev := strings.TrimSpace(string(pin))
	home := t.TempDir()
	for name, script := range map[string]string{
		"git": `case "$1" in
  init) mkdir -p heron/editors/theia; echo example > heron/editors/theia/workspace.mjs ;;
  fetch) test "$5" = "$REVISION" ;;
  -c) test "$6" = "$REVISION" ;;
  *) exit 1 ;;
esac`,
		"mise": `if [ "$1" = install ]; then exit 0; fi
while [ "$1" != -- ]; do shift; done
shift
exec "$@"`,
		"bun": `case "$*" in
  "install --frozen-lockfile") touch installed ;;
  "run --cwd heron/editors/theia build:workspace") test -f installed && test "$BUILD" = yes ;;
  *) exit 1 ;;
esac`,
		"node": "exit 0",
		"npm":  "exit 0",
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	install := func(revision, build string, ok bool) {
		t.Helper()
		cmd := exec.Command("bash", "workstation/files/build-ide.sh", revision)
		cmd.Env = []string{"HOME=" + home, "PATH=" + home + ":/usr/bin:/bin", "REVISION=" + revision, "BUILD=" + build}
		if out, err := cmd.CombinedOutput(); (err == nil) != ok {
			t.Fatalf("build %s, expected success %t: %v\n%s", revision, ok, err, out)
		}
	}
	install(rev, "no", false)
	install(rev, "yes", true)
	install(rev, "no", true) // Reapply does not build again.
	install(strings.Repeat("a", 40), "no", false)
	install(rev, "no", true)
	install("../outside", "yes", false)
}
