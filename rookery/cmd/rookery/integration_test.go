package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/rk"

	"github.com/aiviarium/rookery/rookery/cli"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/store"
)

// TestIntegrationServe runs the sparrow hub (after `rookery hub-config`)
// and `rookery serve` from their config files, as the systemd units do, on the SQLite state, lists the
// hosts over the local socket, and restarts `rookery serve`: what it kept
// in its state file is still there.
func TestIntegrationServe(t *testing.T) {
	dir, err := os.MkdirTemp("", "rki")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	keyFile := write("seal.key", seal.Generate()+"\n")
	serverFile := filepath.Join(dir, "server.json")
	c := config.Server{DataDir: dir, SecretKeyFile: keyFile,
		Hub: config.Hub{Listen: []string{"127.0.0.1:0"},
			Bootstrap: config.Bootstrap{Principal: "user:bootstrap", CredentialFile: write("bootstrap", "integration-bootstrap\n")}}}
	if err := config.Write(serverFile, c, 0o600); err != nil {
		t.Fatal(err)
	}
	sock := c.Socket()
	// rookery serve writes only beneath its directory.
	serveDir := config.ServeDir(dir)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	env := func() *cli.Env {
		return &cli.Env{Version: "test", Stdout: os.Stderr, Stderr: os.Stderr, Wiring: cli.Wiring{NewSecretKey: seal.Generate, ServePlugins: servePlugins}}
	}

	// A host made in the store before the server starts shows in the
	// list. The file belongs to one process at a time, so it is closed
	// again before rookery serve opens it.
	if err := os.MkdirAll(serveDir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(ctx, dir, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Hosts().Create(ctx, rk.Host{Name: "forge", Type: rk.HostNest}); err != nil {
		t.Fatal(err)
	}
	st.Close()

	sparrow := buildSparrow(t, dir)
	if code := cli.Run(ctx, env(), []string{"hub-config", "--config", serverFile}); code != 0 {
		t.Fatalf("rookery hub-config exited %d", code)
	}
	hubDir := config.HubDir(dir)
	hub := exec.CommandContext(ctx, sparrow, "hub", "-config", filepath.Join(hubDir, config.SparrowConfigFile), "-addr-file", filepath.Join(hubDir, config.AddrsFile))
	hub.Stderr = os.Stderr
	hub.Cancel = func() error { return hub.Process.Signal(os.Interrupt) }
	if err := hub.Start(); err != nil {
		t.Fatal(err)
	}
	hubDone := make(chan int, 1)
	go func() { _ = hub.Wait(); hubDone <- hub.ProcessState.ExitCode() }()
	startServe := func() (stop func() int, done chan int) {
		sctx, stopServe := context.WithCancel(ctx)
		done = make(chan int, 1)
		go func() { done <- cli.Run(sctx, env(), []string{"serve", "--config", serverFile}) }()
		return func() int { stopServe(); return <-done }, done
	}

	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "rookery"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Write(filepath.Join(dir, "rookery", "config.json"), config.Client{Socket: sock}, 0o600); err != nil {
		t.Fatal(err)
	}
	// listHosts waits for rookery serve to answer on the local socket.
	listHosts := func(serveDone <-chan int) []map[string]any {
		t.Helper()
		var out strings.Builder
		for {
			out.Reset()
			var errOut strings.Builder
			e := env()
			e.Stdout, e.Stderr = &out, &errOut
			if code := cli.Run(ctx, e, []string{"host", "list", "--local", "--json"}); code == 0 {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatalf("host list --local never worked: %s", errOut.String())
			case code := <-serveDone:
				t.Fatalf("rookery serve exited %d", code)
			case code := <-hubDone:
				t.Fatalf("the hub exited %d", code)
			case <-time.After(100 * time.Millisecond):
			}
		}
		var hosts []map[string]any
		if err := json.Unmarshal([]byte(out.String()), &hosts); err != nil {
			t.Fatalf("hosts %s (%v)", out.String(), err)
		}
		return hosts
	}

	stop, serveDone := startServe()
	if hosts := listHosts(serveDone); len(hosts) != 1 || hosts[0]["name"] != "forge" {
		t.Fatalf("hosts %v", hosts)
	}
	// Rookery's own rookery.jobs answers on the local socket: it keeps no
	// leases, and says so.
	n, err := localsock.Dial(ctx, sock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.Call(ctx, "rookery.jobs", "Leases.inspect", "rookery.none"); err != nil {
		t.Fatalf("rookery.jobs on the local socket: %v", err)
	}
	// The platform's facets are rookery serve's: rookery.spaces is beside
	// rookery.jobs.
	if n.Session().PeerFacet("rookery.spaces") == nil {
		t.Fatal("rookery serve publishes no rookery.spaces")
	}
	n.Close()
	if _, err := os.Stat(config.StoreFile(dir)); err != nil {
		t.Fatalf("the store's file is not in rookery serve's directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(serveDir, "blobs")); err != nil {
		t.Fatalf("the blobs are not in rookery serve's directory: %v", err)
	}

	// A restart keeps the state: the host, and the hub link serve made.
	if code := stop(); code != 0 {
		t.Fatalf("rookery serve exited %d", code)
	}
	stop, serveDone = startServe()
	if hosts := listHosts(serveDone); len(hosts) != 1 || hosts[0]["name"] != "forge" {
		t.Fatalf("hosts after the restart %v", hosts)
	}
	if code := stop(); code != 0 {
		t.Fatalf("rookery serve exited %d after the restart", code)
	}
	st, err = openStore(ctx, dir, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	links, err := st.HubLinks().List(ctx)
	if err != nil || len(links) != 1 || links[0].Node != "rookery" {
		t.Fatalf("no hub link for node rookery: %v %v", links, err)
	}
	cancel()
	<-hubDone
}

// buildSparrow builds the sparrow program of the Sparrow checkout this
// module is built against (SPARROW_DIR, through the workspace file) into dir.
func buildSparrow(t *testing.T, dir string) string {
	t.Helper()
	sparrow := filepath.Join(dir, "sparrow")
	if out, err := exec.Command("go", "build", "-o", sparrow, "github.com/aiviarium/sparrow/go/cmd/sparrow").CombinedOutput(); err != nil {
		t.Fatalf("building sparrow: %v: %s", err, out)
	}
	return sparrow
}

// openStore opens rookery serve's SQLite store in the data directory dir.
func openStore(ctx context.Context, dir, keyFile string) (*store.Store, error) {
	key, err := seal.LoadKey(keyFile)
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, store.Options{Path: config.StoreFile(dir), Key: key})
}
