//go:build linux

package hostd_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// host is a rookeryd in single mode, linked to a hub in memory.
type host struct {
	e    *testenv.Env
	d    *hostd.Daemon
	dir  string
	root string
	name string // its node
	ada  *node.Node
	t    *sval.Types
	// restart stops rookeryd and starts it again on the same state.
	restart func()
}

func start(t *testing.T) *host {
	t.Helper()
	return startWith(t, nil)
}

// startWith starts a host whose options mod changes.
func startWith(t *testing.T, mod func(*hostd.Options)) *host {
	t.Helper()
	return startServing(t, nil, func(_ *host, o *hostd.Options) {
		if mod != nil {
			mod(o)
		}
	})
}

// startServing starts rookery serve with options serveMod changes and a
// host with options mod changes, which may keep the host to use later.
func startServing(t *testing.T, serveMod func(*serve.Options), mod func(*host, *hostd.Options)) *host {
	t.Helper()
	t.Parallel()
	e := testenv.New(t)
	o := e.ServeOptions()
	if serveMod != nil {
		serveMod(&o)
	}
	h, err := o.State.Hosts().Create(e.Ctx, rk.Host{Name: "web-1", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	nodeID := hosts.NodeID(h.ID)
	link, err := hubctl.EnsureLink(e.Ctx, o.State, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	e.Serve(o, true)
	dir := t.TempDir()
	l := hostd.SingleLayout(dir)
	// The agent's home is the root of the file methods.
	root := l.Home
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	id := &hostd.Identity{ID: strings.TrimPrefix(nodeID, "host."), Name: "web-1"}
	// Terminal holders serve in the test's process (TestHolderProcess runs
	// a real one), and a program counts as idle soon.
	ho := hostd.Options{Layout: l, Version: "test", Log: e.Log, Identity: id, Credential: link.Credential, Dial: e.Dial,
		Holder: testenv.Holders(t), Settle: 200 * time.Millisecond, BackoffMin: 10 * time.Millisecond, BackoffMax: 100 * time.Millisecond,
		ServiceBackoff: 20 * time.Millisecond, RestartDelay: 20 * time.Millisecond, PasteSettle: 20 * time.Millisecond,
		TypingPause: 20 * time.Millisecond, CPUSample: 10 * time.Millisecond}
	hh := &host{e: e, dir: dir, root: root, name: nodeID}
	if mod != nil {
		mod(hh, &ho)
	}
	if ho.Program == "" {
		// Avoid hashing the 50+ MiB test binary in every test.
		p := filepath.Join(t.TempDir(), "rookery")
		if err := os.WriteFile(p, []byte("test"), 0o755); err != nil {
			t.Fatal(err)
		}
		ho.Program = p
	}
	var stop func()
	run := func() *hostd.Daemon {
		d, err := hostd.New(ho)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(e.Ctx)
		done := make(chan struct{})
		go func() { defer close(done); _ = d.Run(ctx) }()
		stop = func() {
			cancel()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("rookeryd did not stop within 10 s")
			}
		}
		return d
	}
	var mu sync.Mutex
	hh.restart = func() {
		mu.Lock()
		defer mu.Unlock()
		stop()
		hh.d = run()
	}
	mu.Lock()
	hh.d = run()
	mu.Unlock()
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		stop()
	})
	ada := e.Client(testenv.AdminToken)
	e.Eventually("ada sees the host", func() bool { return testenv.Sees(ada, nodeID) })
	hh.ada, hh.t = ada, sval.New(ada.Session().PeerFacet(nodeID))
	return hh
}

func (h *host) call(method string, in any) (any, error) {
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	return h.ada.Call(ctx, h.name, method, in)
}

func (h *host) must(t *testing.T, method string, in any) any {
	t.Helper()
	out, err := h.call(method, in)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return out
}

func (h *host) fields(t *testing.T, typ string, v any) map[string]any {
	t.Helper()
	f, err := h.t.Fields(typ, v)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func list(v ...string) []any {
	out := []any{}
	for _, s := range v {
		out = append(out, s)
	}
	return out
}

// output waits for a session to end and answers its output.
func (h *host) output(t *testing.T, id any) (string, map[string]any) {
	t.Helper()
	var s map[string]any
	h.e.Eventually("the session ends", func() bool {
		s = h.fields(t, "Session", h.must(t, "Sessions.get", id))
		return h.t.EnumName(s["state"]) == "exited"
	})
	o := h.fields(t, "Output", h.must(t, "Sessions.output", h.t.MustStruct("OutputRequest", map[string]any{"session": id})))
	return string(o["data"].([]byte)), s
}

func TestStatusAndUpdate(t *testing.T) {
	h := startWith(t, func(o *hostd.Options) { o.Update = `echo "updating as $(id -un)"; exit 3` })
	st := h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	roots := sval.List(st, "roots")
	if st["version"] != "test" || h.t.EnumName(st["type"]) != "managed" || len(roots) != 1 {
		t.Fatalf("status: %v", st)
	}
	if r := h.fields(t, "FileRoot", roots[0]); r["path"] != h.root || r["writable"] != true {
		t.Fatalf("the root: %v", r)
	}
	if st["filesFacet"] != hostd.FilesFacet(h.name) || st["home"] != h.root {
		t.Fatalf("host files: %v", st)
	}
	ctxFiles, stopFiles := context.WithTimeout(h.e.Ctx, 5*time.Second)
	defer stopFiles()
	if _, err := h.ada.Call(ctxFiles, hostd.FilesFacet(h.name), "Files.stat", value.Struct{0: h.root}); err != nil {
		t.Fatalf("the agent's home through sparrow.files: %v", err)
	}
	stats := h.fields(t, "Stats", h.must(t, "Host.stats", nil))
	if stats["cpus"].(uint64) == 0 || len(sval.List(stats, "load")) != 3 {
		t.Fatalf("stats: %v", stats)
	}

	// Host.update runs as a session the caller owns, as root (here
	// rookeryd's own account).
	s := h.fields(t, "Session", h.must(t, "Host.update", nil))
	if s["action"] != "Host.update" || s["owner"] != testenv.AdminPrincipal {
		t.Fatalf("the update's session: %v", s)
	}
	out, end := h.output(t, s["id"])
	if !strings.HasPrefix(out, "updating as ") || end["exitCode"] != int64(3) {
		t.Fatalf("the update: %q %v", out, end["exitCode"])
	}

	// A member has no grant on the host.
	mo := h.e.Client(testenv.MemberToken)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 5*time.Second)
	defer cancel()
	if _, err := mo.Call(ctx, h.name, "Host.status", nil); err == nil {
		t.Fatal("a member called the host")
	}
}

func TestTerminal(t *testing.T) {
	h := start(t)
	s := h.fields(t, "Session", h.must(t, "Sessions.open", h.t.MustStruct("OpenSession", map[string]any{
		"kind": h.t.Enum("SessionKind.terminal"), "command": list("/bin/sh"), "env": map[string]any{"PS1": "$ "},
		"size": h.t.MustStruct("TermSize", map[string]any{"rows": uint64(24), "cols": uint64(80)})})))
	id := s["id"]
	ctx, cancel := context.WithTimeout(h.e.Ctx, 20*time.Second)
	defer cancel()
	cc, err := h.ada.Open(ctx, h.name, "Sessions.attach", h.t.MustStruct("AttachRequest", map[string]any{"session": id,
		"readOnly": false, "input": value.Token(1), "control": value.Token(2)}), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		t.Fatal(err)
	}
	att := h.fields(t, "Attached", res)
	tok := att["output"].(value.Token)
	got := make(chan string, 1)
	go func() {
		var all bytes.Buffer
		buf := make([]byte, 4096)
		r := cc.Reader(uint64(tok))
		for {
			n, err := r.ReadContext(ctx, buf)
			all.Write(buf[:n])
			if strings.Contains(all.String(), "rk-42") || err != nil {
				got <- all.String()
				return
			}
		}
	}()
	w := cc.Writer(ctx, 1)
	if _, err := w.Write([]byte("echo rk-$((40+2))\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-got:
		if !strings.Contains(out, "rk-42") {
			t.Fatalf("the terminal wrote %q", out)
		}
	case <-ctx.Done():
		t.Fatal("no output from the terminal")
	}
	// The screen shows it, and a resize reaches the program, by a
	// control frame of the attach or by Sessions.resize.
	sizeIs := func(rows, cols int) {
		t.Helper()
		h.must(t, "Sessions.write", h.t.MustStruct("WriteRequest", map[string]any{"session": id, "data": []byte("clear; stty size\n")}))
		h.e.Eventually("the screen shows the new size", func() bool {
			sc := h.fields(t, "Screen", h.must(t, "Sessions.screen", h.t.MustStruct("ScreenRequest", map[string]any{"session": id, "ansi": false})))
			return strings.Contains(strings.Join(strList(sval.List(sc, "lines")), "\n"), fmt.Sprintf("%d %d", rows, cols))
		})
	}
	cw := cc.Writer(ctx, 2)
	if _, err := cw.Write([]byte{1, 4, 0, 90, 0, 28, 0}); err != nil {
		t.Fatal(err)
	}
	sizeIs(28, 90)
	h.must(t, "Sessions.resize", h.t.MustStruct("ResizeRequest", map[string]any{"session": id,
		"size": h.t.MustStruct("TermSize", map[string]any{"rows": uint64(30), "cols": uint64(100)})}))
	sizeIs(30, 100)
	_ = w.Close()
	_ = cc.Cancel(status.Cancelled)

	// KILL ends it with 128+9; close forgets it.
	h.must(t, "Sessions.signal", h.t.MustStruct("SignalRequest", map[string]any{"session": id, "signal": h.t.Enum("Signal.kill")}))
	_, end := h.output(t, id)
	if end["exitCode"] != int64(137) {
		t.Fatalf("killed: %v", end["exitCode"])
	}
	all := h.must(t, "Sessions.list", nil).([]any)
	if len(all) != 1 {
		t.Fatalf("sessions: %v", all)
	}
	h.must(t, "Sessions.close", id)
	if _, err := h.call("Sessions.get", id); session.Code(err) != status.NotFound {
		t.Fatalf("a closed session: %v", err)
	}
}

func strList(l []any) []string {
	var out []string
	for _, x := range l {
		out = append(out, x.(string))
	}
	return out
}

func TestProcessAndExec(t *testing.T) {
	h := start(t)
	s := h.fields(t, "Session", h.must(t, "Sessions.open", h.t.MustStruct("OpenSession", map[string]any{
		"kind": h.t.Enum("SessionKind.process"), "command": list("/bin/sh", "-c", `read l; echo "$l" | tr a-z A-Z; cat; echo oops >&2; exit 3`),
		"env": map[string]any{}, "input": []byte("piped\n")})))
	h.e.Eventually("the process reads its input", func() bool {
		o := h.fields(t, "Output", h.must(t, "Sessions.output", h.t.MustStruct("OutputRequest", map[string]any{"session": s["id"]})))
		return strings.Contains(string(o["data"].([]byte)), "PIPED")
	})
	// Its input stays open until a caller attached with input ends it.
	ctx, cancel := context.WithTimeout(h.e.Ctx, 10*time.Second)
	defer cancel()
	cc, err := h.ada.Open(ctx, h.name, "Sessions.attach", h.t.MustStruct("AttachRequest", map[string]any{"session": s["id"],
		"readOnly": false, "input": value.Token(1)}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cc.Response(ctx); err != nil {
		t.Fatal(err)
	}
	_ = cc.Writer(ctx, 1).Close()
	_, end := h.output(t, s["id"])
	if end["exitCode"] != int64(3) {
		t.Fatalf("the process ended with %v", end["exitCode"])
	}
	o := h.fields(t, "Output", h.must(t, "Sessions.output", h.t.MustStruct("OutputRequest", map[string]any{"session": s["id"],
		"stream": h.t.Enum("OutputStream.stderr")})))
	if string(o["data"].([]byte)) != "oops\n" || o["ended"] != true {
		t.Fatalf("stderr: %v", o)
	}

	r := h.fields(t, "ExecResult", h.must(t, "Sessions.exec", h.t.MustStruct("ExecRequest", map[string]any{
		"command": list("/bin/sh", "-c", "cat; echo err >&2; exit 2"), "env": map[string]any{}, "stdin": []byte("in")})))
	if r["exitCode"] != int64(2) || string(r["stdout"].([]byte)) != "in" || string(r["stderr"].([]byte)) != "err\n" {
		t.Fatalf("exec: %v", r)
	}
	r = h.fields(t, "ExecResult", h.must(t, "Sessions.exec", h.t.MustStruct("ExecRequest", map[string]any{
		"command": list("sleep", "5"), "env": map[string]any{}, "timeoutMs": uint64(200)})))
	if r["timedOut"] != true {
		t.Fatalf("a timeout: %v", r)
	}
}

func TestFiles(t *testing.T) {
	h := start(t)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	put := func(path string, data []byte, extra map[string]any) (any, error) {
		in := map[string]any{"path": path, "data": value.Token(1), "overwrite": false}
		for k, v := range extra {
			in[k] = v
		}
		cc, err := h.ada.Open(ctx, h.name, "Files.write", h.t.MustStruct("WriteFile", in), nil)
		if err != nil {
			return nil, err
		}
		if err := cc.Writer(ctx, 1).WriteAll(data); err != nil {
			return nil, err
		}
		return cc.Response(ctx)
	}
	p := filepath.Join(h.root, "sub", "a.txt")
	big := bytes.Repeat([]byte("0123456789"), 300_000) // more than one message
	fi, err := put(p, big, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f := h.fields(t, "FileInfo", fi); f["size"] != uint64(len(big)) || f["mode"] != uint64(0o644) {
		t.Fatalf("written: %v", f)
	}
	if _, err := put(p, []byte("again"), nil); session.Code(err) != status.AlreadyExists {
		t.Fatalf("a second write without overwrite: %v", err)
	}
	// Read it back, then write only if it did not change.
	cc, err := h.ada.Open(ctx, h.name, "Files.read", h.t.MustStruct("ReadRequest", map[string]any{"path": p}), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fd := h.fields(t, "FileData", res)
	back, err := io.ReadAll(cc.Reader(uint64(fd["data"].(value.Token))))
	if err != nil || !bytes.Equal(back, big) {
		t.Fatalf("read %d bytes: %v", len(back), err)
	}
	if _, err := put(p, []byte("v2"), map[string]any{"ifMatch": fd["sha256"]}); err != nil {
		t.Fatal(err)
	}
	if _, err := put(p, []byte("v3"), map[string]any{"ifMatch": fd["sha256"]}); session.Code(err) != status.Aborted {
		t.Fatalf("a stale ifMatch: %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "v2" {
		t.Fatalf("the file holds %q", b)
	}
	ls := h.fields(t, "Listing", h.must(t, "Files.list", h.t.MustStruct("ListRequest", map[string]any{"path": filepath.Dir(p)})))
	if len(sval.List(ls, "entries")) != 1 {
		t.Fatalf("listing: %v", ls)
	}
	if st := h.must(t, "Files.stat", filepath.Join(h.root, "none")); st != nil {
		t.Fatalf("stat of nothing: %v", st)
	}

	// Outside the roots, by path or by a link, is refused.
	if _, err := h.call("Files.stat", "/etc/passwd"); session.Code(err) != status.PermissionDenied {
		t.Fatalf("outside the roots: %v", err)
	}
	if err := os.Symlink("/etc", filepath.Join(h.root, "etc")); err != nil {
		t.Fatal(err)
	}
	_, err = h.call("Files.read", h.t.MustStruct("ReadRequest", map[string]any{"path": filepath.Join(h.root, "etc", "passwd")}))
	if session.Code(err) != status.PermissionDenied {
		t.Fatalf("through a link out of the root: %v", err)
	}
	if _, err := put(filepath.Join(h.root, "etc", "x"), []byte("x"), nil); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a write through a link out of the root: %v", err)
	}

	if _, err := h.call("Files.remove", h.t.MustStruct("RemoveRequest", map[string]any{"path": filepath.Dir(p), "recursive": false})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("removing a full folder: %v", err)
	}
	h.must(t, "Files.remove", h.t.MustStruct("RemoveRequest", map[string]any{"path": filepath.Dir(p), "recursive": true}))
	if _, err := os.Stat(filepath.Dir(p)); !os.IsNotExist(err) {
		t.Fatalf("the folder is still there: %v", err)
	}
	if _, err := h.call("Files.remove", h.t.MustStruct("RemoveRequest", map[string]any{"path": h.root, "recursive": true})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("removing a root: %v", err)
	}
}

// With a browse folder, the file methods read anywhere in it, but write
// only in the agent's home.
func TestFilesBrowse(t *testing.T) {
	var browse string
	h := startWith(t, func(o *hostd.Options) {
		browse = filepath.Dir(o.Layout.Home)
		o.Layout.Browse = browse
	})
	if err := os.MkdirAll(filepath.Join(browse, "home", "ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(browse, "notes.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := h.fields(t, "HostStatus", h.must(t, "Host.status", nil))
	var paths []string
	for _, r := range sval.List(st, "roots") {
		f := h.fields(t, "FileRoot", r)
		paths = append(paths, fmt.Sprintf("%s %v", f["path"], f["writable"]))
	}
	want := []string{h.root + " true", browse + " false", filepath.Join(browse, "home", "ada") + " false"}
	if strings.Join(paths, "\n") != strings.Join(want, "\n") {
		t.Fatalf("roots: %v", paths)
	}
	ls := h.fields(t, "Listing", h.must(t, "Files.list", h.t.MustStruct("ListRequest", map[string]any{"path": browse})))
	if len(sval.List(ls, "entries")) == 0 {
		t.Fatalf("listing %s: %v", browse, ls)
	}
	if _, err := h.call("Files.stat", filepath.Join(browse, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := h.call("Files.remove", h.t.MustStruct("RemoveRequest", map[string]any{"path": filepath.Join(browse, "notes.txt"), "recursive": false})); session.Code(err) != status.PermissionDenied {
		t.Fatalf("removing outside the home: %v", err)
	}
	if _, err := h.call("Files.stat", "/etc/passwd"); session.Code(err) != status.PermissionDenied {
		t.Fatalf("outside the browse folder: %v", err)
	}
}

func TestUnitsWithoutSystemd(t *testing.T) {
	h := start(t)
	for _, m := range []struct {
		method string
		in     any
	}{
		{"Units.list", nil},
		{"Units.get", "ssh.service"},
		{"Logs.read", h.t.MustStruct("LogQuery", map[string]any{})},
	} {
		if _, err := h.call(m.method, m.in); session.Code(err) != status.FailedPrecondition {
			t.Fatalf("%s without systemd: %v", m.method, err)
		}
	}
	// rookeryd is still there.
	h.must(t, "Host.status", nil)
}

func TestLocalSocket(t *testing.T) {
	h := start(t)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	n, err := hostd.DialLocal(ctx, filepath.Join(h.dir, "rookeryd.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	f := hostd.LocalFacet(n)
	if f == "" {
		t.Fatal("rookeryd lists no host facet on its socket")
	}
	out, err := n.Call(ctx, f, "Sessions.exec", h.t.MustStruct("ExecRequest", map[string]any{"command": list("echo", "local"), "env": map[string]any{}}))
	if err != nil {
		t.Fatal(err)
	}
	if r := h.fields(t, "ExecResult", out); string(r["stdout"].([]byte)) != "local\n" {
		t.Fatalf("exec over the socket: %v", r)
	}
}

// The methods ending in As act as another account, and need manage: a
// caller with use gets the agent's methods only; a manager acts as root,
// who may write where the agent may not.
func TestFilesAsAccount(t *testing.T) {
	var p rk.State
	var browse string
	h := startServing(t, func(o *serve.Options) { p = o.State }, func(_ *host, o *hostd.Options) {
		browse = filepath.Dir(o.Layout.Home)
		o.Layout.Browse = browse
	})
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	put := func(n *node.Node, method, typ string, in map[string]any) (any, error) {
		in["data"], in["overwrite"] = value.Token(1), true
		cc, err := n.Open(ctx, h.name, method, h.t.MustStruct(typ, in), nil)
		if err != nil {
			return nil, err
		}
		// A callee that refuses the write may end the call before the data
		// is sent; its response carries why, not the writer's "call ended".
		werr := cc.Writer(ctx, 1).WriteAll([]byte("as root"))
		out, err := cc.Response(ctx)
		if err == nil && werr != nil {
			return nil, werr
		}
		return out, err
	}
	target := filepath.Join(browse, "etc", "motd")

	// The agent may read the browse folder but not write in it.
	if _, err := put(h.ada, "Files.write", "WriteFile", map[string]any{"path": target}); session.Code(err) != status.PermissionDenied {
		t.Fatalf("the agent writing outside its home: %v", err)
	}

	// A caller with use on the host may not name an account.
	if _, err := p.Access().Grant(h.e.Ctx, rk.ResourceGrant{Resource: "host://" + strings.TrimPrefix(h.name, "host."), Principal: testenv.MemberPrincipal, Level: rk.LevelUse}); err != nil {
		t.Fatal(err)
	}
	mo := h.e.Client(testenv.MemberToken)
	h.e.Eventually("mo sees the host", func() bool { return testenv.Sees(mo, h.name) })
	if _, err := mo.Call(ctx, h.name, "Files.list", h.t.MustStruct("ListRequest", map[string]any{"path": h.root})); err != nil {
		t.Fatalf("use lists as the agent: %v", err)
	}
	if _, err := mo.Call(ctx, h.name, "Files.listAs", h.t.MustStruct("ListAs", map[string]any{"account": "root", "path": browse})); session.Code(err) != status.PermissionDenied {
		t.Fatalf("use listing as root: %v", err)
	}
	if _, err := mo.Call(ctx, h.name, "Files.accounts", nil); session.Code(err) != status.PermissionDenied {
		t.Fatalf("use listing the accounts: %v", err)
	}
	if _, err := put(mo, "Files.writeAs", "WriteAs", map[string]any{"account": "root", "path": target}); session.Code(err) != status.PermissionDenied {
		t.Fatalf("use writing as root: %v", err)
	}

	// A manager lists the accounts with their roots: root's is the whole
	// system, writable.
	accts := map[string][]string{}
	for _, a := range h.must(t, "Files.accounts", nil).([]any) {
		f := h.fields(t, "LocalAccount", a)
		for _, r := range sval.List(f, "roots") {
			rf := h.fields(t, "FileRoot", r)
			accts[sval.String(f, "name")] = append(accts[sval.String(f, "name")], fmt.Sprintf("%s %v", rf["path"], rf["writable"]))
		}
	}
	if len(accts["root"]) == 0 || accts["root"][0] != browse+" true" || len(accts["agent"]) == 0 || accts["agent"][0] != h.root+" true" {
		t.Fatalf("accounts: %v", accts)
	}

	// and writes as root where the agent may not.
	fi, err := put(h.ada, "Files.writeAs", "WriteAs", map[string]any{"account": "root", "path": target})
	if err != nil {
		t.Fatal(err)
	}
	if f := h.fields(t, "FileInfo", fi); f["path"] != target {
		t.Fatalf("written: %v", f)
	}
	st, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getuid() == 0 {
		if uid := st.Sys().(*syscall.Stat_t).Uid; uid != 0 {
			t.Fatalf("a file written as root belongs to %d", uid)
		}
	}
	ls := h.fields(t, "Listing", h.must(t, "Files.listAs", h.t.MustStruct("ListAs", map[string]any{"account": "root", "path": filepath.Dir(target)})))
	if len(sval.List(ls, "entries")) != 1 {
		t.Fatalf("listing as root: %v", ls)
	}
	if st := h.must(t, "Files.statAs", h.t.MustStruct("StatAs", map[string]any{"account": "root", "path": target})); st == nil {
		t.Fatal("stat as root sees nothing")
	}
	h.must(t, "Files.removeAs", h.t.MustStruct("RemoveAs", map[string]any{"account": "root", "path": filepath.Dir(target), "recursive": true}))
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("the file is still there: %v", err)
	}
	if _, err := h.call("Files.removeAs", h.t.MustStruct("RemoveAs", map[string]any{"account": "root", "path": browse, "recursive": true})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("removing root's root: %v", err)
	}
	// A single-mode rookeryd has no other accounts to name.
	if _, err := h.call("Files.listAs", h.t.MustStruct("ListAs", map[string]any{"account": "zoe", "path": browse})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("naming another account in single mode: %v", err)
	}
}
