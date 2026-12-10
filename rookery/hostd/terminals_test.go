//go:build linux

package hostd_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"net"
	"net/http"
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
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/agentfixture"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/term"
	"github.com/aiviarium/rookery/rookery/term/holder"
)

// TestMain lets the test binary be the terminal holder rookeryd starts,
// as the rookery program is on a host (TestHolderProcess), a feature's
// service (services_test.go).
func TestMain(m *testing.M) {
	agentfixture.Main()
	if len(os.Args) > 1 && os.Args[1] == "feature-service" {
		featureService()
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "terminals-holder" {
		fs := flag.NewFlagSet("terminals-holder", flag.ExitOnError)
		dir, build := fs.String("dir", "", ""), fs.String("build", "", "")
		_ = fs.Parse(os.Args[2:])
		if err := holder.Run(context.Background(), holder.Options{Dir: *dir, Version: "test", Build: *build, KillWait: 20 * time.Millisecond}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// back waits until rookeryd answers again after a restart.
func (h *host) back(t *testing.T) {
	t.Helper()
	h.e.Eventually("rookeryd answers again", func() bool {
		_, err := h.call("Host.status", nil)
		return err == nil
	})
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

func (h *host) terminal(t *testing.T, n *node.Node, argv ...string) any {
	t.Helper()
	s := h.open(t, n, "Sessions.open", h.t.MustStruct("OpenSession", map[string]any{
		"kind": h.t.Enum("SessionKind.terminal"), "command": list(argv...), "env": map[string]any{"PS1": "$ "}, "title": "Shared",
		"size": h.t.MustStruct("TermSize", map[string]any{"rows": uint64(24), "cols": uint64(80)})}))
	if s["lasting"] != true {
		t.Fatalf("a terminal: %v", s)
	}
	return s["id"]
}

// attachment is an attach call with what it has shown so far.
type attachment struct {
	cc  *session.ClientCall
	att map[string]any
	mu  sync.Mutex
	e   *term.Emulator
	got chan struct{}
}

func (a *attachment) screen() *term.Screen {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.e.Screen(0)
}

// attach joins a terminal at a size and feeds what comes to an emulator.
func (h *host) attach(t *testing.T, ctx context.Context, n *node.Node, id any, readOnly bool) *attachment {
	t.Helper()
	cc, err := n.Open(ctx, h.name, "Sessions.attach", h.t.MustStruct("AttachRequest", map[string]any{"session": id, "readOnly": readOnly,
		"input": value.Token(1), "control": value.Token(2), "size": h.t.MustStruct("TermSize", map[string]any{"rows": uint64(24), "cols": uint64(80)})}), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := cc.Response(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a := &attachment{cc: cc, att: h.fields(t, "Attached", res), e: term.NewEmulator(80, 24, nil), got: make(chan struct{}, 1)}
	t.Cleanup(a.e.Close)
	go func() {
		buf := make([]byte, 32<<10)
		r := cc.Reader(uint64(a.att["output"].(value.Token)))
		for {
			n, err := r.ReadContext(ctx, buf)
			if n > 0 {
				a.mu.Lock()
				a.e.Write(buf[:n])
				a.mu.Unlock()
				select {
				case a.got <- struct{}{}:
				default:
				}
			}
			if err != nil {
				close(a.got)
				return
			}
		}
	}()
	return a
}

// shows waits until the attachment shows a text.
func (a *attachment) shows(t *testing.T, text string) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for !a.screen().Contains(text) {
		select {
		case _, ok := <-a.got:
			if !ok && !a.screen().Contains(text) {
				t.Fatalf("the attach ended without showing %q:\n%s", text, a.screen().Text())
			}
		case <-deadline:
			t.Fatalf("the attach did not show %q:\n%s", text, a.screen().Text())
		}
	}
}

// Terminals are shared by everyone with use on the host, typed into, read,
// steered with the Terminals methods, and still there, with the same id
// and screen, after rookeryd restarts.
func TestTerminals(t *testing.T) {
	var p rk.State
	h := startServing(t, func(o *serve.Options) { p = o.State }, nil)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 90*time.Second)
	defer cancel()

	st := h.fields(t, "TerminalsStatus", h.must(t, "Terminals.status", nil))
	if st["available"] != true || st["generation"] != uint64(holder.Protocol) || st["managed"] != true {
		t.Fatalf("status: %v", st)
	}

	// Ada opens a shell; mo, with use on the host, sees it and types in it.
	id := h.terminal(t, h.ada, "/bin/sh")
	if _, err := p.Access().Grant(h.e.Ctx, rk.ResourceGrant{Resource: "host://" + strings.TrimPrefix(h.name, "host."), Principal: testenv.MemberPrincipal, Level: rk.LevelUse}); err != nil {
		t.Fatal(err)
	}
	mo := h.e.Client(testenv.MemberToken)
	h.e.Eventually("mo sees the host", func() bool { return testenv.Sees(mo, h.name) })
	ml, err := mo.Call(ctx, h.name, "Sessions.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := ids(h, t, ml.([]any))[id.(value.UUID)]; !ok || s["owner"] != testenv.AdminPrincipal || s["title"] != "Shared" {
		t.Fatalf("mo's list lacks ada's terminal: %v", ml)
	}
	if _, err := mo.Call(ctx, h.name, "Sessions.write", h.t.MustStruct("WriteRequest", map[string]any{"session": id, "data": []byte("echo rk-$((40+2))\r")})); err != nil {
		t.Fatal(err)
	}
	h.e.Eventually("ada's screen shows what mo typed", func() bool { return strings.Contains(h.screenText(t, h.ada, id), "rk-42") })

	// Two viewers: ada types and resizes through her attach, and mo, who
	// only watches, sees it.
	a := h.attach(t, ctx, h.ada, id, false)
	m := h.attach(t, ctx, mo, id, true)
	a.shows(t, "rk-42")
	m.shows(t, "rk-42")
	ctl := binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16([]byte{1, 4, 0}, 101), 33)
	if _, err := a.cc.Writer(ctx, 2).Write(ctl); err != nil {
		t.Fatal(err)
	}
	h.e.Eventually("the terminal takes the viewer's size", func() bool {
		s := h.fields(t, "Session", h.must(t, "Sessions.get", id))
		return h.fields(t, "TermSize", s["size"])["cols"] == uint64(101)
	})
	if _, err := a.cc.Writer(ctx, 1).Write([]byte("stty size\r")); err != nil {
		t.Fatal(err)
	}
	m.shows(t, "33 101")
	_ = a.cc.Cancel(status.Cancelled)
	_ = m.cc.Cancel(status.Cancelled)

	// Output is the raw bytes, with offsets.
	o := h.fields(t, "Output", h.must(t, "Sessions.output", h.t.MustStruct("OutputRequest", map[string]any{"session": id})))
	if !bytes.Contains(o["data"].([]byte), []byte("rk-42")) || o["from"] != uint64(0) || o["ended"] != false {
		t.Fatalf("output: %v", o)
	}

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
	h.must(t, "Terminals.send", h.t.MustStruct("TerminalSend", map[string]any{"session": id, "text": "echo waited-$((0))k | tr 0 o", "force": false, "wait": false}))
	if w := <-waited; w == nil || w["reason"] != "output" || w["ended"] != true {
		t.Fatalf("wait: %v", w)
	}
	h.must(t, "Terminals.keys", h.t.MustStruct("TerminalKeys", map[string]any{"session": id, "keys": list("ctrl+c")}))
	if _, err := h.call("Terminals.keys", h.t.MustStruct("TerminalKeys", map[string]any{"session": id, "keys": list("hyper+q")})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a key that is none: %v", err)
	}
	// ctrl+c on a command the shell runs stops it.
	// The command says when it runs, which is once the shell has made it
	// the terminal's foreground.
	h.must(t, "Sessions.write", h.t.MustStruct("WriteRequest", map[string]any{"session": id, "data": []byte("sh -c 'echo slee''ping; exec sleep 600'\r")}))
	h.e.Eventually("sleep runs", func() bool {
		return strings.Contains(h.screenText(t, h.ada, id), "sleeping")
	})
	in := h.fields(t, "TerminalInterrupted", h.must(t, "Terminals.interrupt", h.t.MustStruct("TerminalInterrupt", map[string]any{"session": id, "timeoutMs": uint64(10000)})))
	if in["key"] != "ctrl+c" || in["outcome"] != "stopped" {
		t.Fatalf("interrupt: %v", in)
	}

	// Labels, keep, and a file beside it.
	l := h.fields(t, "Session", h.must(t, "Terminals.label", h.t.MustStruct("TerminalLabels", map[string]any{"session": id, "labels": map[string]any{"team": "blue"}})))
	if sval.StringMap(l["labels"])["team"] != "blue" {
		t.Fatalf("labels: %v", l["labels"])
	}
	if _, err := h.call("Terminals.label", h.t.MustStruct("TerminalLabels", map[string]any{"session": id, "labels": map[string]any{"rookery.owner": testenv.MemberPrincipal}})); session.Code(err) != status.InvalidArgument {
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
	run := h.fields(t, "Session", h.must(t, "Terminals.run", h.t.MustStruct("TerminalRun", map[string]any{"command": list("sh", "-c", "echo run-ok; exec sleep 600"),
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

	// rookeryd restarts; the terminals do not, and a viewer that joins
	// again gets the screen.
	h.restart()
	h.back(t)
	again := h.fields(t, "Session", h.must(t, "Sessions.get", id))
	if h.t.EnumName(again["state"]) != "running" || again["owner"] != testenv.AdminPrincipal || again["title"] != "Shared" || again["keep"] != true {
		t.Fatalf("after the restart: %v", again)
	}
	if !strings.Contains(h.screenText(t, h.ada, id), "rk-42") {
		t.Fatal("the screen did not survive the restart")
	}
	b := h.attach(t, ctx, h.ada, id, false)
	b.shows(t, "33 101")
	_ = b.cc.Cancel(status.Cancelled)

	// kill keeps it, finished; close removes it.
	k := h.fields(t, "Session", h.must(t, "Terminals.kill", id))
	if h.t.EnumName(k["state"]) != "exited" || k["keep"] != false {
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
	if rs["lasting"] != true || rs["account"] == "" {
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
	h.must(t, "Sessions.close", rs["id"])
}

// A full-screen program keeps its screen across a restart of rookeryd: a
// viewer that joins after it gets the alternate screen with the program's
// modes, and the primary screen behind it.
func TestTerminalReattachFullScreen(t *testing.T) {
	h := start(t)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 60*time.Second)
	defer cancel()
	id := h.terminal(t, h.ada, "/bin/sh", "-c", `printf 'behind\r\n'; printf '\033[?1049h\033[?2004h\033[?1000h\033[?1006h\033]2;rk-tui\007\033[3;10H\033[7m menu \033[0m'; read x; printf '\033[?1049lleft\r\n'; read y`)
	h.e.Eventually("the program draws", func() bool { return strings.Contains(h.screenText(t, h.ada, id), "menu") })
	h.restart()
	h.back(t)
	a := h.attach(t, ctx, h.ada, id, false)
	a.shows(t, "menu")
	s := a.screen()
	if !s.Alt || !s.Modes.BracketedPaste || s.Modes.Mouse != 1000 || !s.Modes.MouseSGR || s.Title != "rk-tui" || s.Lines[2].Runs[1].Style == nil || !s.Lines[2].Runs[1].Style.Reverse {
		t.Fatalf("the first paint: %+v", s)
	}
	if _, err := a.cc.Writer(ctx, 1).Write([]byte("\r")); err != nil {
		t.Fatal(err)
	}
	a.shows(t, "left")
	if s := a.screen(); s.Alt || !s.Contains("behind") {
		t.Fatalf("after leaving the alternate screen the viewer shows:\n%s", s.Text())
	}
	_ = a.cc.Cancel(status.Cancelled)
	h.must(t, "Sessions.close", id)
}

// A program that reports its status with OSC 7501 is shown as an agent:
// send types a message and waits for the turn it starts, and a template's
// instructions go in once its program is ready.
func TestTerminalAgents(t *testing.T) {
	bin := t.TempDir()
	// A stand-in for an agent: it reads a message, works on it a while,
	// then answers, reporting its state as it goes.
	agent := `#!/bin/sh
printf '\033]7501;state=idle:app=standin\007agent ready\r\n> '
while IFS= read -r line; do
  case "$line" in "") continue ;; esac
  printf '\033]7501;state=working:app=standin\007'
  i=0; while [ $i -lt 5 ]; do printf '\rworking %s' "$i"; sleep 0.02; i=$((i+1)); done
  printf '\033]7501;state=idle:app=standin\007\r\ndone: %s\r\n> ' "$line"
done
`
	if err := os.WriteFile(filepath.Join(bin, "standin"), []byte(agent), 0o755); err != nil {
		t.Fatal(err)
	}
	tmpls := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmpls, "reviewer.json"), []byte(`{"description": "Reviews", "command": ["standin"], "instructions": "review it"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpls, "broken.json"), []byte(`{"description": "Nothing to run"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	h := startWith(t, func(o *hostd.Options) { o.TemplateDir = tmpls })
	path := bin + ":/usr/bin:/bin"
	tl := h.must(t, "Terminals.templates", nil).([]any)
	if len(tl) != 2 || h.fields(t, "TerminalTemplate", tl[0])["error"] == nil || h.fields(t, "TerminalTemplate", tl[1])["command"] != "standin" {
		t.Fatalf("templates: %v", tl)
	}
	s := h.fields(t, "Session", h.must(t, "Terminals.run", h.t.MustStruct("TerminalRun", map[string]any{"template": "reviewer", "task": "the branch",
		"command": list(), "env": map[string]any{"PATH": path}, "labels": map[string]any{}, "keep": false})))
	id := s["id"]
	if s["template"] != "reviewer" || s["title"] != "reviewer" {
		t.Fatalf("a template's terminal: %v", s)
	}
	h.e.Eventually("the template's instructions and task went in", func() bool {
		return strings.Contains(h.screenText(t, h.ada, id), "done: review it")
	})
	h.e.Eventually("the agent is idle", func() bool {
		a := h.fields(t, "Session", h.must(t, "Sessions.get", id))["agent"]
		return a != nil && h.fields(t, "TerminalAgent", a)["state"] == "idle" && h.fields(t, "TerminalAgent", a)["app"] == "standin"
	})
	// The turn a template's instructions started ends once the program is quiet.
	h.must(t, "Terminals.wait", h.t.MustStruct("TerminalWait", map[string]any{"session": id, "timeoutMs": uint64(30000)}))
	turn := h.fields(t, "TerminalTurn", h.must(t, "Terminals.send", h.t.MustStruct("TerminalSend", map[string]any{"session": id, "text": "fix it",
		"force": false, "wait": true, "onlyIf": "idle", "timeoutMs": uint64(30000)})))
	w := h.fields(t, "TerminalWaited", turn["waited"])
	if turn["started"] != true || w["reason"] != "status" || w["status"] != "idle" || w["turn"].(uint64) <= turn["turn"].(uint64) {
		t.Fatalf("send and wait: %v %v", turn, w)
	}
	if !strings.Contains(h.screenText(t, h.ada, id), "done: fix it") {
		t.Fatal("the agent did not answer the message")
	}
	if _, err := h.call("Terminals.send", h.t.MustStruct("TerminalSend", map[string]any{"session": id, "text": "x", "force": false, "wait": false, "onlyIf": "working"})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("sending only to a working agent: %v", err)
	}
	in := h.fields(t, "TerminalInterrupted", h.must(t, "Terminals.interrupt", h.t.MustStruct("TerminalInterrupt", map[string]any{"session": id})))
	if in["key"] != "esc" {
		t.Fatalf("interrupting an agent: %v", in)
	}
	if _, err := h.call("Terminals.run", h.t.MustStruct("TerminalRun", map[string]any{"template": "broken", "command": list(), "env": map[string]any{},
		"labels": map[string]any{}, "keep": false})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("a broken template: %v", err)
	}
	h.must(t, "Sessions.close", id)
}

// The holder is a process of its own, which rookeryd starts from its
// program and finds again after it restarts; a holder of another build
// that holds no terminals is replaced.
func TestHolderProcess(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := startServing(t, nil, func(_ *host, o *hostd.Options) { o.Holder, o.Program = nil, self })
	id := h.terminal(t, h.ada, "/bin/sh")
	st := h.fields(t, "TerminalsStatus", h.must(t, "Terminals.status", nil))
	h.must(t, "Sessions.write", h.t.MustStruct("WriteRequest", map[string]any{"session": id, "data": []byte("echo $PPID > pid; echo in-$((6*7))\r")}))
	h.e.Eventually("the shell answers", func() bool { return strings.Contains(h.screenText(t, h.ada, id), "in-42") })
	b, err := os.ReadFile(filepath.Join(h.root, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	if _, err := fmt.Sscan(string(b), &pid); err != nil || pid == os.Getpid() {
		t.Fatalf("the holder's pid %q: %v", b, err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(pid, syscall.SIGTERM)
		for i := 0; i < 200 && syscall.Kill(pid, 0) == nil; i++ {
			time.Sleep(10 * time.Millisecond)
		}
	})
	if st["path"] != self || st["version"] != "test" {
		t.Fatalf("status: %v", st)
	}
	h.restart()
	h.back(t)
	if !strings.Contains(h.screenText(t, h.ada, id), "in-42") {
		t.Fatal("the terminal did not outlive rookeryd")
	}
	h.must(t, "Sessions.close", id)
}

// A holder of another build quits once it holds no terminals, and one of
// rookeryd's build takes its place; one that holds terminals stays.
func TestStaleHolderIsReplaced(t *testing.T) {
	var builds []string
	h := startServing(t, nil, func(hh *host, o *hostd.Options) {
		serve := testenv.Holders(t)
		o.Holder = func(role, dir, build string) error {
			if len(builds) == 0 {
				build = "an-older-build"
			}
			builds = append(builds, build)
			return serve(role, dir, build)
		}
	})
	id := h.terminal(t, h.ada, "/bin/sh")
	h.restart()
	h.back(t)
	// It holds a terminal: it stays.
	other := h.terminal(t, h.ada, "/bin/sh")
	if len(builds) != 1 {
		t.Fatalf("holders started: %v", builds)
	}
	h.must(t, "Sessions.close", id)
	h.must(t, "Sessions.close", other)
	h.restart()
	h.back(t)
	last := h.terminal(t, h.ada, "/bin/sh")
	if len(builds) != 2 || builds[1] == "an-older-build" {
		t.Fatalf("holders started: %v", builds)
	}
	h.must(t, "Sessions.close", last)
}

// watchOnly sends the snapshot and the changes of the sessions it names and
// of no other, and refuses to watch none.
func TestWatchOnly(t *testing.T) {
	h := start(t)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 60*time.Second)
	defer cancel()
	a, b, c := h.terminal(t, h.ada, "/bin/sh"), h.terminal(t, h.ada, "/bin/sh"), h.terminal(t, h.ada, "/bin/sh")

	empty := h.t.MustStruct("WatchSessions", map[string]any{"sessions": []any{}})
	if _, err := h.call("Sessions.watchOnly", empty); session.Code(err) != status.InvalidArgument {
		t.Fatalf("watching none: %v", err)
	}

	wc, err := h.ada.Open(ctx, h.name, "Sessions.watchOnly", h.t.MustStruct("WatchSessions", map[string]any{"sessions": []any{a, value.UUID{1}}}), nil)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan map[string]any, 16)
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
	snap := <-events
	rows := sval.List(snap, "sessions")
	if h.t.EnumName(snap["kind"]) != "snapshot" || len(rows) != 1 || h.fields(t, "Session", rows[0])["id"] != a {
		t.Fatalf("the snapshot holds the named session that exists: %v", snap)
	}

	// Changes of the others, and the end of one, are not heard.
	label := func(id any, v string) {
		h.must(t, "Terminals.label", h.t.MustStruct("TerminalLabels", map[string]any{"session": id, "labels": map[string]any{"step": v}}))
	}
	label(c, "1")
	h.must(t, "Sessions.close", b)
	label(a, "2")
	ev, ok := <-events
	if !ok {
		t.Fatal("the watch ended")
	}
	got := sval.List(ev, "sessions")
	if h.t.EnumName(ev["kind"]) != "changed" || len(got) != 1 || h.fields(t, "Session", got[0])["id"] != a {
		t.Fatalf("the first change heard is the named session's: %v", ev)
	}
	h.must(t, "Sessions.close", a)
	// It finishes, then goes: whatever comes before is about it alone.
	for {
		ev, ok := <-events
		if !ok {
			t.Fatal("the watch ended before the named session's end")
		}
		if h.t.EnumName(ev["kind"]) == "removed" {
			if ev["removed"] != a {
				t.Fatalf("a removal of another session: %v", ev)
			}
			return
		}
		if got := sval.List(ev, "sessions"); len(got) != 1 || h.fields(t, "Session", got[0])["id"] != a {
			t.Fatalf("a change of another session: %v", ev)
		}
	}
}

// agentOf reads the program status of a terminal's session, or nil.
func (h *host) agentOf(t *testing.T, id any) map[string]any {
	t.Helper()
	a := h.fields(t, "Session", h.must(t, "Sessions.get", id))["agent"]
	if a == nil {
		return nil
	}
	return h.fields(t, "TerminalAgent", a)
}

// A program that reports its status shows it as the session's agent,
// from its output and from the status socket, which wins; a blocked one
// is not typed into without force; the stop key follows the status.
func TestTerminalProgramStatus(t *testing.T) {
	h := start(t)
	ctx, cancel := context.WithTimeout(h.e.Ctx, 60*time.Second)
	defer cancel()
	s := h.open(t, h.ada, "Sessions.open", h.t.MustStruct("OpenSession", map[string]any{
		"kind": h.t.Enum("SessionKind.terminal"), "env": map[string]any{"PS1": "$ "}, "title": "Reporter",
		"command": list("/bin/sh", "-c", `echo "sock=$ROOKERY_STATUS_SOCKET session=$ROOKERY_SESSION"; read y; printf '\033]7501;state=blocked:kind=question:app=demo:msg=SGVsbG8=\033\\'; read x; read z`),
		"size":    h.t.MustStruct("TermSize", map[string]any{"rows": uint64(24), "cols": uint64(400)})}))
	id := s["id"]
	if s["agent"] != nil {
		t.Fatalf("a program that reports nothing has no agent: %v", s["agent"])
	}
	// What a program that reports nothing is told, apart from the old logic.
	if _, err := h.call("Terminals.interrupt", h.t.MustStruct("TerminalInterrupt", map[string]any{"session": id, "key": "enter"})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a key that is not esc or ctrl+c: %v", err)
	}

	wc, err := h.ada.Open(ctx, h.name, "Sessions.watchOnly", h.t.MustStruct("WatchSessions", map[string]any{"sessions": []any{id}}), nil)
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
	// heard waits for a status change whose session's agent is as asked.
	heard := func(state, source string) {
		t.Helper()
		for {
			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatal("the watch ended")
				}
				rows := sval.List(ev, "sessions")
				if ev["change"] != "status" || len(rows) != 1 {
					continue
				}
				if a := h.fields(t, "Session", rows[0])["agent"]; a != nil {
					if f := h.fields(t, "TerminalAgent", a); f["state"] == state && f["source"] == source {
						return
					}
				}
			case <-ctx.Done():
				t.Fatalf("no status change to %s from %s was heard", state, source)
			}
		}
	}

	var sock string
	h.e.Eventually("the program's environment", func() bool {
		for _, line := range strings.Split(h.screenText(t, h.ada, id), "\n") {
			if p, ok := strings.CutPrefix(strings.TrimSpace(line), "sock="); ok {
				path, sess, _ := strings.Cut(p, " session=")
				if sess != uuidText(id) {
					t.Fatalf("ROOKERY_SESSION is %q, the session is %s", sess, uuidText(id))
				}
				sock = path
				return true
			}
		}
		return false
	})
	h.must(t, "Sessions.write", h.t.MustStruct("WriteRequest", map[string]any{"session": id, "data": []byte("\r")}))

	heard("blocked", "terminal")
	a := h.agentOf(t, id)
	if a["blockedOn"] != "question" || a["app"] != "demo" || a["message"] != "Hello" || a["title"] != "Reporter" || a["since"] == nil {
		t.Fatalf("the agent: %v", a)
	}

	// Blocked: send refuses, unless forced.
	send := func(force bool) error {
		_, err := h.call("Terminals.send", h.t.MustStruct("TerminalSend", map[string]any{"session": id, "text": "yes", "force": force, "wait": false}))
		return err
	}
	if err := send(false); session.Code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "waits on a person (question)") {
		t.Fatalf("sending to a blocked program: %v", err)
	}

	// A report through the socket shows over the program's own.
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}, Timeout: 15 * time.Second}
	post := func(body string) int {
		t.Helper()
		resp, err := hc.Post("http://localhost/v1/terminals/"+uuidText(id)+"/status", "text/plain", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := post("state=working:app=hook"); code != http.StatusNoContent {
		t.Fatalf("post: %d", code)
	}
	heard("working", "report")
	if a := h.agentOf(t, id); a["app"] != "hook" || a["blockedOn"] != nil {
		t.Fatalf("the agent: %v", a)
	}
	if code := post("state=blocked:kind=permission"); code != http.StatusNoContent {
		t.Fatalf("post: %d", code)
	}
	heard("blocked", "report")
	if err := send(false); session.Code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "(permission)") {
		t.Fatalf("sending to a program blocked by a report: %v", err)
	}
	if code := post("state=clear"); code != http.StatusNoContent {
		t.Fatalf("clear: %d", code)
	}
	heard("blocked", "terminal")

	// Forced, it types.
	if err := send(true); err != nil {
		t.Fatalf("a forced send: %v", err)
	}

	// A program that reports its status is stopped with esc, unless the
	// caller names the key.
	in := h.fields(t, "TerminalInterrupted", h.must(t, "Terminals.interrupt", h.t.MustStruct("TerminalInterrupt", map[string]any{"session": id, "timeoutMs": uint64(2000)})))
	if in["key"] != "esc" {
		t.Fatalf("interrupting a program that reports its status: %v", in)
	}
	in = h.fields(t, "TerminalInterrupted", h.must(t, "Terminals.interrupt", h.t.MustStruct("TerminalInterrupt", map[string]any{"session": id, "key": "ctrl+c"})))
	// The program may be seen idle before it has exited: either says ctrl+c stopped it.
	if in["key"] != "ctrl+c" || (in["outcome"] != "exited" && in["outcome"] != "stopped") {
		t.Fatalf("interrupting with ctrl+c: %v", in)
	}
	h.e.Eventually("the status ends with the program", func() bool { return h.agentOf(t, id) == nil })

	// Another program is stopped with ctrl+c unless told otherwise.
	plain := h.terminal(t, h.ada, "/bin/sh")
	if in := h.fields(t, "TerminalInterrupted", h.must(t, "Terminals.interrupt", h.t.MustStruct("TerminalInterrupt", map[string]any{"session": plain, "timeoutMs": uint64(300)}))); in["key"] != "ctrl+c" {
		t.Fatalf("interrupting a plain shell: %v", in)
	}
}

func uuidText(id any) string {
	u := id.(value.UUID)
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}
