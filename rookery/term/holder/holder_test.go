//go:build linux

package holder_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/term"
	"github.com/aiviarium/rookery/rookery/term/holder"
)

// start serves a holder in the test's process, in a short folder of its
// own (a socket's path is short).
func start(t *testing.T) (*holder.Client, string) {
	t.Helper()
	return startWith(t, holder.Options{})
}

func startWith(t *testing.T, o holder.Options) (*holder.Client, string) {
	t.Helper()
	t.Parallel()
	dir, err := os.MkdirTemp("", "rk-holder-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	o.Dir, o.Version, o.Build = dir, "test", "b1"
	s, err := holder.Listen(o)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = s.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("the holder did not stop")
		}
	})
	return &holder.Client{Socket: filepath.Join(dir, holder.SocketName)}, dir
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c
}

func do(t *testing.T, c *holder.Client, req *holder.Request) *holder.Response {
	t.Helper()
	r, err := c.Do(ctx(t), req)
	if err != nil {
		t.Fatalf("%s: %v", req.Op, err)
	}
	return r
}

var env = []string{"PATH=/usr/bin:/bin", "TERM=xterm-256color", "HOME=/tmp", "PS1=$ "}

func run(t *testing.T, c *holder.Client, argv ...string) string {
	t.Helper()
	r := do(t, c, &holder.Request{Op: "run", Run: &holder.RunSpec{Argv: argv, Env: env, Dir: "/", Cols: 80, Rows: 24}})
	return r.Info.ID
}

// eventually polls until ok, failing after a deadline.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 60 s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func screen(t *testing.T, c *holder.Client, id string) *term.Screen {
	t.Helper()
	return do(t, c, &holder.Request{Op: "screen", ID: id}).Screen
}

func shows(t *testing.T, c *holder.Client, id, text string) {
	t.Helper()
	eventually(t, "the screen shows "+text, func() bool { return screen(t, c, id).Contains(text) })
}

// read feeds an attachment's output to e until until holds; it answers
// false when the attachment ended first.
func read(t *testing.T, a *holder.Attachment, e *term.Emulator, until func(*term.Emulator) bool) bool {
	t.Helper()
	got := make(chan bool, 1)
	go func() {
		for {
			kind, p, err := a.Next()
			if err != nil || kind == holder.FrameEnd {
				got <- false
				return
			}
			e.Write(p)
			if until(e) {
				got <- true
				return
			}
		}
	}()
	select {
	case ok := <-got:
		return ok
	case <-time.After(15 * time.Second):
		t.Fatal("the attachment did not show what was expected within 15 s")
	}
	return false
}

func emulator(t *testing.T, cols, rows int) *term.Emulator {
	e := term.NewEmulator(cols, rows, nil)
	t.Cleanup(e.Close)
	return e
}

func TestRunWriteScreenOutput(t *testing.T) {
	c, _ := start(t)
	h := do(t, c, &holder.Request{Op: "hello"}).Hello
	if h.Protocol != holder.Protocol || h.Build != "b1" || h.Terminals != 0 {
		t.Fatalf("hello: %+v", h)
	}
	id := run(t, c, "/bin/sh")
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("echo rk-$((40+2))\r")})
	shows(t, c, id, "rk-42")
	o := do(t, c, &holder.Request{Op: "output", ID: id})
	if !bytes.Contains(o.Data, []byte("rk-42")) || o.From != 0 || o.Next != uint64(len(o.Data)) {
		t.Fatalf("output: %q %d %d", o.Data, o.From, o.Next)
	}
	tail := do(t, c, &holder.Request{Op: "output", ID: id, Tail: 1})
	if tail.Next != o.Next || len(tail.Data) >= len(o.Data) {
		t.Fatalf("the last line: %q", tail.Data)
	}
	info := do(t, c, &holder.Request{Op: "get", ID: id}).Info
	if !info.Running() || info.Foreground == nil || info.Foreground.Name != "sh" || info.LastInput.IsZero() {
		t.Fatalf("info: %+v", info)
	}
	// A program that does not start ends its terminal, saying why.
	bad := run(t, c, "no-such-program-rk")
	eventually(t, "the bad terminal ends", func() bool { return !do(t, c, &holder.Request{Op: "get", ID: bad}).Info.Running() })
	if i := do(t, c, &holder.Request{Op: "get", ID: bad}).Info; *i.ExitCode != 127 || !screen(t, c, bad).Contains("could not start") {
		t.Fatalf("a program that does not start: %+v", i)
	}
	if _, err := c.Do(ctx(t), &holder.Request{Op: "write", ID: bad, Data: []byte("x")}); !errors.Is(err, holder.ErrPrecondition) {
		t.Fatalf("typing into an ended terminal: %v", err)
	}
	if _, err := c.Do(ctx(t), &holder.Request{Op: "get", ID: "nope"}); !errors.Is(err, holder.ErrNotFound) {
		t.Fatalf("an unknown terminal: %v", err)
	}
}

// A viewer that joins a full-screen program gets its screen drawn: the
// alternate screen with the program's modes, and the primary screen the
// program left behind it, which shows once the program leaves.
func TestAttachDrawsTheScreen(t *testing.T) {
	c, _ := start(t)
	id := run(t, c, "/bin/sh", "-c", `printf 'before\r\n'; printf '\033[?1049h\033[?2004h\033[?1h\033[>1u\033]2;rk-title\007\033[2;5H\033[1;31mbusy\033[0m'; read x; printf '\033[?1049l'; read y`)
	shows(t, c, id, "busy")
	want := screen(t, c, id)
	a, err := c.Attach(ctx(t), &holder.Request{ID: id, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.Offset != want.Offset {
		t.Fatalf("the stream starts at %d, the screen shows %d", a.Offset, want.Offset)
	}
	e := emulator(t, 80, 24)
	read(t, a, e, func(e *term.Emulator) bool { return e.Screen(0).Contains("busy") && e.Title() == "rk-title" })
	got := e.Screen(0)
	got.Offset = want.Offset
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the viewer shows\n%+v\nthe terminal\n%+v", got, want)
	}
	if !got.Alt || !got.Modes.BracketedPaste || !got.Modes.AppCursor || got.Modes.Kitty != 1 {
		t.Fatalf("modes: %+v", got)
	}
	// The program leaves the alternate screen: the viewer shows what was
	// there before.
	if err := a.Send(holder.FrameInput, []byte("\r")); err != nil {
		t.Fatal(err)
	}
	if !read(t, a, e, func(e *term.Emulator) bool { return !e.Screen(0).Alt }) || !e.Screen(0).Contains("before") {
		t.Fatalf("after the program left the alternate screen the viewer shows\n%s", e.Screen(0).Text())
	}
}

// Two viewers see the same output; one that only watches cannot type or
// resize. A resize from the other reaches the program.
func TestViewers(t *testing.T) {
	c, _ := start(t)
	id := run(t, c, "/bin/sh")
	shows(t, c, id, "$")
	writer, err := c.Attach(ctx(t), &holder.Request{ID: id, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	watcher, err := c.Attach(ctx(t), &holder.Request{ID: id, Observe: true, Cols: 30, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	if i := do(t, c, &holder.Request{Op: "get", ID: id}).Info; i.Viewers != 2 || i.Cols != 80 {
		t.Fatalf("an observer resized the terminal: %+v", i)
	}
	_ = watcher.Send(holder.FrameInput, []byte("echo from-the-watcher\r"))
	size := binary.LittleEndian.AppendUint16(binary.LittleEndian.AppendUint16(nil, 101), 33)
	if err := writer.Send(holder.FrameResize, size); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the resize", func() bool { return do(t, c, &holder.Request{Op: "get", ID: id}).Info.Cols == 101 })
	if err := writer.Send(holder.FrameInput, []byte("stty size\r")); err != nil {
		t.Fatal(err)
	}
	for _, a := range []*holder.Attachment{writer, watcher} {
		if !read(t, a, emulator(t, 101, 33), func(e *term.Emulator) bool { return e.Screen(0).Contains("33 101") }) {
			t.Fatal("a viewer did not see the output")
		}
	}
	if screen(t, c, id).Contains("from-the-watcher") {
		t.Fatal("the observer typed")
	}
}

// A viewer that does not read while a program floods its terminal costs
// the holder a bounded queue; when it reads again it gets the screen
// drawn afresh, not everything it missed.
func TestSlowViewerGetsARepaint(t *testing.T) {
	c, _ := startWith(t, holder.Options{ViewerQueue: 64 << 10})
	id := run(t, c, "/bin/sh", "-c", `yes "a line of the flood" | head -n 50000; echo flood-done; read x`)
	a, err := c.Attach(ctx(t), &holder.Request{ID: id, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	// The viewer reads nothing until the flood is over.
	shows(t, c, id, "flood-done")
	var all bytes.Buffer
	e := term.NewEmulator(80, 24, nil)
	defer e.Close()
	deadline := time.Now().Add(15 * time.Second)
	for !e.Screen(0).Contains("flood-done") {
		if time.Now().After(deadline) {
			t.Fatal("the viewer never saw the end of the flood")
		}
		kind, p, err := a.Next()
		if err != nil || kind != holder.FrameOutput {
			t.Fatalf("frame %d: %v", kind, err)
		}
		all.Write(p)
		e.Write(p)
	}
	total := do(t, c, &holder.Request{Op: "get", ID: id}).Info.Output
	if uint64(all.Len()) >= total || !bytes.Contains(all.Bytes(), []byte("\x1bc")) {
		t.Fatalf("the viewer got %d of %d bytes and no repaint", all.Len(), total)
	}
}

// Without a viewer that types, the holder's emulator answers the
// program's queries, so a program that asks where the cursor is goes on.
func TestQueriesAnsweredWithoutViewers(t *testing.T) {
	c, _ := start(t)
	id := run(t, c, "/bin/sh", "-c", `stty raw -echo; printf 'abc\033[6n'; r=$(dd bs=1 count=6 2>/dev/null | od -An -c | tr -d ' \n'); stty sane; printf '\r\nreply %s\r\n' "$r"; read x`)
	shows(t, c, id, `reply 033[1;4R`)
}

// A kept terminal starts the shell when its program ends; kill ends it
// for good, and remove forgets it.
func TestKeepKillRemove(t *testing.T) {
	c, dir := start(t)
	r := do(t, c, &holder.Request{Op: "run", Run: &holder.RunSpec{Argv: []string{"/bin/sh", "-c", "echo first; exit 3"}, Env: env, Dir: "/",
		Shell: []string{"/bin/sh"}, Keep: true, Labels: map[string]string{"team": "blue"}}})
	id := r.Info.ID
	if r.Info.Labels["team"] != "blue" || !r.Info.Keep {
		t.Fatalf("run: %+v", r.Info)
	}
	shows(t, c, id, "first")
	// The program may have ended, and the shell started, before the reply to
	// run was made, so the reply's PID can be the shell's already: the prompt,
	// which only the interactive shell draws, says that it replaced the program.
	shows(t, c, id, "$")
	eventually(t, "the shell runs in the terminal", func() bool {
		i := do(t, c, &holder.Request{Op: "get", ID: id}).Info
		return i.Running() && i.Foreground != nil && i.Foreground.Name == "sh"
	})
	// Type only once the shell shows its prompt (above): until then it may
	// still be setting up the terminal, and what is typed can be lost, as for
	// a person.
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("echo kept-$((1+1))\r")})
	shows(t, c, id, "kept-2")
	l := do(t, c, &holder.Request{Op: "label", ID: id, Labels: map[string]string{"team": "", "job": "x"}}).Info
	if _, ok := l.Labels["team"]; ok || l.Labels["job"] != "x" {
		t.Fatalf("labels: %v", l.Labels)
	}
	p := do(t, c, &holder.Request{Op: "put", ID: id, Name: "note.txt", Data: []byte("beside")}).Path
	if b, err := os.ReadFile(p); err != nil || string(b) != "beside" || !strings.HasPrefix(p, dir) {
		t.Fatalf("put: %s %q %v", p, b, err)
	}
	if _, err := c.Do(ctx(t), &holder.Request{Op: "put", ID: id, Name: "../x", Data: []byte("x")}); !errors.Is(err, holder.ErrInvalid) {
		t.Fatalf("a name with folders: %v", err)
	}
	k := do(t, c, &holder.Request{Op: "kill", ID: id}).Info
	if k.Running() || k.Keep || k.Signal == nil {
		t.Fatalf("killed: %+v", k)
	}
	if !screen(t, c, id).Contains("kept-2") {
		t.Fatal("a killed terminal keeps its screen")
	}
	do(t, c, &holder.Request{Op: "remove", ID: id})
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("the file beside a removed terminal: %v", err)
	}
	if _, err := c.Do(ctx(t), &holder.Request{Op: "get", ID: id}); !errors.Is(err, holder.ErrNotFound) {
		t.Fatalf("a removed terminal: %v", err)
	}
}

// The events tell of terminals made, changed, writing, ended and removed.
func TestEvents(t *testing.T) {
	c, _ := start(t)
	ev, err := c.Events(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer ev.Close()
	got := make(chan holder.Event, 256)
	go func() {
		for {
			e, err := ev.Next()
			if err != nil {
				close(got)
				return
			}
			got <- e
		}
	}()
	id := run(t, c, "/bin/sh", "-c", `printf '\033]2;named\007hello\r\n'; read x`)
	want := map[string]bool{"created": false, "output": false, "changed:title": false, "changed:finished": false, "removed": false}
	seen := func(e holder.Event) {
		k := e.Kind
		if e.Change != "" {
			k += ":" + e.Change
		}
		if e.ID == id {
			want[k] = true
		}
	}
	waitFor := func(keys ...string) {
		t.Helper()
		deadline := time.After(15 * time.Second)
		for {
			all := true
			for _, k := range keys {
				all = all && want[k]
			}
			if all {
				return
			}
			select {
			case e, ok := <-got:
				if !ok {
					t.Fatal("the events ended")
				}
				seen(e)
			case <-deadline:
				t.Fatalf("events: %v", want)
			}
		}
	}
	waitFor("created", "output", "changed:title")
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("\r")})
	waitFor("changed:finished")
	do(t, c, &holder.Request{Op: "remove", ID: id})
	waitFor("removed")
}

// A program that leaves something running on its terminal does not keep
// the terminal from closing: once its output has drained, the terminal
// closes, the viewer hears the end, and remove does not wait on it.
func TestBackgroundProgramsDoNotHoldATerminal(t *testing.T) {
	c, _ := start(t)
	// The program it leaves ignores the hangup closing the terminal sends,
	// and would hold the terminal for 12 seconds.
	started := time.Now()
	id := run(t, c, "/bin/sh", "-c", "trap '' HUP; sleep 12 & echo left-behind")
	a, err := c.Attach(ctx(t), &holder.Request{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if read(t, a, emulator(t, 80, 24), func(*term.Emulator) bool { return false }) {
		t.Fatal("the viewer saw no end")
	}
	if took := time.Since(started); took > 8*time.Second {
		t.Fatalf("the terminal closed after %s, when what was left behind ended", took)
	}
	if i := do(t, c, &holder.Request{Op: "get", ID: id}).Info; i.Running() {
		t.Fatalf("still running: %+v", i)
	}
	do(t, c, &holder.Request{Op: "remove", ID: id})
}

// A client that attaches again from the offset it was given gets what
// came after it, and the offset it gets with it is the end of what it
// was sent, not the start.
func TestReattachFromOffset(t *testing.T) {
	c, _ := start(t)
	id := run(t, c, "/bin/sh", "-c", "echo one; read x; echo two; read y")
	shows(t, c, id, "one")
	zero := uint64(0)
	a, err := c.Attach(ctx(t), &holder.Request{ID: id, From: &zero, Observe: true})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	end := do(t, c, &holder.Request{Op: "get", ID: id}).Info.Output
	if a.Offset < end || a.Offset == 0 {
		t.Fatalf("the replay from 0 ends at %d, the output is %d long", a.Offset, end)
	}
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("\r")})
	shows(t, c, id, "two")
	from := a.Offset
	b, err := c.Attach(ctx(t), &holder.Request{ID: id, From: &from, Observe: true})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	e := emulator(t, 80, 24)
	if !read(t, b, e, func(e *term.Emulator) bool { return e.Screen(0).Contains("two") }) {
		t.Fatal("the second attach ended")
	}
	if e.Screen(0).Contains("one") {
		t.Fatalf("the second attach replays what the first sent:\n%s", e.Screen(0).Text())
	}
}

// What runs in the foreground under job control, in a group of its own,
// does not outlive the terminal's removal when it ignores the hangup.
func TestRemoveEndsAForegroundJobThatIgnoresHangup(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash for job control")
	}
	c, _ := startWith(t, holder.Options{KillWait: 200 * time.Millisecond})
	id := run(t, c, bash, "--norc", "--noprofile", "-i")
	shows(t, c, id, "$")
	do(t, c, &holder.Request{Op: "write", ID: id, Data: []byte("bash -c 'trap \"\" HUP TERM; echo job-pid=$$; exec sleep 300'\r")})
	var pid int
	eventually(t, "the job says its pid", func() bool {
		m := regexp.MustCompile(`job-pid=(\d+)`).FindStringSubmatch(screen(t, c, id).Text())
		if m == nil {
			return false
		}
		pid, _ = strconv.Atoi(m[1])
		return true
	})
	eventually(t, "the job is in the foreground", func() bool {
		i := do(t, c, &holder.Request{Op: "get", ID: id}).Info
		return i.Foreground != nil && i.Foreground.PID == pid && i.PID != pid
	})
	do(t, c, &holder.Request{Op: "remove", ID: id})
	// Removal waits for the groups to be empty, so the job is gone now.
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("the job %d survived the removal: %v", pid, err)
	}
}

// serveOwn serves a holder whose stop the test watches itself.
func serveOwn(t *testing.T, o holder.Options) (*holder.Client, context.CancelFunc, <-chan struct{}) {
	t.Helper()
	t.Parallel()
	dir, err := os.MkdirTemp("", "rk-holder-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	o.Dir, o.Version, o.Build = dir, "test", "b1"
	s, err := holder.Listen(o)
	if err != nil {
		t.Fatal(err)
	}
	cx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan struct{})
	go func() { defer close(done); _ = s.Serve(cx) }()
	return &holder.Client{Socket: filepath.Join(dir, holder.SocketName)}, cancel, done
}

// A viewer that stops reading cannot keep the holder from stopping.
func TestShutdownWithAViewerThatDoesNotRead(t *testing.T) {
	c, stop, done := serveOwn(t, holder.Options{ViewerQueue: 16 << 10})
	id := run(t, c, "/bin/sh", "-c", "yes")
	a, err := c.Attach(ctx(t), &holder.Request{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	// The output grows past what the socket and the viewer's queue take.
	eventually(t, "the output outgrows the viewer's queue", func() bool {
		return do(t, c, &holder.Request{Op: "get", ID: id}).Info.Output > 1<<20
	})
	stop()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the holder did not stop within 15 s with a viewer that does not read")
	}
}

// A viewer that stops reading is dropped once a write to it times out.
func TestViewerThatDoesNotReadIsDropped(t *testing.T) {
	c, _, _ := serveOwn(t, holder.Options{WriteTimeout: 300 * time.Millisecond})
	id := run(t, c, "/bin/sh", "-c", "yes")
	a, err := c.Attach(ctx(t), &holder.Request{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	eventually(t, "the viewer is dropped", func() bool {
		return do(t, c, &holder.Request{Op: "get", ID: id}).Info.Viewers == 0
	})
}
