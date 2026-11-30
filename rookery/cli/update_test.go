package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/serve"
)

func TestHostAutoUpdate(t *testing.T) {
	prog := filepath.Join(t.TempDir(), "rookery")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho rookery 2.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) { o.Release = release.New("2.0.0", prog, t.TempDir()) })
	code, out, errOut := run(t, e, "host", "auto-update")
	if code != 0 || !strings.Contains(out, "is on") || !strings.Contains(out, "rookery 2.0.0 for linux/") {
		t.Fatalf("auto-update: %d %q %s", code, out, errOut)
	}
	if code, out, errOut = run(t, e, "host", "auto-update", "off"); code != 0 || !strings.Contains(out, "is off") {
		t.Fatalf("auto-update off: %d %q %s", code, out, errOut)
	}
	if code, out, _ = run(t, e, "host", "auto-update"); code != 0 || !strings.Contains(out, "is off") {
		t.Fatalf("auto-update stays off: %d %q", code, out)
	}
	if code, _, errOut = run(t, e, "host", "update"); code == 0 || !strings.Contains(errOut, "--all") {
		t.Fatalf("host update without hosts: %d %s", code, errOut)
	}
	// No host is online, so none is behind.
	if code, _, errOut = run(t, e, "host", "update", "--all"); code == 0 || !strings.Contains(errOut, "runs the server's rookeryd") {
		t.Fatalf("host update --all with nothing to do: %d %s", code, errOut)
	}
}
