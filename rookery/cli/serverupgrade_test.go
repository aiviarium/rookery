package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiviarium/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/upgrade"
	"github.com/aiviarium/sparrow/go/node"
)

func script(version string) []byte { return []byte("#!/bin/sh\necho rookery " + version + "\n") }

// systemctl is a log; everything else runs.
type recordingSystem struct {
	mu   sync.Mutex
	cmds []string
}

func (s *recordingSystem) Run(ctx context.Context, in io.Reader, name string, args ...string) ([]byte, error) {
	if name != "systemctl" {
		return install.Exec{}.Run(ctx, in, name, args...)
	}
	s.mu.Lock()
	s.cmds = append(s.cmds, strings.Join(args, " "))
	s.mu.Unlock()
	if args[0] == "is-active" {
		return []byte("active\n"), nil
	}
	return nil, nil
}

// serverWorld is a server that upgrades: a release mirror, the directories
// of an installed server, and the upgrade unit, played here by a goroutine
// that runs what the path unit would start when a request appears.
type serverWorld struct {
	l       upgrade.Layout
	mirror  *httptest.Server
	latest  atomic.Value
	running atomic.Value
	// healthy says whether the server comes up on the new program.
	healthy atomic.Bool
	sys     *recordingSystem
	applies atomic.Int32
}

func newServerWorld(t *testing.T) *serverWorld {
	root := t.TempDir()
	w := &serverWorld{sys: &recordingSystem{}}
	w.latest.Store("v2.1.0")
	w.running.Store("2.0.0")
	w.healthy.Store(true)
	w.l = upgrade.Layout{Binary: filepath.Join(root, "bin", "rookery"), Previous: filepath.Join(root, "bin", "rookery.previous"), ReleaseDir: filepath.Join(root, "release"),
		Dir: filepath.Join(root, "upgrade"), RequestDir: filepath.Join(root, "upgrade", "request"), ServerFile: filepath.Join(root, "server.json"), UnitDir: filepath.Join(root, "units")}
	for p, b := range map[string][]byte{w.l.Binary: script("2.0.0"), w.l.ServerFile: []byte("{}"), filepath.Join(w.l.UnitDir, install.UpgradePath): nil,
		filepath.Join(w.l.UnitDir, install.HubUnit): []byte("hub"), filepath.Join(w.l.UnitDir, install.ServeUnit): []byte("serve")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(w.l.RequestDir, 0o750); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte(w.latest.Load().(string))) })
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		tag, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		prog := script(strings.TrimPrefix(tag, "v"))
		if name == "SHA256SUMS" {
			sum := sha256.Sum256(prog)
			fmt.Fprintf(rw, "%s  rookery-linux-amd64\n", hex.EncodeToString(sum[:]))
			return
		}
		if name == "rookery-linux-amd64" {
			_, _ = rw.Write(prog)
			return
		}
		http.NotFound(rw, r)
	})
	w.mirror = httptest.NewServer(mux)
	t.Cleanup(w.mirror.Close)
	return w
}

func (w *serverWorld) source() release.Source { return release.Source{URL: w.mirror.URL} }

// unit plays rookery-upgrade.path and the service it starts.
func (w *serverWorld) unit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	ch := upgrade.Channel{L: w.l}
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(w.l.RequestDir, install.UpgradeRequestFile)); err != nil {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			req, err := ch.Take()
			if err != nil {
				continue
			}
			w.applies.Add(1)
			_, _ = upgrade.Apply(ctx, upgrade.Options{Layout: w.l, Source: w.source(), System: w.sys, Version: w.running.Load().(string), Request: req, OS: "linux", Arch: "amd64",
				HealthTimeout: 300 * time.Millisecond, HealthEvery: time.Millisecond,
				Healthy: func(_ context.Context, version string) error {
					if version != w.running.Load().(string) {
						if !w.healthy.Load() {
							return errors.New("rookery serve runs " + w.running.Load().(string))
						}
						w.running.Store(version)
					}
					return nil
				},
				Refresh: func(context.Context) error { return nil }})
		}
	}()
}

// withJobs publishes rookery.jobs, which the CLI follows upgrades with.
func withJobs(o *serve.Options) {
	o.PlatformFacets = func(d facet.Deps) ([]*node.Facet, error) {
		return facets.Build(facets.Deps{Platform: d.Platform, Log: d.Log, Caller: d.Caller})
	}
}

func upgradeEnv(t *testing.T, w *serverWorld) (*testenv.Env, *Env) {
	upgradePoll = 10 * time.Millisecond
	t.Cleanup(func() { upgradePoll = 2 * time.Second })
	ch := upgrade.Channel{L: w.l}
	return hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.Release = release.New("2.0.0", "", t.TempDir())
		o.ReleaseSource = w.source()
		o.ReleaseCheckEvery = time.Hour
		o.Upgrade = &ch
		withJobs(o)
	})
}

// An admin upgrades the server from their own machine: the job's log
// streams the upgrade, the command waits for the server to be back, and
// status says how it came out.
func TestServerUpgradeThroughTheHub(t *testing.T) {
	w := newServerWorld(t)
	w.unit(t)
	_, e := upgradeEnv(t, w)
	code, out, errOut := run(t, e, "server", "upgrade")
	if code != 0 {
		t.Fatalf("server upgrade: %d\n%s\n%s", code, out, errOut)
	}
	for _, want := range []string{"upgrading rookery from 2.0.0 to 2.1.0", "matches the release's SHA256SUMS", "restarting"} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %q:\n%s", want, out)
		}
	}
	if !strings.Contains(errOut, "done: the server runs 2.1.0") {
		t.Fatalf("stderr: %s", errOut)
	}
	if b, _ := os.ReadFile(w.l.Binary); string(b) != string(script("2.1.0")) {
		t.Fatalf("the program: %s", b)
	}
	code, out, _ = run(t, e, "server", "status")
	if code != 0 || !strings.Contains(out, "last upgrade: done, from 2.0.0 to 2.1.0") {
		t.Fatalf("status: %d %s", code, out)
	}
	// With nothing newer, asking again says so and starts nothing.
	w.latest.Store("v2.0.0")
	if code, _, errOut = run(t, e, "server", "upgrade"); code == 0 || !strings.Contains(errOut, "2.0.0") || w.applies.Load() != 1 {
		t.Fatalf("again: %d %s (%d upgrades)", code, errOut, w.applies.Load())
	}
}

func TestServerUpgradeThatDoesNotHoldRollsBack(t *testing.T) {
	w := newServerWorld(t)
	w.healthy.Store(false)
	w.unit(t)
	_, e := upgradeEnv(t, w)
	code, out, errOut := run(t, e, "server", "upgrade", "--to", "2.1.0")
	if code == 0 || !strings.Contains(errOut, "did not hold") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	if b, _ := os.ReadFile(w.l.Binary); string(b) != string(script("2.0.0")) {
		t.Fatalf("the old program is not back: %s", b)
	}
	if _, out, _ = run(t, e, "server", "status"); !strings.Contains(out, "last upgrade: rolledBack") {
		t.Fatalf("status: %s", out)
	}
}

func TestServerUpgradeWithoutTheUnit(t *testing.T) {
	w := newServerWorld(t)
	if err := os.Remove(filepath.Join(w.l.UnitDir, install.UpgradePath)); err != nil {
		t.Fatal(err)
	}
	_, e := upgradeEnv(t, w)
	if code, _, errOut := run(t, e, "server", "upgrade"); code == 0 || !strings.Contains(errOut, "run `rookery server install` on it once") {
		t.Fatalf("%d %s", code, errOut)
	}
	if _, out, _ := run(t, e, "server", "status"); !strings.Contains(out, "upgrading by call: not possible yet") {
		t.Fatalf("status: %s", out)
	}
	if code, _, errOut := run(t, e, "server", "upgrade", "--to", "x; reboot"); code != 2 || !strings.Contains(errOut, "not a release's version") {
		t.Fatalf("a version that is not one: %d %s", code, errOut)
	}
}

// With upgrading by itself on, the leader upgrades when it finds a newer
// release, once: a release that did not hold is not tried again.
func TestServerUpgradesItselfWhenAdminsAllowIt(t *testing.T) {
	w := newServerWorld(t)
	w.healthy.Store(false)
	w.unit(t)
	te, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		ch := upgrade.Channel{L: w.l}
		o.Release = release.New("2.0.0", "", t.TempDir())
		o.ReleaseSource = w.source()
		o.ReleaseCheckEvery = 20 * time.Millisecond
		o.Upgrade = &ch
		withJobs(o)
	})
	if code, _, errOut := run(t, e, "server", "auto-upgrade", "on"); code != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	te.Eventually("the leader tries the upgrade", func() bool {
		_, out, _ := run(t, e, "server", "status")
		return strings.Contains(out, "last upgrade: rolledBack")
	})
	// Several checks later it is still the one try.
	time.Sleep(200 * time.Millisecond)
	if n := w.applies.Load(); n != 1 {
		t.Fatalf("%d upgrades of the same release", n)
	}
	// A newer release is another try, and holds.
	w.healthy.Store(true)
	w.latest.Store("v2.2.0")
	// The hub of this test cannot restart on the new program, so it keeps
	// finding the release newer; the program the unit installed is the proof.
	te.Eventually("the leader upgrades to the newer release", func() bool { return w.running.Load() == "2.2.0" })
}
