//go:build linux

package holder

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/aiviarium/rookery/rookery/term"
)

const (
	minSize = 2
	maxSize = 1000
	// drainAfterExit is how long output may still come once the program
	// ended, from what it left running, before the terminal closes.
	drainAfterExit = 2 * time.Second
)

// terminal is a PTY, the program on it and its emulator.
type terminal struct {
	s       *Server
	id      string
	spec    RunSpec
	created time.Time

	mu       sync.Mutex
	labels   map[string]string
	keep     bool
	killing  bool
	finished *time.Time
	exitCode *int
	signum   *int
	cmd      *exec.Cmd
	// progDone is closed once the program that runs now has ended and
	// the terminal has either finished or started the shell it keeps. It
	// exists from the start, so the reader always has one to wait on.
	progDone   chan struct{}
	ptmx       *os.File
	ttyName    string
	cols, rows int
	emu        *term.Emulator
	ring       *term.Ring
	title      string
	viewers    map[*viewer]struct{}
	lastOutput time.Time
	lastInput  time.Time
	// recs are the program's reports, by source, and status what shows
	// of them (status.go).
	recs   [2]*statusRec
	status *Status

	// writers counts the attached viewers that type, whose emulators
	// answer the program's queries; with none the holder's does.
	writers atomic.Int32
	replies chan []byte
	// outputDone is closed once no more output can come.
	outputDone chan struct{}
	closeOnce  sync.Once
}

func newTerminal(s *Server, id string, spec RunSpec) *terminal {
	t := &terminal{s: s, id: id, spec: spec, created: time.Now(), labels: map[string]string{}, keep: spec.Keep,
		cols: clamp(spec.Cols, 80), rows: clamp(spec.Rows, 24), ring: term.NewRing(RingBytes), viewers: map[*viewer]struct{}{},
		replies: make(chan []byte, 64), outputDone: make(chan struct{}), progDone: make(chan struct{})}
	maps.Copy(t.labels, spec.Labels)
	t.emu = term.NewEmulator(t.cols, t.rows, func(p []byte) {
		if t.writers.Load() == 0 {
			select {
			case t.replies <- p:
			default:
			}
		}
	})
	t.emu.HandleOSC(term.ProgramStatusOSC, t.statusOSC)
	return t
}

func clamp(v, def int) int {
	if v <= 0 {
		return def
	}
	return min(max(v, minSize), maxSize)
}

// start opens the PTY and starts the program; a program that does not
// start ends the terminal at once, with why on its screen.
func (t *terminal) start() {
	ptmx, tty, err := openPTY()
	if err != nil {
		t.output([]byte(fmt.Sprintf("rookery: no terminal: %v\r\n", err)))
		t.finish(127, nil)
		close(t.outputDone)
		return
	}
	_ = setSize(ptmx, t.cols, t.rows)
	t.mu.Lock()
	t.ptmx, t.ttyName = ptmx, tty.Name()
	t.mu.Unlock()
	go t.read()
	go t.answer()
	t.mu.Lock()
	done := t.progDone
	err = t.spawnLocked(tty, t.spec.Argv, done)
	t.mu.Unlock()
	_ = tty.Close()
	if err != nil {
		t.output([]byte(fmt.Sprintf("rookery: could not start %s: %v\r\n", t.spec.Argv[0], err)))
		t.finish(127, nil)
		close(done)
		t.closePTY()
	}
}

// spawnLocked starts a program on the terminal's PTY and a goroutine that
// waits for it and closes done once it has ended.
func (t *terminal) spawnLocked(tty *os.File, argv []string, done chan struct{}) error {
	path, err := lookPath(argv[0], t.spec.Env)
	if err != nil {
		return err
	}
	cmd := &exec.Cmd{Path: path, Args: argv, Env: t.programEnv(), Dir: t.spec.Dir, Stdin: tty, Stdout: tty, Stderr: tty,
		SysProcAttr: &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}}
	if err := cmd.Start(); err != nil {
		return err
	}
	t.cmd, t.progDone = cmd, done
	go t.wait(cmd, done)
	return nil
}

// lookPath finds a program on the PATH of the environment it runs with,
// which is the account's, not the holder's.
func lookPath(name string, env []string) (string, error) {
	if strings.Contains(name, "/") {
		return name, nil
	}
	path := "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s is not on the PATH (%s)", name, path)
}

// wait follows a program to its end. A kept terminal starts the
// account's shell in its place; else the terminal finishes and, once its
// output has drained, closes.
func (t *terminal) wait(cmd *exec.Cmd, done chan struct{}) {
	err := cmd.Wait()
	code, sig := 0, (*int)(nil)
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			n := int(ws.Signal())
			sig, code = &n, 128+n
		} else {
			code = ee.ExitCode()
		}
	} else if err != nil {
		code = 127
	}
	// Its status ends with it, before what follows is told.
	t.clearStatus()
	t.mu.Lock()
	if t.keep && !t.killing && len(t.spec.Shell) > 0 {
		tty, err := os.OpenFile(t.ttyName, os.O_RDWR|syscall.O_NOCTTY, 0)
		if err == nil {
			err = t.spawnLocked(tty, t.spec.Shell, make(chan struct{}))
			_ = tty.Close()
		}
		t.mu.Unlock()
		close(done)
		if err == nil {
			t.s.publish(Event{Kind: "changed", Change: "restarted", ID: t.id, Info: t.info()})
			return
		}
		t.output([]byte(fmt.Sprintf("rookery: could not start the shell: %v\r\n", err)))
		t.mu.Lock()
	}
	t.mu.Unlock()
	t.finish(code, sig)
	close(done)
	select {
	case <-t.outputDone:
	case <-time.After(drainAfterExit):
	}
	t.closePTY()
}

func (t *terminal) finish(code int, sig *int) {
	now := time.Now()
	t.mu.Lock()
	t.finished, t.exitCode, t.signum, t.cmd = &now, &code, sig, nil
	t.recs = [2]*statusRec{}
	cleared := t.settleLocked()
	t.mu.Unlock()
	if cleared {
		t.publishStatus()
	}
	t.s.publish(Event{Kind: "changed", Change: "finished", ID: t.id, Info: t.info()})
}

// closePTY closes the master, which hangs up what still holds the
// terminal and ends the reader.
func (t *terminal) closePTY() {
	t.mu.Lock()
	p := t.ptmx
	t.mu.Unlock()
	if p != nil {
		_ = p.Close()
	}
}

// close lets go of the terminal once its program has ended.
func (t *terminal) close() {
	t.closeOnce.Do(func() {
		t.closePTY()
		<-t.outputDone
		t.emu.Close()
	})
}

// read passes the program's output on until the terminal closes. With no
// program on the terminal reading fails with EIO; a kept terminal goes on
// once its shell has started.
func (t *terminal) read() {
	defer close(t.outputDone)
	buf := make([]byte, 32<<10)
	for {
		// The program that may end while this read waits: its end, not
		// that of a shell started after it, says whether to read on.
		t.mu.Lock()
		done := t.progDone
		t.mu.Unlock()
		n, err := t.ptmx.Read(buf)
		if n > 0 {
			t.output(buf[:n])
		}
		if err == nil {
			continue
		}
		if !errors.Is(err, syscall.EIO) {
			return
		}
		<-done
		t.mu.Lock()
		finished := t.finished != nil
		t.mu.Unlock()
		if finished {
			return
		}
	}
}

// answer writes the emulator's replies to the program while no viewer
// that types is attached to answer for itself.
func (t *terminal) answer() {
	for {
		select {
		case p := <-t.replies:
			t.mu.Lock()
			ptmx := t.ptmx
			t.mu.Unlock()
			_, _ = ptmx.Write(p)
		case <-t.outputDone:
			return
		}
	}
}

// output takes what the program wrote.
func (t *terminal) output(b []byte) {
	t.mu.Lock()
	t.emu.Write(b)
	t.ring.Write(b)
	t.lastOutput = time.Now()
	for v := range t.viewers {
		v.push(b)
	}
	title := t.emu.Title()
	changed := title != t.title
	t.title = title
	statusChanged := t.settleLocked()
	t.mu.Unlock()
	t.s.wrote(t.id)
	if changed {
		t.s.publish(Event{Kind: "changed", Change: "title", ID: t.id, Info: t.info()})
	}
	if statusChanged {
		t.publishStatus()
	}
}

func (t *terminal) total() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ring.Total()
}

// input types into the terminal; typed is false for an emulator's
// replies, which are not someone typing.
func (t *terminal) input(p []byte, typed bool) error {
	t.mu.Lock()
	running, ptmx := t.finished == nil && t.cmd != nil, t.ptmx
	if typed && running {
		t.lastInput = time.Now()
	}
	t.mu.Unlock()
	if !running {
		return fmt.Errorf("%w: %w", ErrPrecondition, errEnded)
	}
	_, err := ptmx.Write(p)
	return err
}

func (t *terminal) resize(cols, rows int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished != nil {
		return fmt.Errorf("%w: %w", ErrPrecondition, errEnded)
	}
	t.resizeLocked(clamp(cols, t.cols), clamp(rows, t.rows))
	return nil
}

func (t *terminal) resizeLocked(cols, rows int) {
	if cols == t.cols && rows == t.rows {
		return
	}
	t.cols, t.rows = cols, rows
	t.emu.Resize(cols, rows)
	if t.ptmx != nil {
		// The program hears of it by SIGWINCH.
		_ = setSize(t.ptmx, cols, rows)
	}
	// Told from another goroutine: info takes the lock held here.
	go func() { t.s.publish(Event{Kind: "changed", Change: "size", ID: t.id, Info: t.info()}) }()
}

// foreground is the process group in the terminal's foreground.
func (t *terminal) foreground() int {
	t.mu.Lock()
	ptmx := t.ptmx
	running := t.finished == nil
	t.mu.Unlock()
	if ptmx == nil || !running {
		return 0
	}
	rc, err := ptmx.SyscallConn()
	if err != nil {
		return 0
	}
	pg := 0
	_ = rc.Control(func(fd uintptr) {
		pg, _ = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP)
	})
	return pg
}

// signal sends a signal to the program in the foreground, or to the
// terminal's own program.
func (t *terminal) signal(n int) error {
	if pg := t.foreground(); pg > 0 {
		return syscall.Kill(-pg, syscall.Signal(n))
	}
	t.mu.Lock()
	cmd := t.cmd
	t.mu.Unlock()
	if cmd == nil {
		return fmt.Errorf("%w: %w", ErrPrecondition, errEnded)
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.Signal(n))
}

// kill ends the program, and what runs in its session, the foreground
// job's group and the program's own: HUP, then TERM, then KILL. A kept terminal is kept no more.
func (t *terminal) kill() error {
	t.mu.Lock()
	cmd, done := t.cmd, t.progDone
	if t.finished != nil || cmd == nil {
		t.mu.Unlock()
		return nil
	}
	t.killing, t.keep = true, false
	t.mu.Unlock()
	hupWait, termWait := time.Second, 2*time.Second
	if t.s != nil && t.s.o.KillWait > 0 {
		hupWait, termWait = t.s.o.KillWait, t.s.o.KillWait
	}
	// The groups to end: the program's own, and the foreground job's under
	// job control, which may outlive the program by ignoring its signals.
	groups := []int{cmd.Process.Pid}
	for _, step := range []struct {
		sig  syscall.Signal
		wait time.Duration
	}{{syscall.SIGHUP, hupWait}, {syscall.SIGTERM, termWait}, {syscall.SIGKILL, 5 * time.Second}} {
		if fg := t.foreground(); fg > 0 && !slices.Contains(groups, fg) {
			groups = append(groups, fg)
		}
		for _, g := range groups {
			_ = syscall.Kill(-g, step.sig)
		}
		if t.endedWithin(done, groups, step.wait) {
			return nil
		}
	}
	return fmt.Errorf("the program %d did not end", cmd.Process.Pid)
}

// endedWithin waits until the program has ended and no process is left
// in the groups, or the time is up.
func (t *terminal) endedWithin(done chan struct{}, groups []int, d time.Duration) bool {
	timeout := time.NewTimer(d)
	defer timeout.Stop()
	select {
	case <-done:
	case <-timeout.C:
		return false
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		left := false
		for _, g := range groups {
			if syscall.Kill(-g, 0) == nil {
				left = true
			}
		}
		if !left {
			return true
		}
		select {
		case <-tick.C:
		case <-timeout.C:
			return false
		}
	}
}

func (t *terminal) label(l map[string]string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range l {
		if v == "" {
			delete(t.labels, k)
		} else {
			t.labels[k] = v
		}
	}
}

func (t *terminal) setKeep(keep bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.keep = keep
}

func (t *terminal) screen(history int) *term.Screen {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.emu.Screen(history)
	s.Offset = t.ring.Total()
	return s
}

// since reads the raw output kept: from an offset, or its last lines.
func (t *terminal) since(from *uint64, limit, tail int) ([]byte, uint64, uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if tail > 0 {
		return t.ring.Tail(tail, limit)
	}
	off := uint64(0)
	if from != nil {
		off = *from
	}
	return t.ring.Since(off, limit)
}

func (t *terminal) info() *Info {
	fg := t.foreground()
	t.mu.Lock()
	defer t.mu.Unlock()
	i := &Info{ID: t.id, Argv: t.spec.Argv, Dir: t.spec.Dir, Labels: maps.Clone(t.labels), Keep: t.keep, Created: t.created,
		Finished: t.finished, ExitCode: t.exitCode, Signal: t.signum, Cols: t.cols, Rows: t.rows, Title: t.title,
		Output: t.ring.Total(), LastOutput: t.lastOutput, LastInput: t.lastInput, Viewers: len(t.viewers)}
	if t.cmd != nil {
		i.PID = t.cmd.Process.Pid
	}
	if fg > 0 {
		i.Foreground = &Process{PID: fg, Name: processName(fg)}
	}
	i.Status = cloneStatus(t.status)
	return i
}

// processName is a process's name as the kernel keeps it, such as bash or
// claude.
func processName(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// ---- viewers

// viewer is an attached connection.
type viewer struct {
	t       *terminal
	conn    net.Conn
	observe bool
	// Output waiting for the viewer, under t.mu. A viewer too far behind
	// drops it and gets the screen drawn again instead.
	q       [][]byte
	size    int
	repaint bool
	wake    chan struct{}
	gone    chan struct{}
}

func (v *viewer) push(b []byte) {
	if v.repaint {
		return
	}
	if v.size+len(b) > v.t.s.o.ViewerQueue {
		v.q, v.size, v.repaint = nil, 0, true
	} else {
		v.q = append(v.q, append([]byte(nil), b...))
		v.size += len(b)
	}
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// attach joins a terminal: the screen drawn (or the output from an
// offset), then what the program writes, while the viewer's frames come
// in the other way.
func (s *Server) attach(c *net.UnixConn, r *bufio.Reader, req *Request) {
	defer c.Close()
	t, err := s.find(req.ID)
	if err != nil {
		respond(c, nil, err)
		return
	}
	v := &viewer{t: t, conn: c, observe: req.Observe, wake: make(chan struct{}, 1), gone: make(chan struct{})}
	t.mu.Lock()
	live := true
	select {
	case <-t.outputDone:
		live = false
	default:
	}
	if live && !req.Observe && req.Cols > 0 && req.Rows > 0 && t.finished == nil {
		t.resizeLocked(clamp(req.Cols, t.cols), clamp(req.Rows, t.rows))
	}
	var first []byte
	var offset uint64
	if req.From == nil {
		first, offset = t.emu.Serialize(PaintHistory), t.ring.Total()
	} else {
		// The offset to go on from is the end of the replay, not its start.
		first, _, offset = t.ring.Since(*req.From, 0)
	}
	if live {
		t.viewers[v] = struct{}{}
		if !v.observe {
			t.writers.Add(1)
		}
	}
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		if _, ok := t.viewers[v]; ok {
			delete(t.viewers, v)
			if !v.observe {
				t.writers.Add(-1)
			}
		}
		t.mu.Unlock()
	}()
	_ = c.SetWriteDeadline(time.Now().Add(s.writeTimeout()))
	respond(c, &Response{Info: t.info(), Offset: offset}, nil)
	if err := writeOutput(c, first); err != nil {
		return
	}
	if !live {
		_ = WriteFrame(c, FrameEnd, []byte("ended"))
		return
	}
	go v.read(r)
	v.write()
}

func writeOutput(c net.Conn, p []byte) error {
	for len(p) > 0 {
		n := min(len(p), maxFrame)
		if err := WriteFrame(c, FrameOutput, p[:n]); err != nil {
			return err
		}
		p = p[n:]
	}
	return nil
}

// write sends the viewer its output until the terminal's output ends or
// the viewer leaves.
func (v *viewer) write() {
	t := v.t
	for {
		ended := false
		select {
		case <-v.wake:
		case <-v.gone:
			return
		case <-t.outputDone:
			ended = true
		}
		t.mu.Lock()
		var out []byte
		if v.repaint {
			out = append([]byte("\x1bc"), t.emu.Serialize(PaintHistory)...)
		} else {
			for _, b := range v.q {
				out = append(out, b...)
			}
		}
		v.q, v.size, v.repaint = nil, 0, false
		t.mu.Unlock()
		_ = v.conn.SetWriteDeadline(time.Now().Add(t.s.writeTimeout()))
		if err := writeOutput(v.conn, out); err != nil {
			return
		}
		if ended {
			_ = WriteFrame(v.conn, FrameEnd, []byte("ended"))
			return
		}
	}
}

// read takes the viewer's frames: typing, sizes, focus and its
// emulator's replies.
func (v *viewer) read(r *bufio.Reader) {
	defer close(v.gone)
	for {
		kind, p, err := ReadFrame(r)
		if err != nil {
			return
		}
		if v.observe {
			continue
		}
		switch kind {
		case FrameInput:
			_ = v.t.input(p, true)
		case FrameReply:
			_ = v.t.input(p, false)
		case FrameResize:
			if len(p) >= 4 {
				_ = v.t.resize(int(binary.LittleEndian.Uint16(p)), int(binary.LittleEndian.Uint16(p[2:])))
			}
		case FrameFocus:
			// The viewer's own emulator reports focus to the program
			// when it asked (mode 1004); the holder has nothing to add.
		}
	}
}
