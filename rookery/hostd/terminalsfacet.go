//go:build linux

package hostd

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/term"
	"github.com/aiviarium/rookery/rookery/term/holder"
)

// Waits on terminals.
const (
	waitDefault = 180 * time.Second
	waitMax     = time.Hour
	// typingPause is how long a person typing in a terminal has to pause
	// before send types into it, at most typingWait.
	typingPause = time.Second
	typingWait  = 10 * time.Second
	// startWindow is how soon a program has to start working after send
	// for its turn to count as started.
	startWindow = 5 * time.Second
	// pasteSettle lets a program take a paste in before Enter follows,
	// which some take as part of the paste when it comes in the same
	// read.
	pasteSettle = 150 * time.Millisecond
	// readyWait bounds how long a template's program has to settle before
	// its instructions are sent.
	readyWait = 60 * time.Second
)

// TemplateDir is where a host declares the templates terminals can be
// started as: one JSON file each,
//
//	{"name": "reviewer", "description": "Reviews the branch",
//	 "command": ["claude"], "instructions": "Review the changes on this branch."}
//
// A plugin's feature adds one by putting its file there. Only root writes
// here.
const TemplateDir = EtcDir + "/templates.d"

type templateSpec struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Command      []string `json:"command"`
	Instructions string   `json:"instructions"`
	err          string
}

var templateName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// templates are the declared templates, by name; one that cannot be used
// says why.
func (d *Daemon) templates() []templateSpec {
	dir := d.o.TemplateDir
	if dir == "" {
		dir = TemplateDir
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var out []templateSpec
	for _, f := range files {
		t := templateSpec{Name: strings.TrimSuffix(filepath.Base(f), ".json")}
		b, err := os.ReadFile(f)
		if err == nil {
			err = json.Unmarshal(b, &t)
		}
		switch {
		case err != nil:
			t.err = fmt.Sprintf("%s: %v", f, err)
		case !templateName.MatchString(t.Name):
			t.err = fmt.Sprintf("the name %q is lowercase letters, digits, . _ and -", t.Name)
		case len(t.Command) == 0 || t.Command[0] == "":
			t.err = "it names no command"
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ---- opening

// openTerminal starts a terminal in a role's holder, as the role's
// account, with the environment rookeryd gives every program it runs.
func (d *Daemon) openTerminal(ctx context.Context, role string, sp spec, labels map[string]string, keep bool) (*lterm, error) {
	a, err := d.resolve(role)
	if err != nil {
		return nil, err
	}
	link, err := d.terms.link(ctx, role, true)
	if err != nil {
		return nil, err
	}
	id := newID()
	env := map[string]string{}
	for k, v := range sp.steps[0].env {
		env[k] = v
	}
	env["TERM"], env["COLORTERM"], env["ROOKERY_SESSION"] = "xterm-256color", "truecolor", uuidString(id)
	if !d.layout.Single {
		// What a login would give, for programs that reach the account's
		// user manager.
		if run := filepath.Join("/run/user", strconv.FormatUint(uint64(a.UID), 10)); dirExists(run) {
			env["XDG_RUNTIME_DIR"] = run
			env["DBUS_SESSION_BUS_ADDRESS"] = "unix:path=" + filepath.Join(run, "bus")
		}
	}
	cmd, err := d.command(a, role, sp.command, sp.cwd, env)
	if err != nil {
		return nil, err
	}
	shell, err := d.command(a, role, nil, "", nil)
	if err != nil {
		return nil, err
	}
	all := map[string]string{labelOwner: sp.owner}
	if sp.title != "" {
		all[labelTitle] = sp.title
	}
	for k, v := range labels {
		all[k] = v
	}
	run := &holder.RunSpec{ID: uuidString(id), Argv: cmd.Args, Env: cmd.Env, Dir: cmd.Dir, Cols: sp.cols, Rows: sp.rows,
		Shell: shell.Args, Labels: all, Keep: keep}
	cctx, cancel := context.WithTimeout(ctx, holderCallTime)
	defer cancel()
	r, err := link.client.Do(cctx, &holder.Request{Op: "run", Run: run})
	if err != nil {
		return nil, holderErr(err)
	}
	l := &lterm{link: link, info: r.Info}
	d.terms.note(l)
	if sp.timeout > 0 {
		time.AfterFunc(sp.timeout, func() {
			kctx, cancel := context.WithTimeout(d.terms.ctx, holderCallTime)
			defer cancel()
			_, _ = (&lterm{link: link, info: r.Info}).call(kctx, &holder.Request{Op: "kill"})
		})
	}
	if len(sp.input) > 0 {
		if _, err := l.call(ctx, &holder.Request{Op: "write", Data: sp.input}); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// ---- the Sessions methods on terminals

// attachTerminal joins a terminal: its screen drawn, or its output from an
// offset, then what it writes; the caller's typing and control frames go
// the other way.
func (d *Daemon) attachTerminal(ctx context.Context, call *session.ServerCall, f map[string]any, l *lterm) (any, error) {
	readOnly, _ := f["readOnly"].(bool)
	req := &holder.Request{ID: l.info.ID, Observe: readOnly}
	if v, ok := f["from"].(uint64); ok {
		req.From = &v
	}
	if sz, ok := f["size"]; ok && sz != nil {
		tf, _ := d.t.Fields("TermSize", sz)
		req.Rows, req.Cols = clampSize(sval.Uint(tf, "rows"), defaultRows), clampSize(sval.Uint(tf, "cols"), defaultCols)
	}
	a, err := l.link.client.Attach(ctx, req)
	if err != nil {
		return nil, holderErr(err)
	}
	defer a.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = a.Close() })
	defer stop()
	l.info = a.Info
	if err := call.Respond(ctx, d.t.MustStruct("Attached", map[string]any{"session": d.ltermValue(l), "offset": a.Offset, "output": value.Token(1)})); err != nil {
		return nil, err
	}
	if tok, ok := f["input"].(value.Token); ok && !readOnly {
		go func() {
			r := call.Reader(uint64(tok))
			buf := make([]byte, readChunk)
			for {
				n, err := r.ReadContext(ctx, buf)
				if n > 0 && a.Send(holder.FrameInput, buf[:n]) != nil {
					return
				}
				if err != nil {
					return
				}
			}
		}()
	}
	if tok, ok := f["control"].(value.Token); ok && !readOnly {
		go readControl(ctx, call.Reader(uint64(tok)), func(kind byte, p []byte) {
			switch {
			case kind == controlResize && len(p) >= 4:
				_ = a.Send(holder.FrameResize, p[:4])
			case kind == controlFocus && len(p) >= 1:
				_ = a.Send(holder.FrameFocus, p[:1])
			case kind == controlReply:
				_ = a.Send(holder.FrameReply, p)
			}
		})
	}
	w := call.Writer(ctx, 1)
	for {
		kind, p, err := a.Next()
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, w.Close()
		}
		if kind == holder.FrameEnd {
			return nil, w.Close()
		}
		if _, err := w.Write(p); err != nil {
			return nil, err
		}
	}
}

// Control frames of an attach: kind u8, length u16 little endian, payload.
const (
	controlResize = 1
	controlFocus  = 2
	controlReply  = 3
)

// readControl reads an attach's control frames and hands each to f.
func readControl(ctx context.Context, r *session.ByteReader, f func(kind byte, p []byte)) {
	var buf []byte
	chunk := make([]byte, 4096)
	for {
		n, err := r.ReadContext(ctx, chunk)
		buf = append(buf, chunk[:n]...)
		for len(buf) >= 3 {
			size := int(binary.LittleEndian.Uint16(buf[1:3]))
			if len(buf) < 3+size {
				break
			}
			f(buf[0], buf[3:3+size])
			buf = buf[3+size:]
		}
		if err != nil {
			return
		}
	}
}

// screenOf is a terminal's screen with lines of scrollback above it.
func (d *Daemon) screenOf(ctx context.Context, l *lterm, history int) (*term.Screen, error) {
	r, err := l.call(ctx, &holder.Request{Op: "screen", History: history})
	if err != nil {
		return nil, err
	}
	return r.Screen, nil
}

func (d *Daemon) screenValue(s *term.Screen, ansi bool) value.Struct {
	ls := []any{}
	for _, l := range append(slices.Clone(s.History), s.Lines...) {
		if ansi {
			ls = append(ls, l.ANSI())
		} else {
			ls = append(ls, l.Text())
		}
	}
	return d.t.MustStruct("Screen", map[string]any{"lines": ls, "cursorRow": uint64(len(s.History) + s.Cursor.Row),
		"cursorCol": uint64(s.Cursor.Col), "size": d.termSize(s.Rows, s.Cols), "offset": s.Offset})
}

func (d *Daemon) terminalOutput(ctx context.Context, f map[string]any, l *lterm) (any, error) {
	limit := OutputDefault
	if n := sval.Uint(f, "limit"); n > 0 {
		limit = int(min(n, OutputMax))
	}
	req := &holder.Request{Op: "output", Limit: limit}
	from := sval.Uint(f, "from")
	if from > l.info.Output {
		return nil, fmt.Errorf("%w: the session has written %d bytes", errOutOfRange, l.info.Output)
	}
	req.From = &from
	if t := sval.Uint(f, "tailLines"); t > 0 {
		req.Tail = int(min(t, 100000))
	}
	r, err := l.call(ctx, req)
	if err != nil {
		return nil, err
	}
	return d.t.MustStruct("Output", map[string]any{"data": nonNil(r.Data), "from": r.From, "next": r.Next,
		"ended": !l.live() && r.Next >= l.info.Output}), nil
}

// ---- the Terminals service

// lasting finds a terminal the caller may use.
func (d *Daemon) lasting(ctx context.Context, v any, c *caller) (*lterm, error) {
	id, err := d.sessionID(v)
	if err != nil {
		return nil, err
	}
	l := d.terms.find(ctx, id)
	if l == nil || !c.mayUse(l.role(), l.participants()) {
		if s, _ := d.sessions.get(id, c, false); s != nil {
			return nil, fmt.Errorf("%w: the session is a process: the Terminals methods work on terminals", errPrecondition)
		}
		return nil, fmt.Errorf("%w: no session %s", errNotFound, uuidString(id))
	}
	return l, nil
}

func (d *Daemon) terminalsStatus(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	prog, _ := d.program()
	f := map[string]any{"available": false, "managed": true, "path": prog, "missing": []any{}}
	l, err := d.terms.link(ctx, "agent", true)
	if err != nil {
		f["problem"] = message(err, errUnavailable)
	} else {
		f["available"] = true
		f["version"] = l.hello.Version
		f["generation"] = uint64(l.hello.Protocol)
	}
	return d.t.MustStruct("TerminalsStatus", f), nil
}

func (d *Daemon) terminalTemplates(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	out := []any{}
	for _, t := range d.templates() {
		f := map[string]any{"name": t.Name, "description": t.Description, "command": strings.Join(t.Command, " ")}
		if t.err != "" {
			f["error"] = t.err
		}
		out = append(out, d.t.MustStruct("TerminalTemplate", f))
	}
	return out, nil
}

func (d *Daemon) terminalRun(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalRun")
	if err != nil {
		return nil, err
	}
	argv := strList(f["command"])
	tmplName, task := sval.String(f, "template"), sval.String(f, "task")
	var tmpl *templateSpec
	if tmplName != "" {
		if len(argv) > 0 {
			return nil, fmt.Errorf("%w: give a template or a command, not both", errInvalid)
		}
		for _, t := range d.templates() {
			if t.Name == tmplName {
				tmpl = &t
			}
		}
		if tmpl == nil {
			return nil, fmt.Errorf("%w: no template %q", errInvalid, tmplName)
		}
		if tmpl.err != "" {
			return nil, fmt.Errorf("%w: the template %s: %s", errPrecondition, tmplName, tmpl.err)
		}
		argv = tmpl.Command
	} else if task != "" {
		if len(argv) == 0 {
			return nil, fmt.Errorf("%w: a task goes to a template or a command", errInvalid)
		}
		argv = append(argv, task)
	}
	labels := sval.StringMap(f["labels"])
	for k := range labels {
		if strings.HasPrefix(k, labelPrefix) {
			return nil, fmt.Errorf("%w: labels starting with %s are rookeryd's", errInvalid, labelPrefix)
		}
	}
	if tmpl != nil {
		labels[labelTemplate] = tmpl.Name
	}
	a, err := d.resolve("agent")
	if err != nil {
		return nil, err
	}
	sp := spec{kind: "terminal", title: sval.String(f, "title"), command: argv, cwd: sval.String(f, "cwd"), owner: c.Principal,
		rows: defaultRows, cols: defaultCols, steps: []step{{name: "main", account: a, role: "agent", env: sval.StringMap(f["env"])}}}
	if sz, ok := f["size"]; ok && sz != nil {
		tf, _ := d.t.Fields("TermSize", sz)
		sp.rows, sp.cols = clampSize(sval.Uint(tf, "rows"), defaultRows), clampSize(sval.Uint(tf, "cols"), defaultCols)
	}
	if sp.title == "" && tmpl != nil {
		sp.title = tmpl.Name
	}
	keep, _ := f["keep"].(bool)
	l, err := d.openTerminal(ctx, "agent", sp, labels, keep)
	if err != nil {
		return nil, err
	}
	if tmpl != nil && (tmpl.Instructions != "" || task != "") {
		text := strings.TrimSpace(tmpl.Instructions + "\n\n" + task)
		go d.sendWhenReady(&lterm{link: l.link, info: l.info}, text)
	}
	return d.ltermValue(l), nil
}

// sendWhenReady sends a template's first message once its program has
// drawn itself and gone quiet.
func (d *Daemon) sendWhenReady(l *lterm, text string) {
	ctx, cancel := context.WithTimeout(d.terms.ctx, readyWait)
	defer cancel()
	a := d.terms.activityOf(l.id(), l.info)
	for {
		d.terms.mu.Lock()
		ready := !a.working && a.output > 0
		changed := a.changed
		d.terms.mu.Unlock()
		if ready {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			d.log.Warn("a template's program did not settle; its instructions were not sent", "session", l.info.ID)
			return
		}
	}
	if err := d.typeLine(ctx, l, text); err != nil {
		d.log.Warn("sending a template's instructions failed", "session", l.info.ID, "err", err)
	}
}

// typeLine pastes text and presses Enter, in the program's modes.
func (d *Daemon) typeLine(ctx context.Context, l *lterm, text string) error {
	s, err := d.screenOf(ctx, l, 0)
	if err != nil {
		return err
	}
	if _, err := l.call(ctx, &holder.Request{Op: "write", Data: term.Paste(text, s.Modes)}); err != nil {
		return err
	}
	settle := pasteSettle
	if d.o.PasteSettle > 0 {
		settle = d.o.PasteSettle
	}
	select {
	case <-time.After(settle):
	case <-ctx.Done():
		return ctx.Err()
	}
	enter, _ := term.EncodeKeys([]string{"enter"}, s.Modes)
	_, err = l.call(ctx, &holder.Request{Op: "write", Data: enter})
	return err
}

func timeoutOf(f map[string]any, def time.Duration) time.Duration {
	if ms := sval.Uint(f, "timeoutMs"); ms > 0 {
		return min(time.Duration(ms)*time.Millisecond, waitMax)
	}
	return def
}

// state is a terminal's activity now: its word, its turn and the channel
// that closes at its next change.
func (ts *terminals) state(l *lterm) (string, uint64, <-chan struct{}) {
	a := ts.activityOf(l.id(), l.info)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if a.working {
		return "working", a.turn, a.changed
	}
	return "idle", a.turn, a.changed
}

func (d *Daemon) waitedValue(ended bool, reason, status string, l *lterm, turn uint64) value.Struct {
	f := map[string]any{"ended": ended, "reason": reason, "turn": turn}
	if status != "" {
		f["status"] = status
	}
	if l.info.ExitCode != nil && !l.live() {
		f["exitCode"] = int64(*l.info.ExitCode)
	}
	return d.t.MustStruct("TerminalWaited", f)
}

// waitTurn waits until the program goes quiet after turn, ends, or the
// deadline passes.
func (d *Daemon) waitTurn(ctx context.Context, l *lterm, after uint64, deadline time.Time) value.Struct {
	for {
		if _, err := l.call(ctx, &holder.Request{Op: "get"}); err == nil && !l.live() {
			st, turn, _ := d.terms.state(l)
			return d.waitedValue(true, "exit", st, l, turn)
		}
		st, turn, changed := d.terms.state(l)
		if st == "idle" && turn > after {
			return d.waitedValue(true, "status", st, l, turn)
		}
		if !d.sleepUntil(ctx, changed, deadline, time.Second) {
			return d.waitedValue(false, "timeout", st, l, turn)
		}
	}
}

// sleepUntil waits for a change, at most poll, and answers false once the
// deadline has passed or ctx ended.
func (d *Daemon) sleepUntil(ctx context.Context, changed <-chan struct{}, deadline time.Time, poll time.Duration) bool {
	left := time.Until(deadline)
	if left <= 0 {
		return false
	}
	t := time.NewTimer(min(left, poll))
	defer t.Stop()
	select {
	case <-changed:
	case <-t.C:
	case <-ctx.Done():
		return false
	}
	return true
}

func (d *Daemon) terminalSend(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalSend")
	if err != nil {
		return nil, err
	}
	l, err := d.lasting(ctx, f["session"], c)
	if err != nil {
		return nil, err
	}
	if !l.live() {
		return nil, fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	deadline := time.Now().Add(timeoutOf(f, waitDefault))
	st, turn, _ := d.terms.state(l)
	if force, _ := f["force"].(bool); !force {
		if s := l.info.Status; s != nil && s.State == "blocked" {
			kind := s.Kind
			if kind == "" {
				kind = "blocked"
			}
			return nil, fmt.Errorf("%w: the program waits on a person (%s): answer it, or send with force", errPrecondition, kind)
		}
		if t := d.terms.treeOf(l.id()); t != nil {
			switch s := d.agentState(t); s {
			case "permission", "question", "auth":
				return nil, fmt.Errorf("%w: the program waits on a person (%s, in state %s): answer it, or send with force", errPrecondition, s, t.auto.State())
			}
		}
	}
	if only := sval.String(f, "onlyIf"); only != "" {
		if only != "idle" && only != "working" {
			return nil, fmt.Errorf("%w: onlyIf is idle or working", errInvalid)
		}
		if only != st {
			return nil, fmt.Errorf("%w: the program is %s", errPrecondition, st)
		}
	}
	// Someone typing there finishes first.
	tp := typingPause
	if d.o.TypingPause > 0 {
		tp = d.o.TypingPause
	}
	pause := time.Now().Add(typingWait)
	for time.Since(l.info.LastInput) < tp {
		if !d.sleepUntil(ctx, nil, pause, tp-time.Since(l.info.LastInput)) {
			break
		}
		if _, err := l.call(ctx, &holder.Request{Op: "get"}); err != nil {
			return nil, err
		}
	}
	if err := d.typeLine(ctx, l, sval.String(f, "text")); err != nil {
		return nil, err
	}
	out := map[string]any{"turn": turn, "status": st}
	started := st == "working"
	for until := time.Now().Add(startWindow); !started; {
		s, _, changed := d.terms.state(l)
		if started = s == "working"; started || !d.sleepUntil(ctx, changed, until, startWindow) {
			break
		}
	}
	out["started"] = started
	if w, _ := f["wait"].(bool); w && started {
		out["waited"] = d.waitTurn(ctx, l, turn, deadline)
	} else if w {
		out["waited"] = d.waitedValue(true, "not_started", st, l, turn)
	}
	return d.t.MustStruct("TerminalTurn", out), nil
}

func (d *Daemon) terminalKeys(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalKeys")
	if err != nil {
		return nil, err
	}
	keys := strList(f["keys"])
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: name a key", errInvalid)
	}
	l, err := d.lasting(ctx, f["session"], c)
	if err != nil {
		return nil, err
	}
	s, err := d.screenOf(ctx, l, 0)
	if err != nil {
		return nil, err
	}
	b, err := term.EncodeKeys(keys, s.Modes)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalid, err)
	}
	st, turn, _ := d.terms.state(l)
	if _, err := l.call(ctx, &holder.Request{Op: "write", Data: b}); err != nil {
		return nil, err
	}
	return d.t.MustStruct("TerminalTurn", map[string]any{"turn": turn, "status": st}), nil
}

func (d *Daemon) terminalWait(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalWait")
	if err != nil {
		return nil, err
	}
	l, err := d.lasting(ctx, f["session"], c)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeoutOf(f, waitDefault))
	text := sval.String(f, "output")
	if text == "" {
		st, turn, _ := d.terms.state(l)
		if st == "idle" || !l.live() {
			return d.waitedValue(true, map[bool]string{true: "status", false: "exit"}[l.live()], st, l, turn), nil
		}
		return d.waitTurn(ctx, l, turn, deadline), nil
	}
	from := l.info.Output
	for {
		r, err := l.call(ctx, &holder.Request{Op: "output", From: &from})
		if err != nil {
			return nil, err
		}
		st, turn, _ := d.terms.state(l)
		if strings.Contains(string(term.Plain(r.Data)), text) {
			return d.waitedValue(true, "output", st, l, turn), nil
		}
		if !l.live() {
			return d.waitedValue(true, "exit", st, l, turn), nil
		}
		if !d.sleepUntil(ctx, d.terms.pulse(l), deadline, time.Second) {
			return d.waitedValue(false, "timeout", st, l, turn), nil
		}
	}
}

func (d *Daemon) terminalInterrupt(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalInterrupt")
	if err != nil {
		return nil, err
	}
	l, err := d.lasting(ctx, f["session"], c)
	if err != nil {
		return nil, err
	}
	if !l.live() {
		return nil, fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	// A program that reports its status is stopped like a coding agent.
	agent := l.info.Status != nil || d.terms.isAgent(l.info)
	key := "ctrl+c"
	if agent {
		key = "esc"
	}
	if k := sval.String(f, "key"); k != "" {
		if k != "esc" && k != "ctrl+c" {
			return nil, fmt.Errorf("%w: key is esc or ctrl+c", errInvalid)
		}
		key = k
	}
	s, err := d.screenOf(ctx, l, 0)
	if err != nil {
		return nil, err
	}
	b, _ := term.EncodeKeys([]string{key}, s.Modes)
	fg := 0
	if l.info.Foreground != nil {
		fg = l.info.Foreground.PID
	}
	if _, err := l.call(ctx, &holder.Request{Op: "write", Data: b}); err != nil {
		return nil, err
	}
	outcome := func(o string) (any, error) {
		return d.t.MustStruct("TerminalInterrupted", map[string]any{"outcome": o, "key": key}), nil
	}
	deadline := time.Now().Add(timeoutOf(f, 10*time.Second))
	for {
		if _, err := l.call(ctx, &holder.Request{Op: "get"}); err != nil {
			return nil, err
		}
		st, _, changed := d.terms.state(l)
		switch {
		case !l.live():
			return outcome("exited")
		case agent && st == "idle":
			return outcome("stopped")
		case !agent && l.info.Foreground != nil && l.info.Foreground.PID != fg:
			return outcome("stopped")
		}
		if !d.sleepUntil(ctx, changed, deadline, 100*time.Millisecond) {
			if agent {
				return outcome("still_working")
			}
			return outcome("unknown")
		}
	}
}

func (d *Daemon) terminalPut(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalPut")
	if err != nil {
		return nil, err
	}
	name := sval.String(f, "name")
	if name == "" || strings.ContainsAny(name, "/\x00") || name == "." || name == ".." {
		return nil, fmt.Errorf("%w: a file's name, without folders", errInvalid)
	}
	l, err := d.lasting(ctx, f["session"], c)
	if err != nil {
		return nil, err
	}
	tok, ok := f["data"].(value.Token)
	if !ok {
		return nil, fmt.Errorf("%w: the file's content is a byte stream", errInvalid)
	}
	data, err := io.ReadAll(io.LimitReader(readerCtx{ctx, call.Reader(uint64(tok))}, holder.PutMax+1))
	if err != nil {
		return nil, err
	}
	if len(data) > holder.PutMax {
		return nil, fmt.Errorf("%w: a file put beside a terminal holds at most %d MiB", errInvalid, holder.PutMax>>20)
	}
	r, err := l.call(ctx, &holder.Request{Op: "put", Name: name, Data: data})
	if err != nil {
		return nil, err
	}
	return d.t.MustStruct("TerminalPlaced", map[string]any{"path": r.Path, "bytes": uint64(len(data))}), nil
}

type readerCtx struct {
	ctx context.Context
	r   *session.ByteReader
}

func (r readerCtx) Read(p []byte) (int, error) { return r.r.ReadContext(r.ctx, p) }

func (d *Daemon) terminalLabel(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalLabels")
	if err != nil {
		return nil, err
	}
	labels := sval.StringMap(f["labels"])
	for k := range labels {
		if k == "" || strings.HasPrefix(k, labelPrefix) || strings.ContainsAny(k, "=\x00") {
			return nil, fmt.Errorf("%w: the label %q: keys starting with %s are rookeryd's", errInvalid, k, labelPrefix)
		}
	}
	l, err := d.lasting(ctx, f["session"], c)
	if err != nil {
		return nil, err
	}
	if _, err := l.call(ctx, &holder.Request{Op: "label", Labels: labels}); err != nil {
		return nil, err
	}
	return d.ltermValue(l), nil
}

func (d *Daemon) terminalKeep(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalKeep")
	if err != nil {
		return nil, err
	}
	l, err := d.lasting(ctx, f["session"], c)
	if err != nil {
		return nil, err
	}
	keep, _ := f["keep"].(bool)
	if keep && !l.live() {
		return nil, fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	if _, err := l.call(ctx, &holder.Request{Op: "keep", Keep: keep}); err != nil {
		return nil, err
	}
	return d.ltermValue(l), nil
}

func (d *Daemon) terminalKill(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	l, err := d.lasting(ctx, in, c)
	if err != nil {
		return nil, err
	}
	if _, err := l.call(ctx, &holder.Request{Op: "kill"}); err != nil {
		return nil, err
	}
	return d.ltermValue(l), nil
}
