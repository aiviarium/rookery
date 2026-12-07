package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/upgrade"
	"github.com/aiviarium/rookery/rookery/webbuild"
	"github.com/aiviarium/rookery/rookery/webfacet"
)

func script(version string) []byte { return []byte("#!/bin/sh\necho rookery " + version + "\n") }

// systemctl is a log; everything else runs.
type recordingSystem struct {
	mu   sync.Mutex
	cmds []string
	// docker, when set, answers docker's commands, which are recorded;
	// without it they run.
	docker func(args []string) []byte
}

func (s *recordingSystem) Run(ctx context.Context, in io.Reader, name string, args ...string) ([]byte, error) {
	if name == "docker" && s.docker != nil {
		s.mu.Lock()
		s.cmds = append(s.cmds, "docker "+strings.Join(args, " "))
		s.mu.Unlock()
		return s.docker(args), nil
	}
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
	l upgrade.Layout
	// releaseDir holds the programs the server offers its hosts: none here.
	releaseDir string
	mirror     *httptest.Server
	latest     atomic.Value
	running    atomic.Value
	// healthy says whether the server comes up on the new program.
	healthy atomic.Bool
	sys     *recordingSystem
	applies atomic.Int32
	// pluginAPI is the plugin API every release's manifest provides.
	pluginAPI atomic.Value
	// identity replaces what moving to the built-in issuer asks of the machine.
	identity upgrade.Identity
}

// manifest is the release.json of a release.
func (w *serverWorld) manifest(tag string) []byte {
	b, _ := json.Marshal(map[string]any{"schema": 1, "component": "rookery", "version": strings.TrimPrefix(tag, "v"), "commit": strings.Repeat("ab", 20),
		"provides": map[string]string{"rookery.plugin-api": w.pluginAPI.Load().(string), "rookery.capability.plugin-sources": "1.0.0"}, "requires": map[string]string{}})
	return b
}

func newServerWorld(t *testing.T) *serverWorld {
	root := t.TempDir()
	w := &serverWorld{sys: &recordingSystem{}, releaseDir: filepath.Join(root, "release")}
	w.latest.Store("v2.1.0")
	w.running.Store("2.0.0")
	w.healthy.Store(true)
	w.pluginAPI.Store(plugindef.APIVersion)
	w.l = upgrade.Layout{Binary: filepath.Join(root, "bin", "rookery"), Previous: filepath.Join(root, "bin", "rookery.previous"),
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
		manifest := w.manifest(tag)
		if name == "SHA256SUMS" {
			sum := sha256.Sum256(prog)
			fmt.Fprintf(rw, "%s  rookery-linux-amd64\n", hex.EncodeToString(sum[:]))
			msum := sha256.Sum256(manifest)
			fmt.Fprintf(rw, "%s  release.json\n", hex.EncodeToString(msum[:]))
			return
		}
		if name == "release.json" {
			_, _ = rw.Write(manifest)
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
			_, _ = upgrade.Apply(ctx, upgrade.Options{Layout: w.l, ReleaseDir: w.releaseDir, Source: w.source(), System: w.sys, Version: w.running.Load().(string), Request: req, OS: "linux", Arch: "amd64", Identity: w.identity,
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

func upgradeEnv(t *testing.T, w *serverWorld) (*testenv.Env, *Env) {
	upgradePoll = 10 * time.Millisecond
	t.Cleanup(func() { upgradePoll = 2 * time.Second })
	ch := upgrade.Channel{L: w.l}
	return hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.Release = release.New("2.0.0", "", t.TempDir())
		o.ReleaseSource = w.source()
		o.ReleaseCheckEvery = time.Hour
		o.Upgrade = &ch
	})
}

// An admin upgrades the server from their own machine: the job's log
// streams the upgrade, the command waits for the server to be back, and
// status says how it came out.
func TestServerUpgradeThroughTheHub(t *testing.T) {
	w := newServerWorld(t)
	w.unit(t)
	_, e := upgradeEnv(t, w)
	code, out, errOut := run(t, e, "server", "upgrade", "--no-follow")
	if code != 0 {
		t.Fatalf("server upgrade: %d\n%s\n%s", code, out, errOut)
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
	if code, _, errOut = run(t, e, "server", "upgrade", "--no-follow"); code == 0 || !strings.Contains(errOut, "2.0.0") || w.applies.Load() != 1 {
		t.Fatalf("again: %d %s (%d upgrades)", code, errOut, w.applies.Load())
	}
}

func TestServerUpgradeThatDoesNotHoldRollsBack(t *testing.T) {
	w := newServerWorld(t)
	w.healthy.Store(false)
	w.unit(t)
	_, e := upgradeEnv(t, w)
	code, out, errOut := run(t, e, "server", "upgrade", "--no-follow", "--to", "2.1.0")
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
	if code, _, errOut := run(t, e, "server", "upgrade", "--no-follow"); code == 0 || !strings.Contains(errOut, "run `rookery server install` on it once") {
		t.Fatalf("%d %s", code, errOut)
	}
	if _, out, _ := run(t, e, "server", "status"); !strings.Contains(out, "upgrading by call: not possible yet") {
		t.Fatalf("status: %s", out)
	}
	if code, _, errOut := run(t, e, "server", "upgrade", "--to", "x; reboot"); code != 2 || !strings.Contains(errOut, "not a release's version") {
		t.Fatalf("a version that is not one: %d %s", code, errOut)
	}
}

// With upgrading by itself on, the server upgrades when it finds a newer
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
	})
	if code, _, errOut := run(t, e, "server", "auto-upgrade", "on"); code != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	te.Eventually("the server tries the upgrade", func() bool {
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
	te.Eventually("the server upgrades to the newer release", func() bool { return w.running.Load() == "2.2.0" })
}

// --no-web leaves the web build alone; without it the upgrade marker says
// the web build follows the new server.
func TestServerUpgradeNoWeb(t *testing.T) {
	w := newServerWorld(t)
	w.unit(t)
	upgradePoll = 10 * time.Millisecond
	t.Cleanup(func() { upgradePoll = 2 * time.Second })
	root := t.TempDir()
	stateDir := filepath.Join(root, "serve")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ch := upgrade.Channel{L: w.l}
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.Release = release.New("2.0.0", "", t.TempDir())
		o.ReleaseSource = w.source()
		o.ReleaseCheckEvery = time.Hour
		o.Upgrade = &ch
		o.Web = &webbuild.Store{Dir: filepath.Join(root, "web")}
		o.StateDir = stateDir
	})
	const source = "http://127.0.0.1:1/web.tar.gz"
	if code, _, errOut := run(t, e, "web", "source", "set", source); code != 0 {
		t.Fatalf("web source set: %s", errOut)
	}
	if _, out, _ := run(t, e, "server", "status"); !strings.Contains(out, "Web build: none from "+source) {
		t.Fatalf("status: %s", out)
	}
	if code, _, errOut := run(t, e, "server", "upgrade", "--no-follow", "--no-web"); code != 0 {
		t.Fatalf("upgrade --no-web: %s", errOut)
	}
	if _, err := os.Stat(webfacet.FollowMarkerPath(stateDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a marker after --no-web: %v", err)
	}
	// Without --no-web, the next upgrade leaves the marker.
	if code, _, errOut := run(t, e, "server", "upgrade", "--no-follow", "--to", "2.0.0"); code != 0 {
		t.Fatalf("upgrade with the web build: %s", errOut)
	}
	b, err := os.ReadFile(webfacet.FollowMarkerPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	var m webfacet.FollowMarker
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "2.0.0" || m.By == "" || m.At.IsZero() {
		t.Fatalf("the marker: %+v", m)
	}
}

// An upgrade here as root, without the hub, leaves the same follow marker
// unless --no-web is given.
func TestServerUpgradeHereNoWeb(t *testing.T) {
	w := newServerWorld(t)
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(config.ServeDir(dataDir), 0o700); err != nil {
		t.Fatal(err)
	}
	c := &config.Server{DataDir: dataDir, Release: &config.ReleaseSource{URL: w.mirror.URL}}
	var out, errOut strings.Builder
	e := &Env{Version: "2.0.0", Stdout: &out, Stderr: &errOut}
	mod := func(o *upgrade.Options) {
		o.ReleaseDir = w.releaseDir
		o.System = w.sys
		o.HealthTimeout = 300 * time.Millisecond
		o.HealthEvery = time.Millisecond
		o.Healthy = func(_ context.Context, version string) error {
			if version != w.running.Load().(string) {
				if !w.healthy.Load() {
					return fmt.Errorf("rookery serve runs %s", w.running.Load().(string))
				}
				w.running.Store(version)
			}
			return nil
		}
		o.Refresh = func(context.Context) error { return nil }
	}
	ctx := context.Background()
	if err := upgradeHereWith(ctx, e, c, w.l, "", true, mod); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(webfacet.FollowMarkerPath(config.ServeDir(dataDir))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a marker after --no-web: %v", err)
	}
	// Without --no-web, the next upgrade leaves the marker.
	if err := upgradeHereWith(ctx, e, c, w.l, "2.2.0", false, mod); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(webfacet.FollowMarkerPath(config.ServeDir(dataDir)))
	if err != nil {
		t.Fatal(err)
	}
	var m webfacet.FollowMarker
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "2.2.0" || m.By != "root" || m.At.IsZero() {
		t.Fatalf("the marker: %+v", m)
	}
}

// records are installed plugins' records, in memory.
type records struct {
	mu sync.Mutex
	m  map[string]facet.PluginRecord
}

func (r *records) List(context.Context) ([]facet.PluginRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []facet.PluginRecord
	for _, v := range r.m {
		out = append(out, v)
	}
	return out, nil
}

func (r *records) Get(_ context.Context, id string) (facet.PluginRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.m[id]
	if !ok {
		return v, rk.ErrNotFound
	}
	return v, nil
}

func (r *records) Put(_ context.Context, v facet.PluginRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[v.ID] = v
	return nil
}

func (r *records) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.m, id)
	return nil
}

// A release whose plugin API an installed plugin doesn't take: status
// shows the blocker, an upgrade is refused with it, and goes ahead with
// --force.
func TestServerUpgradeBlockedByAPlugin(t *testing.T) {
	w := newServerWorld(t)
	w.pluginAPI.Store("9.0.0")
	w.unit(t)
	recs := &records{m: map[string]facet.PluginRecord{"shelf": {ID: "shelf", Source: strings.Repeat("0", 32), Version: "1.2.0", Enabled: true,
		Manifest: []byte(`{"id":"shelf","name":"Shelf","version":"1.2.0","entry":{"definition":"plugin.ts"},"requires":{"rookery":"^1.1.0"}}`)}}}
	upgradePoll = 10 * time.Millisecond
	t.Cleanup(func() { upgradePoll = 2 * time.Second })
	ch := upgrade.Channel{L: w.l}
	_, e := hubEnvWith(t, testenv.AdminToken, func(o *serve.Options) {
		o.Release = release.New("2.0.0", "", t.TempDir())
		o.ReleaseSource = w.source()
		o.ReleaseCheckEvery = time.Hour
		o.Upgrade = &ch
		o.PluginRecords = recs
	})
	want := "Rookery 2.1.0 has plugin API 9.0.0, and the installed plugin shelf 1.2.0 needs ^1.1.0: it would stop working. Update the plugin's source first, or upgrade with force."
	if code, out, errOut := run(t, e, "server", "check"); code != 0 || !strings.Contains(out, "blocked") || !strings.Contains(out, want) {
		t.Fatalf("check: %d\n%s\n%s", code, out, errOut)
	}
	if code, out, errOut := run(t, e, "server", "upgrade", "--no-follow"); code == 0 || !strings.Contains(errOut, want) || w.applies.Load() != 0 {
		t.Fatalf("upgrade: %d\n%s\n%s", code, out, errOut)
	}
	if code, out, errOut := run(t, e, "server", "upgrade", "--no-follow", "--force"); code != 0 || !strings.Contains(errOut, "done: the server runs 2.1.0") {
		t.Fatalf("forced: %d\n%s\n%s", code, out, errOut)
	}
}
