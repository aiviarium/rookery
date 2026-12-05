package upgrade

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
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

// program is a stand-in for the rookery program: a script that says its
// version.
func program(version string) []byte { return []byte("#!/bin/sh\necho rookery " + version + "\n") }

// mirror is a release source with a folder for each release.
type mirror struct {
	srv    *httptest.Server
	mu     sync.Mutex
	latest string
	// files by release and name; sums are made from them unless told.
	files map[string]map[string][]byte
	sums  map[string]string
}

func newMirror(t *testing.T) *mirror {
	m := &mirror{latest: "v1.1.0", files: map[string]map[string][]byte{}, sums: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		_, _ = w.Write([]byte(m.latest))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		tag, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if name == "SHA256SUMS" {
			var b strings.Builder
			for n, data := range m.files[tag] {
				sum := sha256.Sum256(data)
				got := hex.EncodeToString(sum[:])
				if bad, ok := m.sums[tag+"/"+n]; ok {
					got = bad
				}
				fmt.Fprintf(&b, "%s  %s\n", got, n)
			}
			_, _ = w.Write([]byte(b.String()))
			return
		}
		if data, ok := m.files[tag][name]; ok {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	})
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mirror) release(tag string, files map[string][]byte) { m.files[tag] = files }

// fakeSystem runs systemctl as a log, and everything else for real.
type fakeSystem struct {
	mu   sync.Mutex
	cmds []string
	// failRestart makes restarting that unit fail.
	failRestart string
}

func (f *fakeSystem) Run(ctx context.Context, in io.Reader, name string, args ...string) ([]byte, error) {
	if name != "systemctl" {
		return install.Exec{}.Run(ctx, in, name, args...)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, strings.Join(args, " "))
	if len(args) == 2 && args[0] == "restart" && args[1] == f.failRestart {
		return nil, errors.New("unit failed")
	}
	if args[0] == "is-active" {
		return []byte("active\n"), nil
	}
	return nil, nil
}

func (f *fakeSystem) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cmds...)
}

type world struct {
	l   Layout
	m   *mirror
	sys *fakeSystem
	// running is the version the server runs now, as health sees it.
	running string
	refresh int
}

func newWorld(t *testing.T) *world {
	root := t.TempDir()
	w := &world{m: newMirror(t), sys: &fakeSystem{}, running: "1.0.0"}
	w.l = Layout{Binary: filepath.Join(root, "bin", "rookery"), Previous: filepath.Join(root, "bin", "rookery.previous"), ReleaseDir: filepath.Join(root, "release"),
		Dir: filepath.Join(root, "upgrade"), RequestDir: filepath.Join(root, "upgrade", "request"), ServerFile: filepath.Join(root, "etc", "server.json"),
		UnitDir: filepath.Join(root, "units"), Socket: filepath.Join(root, "rookery.sock")}
	write := func(p string, b []byte, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, mode); err != nil {
			t.Fatal(err)
		}
	}
	write(w.l.Binary, program("1.0.0"), 0o755)
	write(w.l.ServerFile, []byte(`{"dataDir":"/d"}`), 0o644)
	write(filepath.Join(w.l.ReleaseDir, "rookery-linux-arm64"), program("1.0.0"), 0o755)
	for _, u := range []string{install.HubUnit, install.ServeUnit} {
		write(filepath.Join(w.l.UnitDir, u), []byte("unit "+u+" of 1.0.0"), 0o644)
	}
	w.m.release("v1.1.0", map[string][]byte{"rookery-linux-amd64": program("1.1.0"), "rookery-linux-arm64": program("1.1.0")})
	return w
}

func (w *world) options(req Request) Options {
	return Options{Layout: w.l, Source: release.Source{URL: w.m.srv.URL}, System: w.sys, Version: "1.0.0", Request: req, OS: "linux", Arch: "amd64",
		HealthTimeout: 300 * time.Millisecond, HealthEvery: time.Millisecond,
		Healthy: func(_ context.Context, version string) error {
			if version != w.running {
				return fmt.Errorf("rookery serve runs %s", w.running)
			}
			return nil
		},
		Refresh: func(context.Context) error {
			w.refresh++
			// The new program writes a unit of its own.
			return os.WriteFile(filepath.Join(w.l.UnitDir, install.HubUnit), []byte("unit of 1.1.0"), 0o644)
		}}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestUpgradeToTheNewestRelease(t *testing.T) {
	w := newWorld(t)
	o := w.options(Request{ID: "a1", Job: "j1"})
	o.Refresh = func(ctx context.Context) error {
		w.refresh++
		// The server runs the new version once it is restarted.
		w.running = "1.1.0"
		return nil
	}
	var logged []string
	o.Log = func(_, text string) { logged = append(logged, text) }
	st, err := Apply(context.Background(), o)
	if err != nil || st.State != Done || st.From != "1.0.0" || st.To != "1.1.0" || st.ID != "a1" || st.Job != "j1" {
		t.Fatalf("%+v %v\n%s", st, err, strings.Join(logged, "\n"))
	}
	if string(program("1.1.0")) != read(t, w.l.Binary) || string(program("1.0.0")) != read(t, w.l.Previous) {
		t.Fatal("the program is not the release's, or the one before is not kept")
	}
	if read(t, filepath.Join(w.l.ReleaseDir, "rookery-linux-arm64")) != string(program("1.1.0")) {
		t.Fatal("hosts of another system were not given the release's program")
	}
	if got := w.sys.commands(); strings.Join(got, "|") != "restart "+install.HubUnit+"|restart "+install.ServeUnit {
		t.Fatalf("systemctl: %v", got)
	}
	if w.refresh != 1 || read(t, filepath.Join(w.l.beforeDir(), "server.json")) != `{"dataDir":"/d"}` {
		t.Fatal("the new program was not refreshed, or server.json was not kept")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(w.l.Binary), ".rookery-*.new.*")); len(left) > 0 {
		t.Fatalf("left over: %v", left)
	}
	// What rookery serve reads: the state, and the log it streams.
	c := Channel{L: w.l}
	s, err := c.State()
	if err != nil || s == nil || s.State != Done || !s.Ended() {
		t.Fatalf("state: %+v %v", s, err)
	}
	lines, next, err := c.Lines(0)
	if err != nil || len(lines) != len(logged) || next == 0 {
		t.Fatalf("log: %d lines for %d logged, %v", len(lines), len(logged), err)
	}
	more, same, _ := c.Lines(next)
	if len(more) != 0 || same != next {
		t.Fatalf("a second read from the end: %v %d", more, same)
	}
}

func TestAnUpgradeThatDoesNotComeUpRollsBack(t *testing.T) {
	w := newWorld(t)
	// The server never runs 1.1.0: health says 1.0.0 whatever is asked.
	st, err := Apply(context.Background(), w.options(Request{}))
	if err != nil || st.State != RolledBack || !strings.Contains(st.Message, "within") {
		t.Fatalf("%+v %v", st, err)
	}
	if read(t, w.l.Binary) != string(program("1.0.0")) {
		t.Fatal("the old program is not back")
	}
	if read(t, filepath.Join(w.l.UnitDir, install.HubUnit)) != "unit "+install.HubUnit+" of 1.0.0" {
		t.Fatal("the unit the new program wrote is still there")
	}
	// Restarted on the new program, then on the old.
	got := w.sys.commands()
	restarts := 0
	for _, c := range got {
		if strings.HasPrefix(c, "restart ") {
			restarts++
		}
	}
	if restarts != 4 || !contains(got, "daemon-reload") {
		t.Fatalf("systemctl: %v", got)
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestAnUpgradeThatCannotRestartRollsBack(t *testing.T) {
	w := newWorld(t)
	w.running = "1.1.0"
	w.sys.failRestart = install.ServeUnit
	st, err := Apply(context.Background(), w.options(Request{}))
	// Restarting fails for the old program too, so there is nothing to
	// say but where everything is.
	if err != nil || st.State != Failed || !strings.Contains(st.Message, "rollback failed") || !strings.Contains(st.Message, w.l.Previous) {
		t.Fatalf("%+v %v", st, err)
	}
	if read(t, w.l.Binary) != string(program("1.0.0")) {
		t.Fatal("the old program is not back, though the restart is what failed")
	}
}

func TestAProgramThatIsNotTheReleaseChangesNothing(t *testing.T) {
	for name, tc := range map[string]func(w *world){
		"a wrong checksum": func(w *world) { w.m.sums["v1.1.0/rookery-linux-amd64"] = strings.Repeat("0", 64) },
		"the wrong version": func(w *world) {
			w.m.release("v1.1.0", map[string][]byte{"rookery-linux-amd64": program("9.9.9"), "rookery-linux-arm64": program("1.1.0")})
		},
		"no program for this system": func(w *world) {
			w.m.release("v1.1.0", map[string][]byte{"rookery-linux-arm64": program("1.1.0")})
		},
		"a program that does not run": func(w *world) {
			w.m.release("v1.1.0", map[string][]byte{"rookery-linux-amd64": []byte("#!/bin/sh\nexit 3\n"), "rookery-linux-arm64": program("1.1.0")})
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			tc(w)
			st, err := Apply(context.Background(), w.options(Request{}))
			if err != nil || st.State != Failed || !strings.Contains(st.Message, "nothing was changed") {
				t.Fatalf("%+v %v", st, err)
			}
			if read(t, w.l.Binary) != string(program("1.0.0")) || len(w.sys.commands()) != 0 || w.refresh != 0 {
				t.Fatal("something was changed")
			}
			if left, _ := filepath.Glob(filepath.Join(filepath.Dir(w.l.Binary), ".rookery-*.new.*")); len(left) > 0 {
				t.Fatalf("left over: %v", left)
			}
		})
	}
}

func TestAnotherSystemsProgramThatDoesNotMatchStopsBeforeTheServersOwnIsReplaced(t *testing.T) {
	w := newWorld(t)
	w.m.sums["v1.1.0/rookery-linux-arm64"] = strings.Repeat("0", 64)
	st, _ := Apply(context.Background(), w.options(Request{}))
	if st.State != Failed || read(t, w.l.Binary) != string(program("1.0.0")) || !strings.Contains(st.Message, "own program was not replaced") {
		t.Fatalf("%+v", st)
	}
}

func TestOnlyANewerReleaseUnlessAskedFor(t *testing.T) {
	w := newWorld(t)
	w.m.latest = "v1.0.0"
	st, err := Apply(context.Background(), w.options(Request{}))
	if err != nil || st.State != Done || !strings.Contains(st.Message, "newest release is 1.0.0") || len(w.sys.commands()) != 0 {
		t.Fatalf("the newest is what runs: %+v %v", st, err)
	}
	// A version asked for is taken, older than the one that runs too.
	w.m.release("v0.9.0", map[string][]byte{"rookery-linux-amd64": program("0.9.0"), "rookery-linux-arm64": program("0.9.0")})
	w.running = "0.9.0"
	st, err = Apply(context.Background(), w.options(Request{Version: "0.9.0"}))
	if err != nil || st.State != Done || st.To != "0.9.0" || read(t, w.l.Binary) != string(program("0.9.0")) {
		t.Fatalf("going back: %+v %v", st, err)
	}
	st, _ = Apply(context.Background(), w.options(Request{Version: "../../etc"}))
	if st.State != Failed || !strings.Contains(st.Message, "not a release's version") {
		t.Fatalf("a path as the version: %+v", st)
	}
}

func TestTheRequestChannel(t *testing.T) {
	w := newWorld(t)
	if err := os.MkdirAll(w.l.RequestDir, 0o750); err != nil {
		t.Fatal(err)
	}
	c := Channel{L: w.l}
	if s, err := c.State(); s != nil || err != nil {
		t.Fatalf("before any upgrade: %v %v", s, err)
	}
	if c.Installed() {
		t.Fatal("no upgrade unit is there")
	}
	if err := os.WriteFile(filepath.Join(w.l.UnitDir, install.UpgradePath), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !c.Installed() {
		t.Fatal("the upgrade unit is there")
	}
	if err := c.Ask(Request{ID: "r1", Version: "v1.1.0", Job: "j", By: "user:ada"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Ask(Request{ID: "r2"}); !errors.Is(err, ErrAsked) {
		t.Fatalf("a second request: %v", err)
	}
	if err := c.Ask(Request{ID: "r3", Version: "latest; rm -rf /"}); err == nil {
		t.Fatal("a version that is not one")
	}
	r, err := readRequest(w.l)
	if err != nil || r.ID != "r1" || r.Version != "v1.1.0" || r.By != "user:ada" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := os.Stat(w.l.requestFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the request stays, so the unit would start again")
	}
	// The directory is the rookery account's: a link in it is not followed,
	// and a version that is not one is refused.
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte(`{"id":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, w.l.requestFile()); err != nil {
		t.Fatal(err)
	}
	if _, err := readRequest(w.l); err == nil {
		t.Fatal("a link was followed")
	}
	if _, err := os.Lstat(w.l.requestFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a request that is refused stays, so the unit would start again")
	}
	if err := os.WriteFile(w.l.requestFile(), []byte(`{"id":"x","version":"$(reboot)"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := readRequest(w.l); err == nil {
		t.Fatal("a version that is not one was taken")
	}
}

// A rollback puts the state back as it was before the upgrade, which the
// new program may have migrated: rookery serve stops, the old database's
// log files go, and the kept copy takes its place.
func TestARollbackRestoresTheState(t *testing.T) {
	w := newWorld(t)
	data := t.TempDir()
	if err := os.WriteFile(w.l.ServerFile, []byte(`{"dataDir":"`+data+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sp := config.StateFile(data)
	if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := state.Open(context.Background(), statetest.Options(t, sp))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Hosts().Create(context.Background(), rk.Host{Name: "forge", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	o := w.options(Request{})
	o.Refresh = func(context.Context) error {
		// The new program migrates the state, and leaves log files.
		if err := os.WriteFile(sp, []byte("a schema the old program refuses"), 0o600); err != nil {
			return err
		}
		return errors.Join(os.WriteFile(sp+"-wal", []byte("x"), 0o600), os.WriteFile(sp+"-shm", []byte("x"), 0o600))
	}
	st, err := Apply(context.Background(), o)
	if err != nil || st.State != RolledBack {
		t.Fatalf("%+v %v", st, err)
	}
	for _, ext := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(sp + ext); err == nil {
			t.Fatalf("%s is still there", ext)
		}
	}
	back, err := state.Open(context.Background(), statetest.Options(t, sp))
	if err != nil {
		t.Fatalf("the restored state does not open: %v", err)
	}
	defer back.Close()
	if page, err := back.Hosts().List(context.Background(), rk.HostQuery{}); err != nil || len(page.Hosts) != 1 {
		t.Fatalf("hosts: %+v %v", page, err)
	}
	if fi, err := os.Stat(sp); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi, err)
	}
	if fi, err := os.Stat(w.l.stateBefore()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the kept state's mode: %v %v", fi, err)
	}
	got := w.sys.commands()
	stop, restart := -1, -1
	for i, c := range got {
		if c == "stop "+install.ServeUnit && stop < 0 {
			stop = i
		}
		if strings.HasPrefix(c, "restart ") && i > stop && stop >= 0 && restart < 0 {
			restart = i
		}
	}
	if stop < 0 || restart < 0 {
		t.Fatalf("rookery serve was not stopped before the state went back: %v", got)
	}
}

// An upgrade with no state yet keeps none and a rollback leaves it alone.
func TestAnUpgradeWithoutStateKeepsNone(t *testing.T) {
	w := newWorld(t)
	st, err := Apply(context.Background(), w.options(Request{}))
	if err != nil || st.State != RolledBack {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := os.Stat(w.l.stateBefore()); err == nil {
		t.Fatal("a state was kept")
	}
	if contains(w.sys.commands(), "stop "+install.ServeUnit) {
		t.Fatal("rookery serve was stopped for no state")
	}
}
