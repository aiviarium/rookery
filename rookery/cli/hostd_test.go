package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// hostEnv is hubEnv with a rookeryd in single mode linked as anvil.
func hostEnv(t *testing.T) (*Env, string) {
	return hostEnvWith(t, nil)
}

// hostEnvWith is hostEnv with serve's options changed by mod.
func hostEnvWith(t *testing.T, mod func(*serve.Options)) (*Env, string) {
	te, e := hubEnvWith(t, testenv.AdminToken, mod)
	p := te.State
	h, err := p.Hosts().GetByName(te.Ctx, "anvil")
	if err != nil {
		t.Fatal(err)
	}
	link, err := hubctl.EnsureLink(te.Ctx, p, hosts.NodeID(h.ID))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	if err := os.MkdirAll(filepath.Join(dir, "home", "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := &hostd.Identity{ID: strings.TrimPrefix(hosts.NodeID(h.ID), "host."), Name: "anvil"}
	d, err := hostd.New(hostd.Options{Layout: l, Version: "test", Log: te.Log, Identity: id, Credential: link.Credential, Dial: te.Dial,
		Update: `echo "Upgraded 0 packages"`, Holder: testenv.Holders(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(te.Ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	probe := te.Client(testenv.AdminToken)
	// Online as the commands check it: the hub lists the host's facet
	// before its own record of the node says connected.
	te.Eventually("anvil is online", func() bool {
		if !testenv.Sees(probe, id.Node()) {
			return false
		}
		_, _, _, err := hostFacetOf(te.Ctx, probe, "anvil")
		return err == nil
	})
	return e, dir
}

// The terminal holders are facets of each host that the hub offers to a
// person signed in and the local socket does not: health through the socket
// says it does not read them, where it used to show every holder as failed.
func TestHealthLocalDoesNotReadTheHolders(t *testing.T) {
	dir, err := os.MkdirTemp("", "rk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "rookery.sock")
	e, _ := hostEnvWith(t, func(o *serve.Options) {
		o.SocketPath = sock
		o.LocalUIDs = []uint32{uint32(os.Getuid())}
	})
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "rookery"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Write(filepath.Join(dir, "rookery", "config.json"), config.Client{Socket: sock}, 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run(t, &Env{Version: "test"}, "--local", "health")
	if code != 0 || !strings.Contains(out, "anvil") || !strings.Contains(out, "online") {
		t.Fatalf("health --local: exit %d: %s %s", code, out, errOut)
	}
	if strings.Contains(out, "!!") || !strings.Contains(out, "could not read the hosts' terminal holders") {
		t.Fatalf("health --local fails a holder or does not say it skips them:\n%s", out)
	}

	// Signed in, the holder is read.
	code, out, errOut = run(t, e, "health", "--json")
	if code != 0 {
		t.Fatalf("health: exit %d: %s %s", code, out, errOut)
	}
	var h struct {
		Hosts []struct {
			Name   string
			Holder map[string]any
		}
		Unread []string
	}
	if err := json.Unmarshal([]byte(out), &h); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var seen bool
	for _, x := range h.Hosts {
		if x.Name == "anvil" {
			seen = true
			if x.Holder["version"] == nil || x.Holder["problem"] != nil {
				t.Fatalf("holder of anvil: %v", x.Holder)
			}
		}
	}
	if !seen || len(h.Unread) != 0 {
		t.Fatalf("health: %s", out)
	}
}

func TestHostCommands(t *testing.T) {
	e, dir := hostEnv(t)
	code, out, errOut := run(t, e, "host", "status", "anvil")
	if code != 0 || !strings.Contains(out, "Type      managed") && !strings.Contains(out, "managed") {
		t.Fatalf("host status: %d %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, e, "host", "upgrade", "anvil")
	if code != 0 || out != "Upgraded 0 packages\n" {
		t.Fatalf("host upgrade: %d %q %s", code, out, errOut)
	}
	code, out, _ = run(t, e, "exec", "anvil", "--", "sh", "-c", "echo hi; exit 3")
	if code != 3 || out != "hi\n" {
		t.Fatalf("exec: %d %q", code, out)
	}

	// A file there and back.
	local := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(local, []byte("rookery\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	remote := filepath.Join(dir, "home", "work", "notes.txt")
	if code, _, errOut := run(t, e, "file", "put", "anvil", local, remote); code != 0 {
		t.Fatalf("file put: %s", errOut)
	}
	if code, _, errOut := run(t, e, "file", "put", "anvil", local, remote); code == 0 || !strings.Contains(errOut, "--overwrite") {
		t.Fatalf("a second put: %d %s", code, errOut)
	}
	back := filepath.Join(t.TempDir(), "back.txt")
	if code, _, errOut := run(t, e, "file", "get", "anvil", remote, back); code != 0 {
		t.Fatalf("file get: %s", errOut)
	}
	if b, _ := os.ReadFile(back); string(b) != "rookery\n" {
		t.Fatalf("got back %q", b)
	}

	moved := filepath.Join(dir, "home", "work", "moved.txt")
	if code, _, errOut := run(t, e, "file", "mv", "anvil", remote, moved); code != 0 {
		t.Fatalf("file mv: %s", errOut)
	}
	if b, _ := os.ReadFile(moved); string(b) != "rookery\n" {
		t.Fatalf("moved file holds %q", b)
	}

	// A terminal: open it, type into it, read its screen.
	code, out, errOut = run(t, e, "session", "open", "anvil", "--terminal", "--", "/bin/sh")
	if code != 0 {
		t.Fatalf("session open: %s", errOut)
	}
	id := strings.TrimSpace(out)
	if code, _, errOut := run(t, e, "session", "write", "anvil", id, "echo rk-$((6*7))\n"); code != 0 {
		t.Fatalf("session write: %s", errOut)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, out, _ = run(t, e, "session", "screen", "anvil", id)
		if strings.Contains(out, "rk-42") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the screen:\n%s", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if code, out, _ := run(t, e, "session", "list", "anvil"); code != 0 || !strings.Contains(out, id) {
		t.Fatalf("session list: %s", out)
	}
	if code, _, errOut := run(t, e, "session", "close", "anvil", id); code != 0 {
		t.Fatalf("session close: %s", errOut)
	}
	// No systemd in single mode: a clear error, not a crash.
	if code, _, errOut := run(t, e, "unit", "list", "anvil"); code != 1 || !strings.Contains(errOut, "systemd") {
		t.Fatalf("unit list: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "logs", "anvil"); code != 1 || !strings.Contains(errOut, "systemd") {
		t.Fatalf("logs: %d %s", code, errOut)
	}

	// box on the host, over rookeryd's socket.
	t.Setenv("ROOKERY_SOCKET", filepath.Join(dir, "rookeryd.sock"))
	if code, out, errOut := run(t, &Env{}, "box", "exec", "--", "echo", "from box"); code != 0 || out != "from box\n" {
		t.Fatalf("box exec: %d %q %s", code, out, errOut)
	}
	if code, out, errOut := run(t, &Env{}, "box", "status"); code != 0 || !strings.Contains(out, "managed") {
		t.Fatalf("box status: %d %s %s", code, out, errOut)
	}
}

// host add runs `rookery host join --agent A --name N -`: the flags come
// before the invite.
func TestHostJoinFlagsFirst(t *testing.T) {
	e := &Env{Stdin: strings.NewReader("not-an-invite\n")}
	code, _, errOut := run(t, e, "host", "join", "--single", t.TempDir(), "--name", "x", "-")
	if code == 0 || !strings.Contains(errOut, "not a Rookery host invite") {
		t.Fatalf("%d %s", code, errOut)
	}
	if code, _, errOut := run(t, &Env{}, "host", "join", "--name", "x"); code != 2 || !strings.Contains(errOut, "INVITE") {
		t.Fatalf("no invite: %d %s", code, errOut)
	}
}

func TestHostQuarantinedShownInListAndStatus(t *testing.T) {
	te, e := hubEnv(t, testenv.AdminToken)
	p := te.State
	stHost, err := p.Hosts().Create(te.Ctx, rk.Host{Name: "studio", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	nodeID := hosts.NodeID(stHost.ID)
	link, err := hubctl.EnsureLink(te.Ctx, p, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	n := node.New(node.Options{
		ID:   nodeID,
		Auth: &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, string(link.Credential))},
	})
	// Serve minimal Host.status / Host.stats so `rookery host status` reaches it.
	ht := sval.New(conform.Facet(interfaces.Host, nodeID))
	hf, err := conform.Bind(interfaces.Host, nodeID, map[string]session.Handler{
		"Host.status": session.HandlerFunc(func(_ context.Context, _ *session.ServerCall) (any, error) {
			return ht.MustStruct("HostStatus", map[string]any{
				"id":       value.UUID(stHost.ID),
				"hostname": "studio",
				"version":  "test",
				"os":       ht.MustStruct("OsInfo", map[string]any{"name": "ubuntu", "version": "26.04", "arch": "amd64", "kernel": "6.14"}),
				"bootedAt": time.Unix(1_700_000_000, 0).UTC(),
				"type":     ht.Enum("HostType.managed"),
				"features": []any{},
				"roots":    []any{},
				"sessions": uint64(0),
			}), nil
		}),
		"Host.stats": session.HandlerFunc(func(_ context.Context, _ *session.ServerCall) (any, error) {
			zeroMem := ht.MustStruct("Memory", map[string]any{"total": uint64(1), "used": uint64(0), "available": uint64(1)})
			return ht.MustStruct("Stats", map[string]any{
				"at":          time.Unix(1_700_000_000, 0).UTC(),
				"load":        []any{0.0, 0.0, 0.0},
				"cpus":        uint64(1),
				"cpu":         0.0,
				"memory":      zeroMem,
				"swap":        zeroMem,
				"filesystems": []any{},
				"network":     []any{},
				"gpus":        []any{},
				"units":       ht.MustStruct("UnitCounts", map[string]any{"active": uint64(0), "failed": uint64(0), "inactive": uint64(0)}),
				"uptimeMs":    uint64(1000),
			}), nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.Add(te.Ctx, hf); err != nil {
		t.Fatal(err)
	}
	badFacetName := nodeID + ".svc.example.service"
	b := node.NewFacet(badFacetName, "1.0.0")
	b.Service("Example").Method("ping", schema.Named(schema.TypeUnit), schema.Named(schema.TypeUnit),
		session.HandlerFunc(func(context.Context, *session.ServerCall) (any, error) { return nil, nil }))
	badFacet, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	badFacet.Def.Implements = make([]byte, 32)
	if _, err := n.Add(te.Ctx, badFacet); err != nil {
		t.Fatal(err)
	}
	te.Eventually("anvil connects with quarantined facet", func() bool {
		conn, err := te.Dial(te.Ctx)
		if err != nil {
			return false
		}
		if err := n.Connect(te.Ctx, conn, true); err != nil {
			_ = conn.Close(0, "")
			return false
		}
		return true
	})
	t.Cleanup(n.Close)

	te.Eventually("studio is online with quarantined facet", func() bool {
		_, out, _ := run(t, e, "host", "list", "--name", "studio")
		return strings.Contains(out, "online") && strings.Contains(out, "facet "+badFacetName+":")
	})

	code, out, errOut := run(t, e, "host", "list", "--name", "studio")
	if code != 0 || !strings.Contains(out, "1 facet") || !strings.Contains(out, "Quarantined facets:") ||
		!strings.Contains(out, "studio  facet "+badFacetName+":") || !strings.Contains(out, "has an interface document") {
		t.Fatalf("host list: exit %d %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, e, "host", "list", "--name", "studio", "--json")
	if code != 0 {
		t.Fatalf("host list --json: exit %d %s", code, errOut)
	}
	var listed []struct {
		Name        string `json:"name"`
		State       string `json:"state"`
		Quarantined []struct {
			Facet  string `json:"facet"`
			Reason string `json:"reason"`
		} `json:"quarantined"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed) != 1 || listed[0].State != "online" ||
		len(listed[0].Quarantined) != 1 || listed[0].Quarantined[0].Facet != badFacetName {
		t.Fatalf("host list --json: err=%v out=%s", err, out)
	}

	code, out, errOut = run(t, e, "host", "status", "studio")
	if code != 0 || !strings.Contains(out, "Quarantined") || !strings.Contains(out, "facet "+badFacetName+":") {
		t.Fatalf("host status: exit %d %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, e, "host", "status", nodeID)
	if code != 0 || !strings.Contains(out, "Quarantined") || !strings.Contains(out, "facet "+badFacetName+":") {
		t.Fatalf("host status by node id: exit %d %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, e, "host", "status", "studio", "--json")
	if code != 0 || !strings.Contains(out, badFacetName) || !strings.Contains(out, "has an interface document") {
		t.Fatalf("host status --json: exit %d %s %s", code, out, errOut)
	}
}
