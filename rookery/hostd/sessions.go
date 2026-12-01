//go:build linux

package hostd

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/hinshun/vt10x"
)

// Limits of sessions (as rookeryd has always had them).
const (
	MaxRunning     = 64
	TranscriptCap  = 16 << 20
	EndedKept      = 7 * 24 * time.Hour
	CloseGrace     = 5 * time.Second
	MaxTitle       = 200
	viewerBacklog  = 256
	stdoutStream   = 1
	stderrStream   = 2
	defaultRows    = 24
	defaultCols    = 80
	minSize        = 2
	maxSize        = 1000
	readChunk      = 32 << 10
	drainAfterExit = 2 * time.Second
)

// step is one program a session runs; an action's session runs its
// action, then the actions that extend it.
type step struct {
	name    string
	account *Account
	role    string
	argv    []string
	cwd     string
	env     map[string]string
}

// record is a piece of output with its stream and offset.
type record struct {
	stream byte
	off    uint64
	data   []byte
}

// viewer is an attached caller.
type viewer struct {
	ch      chan []byte
	dropped bool
}

// hsession is a terminal or a process.
type hsession struct {
	id           [16]byte
	kind         string // terminal or process
	title        string
	command      []string
	cwd          string
	account      string
	role         string // agent, operator or root
	owner        string
	participants []string
	action       string

	mu        sync.Mutex
	running   bool
	exitCode  *int
	startedAt time.Time
	endedAt   *time.Time
	rows      int
	cols      int
	records   []record
	kept      int
	total     uint64
	viewers   map[*viewer]struct{}
	done      chan struct{}
	ptmx      *os.File       // a terminal's master
	stdin     io.WriteCloser // a process's standard input
	pgid      int
	pending   syscall.Signal // sent before the step started
	cancelled bool
	vt        vt10x.Terminal
}

type sessions struct {
	d  *Daemon
	mu sync.Mutex
	m  map[[16]byte]*hsession
}

func newSessions(d *Daemon) *sessions { return &sessions{d: d, m: map[[16]byte]*hsession{}} }

func newID() [16]byte {
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return id
}

func clampSize(v uint64, def int) int {
	if v == 0 {
		return def
	}
	return int(min(max(v, minSize), maxSize))
}

// running counts the sessions that run.
func (ss *sessions) running() int {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	n := 0
	for _, s := range ss.m {
		s.mu.Lock()
		if s.running {
			n++
		}
		s.mu.Unlock()
	}
	return n
}

// spec is a session to start.
type spec struct {
	kind    string
	title   string
	command []string
	cwd     string
	owner   string
	action  string
	rows    int
	cols    int
	timeout time.Duration
	input   []byte
	closeIn bool
	steps   []step
}

// start starts a session and returns it running.
func (ss *sessions) start(sp spec) (*hsession, error) {
	if ss.running() >= MaxRunning {
		return nil, fmt.Errorf("%w: %d sessions run already; close some first", errExhausted, MaxRunning)
	}
	title := sp.title
	if title == "" {
		title = strings.Join(sp.command, " ")
	}
	if len(title) > MaxTitle {
		title = title[:MaxTitle]
	}
	s := &hsession{id: newID(), kind: sp.kind, title: title, command: sp.command, cwd: sp.cwd, account: sp.steps[0].account.Name, role: roleOf(sp.steps[0].role),
		owner: sp.owner, participants: []string{sp.owner}, action: sp.action, running: true, startedAt: ss.d.o.Now(),
		rows: sp.rows, cols: sp.cols, viewers: map[*viewer]struct{}{}, done: make(chan struct{})}
	var outs []*os.File // the far ends, closed after the last step
	var readers []struct {
		f      *os.File
		stream byte
	}
	var stdio [3]*os.File
	if s.kind == "terminal" {
		ptmx, tty, err := pty.Open()
		if err != nil {
			return nil, fmt.Errorf("a terminal: %w", err)
		}
		_ = pty.Setsize(ptmx, &pty.Winsize{Rows: uint16(s.rows), Cols: uint16(s.cols)})
		s.ptmx = ptmx
		s.vt = vt10x.New(vt10x.WithSize(s.cols, s.rows), vt10x.WithWriter(cursorReplies{s}))
		stdio = [3]*os.File{tty, tty, tty}
		outs = append(outs, tty)
		readers = append(readers, struct {
			f      *os.File
			stream byte
		}{ptmx, stdoutStream})
	} else {
		inR, inW, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		outR, outW, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		errR, errW, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		s.stdin = inW
		stdio = [3]*os.File{inR, outW, errW}
		outs = append(outs, inR, outW, errW)
		readers = append(readers, struct {
			f      *os.File
			stream byte
		}{outR, stdoutStream}, struct {
			f      *os.File
			stream byte
		}{errR, stderrStream})
	}
	cmds := make([]*exec.Cmd, len(sp.steps))
	for i, st := range sp.steps {
		env := map[string]string{}
		for k, v := range st.env {
			env[k] = v
		}
		env["ROOKERY_SESSION"] = uuidString(s.id)
		if s.kind == "terminal" {
			env["TERM"] = "xterm-256color"
		}
		c, err := ss.d.command(st.account, st.role, st.argv, st.cwd, env)
		if err != nil {
			for _, f := range outs {
				f.Close()
			}
			return nil, err
		}
		c.Stdin, c.Stdout, c.Stderr = stdio[0], stdio[1], stdio[2]
		if s.kind == "terminal" {
			c.SysProcAttr.Setsid, c.SysProcAttr.Setctty, c.SysProcAttr.Ctty = true, true, 0
		} else {
			c.SysProcAttr.Setpgid = true
		}
		cmds[i] = c
	}
	var wg sync.WaitGroup
	for _, r := range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, readChunk)
			for {
				n, err := r.f.Read(buf)
				if n > 0 {
					s.out(r.stream, buf[:n])
				}
				if err != nil {
					return
				}
			}
		}()
	}
	ss.mu.Lock()
	ss.m[s.id] = s
	ss.mu.Unlock()
	ss.d.localChanged(s, "changed", "created")
	if len(sp.input) > 0 || sp.closeIn {
		go func() {
			if len(sp.input) > 0 {
				_, _ = s.writeIn(sp.input)
			}
			if sp.closeIn && s.stdin != nil {
				_ = s.stdin.Close()
			}
		}()
	}
	if sp.timeout > 0 {
		time.AfterFunc(sp.timeout, func() { s.stop(syscall.SIGTERM) })
	}
	go func() {
		code := 0
		for i, c := range cmds {
			s.mu.Lock()
			skip := s.cancelled
			s.mu.Unlock()
			if skip {
				break
			}
			rc := s.run(c)
			ss.d.log.Debug("a session's step ended", "session", uuidString(s.id), "step", sp.steps[i].name, "code", rc)
			if rc != 0 && code == 0 {
				code = rc
			}
		}
		for _, f := range outs {
			f.Close()
		}
		// The readers get a moment to reach the end of what was written.
		drained := make(chan struct{})
		go func() { wg.Wait(); close(drained) }()
		select {
		case <-drained:
		case <-time.After(drainAfterExit):
		}
		if s.ptmx != nil {
			_ = s.ptmx.Close()
		}
		if s.stdin != nil {
			_ = s.stdin.Close()
		}
		s.end(code, ss.d.o.Now())
		ss.d.localChanged(s, "changed", "finished")
	}()
	return s, nil
}

// run runs one step and returns its exit code: 127 when it does not
// start, 128 and the signal when one ends it.
func (s *hsession) run(c *exec.Cmd) int {
	if err := c.Start(); err != nil {
		s.out(stderrStream, []byte(fmt.Sprintf("rookeryd: could not start %s: %v\r\n", c.Path, err)))
		return 127
	}
	s.mu.Lock()
	s.pgid = c.Process.Pid
	sig := s.pending
	s.pending = 0
	s.mu.Unlock()
	if sig != 0 {
		_ = syscall.Kill(-c.Process.Pid, sig)
	}
	err := c.Wait()
	s.mu.Lock()
	s.pgid = 0
	s.mu.Unlock()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	if err != nil {
		return 127
	}
	return 0
}

// out keeps output and gives it to the viewers.
func (s *hsession) out(stream byte, b []byte) {
	data := append([]byte(nil), b...)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.vt != nil {
		_, _ = s.vt.Write(data)
	}
	s.records = append(s.records, record{stream: stream, off: s.total, data: data})
	s.total += uint64(len(data))
	s.kept += len(data)
	for s.kept > TranscriptCap && len(s.records) > 1 {
		s.kept -= len(s.records[0].data)
		s.records = s.records[1:]
	}
	for v := range s.viewers {
		select {
		case v.ch <- data:
		default:
			// A viewer that does not keep up is let go; it attaches
			// again from its offset.
			v.dropped = true
			close(v.ch)
			delete(s.viewers, v)
		}
	}
}

func (s *hsession) end(code int, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	s.exitCode = &code
	s.endedAt = &at
	for v := range s.viewers {
		close(v.ch)
		delete(s.viewers, v)
	}
	close(s.done)
}

// cursorReplies answers a program's cursor position queries while no one
// is attached, so programs that ask do not hang; an attached terminal
// answers for itself.
type cursorReplies struct{ s *hsession }

func (c cursorReplies) Write(p []byte) (int, error) {
	// Called by the emulator with s.mu held.
	if len(c.s.viewers) == 0 && c.s.ptmx != nil {
		go func() { _, _ = c.s.ptmx.Write(p) }()
	}
	return len(p), nil
}

// writeIn types into a terminal or writes to a process's input.
func (s *hsession) writeIn(b []byte) (int, error) {
	s.mu.Lock()
	running, ptmx, stdin := s.running, s.ptmx, s.stdin
	s.mu.Unlock()
	if !running {
		return 0, fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	if ptmx != nil {
		return ptmx.Write(b)
	}
	return stdin.Write(b)
}

// signal sends a signal to the running step's process group, or holds
// it until the step starts.
func (s *hsession) signal(sig syscall.Signal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	if s.pgid == 0 {
		s.pending = sig
		return nil
	}
	return syscall.Kill(-s.pgid, sig)
}

// stop cancels the session: sig now, then KILL after CloseGrace.
func (s *hsession) stop(sig syscall.Signal) {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.cancelled = true
	pg := s.pgid
	s.mu.Unlock()
	if pg != 0 {
		_ = syscall.Kill(-pg, sig)
	}
	select {
	case <-s.done:
	case <-time.After(CloseGrace):
		s.mu.Lock()
		pg = s.pgid
		s.mu.Unlock()
		if pg != 0 {
			_ = syscall.Kill(-pg, syscall.SIGKILL)
		}
	}
}

func (s *hsession) resize(rows, cols int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kind != "terminal" {
		return fmt.Errorf("%w: only a terminal has a size", errPrecondition)
	}
	if !s.running {
		return fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	s.rows, s.cols = rows, cols
	s.vt.Resize(cols, rows)
	return pty.Setsize(s.ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
}

// since returns the kept output from off (or the first kept byte), of a
// stream or every stream (0), at most limit bytes (0: all), with the
// offset it starts at and the offset after it.
func (s *hsession) since(off uint64, stream byte, limit int) (data []byte, start, next uint64) {
	start = min(off, s.total)
	if len(s.records) > 0 && start < s.records[0].off {
		start = s.records[0].off
	}
	next = start
	for _, r := range s.records {
		end := r.off + uint64(len(r.data))
		if end <= next {
			continue
		}
		part := r.data[next-r.off:]
		if stream != 0 && r.stream != stream {
			next = end
			continue
		}
		if limit > 0 && len(data)+len(part) > limit {
			part = part[:limit-len(data)]
			data = append(data, part...)
			next += uint64(len(part))
			return data, start, next
		}
		data = append(data, part...)
		next = end
	}
	return data, start, next
}

// screen renders a terminal's screen: plain lines, or with escape
// sequences for colours and attributes.
func (s *hsession) screen(ansi bool) (lines []string, row, col int) {
	s.vt.Lock()
	defer s.vt.Unlock()
	cols, rows := s.vt.Size()
	for y := 0; y < rows; y++ {
		var b strings.Builder
		fg, bg := vt10x.DefaultFG, vt10x.DefaultBG
		var mode int16
		for x := 0; x < cols; x++ {
			g := s.vt.Cell(x, y)
			if ansi && (g.FG != fg || g.BG != bg || g.Mode != mode) {
				b.WriteString(sgr(g))
				fg, bg, mode = g.FG, g.BG, g.Mode
			}
			ch := g.Char
			if ch == 0 {
				ch = ' '
			}
			b.WriteRune(ch)
		}
		line := b.String()
		if ansi {
			if fg != vt10x.DefaultFG || bg != vt10x.DefaultBG || mode != 0 {
				line += "\x1b[0m"
			}
		} else {
			line = strings.TrimRight(line, " ")
		}
		lines = append(lines, line)
	}
	c := s.vt.Cursor()
	return lines, c.Y, c.X
}

// snapshot is the screen as bytes a terminal draws, for an attach that
// starts at the current screen.
func (s *hsession) snapshot() []byte {
	lines, row, col := s.screen(true)
	var b strings.Builder
	b.WriteString("\x1b[0m\x1b[H\x1b[2J")
	for i, l := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(l)
	}
	fmt.Fprintf(&b, "\x1b[0m\x1b[%d;%dH", row+1, col+1)
	return []byte(b.String())
}

func sgr(g vt10x.Glyph) string {
	parts := []string{"0"}
	const (
		attrReverse   = 1 << 0
		attrUnderline = 1 << 1
		attrBold      = 1 << 2
		attrItalic    = 1 << 4
	)
	if g.Mode&attrBold != 0 {
		parts = append(parts, "1")
	}
	if g.Mode&attrItalic != 0 {
		parts = append(parts, "3")
	}
	if g.Mode&attrUnderline != 0 {
		parts = append(parts, "4")
	}
	if g.Mode&attrReverse != 0 {
		parts = append(parts, "7")
	}
	if g.FG != vt10x.DefaultFG && g.FG < 256 {
		parts = append(parts, fmt.Sprintf("38;5;%d", g.FG))
	}
	if g.BG != vt10x.DefaultBG && g.BG < 256 {
		parts = append(parts, fmt.Sprintf("48;5;%d", g.BG))
	}
	return "\x1b[" + strings.Join(parts, ";") + "m"
}

// subscribe registers a viewer and returns what was written from off (or
// the screen, for a terminal with no offset), atomically with it, so no
// output is lost or repeated.
func (s *hsession) subscribe(from *uint64) (*viewer, []byte, uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var replay []byte
	off := s.total
	switch {
	case from == nil && s.kind == "terminal":
		replay = s.snapshot()
	default:
		f := uint64(0)
		if from != nil {
			f = *from
		}
		replay, off, _ = s.since(f, 0, 0)
	}
	if !s.running {
		return nil, replay, off, false
	}
	v := &viewer{ch: make(chan []byte, viewerBacklog)}
	s.viewers[v] = struct{}{}
	return v, replay, off, true
}

func (s *hsession) unsubscribe(v *viewer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.viewers[v]; ok {
		delete(s.viewers, v)
		close(v.ch)
	}
}

// participant reports whether a principal may use the session.
func (s *hsession) participant(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.participants {
		if x == p {
			return true
		}
	}
	return false
}

// get finds a session the caller may use.
func (ss *sessions) get(id [16]byte, c *caller, any bool) (*hsession, error) {
	ss.mu.Lock()
	s := ss.m[id]
	ss.mu.Unlock()
	if s == nil || (!any && !c.root() && !shared(s.role) && !s.participant(c.Principal)) {
		return nil, fmt.Errorf("%w: no session %s", errNotFound, uuidString(id))
	}
	return s, nil
}

func (ss *sessions) list(c *caller, all bool) []*hsession {
	ss.mu.Lock()
	var out []*hsession
	for _, s := range ss.m {
		out = append(out, s)
	}
	ss.mu.Unlock()
	if !all && !c.root() {
		kept := out[:0]
		for _, s := range out {
			if shared(s.role) || s.participant(c.Principal) {
				kept = append(kept, s)
			}
		}
		out = kept
	}
	sort.Slice(out, func(i, j int) bool { return out[i].startedAt.Before(out[j].startedAt) })
	return out
}

// close ends a session (HUP, then KILL) and forgets it.
func (ss *sessions) close(s *hsession) {
	s.stop(syscall.SIGHUP)
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
	}
	ss.mu.Lock()
	delete(ss.m, s.id)
	ss.mu.Unlock()
	ss.d.localChanged(s, "removed", "removed")
}

// tidy forgets sessions that ended a week ago.
func (ss *sessions) tidy(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := ss.d.o.Now()
		ss.mu.Lock()
		for id, s := range ss.m {
			s.mu.Lock()
			old := s.endedAt != nil && now.Sub(*s.endedAt) > EndedKept
			s.mu.Unlock()
			if old {
				delete(ss.m, id)
			}
		}
		ss.mu.Unlock()
	}
}

// shutdown ends every session: HUP, a moment, then KILL.
func (ss *sessions) shutdown() {
	ss.mu.Lock()
	var pgs []int
	for _, s := range ss.m {
		s.mu.Lock()
		if s.pgid != 0 {
			pgs = append(pgs, s.pgid)
		}
		s.cancelled = true
		s.mu.Unlock()
	}
	ss.mu.Unlock()
	for _, pg := range pgs {
		_ = syscall.Kill(-pg, syscall.SIGHUP)
	}
	if len(pgs) > 0 {
		time.Sleep(300 * time.Millisecond)
	}
	for _, pg := range pgs {
		_ = syscall.Kill(-pg, syscall.SIGKILL)
	}
}

func uuidString(id [16]byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16])
}
