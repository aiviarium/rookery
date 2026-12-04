package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

// An admin sees the version the server runs and the newest release from
// their own machine, checks again on request, and turns upgrading by
// itself on; it is off until then.
func TestServerReleaseCheck(t *testing.T) {
	mux := http.NewServeMux()
	var latest atomic.Value
	latest.Store("v2.0.0")
	mux.HandleFunc("/mirror/latest", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(latest.Load().(string))) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	te, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.Release = release.New("2.0.0", "", t.TempDir())
		o.ReleaseSource = release.Source{URL: srv.URL + "/mirror"}
		o.ReleaseCheckEvery = time.Hour
	})
	// The leader reads the source once it leads.
	te.Eventually("the leader checks for a release", func() bool {
		code, out, _ := run(t, e, "server", "status")
		return code == 0 && strings.Contains(out, "2.0.0 is the newest")
	})
	latest.Store("v2.1.0")
	code, out, errOut := run(t, e, "server", "check")
	if code != 0 || !strings.Contains(out, "2.1.0 is out") || !strings.Contains(out, "rookery 2.0.0") {
		t.Fatalf("server check: %d %q %s", code, out, errOut)
	}
	if code, out, _ = run(t, e, "server", "auto-upgrade"); code != 0 || !strings.Contains(out, "only when told") {
		t.Fatalf("auto-upgrade: %d %q", code, out)
	}
	if code, out, _ = run(t, e, "server", "auto-upgrade", "on"); code != 0 || !strings.Contains(out, "upgrades itself") {
		t.Fatalf("auto-upgrade on: %d %q", code, out)
	}
	if code, out, _ = run(t, e, "server", "status", "--json"); code != 0 || !strings.Contains(out, `"autoUpgrade": true`) || !strings.Contains(out, `"newer": true`) {
		t.Fatalf("status --json: %d %q", code, out)
	}
	// A source that does not answer is said, and the version found before stays.
	srv.Close()
	if code, _, errOut = run(t, e, "server", "check"); code == 0 || !strings.Contains(errOut, "release source did not answer") {
		t.Fatalf("check without a source: %d %s", code, errOut)
	}
	if code, out, _ = run(t, e, "server", "status"); code != 0 || !strings.Contains(out, "2.1.0 is out") || !strings.Contains(out, "release check failed") {
		t.Fatalf("status after a failed check: %d %q", code, out)
	}
}
