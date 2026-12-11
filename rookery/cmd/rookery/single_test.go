package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/cli"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/platform/seal"
)

// marker closes its channel when what is written to it holds the text.
type marker struct {
	text string
	once sync.Once
	seen chan struct{}
}

func (m *marker) Write(b []byte) (int, error) {
	if strings.Contains(string(b), m.text) {
		m.once.Do(func() { close(m.seen) })
	}
	return os.Stderr.Write(b)
}

// TestIntegrationSingleMachine runs `rookery serve` with no config on the local hub
// `sparrow hub` runs with none, as the person who holds the hub's key does,
// and calls through the hub: the key's holder administers, and the machine
// itself is the one host there can be
// (rookery.topology.shape.single_machine).
func TestIntegrationSingleMachine(t *testing.T) {
	if _, err := os.Stat(config.ServerFile); err == nil {
		t.Skip("this machine is a server install: rookery serve has a config here")
	}
	// Short paths, for the local socket.
	dir, err := os.MkdirTemp("", "rks")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("SPARROW_HUB_DIR", filepath.Join(dir, "hub"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv(config.ConfigDirEnv, filepath.Join(dir, "config"))
	sparrow := buildSparrow(t, dir)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	run := func(args ...string) (out, errOut string, code int) {
		var o, e strings.Builder
		env := &cli.Env{Version: "test", Stdout: &o, Stderr: &e, Wiring: cli.Wiring{NewSecretKey: seal.Generate, ServePlugins: servePlugins}}
		code = cli.Run(ctx, env, args)
		return o.String(), e.String(), code
	}

	// With no hub running there is nothing to serve on, and nothing is made.
	if _, errOut, code := run("serve"); code == 0 || !strings.Contains(errOut, `no hub: start one with "sparrow hub"`) {
		t.Fatalf("rookery serve with no hub: exit %d, %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, "state")); !os.IsNotExist(err) {
		t.Fatalf("rookery serve made its state with no hub: %v", err)
	}

	stop := startLocal(t, ctx, sparrow)

	// The CLI finds the hub by Sparrow's descriptor and signs in with the
	// administrator's key: nobody signed in.
	out, errOut, code := run("host", "list", "--json")
	if code != 0 {
		t.Fatalf("host list through the hub: exit %d, %s", code, errOut)
	}
	var hosts []map[string]any
	if err := json.Unmarshal([]byte(out), &hosts); err != nil || len(hosts) != 0 {
		t.Fatalf("hosts %q (%v), want none", out, err)
	}
	// The machine itself is the one host there can be: its invite names
	// the local hub, joins here with no install line, and no other host
	// can join.
	if out, errOut, code := run("host", "invite", "me"); code != 0 || !strings.Contains(out, "This machine joins") ||
		!strings.Contains(out, "sudo rookery host join rkhost1.") || strings.Contains(out, "any Linux machine") {
		t.Fatalf("host invite for the machine itself: exit %d, %q %q", code, out, errOut)
	}
	if _, errOut, code := run("host", "invite", "studio"); code == 0 || !strings.Contains(errOut, "more hosts need a server install") {
		t.Fatalf("host invite: exit %d, %q", code, errOut)
	}
	// There are no accounts: nobody signs in.
	if _, errOut, code := run("user", "list"); code == 0 {
		t.Fatalf("user list worked on a single machine (%s)", errOut)
	}

	// The hub names the folder of the host code assets the server wrote.
	var hubConf struct {
		AssetsDir string `json:"assetsDir"`
	}
	readJSON(t, filepath.Join(dir, "hub", "hub.json"), &hubConf)
	if want := filepath.Join(dir, "hub", "assets"); hubConf.AssetsDir != want {
		t.Errorf("the local hub's assetsDir is %q, want %q", hubConf.AssetsDir, want)
	} else if es, err := os.ReadDir(want); err != nil || len(es) == 0 {
		t.Errorf("the local hub's assets folder: %v, %d files", err, len(es))
	}

	state := filepath.Join(dir, "state", "rookery")
	for _, f := range []string{"rookery.db", "blobs", "seal.key"} {
		if _, err := os.Stat(filepath.Join(state, f)); err != nil {
			t.Errorf("single machine's state: %v", err)
		}
	}
	if fi, err := os.Stat(filepath.Join(state, "seal.key")); err == nil && fi.Mode().Perm() != 0o600 {
		t.Errorf("seal.key has mode %v, want 0600", fi.Mode().Perm())
	}

	if code := stop(); code != 0 {
		t.Fatalf("rookery serve exited %d", code)
	}
}

// startLocal runs `sparrow hub` with no config and `rookery serve` on it,
// as on a single machine, until rookery serve is linked to the hub; stop
// ends both and returns rookery serve's exit code.
func startLocal(t *testing.T, ctx context.Context, sparrow string) (stop func() int) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	hub := exec.CommandContext(ctx, sparrow, "hub", "-port", "0")
	hub.Stderr = os.Stderr
	hub.Cancel = func() error { return hub.Process.Signal(os.Interrupt) }
	hubOut, err := hub.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := hub.Start(); err != nil {
		t.Fatal(err)
	}
	hubDone := make(chan struct{})
	go func() { _ = hub.Wait(); close(hubDone) }()
	// The hub writes its descriptor, then says where its page is.
	hubReady := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(hubOut)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "sparrow hub: open ") {
				close(hubReady)
				break
			}
		}
		for sc.Scan() {
		}
	}()
	select {
	case <-hubReady:
	case <-hubDone:
		t.Fatal("the hub exited")
	case <-ctx.Done():
		t.Fatal("the hub never said it was ready")
	}

	linked := &marker{text: "rookery serve is linked to the hub", seen: make(chan struct{})}
	sctx, stopServe := context.WithCancel(ctx)
	serveDone := make(chan int, 1)
	go func() {
		env := &cli.Env{Version: "test", Stdout: os.Stderr, Stderr: linked, Wiring: cli.Wiring{NewSecretKey: seal.Generate, ServePlugins: servePlugins}}
		serveDone <- cli.Run(sctx, env, []string{"serve"})
	}()
	select {
	case <-linked.seen:
	case code := <-serveDone:
		t.Fatalf("rookery serve exited %d", code)
	case <-ctx.Done():
		t.Fatal("rookery serve never linked to the hub")
	}
	return func() int {
		stopServe()
		code := <-serveDone
		cancel()
		<-hubDone
		return code
	}
}
