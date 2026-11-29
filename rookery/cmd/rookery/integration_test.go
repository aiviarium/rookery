package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/pgtest"
	"github.com/aiviarium/rookery/platform/seal"
	"github.com/aiviarium/rookery/platform/store"

	"github.com/aiviarium/rookery/rookery/cli"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/serve"
)

// TestIntegrationServe runs `rookery hub` and `rookery serve` from their
// config files, as the systemd units do, on Postgres, and lists the hosts
// over the local socket.
func TestIntegrationServe(t *testing.T) {
	dbURL := pgtest.URL(t)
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
	hubData := filepath.Join(dir, "hub")
	if err := os.MkdirAll(hubData, 0o700); err != nil {
		t.Fatal(err)
	}
	hubFile := filepath.Join(dir, "hub.json")
	if err := config.Write(hubFile, hubserver.Config{DataDir: hubData, Listen: []string{"127.0.0.1:0"},
		Bootstrap: hubserver.Bootstrap{Principal: "user:bootstrap", CredentialFile: write("bootstrap", "integration-bootstrap\n")}}, 0o600); err != nil {
		t.Fatal(err)
	}
	keyFile := write("seal.key", seal.Generate()+"\n")
	sock := filepath.Join(dir, "rookery.sock")
	serverFile := filepath.Join(dir, "server.json")
	// rookery serve writes only beneath its state directory, and starts
	// and links without Bun, with plugins off.
	state := filepath.Join(dir, "serve")
	t.Setenv("ROOKERY_BUN", filepath.Join(dir, "no-bun"))
	if err := config.Write(serverFile, config.Server{DataDir: dir, StateDir: state, DatabaseURLFile: write("database-url", dbURL), SecretKeyFile: keyFile,
		HubConfig: hubFile, Socket: sock}, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	env := func() *cli.Env {
		return &cli.Env{Version: "test", Stdout: os.Stderr, Stderr: os.Stderr, Wiring: cli.Wiring{OpenPlatform: openPlatform, NewSecretKey: seal.Generate, PlatformFacets: platformFacets, ServeParts: serveParts}}
	}
	hubDone := make(chan int, 1)
	go func() { hubDone <- cli.Run(ctx, env(), []string{"hub", "--config", hubFile}) }()
	serveCtx, stopServe := context.WithCancel(ctx)
	serveDone := make(chan int, 1)
	go func() { serveDone <- cli.Run(serveCtx, env(), []string{"serve", "--config", serverFile}) }()

	// A host made in the database shows in the list.
	key, _ := seal.LoadKey(keyFile)
	st, err := store.Open(ctx, store.Options{URL: dbURL, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Hosts().Create(ctx, api.Host{Name: "forge", Type: api.HostNode}); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "rookery"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Write(filepath.Join(dir, "rookery", "config.json"), config.Client{Socket: sock}, 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for {
		out.Reset()
		var errOut strings.Builder
		e := env()
		e.Stdout, e.Stderr = &out, &errOut
		code := cli.Run(ctx, e, []string{"host", "list", "--local", "--json"})
		if code == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("host list --local never worked: %s", errOut.String())
		case code := <-serveDone:
			t.Fatalf("rookery serve exited %d", code)
		case code := <-hubDone:
			t.Fatalf("rookery hub exited %d", code)
		case <-time.After(100 * time.Millisecond):
		}
	}
	var hosts []map[string]any
	if err := json.Unmarshal([]byte(out.String()), &hosts); err != nil || len(hosts) != 1 || hosts[0]["name"] != "forge" {
		t.Fatalf("hosts %s (%v)", out.String(), err)
	}

	// rookery serve linked to the hub: the hub link is in the database.
	deadline := time.Now().Add(20 * time.Second)
	for {
		links, err := st.HubLinks().List(ctx)
		if err == nil && len(links) == 1 && links[0].Node == "rookery" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no hub link for node rookery: %v %v", links, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	// The leader runs the domain's host status job on the platform's jobs,
	// and the platform's facets answer on the local socket.
	deadline = time.Now().Add(20 * time.Second)
	for {
		page, err := st.Jobs().List(ctx, api.JobQuery{Kinds: []string{serve.HostStatusKind}, States: []api.JobState{api.JobSucceeded}})
		if err == nil && len(page.Jobs) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no host status job succeeded: %+v %v", page, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	n, err := localsock.Dial(ctx, sock)
	if err != nil {
		t.Fatal(err)
	}
	ls, err := n.Call(ctx, "rookery.jobs", "Leases.inspect", serve.HostStatusKind)
	n.Close()
	if err != nil {
		t.Fatalf("rookery.jobs on the local socket: %v", err)
	}
	if _, ok := ls.(value.Struct); !ok {
		t.Fatalf("lease state %#v", ls)
	}
	// The parts of phase 5b are wired in: rookery.spaces answers too.
	n, err = localsock.Dial(ctx, sock)
	if err != nil {
		t.Fatal(err)
	}
	kinds, err := n.Call(ctx, "rookery.spaces", "Spaces.kinds", nil)
	n.Close()
	if err != nil {
		t.Fatalf("rookery.spaces on the local socket: %v", err)
	}
	if _, ok := kinds.([]any); !ok {
		t.Fatalf("space kinds %#v", kinds)
	}

	if _, err := os.Stat(filepath.Join(state, "blobs")); err != nil {
		t.Fatalf("blobs are not in rookery serve's state directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "blobs")); err == nil {
		t.Fatal("blobs went into the data directory")
	}

	stopServe()
	if code := <-serveDone; code != 0 {
		t.Fatalf("rookery serve exited %d", code)
	}
	cancel()
	if code := <-hubDone; code != 0 {
		t.Fatalf("rookery hub exited %d", code)
	}
}
