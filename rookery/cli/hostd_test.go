package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
)

// hostEnv is hubEnv with a rookeryd in single mode linked as anvil.
func hostEnv(t *testing.T) (*Env, string) {
	te, e := hubEnv(t, testenv.AdminToken)
	p := te.Backend.Open()
	h, err := p.Hosts().GetByName(te.Ctx, "anvil")
	if err != nil {
		t.Fatal(err)
	}
	link, err := hubctl.EnsureLink(te.Ctx, p, authority.HostNode(h.ID))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	if err := os.MkdirAll(filepath.Join(dir, "home", "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(l.Settings), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"roots": []string{filepath.Join(dir, "home")}})
	if err := os.WriteFile(l.Settings, b, 0o644); err != nil {
		t.Fatal(err)
	}
	id := &hostd.Identity{ID: strings.TrimPrefix(authority.HostNode(h.ID), "host."), Name: "anvil", Type: "managed"}
	d, err := hostd.New(hostd.Options{Layout: l, Version: "test", Log: te.Log, Identity: id, Credential: link.Credential, Dial: te.Dial})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(te.Ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	probe := te.Client(testenv.AdminToken)
	te.Eventually("anvil is online", func() bool { return testenv.Sees(probe, id.Node()) })
	return e, dir
}

func TestHostCommands(t *testing.T) {
	e, dir := hostEnv(t)
	code, out, errOut := run(t, e, "host", "status", "anvil")
	if code != 0 || !strings.Contains(out, "Type      managed") && !strings.Contains(out, "managed") {
		t.Fatalf("host status: %d %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, e, "run", "anvil", "status")
	if code != 0 || !strings.Contains(out, "Host        ") || !strings.Contains(out, "Disk        ") {
		t.Fatalf("run status: %d %q %s", code, out, errOut)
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
	if code, out, errOut := run(t, &Env{}, "box", "actions"); code != 0 || !strings.Contains(out, "status") {
		t.Fatalf("box actions: %d %s %s", code, out, errOut)
	}
}

// host add runs `rookery host join --agent A --name N -`: the flags come
// before the invite.
func TestHostJoinFlagsFirst(t *testing.T) {
	e := &Env{Stdin: strings.NewReader("not-an-invite\n")}
	code, _, errOut := run(t, e, "host", "join", "--single", t.TempDir(), "--name", "x", "-")
	if code == 0 || !strings.Contains(errOut, "not a Rookery invite") {
		t.Fatalf("%d %s", code, errOut)
	}
	if code, _, errOut := run(t, &Env{}, "host", "join", "--name", "x"); code != 2 || !strings.Contains(errOut, "INVITE") {
		t.Fatalf("no invite: %d %s", code, errOut)
	}
}
