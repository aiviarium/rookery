//go:build linux

package hostd_test

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/serve"
)

// realHC finds herdr core ($HC_BIN, else ~/.local/bin/hc or hc on PATH) and
// gives it scratch state, config and runtime folders, so a test never
// reaches a core someone uses. It skips the test without hc.
func realHC(t *testing.T) (string, map[string]string) {
	t.Helper()
	bin := os.Getenv("HC_BIN")
	if bin == "" {
		if home, err := os.UserHomeDir(); err == nil {
			if p := filepath.Join(home, ".local", "bin", "hc"); fileExists(p) {
				bin = p
			}
		}
	}
	if bin == "" {
		if p, err := exec.LookPath("hc"); err == nil {
			bin = p
		}
	}
	if bin == "" {
		t.Skip("herdr core (hc) is not installed")
	}
	if p, err := filepath.EvalSymlinks(bin); err == nil {
		bin = p
	}
	return bin, scratchHC(t)
}

// scratchHC makes the scratch folders and, when the test ends, stops the
// cores in them and what they left running.
func scratchHC(t *testing.T) map[string]string {
	t.Helper()
	// Short paths: the core's socket lives under the runtime folder.
	dir, err := os.MkdirTemp("", "rk-hc-")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "run"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"XDG_STATE_HOME": dir + "/state", "XDG_CONFIG_HOME": dir + "/config", "XDG_RUNTIME_DIR": dir + "/run"}
	t.Cleanup(func() {
		procs, _ := filepath.Glob("/proc/[0-9]*/environ")
		for _, f := range procs {
			if b, err := os.ReadFile(f); err == nil && bytes.Contains(b, []byte("XDG_RUNTIME_DIR="+dir+"/run")) {
				if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(f))); err == nil && pid != os.Getpid() {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
		}
		_ = os.RemoveAll(dir)
	})
	return env
}

func (h *host) open(t *testing.T, n *node.Node, method string, in any) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(h.e.Ctx, 30*time.Second)
	defer cancel()
	out, err := n.Call(ctx, h.name, method, in)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return h.fields(t, "Session", out)
}

func (h *host) screenText(t *testing.T, n *node.Node, id any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(h.e.Ctx, 15*time.Second)
	defer cancel()
	out, err := n.Call(ctx, h.name, "Sessions.screen", h.t.MustStruct("ScreenRequest", map[string]any{"session": id, "ansi": false, "history": uint64(50)}))
	if err != nil {
		t.Fatalf("Sessions.screen: %v", err)
	}
	return strings.Join(strList(sval.List(h.fields(t, "Screen", out), "lines")), "\n")
}

func ids(h *host, t *testing.T, l []any) map[value.UUID]map[string]any {
	out := map[value.UUID]map[string]any{}
	for _, x := range l {
		f := h.fields(t, "Session", x)
		out[f["id"].(value.UUID)] = f
	}
	return out
}

// Terminals live in herdr core: shared by everyone with use on the host,
// typed into, read, steered with the Terminals methods, and still there,
// with the same id, after rookeryd restarts.
func TestLastingTerminals(t *testing.T) {
	bin, env := realHC(t)
	var p api.Platform
	h := startServing(t, func(o *serve.Options) { p = o.Platform }, func(_ *host, o *hostd.Options) { o.HC, o.HCEnv = bin, env })
	ctx, cancel := context.WithTimeout(h.e.Ctx, 90*time.Second)
	defer cancel()

	st := h.fields(t, "TerminalsStatus", h.must(t, "Terminals.status", nil))
	if st["available"] != true || st["version"] == "" || len(sval.List(st, "missing")) != 0 || st["managed"] != false {
		t.Fatalf("status: %v", st)
	}

	// Ada opens a shell; mo, with use on the host, sees it and types in it.
	s := h.open(t, h.ada, "Sessions.open", h.t.MustStruct("OpenSession", map[string]any{
		"kind": h.t.Enum("SessionKind.terminal"), "command": list("/bin/sh"), "env": map[string]any{"PS1": "$ "}, "title": "Shared",
		"size": h.t.MustStruct("TermSize", map[string]any{"rows": uint64(24), "cols": uint64(80)})}))
	id := s["id"]
	if s["lasting"] != true || s["owner"] != "user:ada" || s["title"] != "Shared" {
		t.Fatalf("the terminal: %v", s)
	}
	if _, err := p.Access().Grant(h.e.Ctx, api.ResourceGrant{Resource: "host://" + strings.TrimPrefix(h.name, "host."), Principal: "user:mo", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	mo := h.e.Client(testenv.MemberToken)
	h.e.Eventually("mo sees the host", func() bool { return testenv.Sees(mo, h.name) })
	ml, err := mo.Call(ctx, h.name, "Sessions.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ids(h, t, ml.([]any))[id.(value.UUID)]; !ok {
		t.Fatalf("mo's list lacks ada's terminal: %v", ml)
	}
	if _, err := mo.Call(ctx, h.name, "Sessions.write", h.t.MustStruct("WriteRequest", map[string]any{"session": id, "data": []byte("echo rk-$((40+2))\r")})); err != nil {
		t.Fatal(err)
	}
	h.e.Eventually("ada's screen shows what mo typed", func() bool { return strings.Contains(h.screenText(t, h.ada, id), "rk-42") })

	// An attach streams the screen and output; its control frames resize
	// the terminal.
	cc, err := mo.Open(ctx, h.name, "Sessions.attach", h.t.MustStruct("AttachRequest", map[string]any{"session": id, "readOnly": false,
		"input": value.Token(1), "control": value.Token(2), "size": h.t.MustStruct("TermSize", map[string]any{"rows": uint64(24), "cols": uint64(80)})}), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		t.Fatal(err)
	}
	att := h.fields(t, "Attached", res)
	got := make(chan string, 1)
	go func() {
		var all bytes.Buffer
		buf := make([]byte, 4096)
		r := cc.Reader(uint64(att["output"].(value.Token)))
		for {
			n, err := r.ReadContext(ctx, buf)
			all.Write(buf[:n])
			if strings.Contains(all.String(), "33 101") || err != nil {
				got <- all.String()
				return
			}
		}
	}()
	ctl := []byte{1, 4, 0}
	ctl = binary.LittleEndian.AppendUint16(ctl, 101)
	ctl = binary.LittleEndian.AppendUint16(ctl, 33)
	if _, err := cc.Writer(ctx, 2).Write(ctl); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if _, err := cc.Writer(ctx, 1).Write([]byte("stty size\r")); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-got:
		if !strings.Contains(out, "33 101") {
			t.Fatalf("the attach wrote %q", out)
		}
	case <-ctx.Done():
		t.Fatal("no output through the attach")
	}
	_ = cc.Cancel(status.Cancelled)

	// wait follows output; send types a line.
	waited := make(chan map[string]any, 1)
	go func() {
		out, err := mo.Call(ctx, h.name, "Terminals.wait", h.t.MustStruct("TerminalWait", map[string]any{"session": id, "output": "waited-ok", "timeoutMs": uint64(30000)}))
		if err != nil {
			t.Errorf("Terminals.wait: %v", err)
			waited <- nil
			return
		}
		waited <- h.fields(t, "TerminalWaited", out)
	}()
	time.Sleep(500 * time.Millisecond)
	h.must(t, "Terminals.send", h.t.MustStruct("TerminalSend", map[string]any{"session": id, "text": "echo waited-$((0))k | tr 0 o", "force": false, "wait": false}))
	if w := <-waited; w == nil || w["reason"] != "output" || w["ended"] != true {
		t.Fatalf("wait: %v", w)
	}
	h.must(t, "Terminals.keys", h.t.MustStruct("TerminalKeys", map[string]any{"session": id, "keys": list("ctrl+c")}))
	in := h.fields(t, "TerminalInterrupted", h.must(t, "Terminals.interrupt", h.t.MustStruct("TerminalInterrupt", map[string]any{"session": id, "timeoutMs": uint64(2000)})))
	if in["key"] != "ctrl+c" || in["outcome"] == "" {
		t.Fatalf("interrupt: %v", in)
	}

	// Labels, keep, and a file beside it.
	l := h.fields(t, "Session", h.must(t, "Terminals.label", h.t.MustStruct("TerminalLabels", map[string]any{"session": id, "labels": map[string]any{"team": "blue"}})))
	if sval.StringMap(l["labels"])["team"] != "blue" {
		t.Fatalf("labels: %v", l["labels"])
	}
	if _, err := h.call("Terminals.label", h.t.MustStruct("TerminalLabels", map[string]any{"session": id, "labels": map[string]any{"rookery.owner": "user:mo"}})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("setting rookeryd's label: %v", err)
	}
	if k := h.fields(t, "Session", h.must(t, "Terminals.keep", h.t.MustStruct("TerminalKeep", map[string]any{"session": id, "keep": true}))); k["keep"] != true {
		t.Fatalf("keep: %v", k)
	}
	pc, err := h.ada.Open(ctx, h.name, "Terminals.put", h.t.MustStruct("TerminalPut", map[string]any{"session": id, "name": "note.txt", "data": value.Token(1)}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.Writer(ctx, 1).WriteAll([]byte("beside")); err != nil {
		t.Fatal(err)
	}
	pr, err := pc.Response(ctx)
	if err != nil {
		t.Fatal(err)
	}
	placed := h.fields(t, "TerminalPlaced", pr)
	if b, err := os.ReadFile(placed["path"].(string)); err != nil || string(b) != "beside" {
		t.Fatalf("the file put beside it: %v %q %v", placed, b, err)
	}

	// A watcher hears of a terminal started from a command.
	wc, err := h.ada.Open(ctx, h.name, "Sessions.watch", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan map[string]any, 64)
	go func() {
		for {
			v, err := wc.Recv(ctx)
			if err != nil {
				close(events)
				return
			}
			f, _ := h.t.Fields("SessionEvent", v)
			events <- f
		}
	}()
	if first := <-events; h.t.EnumName(first["kind"]) != "snapshot" || len(sval.List(first, "sessions")) != 1 {
		t.Fatalf("the first event: %v", first)
	}
	run := h.fields(t, "Session", h.must(t, "Terminals.run", h.t.MustStruct("TerminalRun", map[string]any{"command": list("sh", "-c", "echo run-ok; exec sleep 60"),
		"env": map[string]any{}, "labels": map[string]any{"job": "x"}, "keep": false, "title": "Runner"})))
	for heard := false; !heard; {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("the watch ended")
			}
			for _, x := range sval.List(ev, "sessions") {
				if h.fields(t, "Session", x)["id"] == run["id"] {
					heard = true
				}
			}
		case <-ctx.Done():
			t.Fatal("the watcher did not hear of the new terminal")
		}
	}
	_ = wc.Cancel(status.Cancelled)

	// rookeryd restarts; the terminals do not.
	h.restart()
	h.e.Eventually("ada sees the host again", func() bool { return testenv.Sees(h.ada, h.name) })
	var again map[string]any
	h.e.Eventually("the terminal is there after the restart", func() bool {
		out, err := h.call("Sessions.get", id)
		if err != nil {
			return false
		}
		again = h.fields(t, "Session", out)
		return true
	})
	if h.t.EnumName(again["state"]) != "running" || again["owner"] != "user:ada" || again["title"] != "Shared" {
		t.Fatalf("after the restart: %v", again)
	}
	if !strings.Contains(h.screenText(t, h.ada, id), "rk-42") {
		t.Fatal("the screen did not survive the restart")
	}

	// kill keeps it, finished; close removes it.
	k := h.fields(t, "Session", h.must(t, "Terminals.kill", id))
	if h.t.EnumName(k["state"]) != "exited" {
		t.Fatalf("killed: %v", k)
	}
	h.must(t, "Sessions.close", id)
	h.must(t, "Sessions.close", run["id"])
	if _, err := h.call("Sessions.get", id); session.Code(err) != status.NotFound {
		t.Fatalf("a closed terminal: %v", err)
	}

	// Root's terminals need manage: mo may neither open nor see one.
	rs := h.open(t, h.ada, "Sessions.openPrivileged", h.t.MustStruct("OpenSessionAs", map[string]any{"account": "root",
		"session": h.t.MustStruct("OpenSession", map[string]any{"kind": h.t.Enum("SessionKind.terminal"), "command": list("/bin/sh"), "env": map[string]any{}})}))
	if rs["lasting"] != true {
		t.Fatalf("root's terminal: %v", rs)
	}
	if _, err := mo.Call(ctx, h.name, "Sessions.get", rs["id"]); session.Code(err) != status.NotFound {
		t.Fatalf("mo getting root's terminal: %v", err)
	}
	if _, err := mo.Call(ctx, h.name, "Sessions.write", h.t.MustStruct("WriteRequest", map[string]any{"session": rs["id"], "data": []byte("id\n")})); session.Code(err) != status.NotFound {
		t.Fatalf("mo typing into root's terminal: %v", err)
	}
	ml, _ = mo.Call(ctx, h.name, "Sessions.list", nil)
	if _, ok := ids(h, t, ml.([]any))[rs["id"].(value.UUID)]; ok {
		t.Fatal("mo lists root's terminal")
	}
	if _, err := mo.Call(ctx, h.name, "Terminals.connect", h.t.MustStruct("TerminalsConnect", map[string]any{"data": value.Token(1)})); session.Code(err) != status.PermissionDenied {
		t.Fatalf("mo connecting to the core: %v", err)
	}
	h.must(t, "Sessions.close", rs["id"])
}

type hcConn struct {
	in  interface{ Write([]byte) (int, error) }
	out *bufio.Reader
	id  int
}

func (c *hcConn) frame(ch uint32, kind byte, payload []byte) error {
	b := make([]byte, 9+len(payload))
	binary.LittleEndian.PutUint32(b, ch)
	b[4] = kind
	binary.LittleEndian.PutUint32(b[5:], uint32(len(payload)))
	copy(b[9:], payload)
	_, err := c.in.Write(b)
	return err
}

func (c *hcConn) call(method string, params any) (map[string]any, error) {
	c.id++
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err := c.frame(0, 0, b); err != nil {
		return nil, err
	}
	for {
		h := make([]byte, 9)
		if _, err := c.out.Read(h[:1]); err != nil {
			return nil, err
		}
		if _, err := ioReadFull(c.out, h[1:]); err != nil {
			return nil, err
		}
		p := make([]byte, binary.LittleEndian.Uint32(h[5:]))
		if _, err := ioReadFull(c.out, p); err != nil {
			return nil, err
		}
		if binary.LittleEndian.Uint32(h) != 0 {
			continue
		}
		var m map[string]any
		if json.Unmarshal(p, &m) == nil && m["id"] == float64(c.id) {
			if e, ok := m["error"]; ok {
				return nil, fmt.Errorf("%s: %v", method, e)
			}
			r, _ := m["result"].(map[string]any)
			return r, nil
		}
	}
}

func ioReadFull(r *bufio.Reader, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := r.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// Terminals.connect, at manage, relays the core's own protocol: what the
// other methods do not map is still within reach.
func TestTerminalsConnect(t *testing.T) {
	bin, env := realHC(t)
	h := startWith(t, func(o *hostd.Options) { o.HC, o.HCEnv = bin, env })
	ctx, cancel := context.WithTimeout(h.e.Ctx, 60*time.Second)
	defer cancel()
	cc, err := h.ada.Open(ctx, h.name, "Terminals.connect", h.t.MustStruct("TerminalsConnect", map[string]any{"data": value.Token(1)}), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cc.Cancel(status.Cancelled) }()
	c := &hcConn{in: cc.Writer(ctx, 1), out: bufio.NewReader(cc.Reader(0))}
	hello, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 0, "method": "hello", "params": map[string]any{"framed": true, "generation": 1}})
	if _, err := c.in.Write(append(hello, '\n')); err != nil {
		t.Fatal(err)
	}
	if line, err := c.out.ReadString('\n'); err != nil || !strings.Contains(line, `"framed":true`) {
		t.Fatalf("hello: %q %v", line, err)
	}
	if _, err := c.call("terminal.run", map[string]any{"argv": []string{"sh", "-c", "exec cat"}, "name": "raw", "no_parent": true}); err != nil {
		t.Fatal(err)
	}
	// The terminal it started is a session like any other.
	var found bool
	for _, x := range h.must(t, "Sessions.list", nil).([]any) {
		if f := h.fields(t, "Session", x); f["title"] == "raw" && f["lasting"] == true {
			found = true
			h.must(t, "Sessions.close", f["id"])
		}
	}
	if !found {
		t.Fatal("the raw terminal is no session")
	}
}

// Without hc a terminal is rookeryd's own and ends with it; the Terminals
// methods say what is missing.
func TestTerminalsWithoutCore(t *testing.T) {
	h := start(t)
	st := h.fields(t, "TerminalsStatus", h.must(t, "Terminals.status", nil))
	if st["available"] != false || st["problem"] == "" {
		t.Fatalf("status without hc: %v", st)
	}
	if _, err := h.call("Terminals.templates", nil); session.Code(err) != status.Unavailable {
		t.Fatalf("templates without hc: %v", err)
	}
	s := h.fields(t, "Session", h.must(t, "Sessions.open", h.t.MustStruct("OpenSession", map[string]any{
		"kind": h.t.Enum("SessionKind.terminal"), "command": list("/bin/sh"), "env": map[string]any{}})))
	if s["lasting"] == true {
		t.Fatalf("a terminal without hc: %v", s)
	}
	if _, err := h.call("Terminals.keys", h.t.MustStruct("TerminalKeys", map[string]any{"session": s["id"], "keys": list("enter")})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("keys on rookeryd's own terminal: %v", err)
	}
	h.must(t, "Sessions.close", s["id"])
}

// rookeryd installs hc from the releases when it is missing, checking the
// download against the manifest, and keeps the least version the hub asks
// for.
func TestTerminalsInstall(t *testing.T) {
	bin, env := realHC(t)
	prog, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	version := strings.TrimSpace(string(must(exec.Command(bin, "--version").Output())))
	version = strings.TrimPrefix(version[strings.LastIndex(version, " ")+1:], "v")
	var tgz bytes.Buffer
	zw := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(zw)
	_ = tw.WriteHeader(&tar.Header{Name: "herdr-core", Mode: 0o755, Size: int64(len(prog)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(prog)
	_ = tw.Close()
	_ = zw.Close()
	sum := sha256.Sum256(tgz.Bytes())
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/core/latest.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": version, "generation": 1, "targets": map[string]any{
				hostd.HCTarget(): map[string]any{"url": srv.URL + "/core/" + version + "/herdr-core.tar.gz", "sha256": hex.EncodeToString(sum[:])}}})
		case "/core/" + version + "/herdr-core.tar.gz":
			_, _ = w.Write(tgz.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	var dir string
	h := startServing(t, nil, func(hh *host, o *hostd.Options) {
		o.HCReleases, o.HCEnv, o.HCUpdateEvery = srv.URL, env, -1
		dir = o.Layout.State
	})
	st := h.fields(t, "TerminalsStatus", h.must(t, "Terminals.status", nil))
	if st["available"] != true || st["managed"] != true || st["version"] != version || st["path"] != filepath.Join(dir, "hc", "hc") {
		t.Fatalf("status after the install: %v", st)
	}
	if _, err := h.call("Terminals.update", h.t.MustStruct("TerminalsUpdate", map[string]any{"atLeast": "one"})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a version that is none: %v", err)
	}
	ctx, cancel := context.WithTimeout(h.e.Ctx, 60*time.Second)
	defer cancel()
	out, err := h.ada.Call(ctx, h.name, "Terminals.update", h.t.MustStruct("TerminalsUpdate", map[string]any{"atLeast": version}))
	if err != nil {
		t.Fatal(err)
	}
	if up := h.fields(t, "TerminalsStatus", out); up["minimum"] != version || up["available"] != true {
		t.Fatalf("status after the update: %v", up)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
