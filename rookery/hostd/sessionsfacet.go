//go:build linux

package hostd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

// Limits of the methods that answer output in one message, which holds 1
// MiB.
const (
	ExecTimeout    = 60 * time.Second
	ExecMaxTimeout = time.Hour
	ExecOutputCap  = 256 << 10
	OutputDefault  = 256 << 10
	OutputMax      = 512 << 10
)

func (d *Daemon) sessionValue(s *hsession) value.Struct {
	s.mu.Lock()
	defer s.mu.Unlock()
	parts := []any{}
	for _, p := range s.participants {
		parts = append(parts, p)
	}
	cmd := []any{}
	for _, c := range s.command {
		cmd = append(cmd, c)
	}
	f := map[string]any{"id": value.UUID(s.id), "kind": d.t.Enum("SessionKind." + s.kind), "command": cmd, "account": s.account,
		"owner": s.owner, "participants": parts, "startedAt": s.startedAt, "outputBytes": s.total}
	if s.title != "" {
		f["title"] = s.title
	}
	if s.cwd != "" {
		f["cwd"] = s.cwd
	}
	if s.action != "" {
		f["action"] = s.action
	}
	if s.running {
		f["state"] = d.t.Enum("SessionState.running")
	} else {
		f["state"] = d.t.Enum("SessionState.exited")
	}
	if s.exitCode != nil {
		f["exitCode"] = int64(*s.exitCode)
	}
	if s.endedAt != nil {
		f["endedAt"] = *s.endedAt
	}
	if s.kind == "terminal" {
		f["size"] = d.termSize(s.rows, s.cols)
	}
	return d.t.MustStruct("Session", f)
}

func (d *Daemon) termSize(rows, cols int) value.Struct {
	return d.t.MustStruct("TermSize", map[string]any{"rows": uint64(rows), "cols": uint64(cols)})
}

func (d *Daemon) sessionID(v any) ([16]byte, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return id, fmt.Errorf("%w: a session's id is a UUID", errInvalid)
	}
	return id, nil
}

func strList(v any) []string {
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func (d *Daemon) listSessions(all bool) handler {
	return func(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
		return d.visibleSessions(ctx, c, all), nil
	}
}

// findSession finds a session the caller may use (any: whoever's it is):
// one of rookeryd's own, or a lasting terminal.
func (d *Daemon) findSession(ctx context.Context, v any, c *caller, any bool) (*hsession, *lterm, error) {
	id, err := d.sessionID(v)
	if err != nil {
		return nil, nil, err
	}
	if s, err := d.sessions.get(id, c, any); err == nil {
		return s, nil, nil
	}
	if l := d.terms.find(ctx, id); l != nil && (any || c.mayUse(l.core.role, l.t.participants())) {
		return nil, l, nil
	}
	return nil, nil, fmt.Errorf("%w: no session %s", errNotFound, uuidString(id))
}

func (d *Daemon) getSession(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	s, l, err := d.findSession(ctx, in, c, false)
	if err != nil {
		return nil, err
	}
	if l != nil {
		return d.ltermValue(l), nil
	}
	return d.sessionValue(s), nil
}

// openSpec reads an OpenSession.
func (d *Daemon) openSpec(f map[string]any, a *Account, role string, owner string) (spec, error) {
	kind := d.t.EnumName(f["kind"])
	if kind != "terminal" && kind != "process" {
		return spec{}, fmt.Errorf("%w: a session is a terminal or a process", errInvalid)
	}
	sp := spec{kind: kind, title: sval.String(f, "title"), command: strList(f["command"]), cwd: sval.String(f, "cwd"), owner: owner,
		rows: defaultRows, cols: defaultCols}
	if sz, ok := f["size"]; ok && sz != nil {
		tf, _ := d.t.Fields("TermSize", sz)
		sp.rows, sp.cols = clampSize(sval.Uint(tf, "rows"), defaultRows), clampSize(sval.Uint(tf, "cols"), defaultCols)
	}
	if ms := sval.Uint(f, "timeoutMs"); ms > 0 {
		sp.timeout = time.Duration(ms) * time.Millisecond
	}
	if in, ok := f["input"].([]byte); ok {
		sp.input = in
	}
	argv := sp.command
	if len(argv) == 0 {
		argv = []string{a.Shell, "-l"}
		if sp.title == "" {
			sp.title = a.Name + "@" + hostname()
		}
	}
	sp.steps = []step{{name: "main", account: a, role: role, argv: argv, cwd: sp.cwd, env: sval.StringMap(f["env"])}}
	return sp, nil
}

func (d *Daemon) openSession(privileged bool) handler {
	return func(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
		in, err := call.Input()
		if err != nil {
			return nil, err
		}
		account := "agent"
		if privileged {
			af, err := d.t.Fields("OpenSessionAs", in)
			if err != nil {
				return nil, err
			}
			account, in = sval.String(af, "account"), af["session"]
		}
		f, err := d.t.Fields("OpenSession", in)
		if err != nil {
			return nil, err
		}
		a, err := d.resolve(account)
		if err != nil {
			return nil, err
		}
		sp, err := d.openSpec(f, a, roleOf(account), c.Principal)
		if err != nil {
			return nil, err
		}
		if sp.kind == "terminal" {
			// A terminal lasts in the account's core; without one it ends
			// with rookeryd.
			l, err := d.openLasting(ctx, roleOf(account), sp, nil)
			if err != nil {
				return nil, err
			}
			if l != nil {
				return d.ltermValue(l), nil
			}
		}
		s, err := d.sessions.start(sp)
		if err != nil {
			return nil, err
		}
		return d.sessionValue(s), nil
	}
}

func roleOf(account string) string {
	switch account {
	case "", "agent":
		return "agent"
	}
	return account
}

func (d *Daemon) attach(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "AttachRequest")
	if err != nil {
		return nil, err
	}
	s, l, err := d.findSession(ctx, f["session"], c, false)
	if err != nil {
		return nil, err
	}
	if l != nil {
		return d.attachLasting(ctx, call, f, l)
	}
	var from *uint64
	if v, ok := f["from"].(uint64); ok {
		from = &v
	}
	readOnly, _ := f["readOnly"].(bool)
	if sz, ok := f["size"]; ok && sz != nil && !readOnly && s.kind == "terminal" {
		tf, _ := d.t.Fields("TermSize", sz)
		_ = s.resize(clampSize(sval.Uint(tf, "rows"), defaultRows), clampSize(sval.Uint(tf, "cols"), defaultCols))
	}
	v, replay, off, live := s.subscribe(from)
	if v != nil {
		defer s.unsubscribe(v)
	}
	if err := call.Respond(ctx, d.t.MustStruct("Attached", map[string]any{"session": d.sessionValue(s), "offset": off, "output": value.Token(1)})); err != nil {
		return nil, err
	}
	if tok, ok := f["input"].(value.Token); ok {
		go d.pumpInput(ctx, call.Reader(uint64(tok)), s, readOnly)
	}
	if tok, ok := f["control"].(value.Token); ok && s.kind == "terminal" {
		go pumpLocalControl(ctx, call.Reader(uint64(tok)), s, readOnly)
	}
	w := call.Writer(ctx, 1)
	if len(replay) > 0 {
		if _, err := w.Write(replay); err != nil {
			return nil, err
		}
	}
	if live {
		for {
			select {
			case b, ok := <-v.ch:
				if !ok {
					if v.dropped {
						// Too far behind: the caller attaches again from
						// its offset.
						return nil, w.Close()
					}
					// The program ended; what it wrote last is in the
					// transcript after what this viewer got.
					return nil, w.Close()
				}
				if _, err := w.Write(b); err != nil {
					return nil, err
				}
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return nil, w.Close()
}

// pumpInput passes what the caller types to the session; a process's
// input ends with the caller's.
func (d *Daemon) pumpInput(ctx context.Context, r *session.ByteReader, s *hsession, readOnly bool) {
	buf := make([]byte, readChunk)
	for {
		n, err := r.ReadContext(ctx, buf)
		if n > 0 && !readOnly {
			if _, werr := s.writeIn(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) && !readOnly && s.kind == "process" {
				s.mu.Lock()
				in := s.stdin
				s.mu.Unlock()
				if in != nil {
					_ = in.Close()
				}
			}
			return
		}
	}
}

func (d *Daemon) output(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "OutputRequest")
	if err != nil {
		return nil, err
	}
	s, l, err := d.findSession(ctx, f["session"], c, false)
	if err != nil {
		return nil, err
	}
	if l != nil {
		// A lasting terminal keeps its screen and history, not its bytes.
		lines := hcReadLines
		if t := sval.Uint(f, "tailLines"); t > 0 {
			lines = int(min(t, hcReadLines))
		}
		text, err := readLasting(ctx, l, lines)
		if err != nil {
			return nil, err
		}
		data := []byte(text)
		if from := sval.Uint(f, "from"); from > 0 {
			data = data[min(int(from), len(data)):]
		}
		if lim := sval.Uint(f, "limit"); lim > 0 && int(lim) < len(data) {
			data = data[len(data)-int(lim):]
		}
		return d.t.MustStruct("Output", map[string]any{"data": nonNil(data), "from": uint64(0), "next": uint64(len(text)), "ended": !l.t.live()}), nil
	}
	var stream byte
	switch d.t.EnumName(f["stream"]) {
	case "stdout":
		stream = stdoutStream
	case "stderr":
		stream = stderrStream
	}
	limit := OutputDefault
	if l := sval.Uint(f, "limit"); l > 0 {
		limit = int(min(l, OutputMax))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	from := sval.Uint(f, "from")
	if from > s.total {
		return nil, fmt.Errorf("%w: the session has written %d bytes", errOutOfRange, s.total)
	}
	var data []byte
	var start, next uint64
	if tail := sval.Uint(f, "tailLines"); tail > 0 {
		data, start, next = s.since(0, stream, 0)
		cut := tailLines(data, int(tail))
		start += uint64(len(data) - len(cut))
		data = cut
		if len(data) > limit {
			start += uint64(len(data) - limit)
			data = data[len(data)-limit:]
		}
	} else {
		data, start, next = s.since(from, stream, limit)
	}
	return d.t.MustStruct("Output", map[string]any{"data": nonNil(data), "from": start, "next": next, "ended": !s.running && next >= s.total}), nil
}

func tailLines(b []byte, n int) []byte {
	end := len(b)
	if end > 0 && b[end-1] == '\n' {
		end--
	}
	for i := end - 1; i >= 0; i-- {
		if b[i] == '\n' {
			n--
			if n == 0 {
				return b[i+1:]
			}
		}
	}
	return b
}

func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

func (d *Daemon) screen(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "ScreenRequest")
	if err != nil {
		return nil, err
	}
	s, l, err := d.findSession(ctx, f["session"], c, false)
	if err != nil {
		return nil, err
	}
	if l != nil {
		text, err := readLasting(ctx, l, int(min(sval.Uint(f, "history"), hcReadLines)))
		if err != nil {
			return nil, err
		}
		ls := []any{}
		lines := strings.Split(text, "\n")
		for _, x := range lines {
			ls = append(ls, x)
		}
		last := lines[len(lines)-1]
		return d.t.MustStruct("Screen", map[string]any{"lines": ls, "cursorRow": uint64(len(lines) - 1), "cursorCol": uint64(len(last)),
			"size": d.termSize(l.t.Rows, l.t.Cols), "offset": uint64(0)}), nil
	}
	if s.kind != "terminal" {
		return nil, fmt.Errorf("%w: only a terminal has a screen; read a process's output", errPrecondition)
	}
	ansi, _ := f["ansi"].(bool)
	s.mu.Lock()
	lines, row, col := s.screen(ansi)
	rows, cols, total := s.rows, s.cols, s.total
	s.mu.Unlock()
	ls := []any{}
	for _, l := range lines {
		ls = append(ls, l)
	}
	return d.t.MustStruct("Screen", map[string]any{"lines": ls, "cursorRow": uint64(row), "cursorCol": uint64(col),
		"size": d.termSize(rows, cols), "offset": total}), nil
}

func (d *Daemon) write(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "WriteRequest")
	if err != nil {
		return nil, err
	}
	s, l, err := d.findSession(ctx, f["session"], c, false)
	if err != nil {
		return nil, err
	}
	data, _ := f["data"].([]byte)
	if l != nil {
		return nil, d.typeInto(ctx, l, data)
	}
	_, err = s.writeIn(data)
	return nil, err
}

func (d *Daemon) resize(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "ResizeRequest")
	if err != nil {
		return nil, err
	}
	s, l, err := d.findSession(ctx, f["session"], c, false)
	if err != nil {
		return nil, err
	}
	tf, _ := d.t.Fields("TermSize", f["size"])
	if l != nil {
		return nil, d.resizeLasting(ctx, l, clampSize(sval.Uint(tf, "rows"), defaultRows), clampSize(sval.Uint(tf, "cols"), defaultCols))
	}
	return nil, s.resize(clampSize(sval.Uint(tf, "rows"), defaultRows), clampSize(sval.Uint(tf, "cols"), defaultCols))
}

var signals = map[string]syscall.Signal{"int": syscall.SIGINT, "term": syscall.SIGTERM, "hup": syscall.SIGHUP, "kill": syscall.SIGKILL,
	"quit": syscall.SIGQUIT, "usr1": syscall.SIGUSR1, "usr2": syscall.SIGUSR2}

func (d *Daemon) signalOf(v any) (syscall.Signal, error) {
	sig, ok := signals[d.t.EnumName(v)]
	if !ok {
		return 0, fmt.Errorf("%w: a signal this host does not know", errInvalid)
	}
	return sig, nil
}

func (d *Daemon) signal(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "SignalRequest")
	if err != nil {
		return nil, err
	}
	s, l, err := d.findSession(ctx, f["session"], c, false)
	if err != nil {
		return nil, err
	}
	sig, err := d.signalOf(f["signal"])
	if err != nil {
		return nil, err
	}
	if l != nil {
		return nil, signalLasting(l, sig)
	}
	return nil, s.signal(sig)
}

func (d *Daemon) closeSession(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	s, l, err := d.findSession(ctx, in, c, false)
	if errors.Is(err, errNotFound) {
		return nil, nil // closing is idempotent
	}
	if err != nil {
		return nil, err
	}
	if l != nil {
		return nil, closeLasting(ctx, l)
	}
	d.sessions.close(s)
	return nil, nil
}

func (d *Daemon) adopt(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	s, l, err := d.findSession(ctx, in, c, true)
	if err != nil {
		return nil, err
	}
	if l != nil {
		if err := adoptLasting(ctx, l, c.Principal); err != nil {
			return nil, err
		}
		return d.ltermValue(l), nil
	}
	if !s.participant(c.Principal) {
		s.mu.Lock()
		s.participants = append(s.participants, c.Principal)
		s.mu.Unlock()
	}
	return d.sessionValue(s), nil
}

func (d *Daemon) exec(privileged bool) handler {
	return func(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
		in, err := call.Input()
		if err != nil {
			return nil, err
		}
		account := "agent"
		if privileged {
			af, err := d.t.Fields("ExecAs", in)
			if err != nil {
				return nil, err
			}
			account, in = sval.String(af, "account"), af["exec"]
		}
		f, err := d.t.Fields("ExecRequest", in)
		if err != nil {
			return nil, err
		}
		argv := strList(f["command"])
		if len(argv) == 0 {
			return nil, fmt.Errorf("%w: give the program and its arguments", errInvalid)
		}
		a, err := d.resolve(account)
		if err != nil {
			return nil, err
		}
		timeout := ExecTimeout
		if ms := sval.Uint(f, "timeoutMs"); ms > 0 {
			timeout = min(time.Duration(ms)*time.Millisecond, ExecMaxTimeout)
		}
		stdin, _ := f["stdin"].([]byte)
		r, err := d.runToEnd(ctx, a, roleOf(account), argv, sval.String(f, "cwd"), sval.StringMap(f["env"]), stdin, timeout)
		if err != nil {
			return nil, err
		}
		return d.t.MustStruct("ExecResult", map[string]any{"exitCode": int64(r.code), "stdout": nonNil(r.stdout), "stderr": nonNil(r.stderr),
			"truncated": r.truncated, "timedOut": r.timedOut}), nil
	}
}

type ran struct {
	code           int
	stdout, stderr []byte
	truncated      bool
	timedOut       bool
}

// capped keeps the first n bytes written to it.
type capped struct {
	b   bytes.Buffer
	n   int
	cut bool
}

func (c *capped) Write(p []byte) (int, error) {
	if left := c.n - c.b.Len(); left < len(p) {
		c.b.Write(p[:max(left, 0)])
		c.cut = true
		return len(p), nil
	}
	return c.b.Write(p)
}

// runToEnd runs a program as an account and keeps its output.
func (d *Daemon) runToEnd(ctx context.Context, a *Account, role string, argv []string, cwd string, env map[string]string, stdin []byte, timeout time.Duration) (*ran, error) {
	c, err := d.command(a, role, argv, cwd, env)
	if err != nil {
		return nil, err
	}
	c.SysProcAttr.Setpgid = true
	c.Stdin = bytes.NewReader(stdin)
	out, errb := &capped{n: ExecOutputCap}, &capped{n: ExecOutputCap}
	c.Stdout, c.Stderr = out, errb
	if err := c.Start(); err != nil {
		return &ran{code: 127, stderr: []byte(fmt.Sprintf("rookeryd: could not start %s: %v\n", argv[0], err))}, nil
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	r := &ran{}
	var werr error
	select {
	case werr = <-done:
	case <-time.After(timeout):
		r.timedOut = true
	case <-ctx.Done():
	}
	if r.timedOut || ctx.Err() != nil {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGTERM)
		select {
		case werr = <-done:
		case <-time.After(CloseGrace):
			_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
			werr = <-done
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var ee *exec.ExitError
	switch {
	case errors.As(werr, &ee):
		r.code = ee.ExitCode() // -1 when a signal ended it
	case werr != nil:
		r.code = -1
	}
	r.stdout, r.stderr, r.truncated = out.b.Bytes(), errb.b.Bytes(), out.cut || errb.cut
	return r, nil
}

func hostname() string {
	h, err := osHostname()
	if err != nil {
		return "host"
	}
	return strings.TrimSpace(h)
}
