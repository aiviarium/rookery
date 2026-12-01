//go:build linux

package hostd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

// Lasting terminals are herdr core's. A terminal's session id is derived
// from its core's permanent id and its address there, and who opened it,
// its title and who adopted it are labels on it, so rookeryd keeps nothing
// of its own about them and finds them all again after a restart.

// Labels rookeryd keeps on a terminal.
const (
	labelOwner        = "rookery.owner"
	labelTitle        = "rookery.title"
	labelParticipants = "rookery.participants"
	labelPrefix       = "rookery."
)

const (
	maxTerminalConnections = 64
	hcPutMax               = 8 << 20
	hcReadLines            = 10000
)

// hcTerminal is what rookeryd reads of hc's Terminal.
type hcTerminal struct {
	Address    string            `json:"address"`
	Argv       []string          `json:"argv"`
	Cwd        string            `json:"cwd"`
	State      string            `json:"state"`
	CreatedMs  int64             `json:"created_ms"`
	FinishedMs *int64            `json:"finished_ms"`
	ExitCode   *int              `json:"exit_code"`
	Signal     *int              `json:"signal"`
	Cols       int               `json:"cols"`
	Rows       int               `json:"rows"`
	Labels     map[string]string `json:"labels"`
	Name       *string           `json:"name"`
	Title      string            `json:"title"`
	Template   *string           `json:"template"`
	Keep       bool              `json:"keep"`
	Pid        *int              `json:"pid"`
	Foreground *struct {
		Pid int `json:"pid"`
	} `json:"foreground"`
	Status *struct {
		State    string  `json:"state"`
		Msg      string  `json:"msg"`
		Title    string  `json:"title"`
		App      string  `json:"app"`
		Kind     *string `json:"kind"`
		Progress *int    `json:"progress"`
	} `json:"status"`
	StatusMs *int64 `json:"status_ms"`
}

func (t *hcTerminal) live() bool { return t.State == "live" }

func (t *hcTerminal) participants() []string {
	var out []string
	if o := t.Labels[labelOwner]; o != "" {
		out = append(out, o)
	}
	for _, p := range strings.Fields(t.Labels[labelParticipants]) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// lterm is a lasting terminal as rookeryd found it.
type lterm struct {
	core *hcCore
	conn *hcConn
	t    hcTerminal
}

func (l *lterm) id() [16]byte { return hcID(l.conn.hello.Core.ID, l.t.Address) }

// hcID derives a terminal's session id: a version 4 UUID's layout over a
// hash of its core and its address, which is the terminal's for good.
func hcID(core, address string) [16]byte {
	sum := sha256.Sum256([]byte("rookery-hc\x00" + core + "\x00" + address))
	var id [16]byte
	copy(id[:], sum[:16])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return id
}

type hcRef struct {
	role    string
	address string
}

// terminals holds the cores, the ids rookeryd has seen, and the callers
// that watch the sessions.
type terminals struct {
	d  *Daemon
	mu sync.Mutex
	// cores by role: agent, operator, root.
	cores map[string]*hcCore
	ids   map[[16]byte]hcRef
	subs  map[*hcConn]bool

	wmu      sync.Mutex
	watchers map[*watcher]struct{}

	connections int
}

func newTerminals(d *Daemon) *terminals {
	return &terminals{d: d, cores: map[string]*hcCore{}, ids: map[[16]byte]hcRef{}, subs: map[*hcConn]bool{}, watchers: map[*watcher]struct{}{}}
}

// core is a role's core, made the first time; the role is remembered so
// rookeryd lists its terminals after a restart.
func (ts *terminals) core(role string) *hcCore {
	ts.mu.Lock()
	k := ts.cores[role]
	if k == nil {
		k = &hcCore{d: ts.d, role: role}
		ts.cores[role] = k
	}
	ts.mu.Unlock()
	return k
}

func (ts *terminals) remember(role string) {
	if !slices.Contains(ts.d.hcState().Roles, role) {
		ts.d.setHCState(func(s *hcState) { s.Roles = append(s.Roles, role) })
	}
}

// roles are the cores to look in: the agent's, and those rookeryd started.
func (ts *terminals) roles() []string {
	out := []string{"agent"}
	for _, r := range ts.d.hcState().Roles {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// connected follows a new connection's events for the watchers.
func (ts *terminals) connected(k *hcCore, c *hcConn) {
	ts.mu.Lock()
	if ts.subs[c] {
		ts.mu.Unlock()
		return
	}
	ts.subs[c] = true
	ts.mu.Unlock()
	go ts.follow(k, c)
}

// follow turns a core's events into session events while its connection
// lasts.
func (ts *terminals) follow(k *hcCore, c *hcConn) {
	defer func() {
		ts.mu.Lock()
		delete(ts.subs, c)
		ts.mu.Unlock()
	}()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-c.done; cancel() }()
	defer cancel()
	if !c.hello.has("events.subscribe") {
		return
	}
	ch, err := c.open(ctx, "events.subscribe", map[string]any{}, nil)
	if err != nil {
		return
	}
	defer c.release(ch)
	var buf []byte
	for {
		f, ok := ch.next(ctx)
		if !ok {
			return
		}
		if f.kind != hcData {
			continue
		}
		_ = c.frame(ch.id, hcCredit, binary.LittleEndian.AppendUint32(nil, uint32(len(f.payload))))
		buf = append(buf, f.payload...)
		for {
			i := bytes.IndexByte(buf, '\n')
			if i < 0 {
				break
			}
			line := buf[:i]
			buf = buf[i+1:]
			ts.event(ctx, k, c, line)
		}
	}
}

func (ts *terminals) event(ctx context.Context, k *hcCore, c *hcConn, line []byte) {
	var m struct {
		Method string `json:"method"`
		Params struct {
			Type     string       `json:"type"`
			Terminal string       `json:"terminal"`
			Snapshot []hcTerminal `json:"terminals"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch m.Method {
	case "event":
	case "missed":
		ts.publishSnapshot()
		return
	default:
		return
	}
	addr := m.Params.Terminal
	if addr == "" || strings.Contains(addr, "/") {
		return
	}
	id := hcID(c.hello.Core.ID, addr)
	if m.Params.Type == "removed" {
		ts.mu.Lock()
		delete(ts.ids, id)
		ts.mu.Unlock()
		ts.publish(sessionEvent{kind: "removed", id: id, change: "removed", role: k.role})
		return
	}
	var t hcTerminal
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := c.call(cctx, "terminal.get", map[string]any{"terminal": addr}, &t); err != nil {
		return
	}
	l := &lterm{core: k, conn: c, t: t}
	ts.note(l)
	ts.publish(sessionEvent{kind: "changed", term: l, change: m.Params.Type, role: k.role, participants: t.participants()})
}

func (ts *terminals) note(l *lterm) {
	ts.mu.Lock()
	ts.ids[l.id()] = hcRef{role: l.core.role, address: l.t.Address}
	ts.mu.Unlock()
}

// list is every terminal of the roles' cores that answer.
func (ts *terminals) list(ctx context.Context, roles []string) []*lterm {
	var out []*lterm
	for _, role := range roles {
		k := ts.core(role)
		c, err := k.get(ctx)
		if err != nil {
			continue
		}
		var r struct {
			Terminals []hcTerminal `json:"terminals"`
		}
		if err := c.call(ctx, "terminal.list", map[string]any{"all": true}, &r); err != nil {
			continue
		}
		for _, t := range r.Terminals {
			if strings.Contains(t.Address, "/") {
				continue // another machine's, through hc's own machines
			}
			l := &lterm{core: k, conn: c, t: t}
			ts.note(l)
			out = append(out, l)
		}
	}
	return out
}

// find is the lasting terminal with an id, or nil.
func (ts *terminals) find(ctx context.Context, id [16]byte) *lterm {
	ts.mu.Lock()
	ref, ok := ts.ids[id]
	ts.mu.Unlock()
	if ok {
		k := ts.core(ref.role)
		if c, err := k.get(ctx); err == nil {
			var t hcTerminal
			if err := c.call(ctx, "terminal.get", map[string]any{"terminal": ref.address}, &t); err == nil {
				return &lterm{core: k, conn: c, t: t}
			}
		}
	}
	for _, l := range ts.list(ctx, ts.roles()) {
		if l.id() == id {
			return l
		}
	}
	return nil
}

// restartCores has each core start again on the program an update put in
// place, after root's, which hc update restarted itself.
func (ts *terminals) restartCores(ctx context.Context) {
	ts.mu.Lock()
	cores := make([]*hcCore, 0, len(ts.cores))
	for _, k := range ts.cores {
		cores = append(cores, k)
	}
	ts.mu.Unlock()
	for _, k := range cores {
		if k.role != "root" {
			k.mu.Lock()
			c := k.conn
			k.mu.Unlock()
			if c != nil && c.alive() {
				cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				if err := c.call(cctx, "server.restart", map[string]any{}, nil); err != nil {
					ts.d.log.Warn("restarting a terminal core after its update failed", "account", k.role, "err", err)
				}
				cancel()
			}
		}
		k.drop()
	}
}

// running counts the live terminals of the cores rookeryd is connected to.
func (ts *terminals) running() int {
	ts.mu.Lock()
	cores := make([]*hcCore, 0, len(ts.cores))
	for _, k := range ts.cores {
		cores = append(cores, k)
	}
	ts.mu.Unlock()
	n := 0
	for _, k := range cores {
		k.mu.Lock()
		c := k.conn
		k.mu.Unlock()
		if c == nil || !c.alive() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var r struct {
			Terminals []hcTerminal `json:"terminals"`
		}
		if c.call(ctx, "terminal.list", map[string]any{}, &r) == nil {
			n += len(r.Terminals)
		}
		cancel()
	}
	return n
}

func (ts *terminals) shutdown() {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for _, k := range ts.cores {
		k.mu.Lock()
		if k.conn != nil {
			k.conn.close()
		}
		k.mu.Unlock()
	}
}

// ---- session values

// shared reports whether anyone who may use the host may use a session of
// a role: the agent's sessions are everyone's.
func shared(role string) bool { return role == "agent" }

// mayUse reports whether a caller may use a session.
func (c *caller) mayUse(role string, participants []string) bool {
	return shared(role) || c.root() || slices.Contains(participants, c.Principal)
}

func (d *Daemon) ltermValue(l *lterm) value.Struct {
	t := &l.t
	account := l.core.role
	if a, err := d.resolve(l.core.role); err == nil {
		account = a.Name
	}
	owner := t.Labels[labelOwner]
	if owner == "" {
		owner = "local:" + account
	}
	title := t.Labels[labelTitle]
	if title == "" && t.Name != nil {
		title = *t.Name
	}
	if title == "" {
		title = t.Title
	}
	if title == "" {
		title = strings.Join(t.Argv, " ")
	}
	if len(title) > MaxTitle {
		title = title[:MaxTitle]
	}
	parts := []any{}
	for _, p := range t.participants() {
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		parts = append(parts, owner)
	}
	labels := map[string]any{}
	for k, v := range t.Labels {
		if !strings.HasPrefix(k, labelPrefix) {
			labels[k] = v
		}
	}
	f := map[string]any{"id": value.UUID(l.id()), "kind": d.t.Enum("SessionKind.terminal"), "command": strs(t.Argv), "account": account,
		"owner": owner, "participants": parts, "startedAt": time.UnixMilli(t.CreatedMs), "outputBytes": uint64(0),
		"size": d.termSize(t.Rows, t.Cols), "lasting": true, "labels": labels, "keep": t.Keep}
	if title != "" {
		f["title"] = title
	}
	if t.Cwd != "" {
		f["cwd"] = t.Cwd
	}
	if t.live() {
		f["state"] = d.t.Enum("SessionState.running")
	} else {
		f["state"] = d.t.Enum("SessionState.exited")
	}
	switch {
	case t.ExitCode != nil:
		f["exitCode"] = int64(*t.ExitCode)
	case t.Signal != nil:
		f["exitCode"] = int64(128 + *t.Signal)
	}
	if t.FinishedMs != nil {
		f["endedAt"] = time.UnixMilli(*t.FinishedMs)
	}
	if t.Template != nil && *t.Template != "" {
		f["template"] = *t.Template
	}
	if st := t.Status; st != nil && st.State != "" && t.live() {
		af := map[string]any{"state": st.State}
		if st.Msg != "" {
			af["message"] = st.Msg
		}
		if st.Title != "" {
			af["title"] = st.Title
		}
		if st.App != "" {
			af["app"] = st.App
		}
		if st.Kind != nil && *st.Kind != "" {
			af["blockedOn"] = *st.Kind
		}
		if st.Progress != nil {
			af["progress"] = uint64(max(0, min(100, *st.Progress)))
		}
		if t.StatusMs != nil {
			af["since"] = time.UnixMilli(*t.StatusMs)
		}
		f["agent"] = d.t.MustStruct("TerminalAgent", af)
	}
	return d.t.MustStruct("Session", f)
}

// ---- opening

// openLasting starts a terminal in a role's core. It answers nil, nil when
// there is no core to start it in, and the caller falls back to rookeryd's
// own terminal.
func (d *Daemon) openLasting(ctx context.Context, role string, sp spec, extra map[string]any) (*lterm, error) {
	k := d.terms.core(role)
	c, err := k.get(ctx)
	if err != nil {
		if extra != nil {
			return nil, err
		}
		d.log.Warn("no terminal core: the terminal ends with rookeryd", "err", err)
		return nil, nil
	}
	d.terms.remember(role)
	a, err := d.resolve(role)
	if err != nil {
		return nil, err
	}
	labels := map[string]string{labelOwner: sp.owner}
	if sp.title != "" {
		labels[labelTitle] = sp.title
	}
	for k, v := range sval.StringMap(extra["labels"]) {
		labels[k] = v
	}
	cwd := sp.cwd
	if cwd == "" {
		cwd = a.Home
	}
	env := map[string]string{}
	for k, v := range sp.steps[0].env {
		env[k] = v
	}
	p := map[string]any{"cwd": cwd, "env": env, "labels": labels, "no_parent": true, "no_notify": true,
		"size": map[string]any{"cols": sp.cols, "rows": sp.rows}}
	argv := sp.command
	if len(argv) > 0 {
		p["argv"] = argv
	}
	for k, v := range extra {
		if k != "labels" {
			p[k] = v
		}
	}
	var t hcTerminal
	if err := c.call(ctx, "terminal.run", p, &t); err != nil {
		return nil, err
	}
	l := &lterm{core: k, conn: c, t: t}
	d.terms.note(l)
	if sp.timeout > 0 {
		addr := t.Address
		time.AfterFunc(sp.timeout, func() {
			cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = k.call(cctx, "terminal.kill", map[string]any{"terminal": addr}, nil)
		})
	}
	if len(sp.input) > 0 {
		_ = d.typeInto(ctx, l, sp.input)
	}
	return l, nil
}

// ---- the per-session methods on lasting terminals

// hcAttach opens an attach on rookeryd's connection; close it with
// endAttach.
func hcAttach(ctx context.Context, l *lterm, cols, rows int, observe bool) (*hcChannel, error) {
	return l.conn.open(ctx, "terminal.attach", map[string]any{"terminal": l.t.Address, "cols": cols, "rows": rows, "observe": observe,
		"resize_notifications": true}, nil)
}

func endAttach(l *lterm, ch *hcChannel) {
	_ = l.conn.frame(ch.id, hcClose, nil)
	l.conn.release(ch)
}

func termSizeOf(l *lterm) (int, int) {
	cols, rows := l.t.Cols, l.t.Rows
	if cols <= 0 {
		cols = defaultCols
	}
	if rows <= 0 {
		rows = defaultRows
	}
	return cols, rows
}

// typeInto writes bytes into a live terminal through a short attach that
// keeps its size, since hc types only through an attach.
func (d *Daemon) typeInto(ctx context.Context, l *lterm, b []byte) error {
	if !l.t.live() {
		return fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	cols, rows := termSizeOf(l)
	ch, err := hcAttach(ctx, l, cols, rows, false)
	if err != nil {
		return err
	}
	defer endAttach(l, ch)
	for len(b) > 0 {
		n := min(len(b), readChunk)
		if err := l.conn.frame(ch.id, hcData, b[:n]); err != nil {
			return fmt.Errorf("%w: the terminal core: %v", errUnavailable, err)
		}
		b = b[n:]
	}
	return nil
}

// resizeLasting gives a terminal a size: an attach at that size takes it.
func (d *Daemon) resizeLasting(ctx context.Context, l *lterm, rows, cols int) error {
	if !l.t.live() {
		return fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	ch, err := hcAttach(ctx, l, cols, rows, false)
	if err != nil {
		return err
	}
	_ = l.conn.frame(ch.id, hcResize, sizeFrame(cols, rows))
	endAttach(l, ch)
	return nil
}

func sizeFrame(cols, rows int) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint16(b, uint16(cols))
	binary.LittleEndian.PutUint16(b[2:], uint16(rows))
	return b
}

// readLasting is a terminal's screen with lines of history above it.
func readLasting(ctx context.Context, l *lterm, history int) (string, error) {
	var r struct {
		Text string `json:"text"`
	}
	if err := l.core.call(ctx, "terminal.read", map[string]any{"terminal": l.t.Address, "lines": history}, &r); err != nil {
		return "", err
	}
	return r.Text, nil
}

// attachLasting joins a terminal: the core's attach, its frames turned
// into the output stream, typing, and the viewer's control frames.
func (d *Daemon) attachLasting(ctx context.Context, call *session.ServerCall, f map[string]any, l *lterm) (any, error) {
	readOnly, _ := f["readOnly"].(bool)
	if !l.t.live() {
		// A finished terminal has its screen and history.
		text, err := readLasting(ctx, l, hcReadLines)
		if err != nil {
			return nil, err
		}
		if err := call.Respond(ctx, d.t.MustStruct("Attached", map[string]any{"session": d.ltermValue(l), "offset": uint64(0), "output": value.Token(1)})); err != nil {
			return nil, err
		}
		w := call.Writer(ctx, 1)
		if _, err := w.Write([]byte(strings.ReplaceAll(text, "\n", "\r\n"))); err != nil {
			return nil, err
		}
		return nil, w.Close()
	}
	cols, rows := termSizeOf(l)
	if sz, ok := f["size"]; ok && sz != nil {
		tf, _ := d.t.Fields("TermSize", sz)
		rows, cols = clampSize(sval.Uint(tf, "rows"), rows), clampSize(sval.Uint(tf, "cols"), cols)
	}
	ch, err := hcAttach(ctx, l, cols, rows, readOnly)
	if err != nil {
		return nil, err
	}
	defer endAttach(l, ch)
	if err := call.Respond(ctx, d.t.MustStruct("Attached", map[string]any{"session": d.ltermValue(l), "offset": uint64(0), "output": value.Token(1)})); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if tok, ok := f["input"].(value.Token); ok && !readOnly {
		go func() {
			r := call.Reader(uint64(tok))
			buf := make([]byte, readChunk)
			for {
				n, err := r.ReadContext(ctx, buf)
				if n > 0 {
					if l.conn.frame(ch.id, hcData, buf[:n]) != nil {
						return
					}
				}
				if err != nil {
					return
				}
			}
		}()
	}
	if tok, ok := f["control"].(value.Token); ok {
		go d.pumpControl(ctx, call.Reader(uint64(tok)), l, ch, readOnly)
	}
	w := call.Writer(ctx, 1)
	for {
		fr, ok := ch.next(ctx)
		if !ok {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, w.Close()
		}
		switch fr.kind {
		case hcData:
			if _, err := w.Write(fr.payload); err != nil {
				return nil, err
			}
			// What reached the caller may be followed by as much more.
			_ = l.conn.frame(ch.id, hcCredit, binary.LittleEndian.AppendUint32(nil, uint32(len(fr.payload))))
		case hcClose:
			return nil, w.Close()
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

func (d *Daemon) pumpControl(ctx context.Context, r *session.ByteReader, l *lterm, ch *hcChannel, readOnly bool) {
	readControl(ctx, r, func(kind byte, p []byte) {
		switch {
		case kind == controlResize && len(p) >= 4 && !readOnly:
			_ = l.conn.frame(ch.id, hcResize, p[:4])
		case kind == controlFocus && len(p) >= 1:
			_ = l.conn.frame(ch.id, hcFocus, p[:1])
		case kind == controlReply && !readOnly:
			_ = l.conn.frame(ch.id, hcAutoInput, p)
		}
	})
}

// pumpLocalControl applies an attach's control frames to a terminal that
// ends with rookeryd: resizes and the emulator's replies; focus means
// nothing to it.
func pumpLocalControl(ctx context.Context, r *session.ByteReader, s *hsession, readOnly bool) {
	readControl(ctx, r, func(kind byte, p []byte) {
		if readOnly {
			return
		}
		switch {
		case kind == controlResize && len(p) >= 4:
			cols, rows := binary.LittleEndian.Uint16(p[0:2]), binary.LittleEndian.Uint16(p[2:4])
			_ = s.resize(clampSize(uint64(rows), defaultRows), clampSize(uint64(cols), defaultCols))
		case kind == controlReply:
			_, _ = s.writeIn(p)
		}
	})
}

// signalLasting sends a signal to the program in the foreground of a
// terminal, or to its own program.
func signalLasting(l *lterm, sig syscall.Signal) error {
	if !l.t.live() {
		return fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	if fg := l.t.Foreground; fg != nil && fg.Pid > 0 {
		return syscall.Kill(-fg.Pid, sig)
	}
	if l.t.Pid != nil && *l.t.Pid > 0 {
		return syscall.Kill(*l.t.Pid, sig)
	}
	return fmt.Errorf("%w: the terminal runs no program now", errPrecondition)
}

// closeLasting ends a terminal's program and removes it.
func closeLasting(ctx context.Context, l *lterm) error {
	if l.t.live() {
		if err := l.core.call(ctx, "terminal.kill", map[string]any{"terminal": l.t.Address}, nil); err != nil && !errors.Is(err, errNotFound) {
			return err
		}
	}
	if err := l.core.call(ctx, "terminal.rm", map[string]any{"terminal": l.t.Address}, nil); err != nil && !errors.Is(err, errNotFound) {
		return err
	}
	return nil
}

func adoptLasting(ctx context.Context, l *lterm, principal string) error {
	if slices.Contains(l.t.participants(), principal) {
		return nil
	}
	ps := strings.TrimSpace(l.t.Labels[labelParticipants] + " " + principal)
	return l.core.call(ctx, "terminal.label", map[string]any{"terminal": l.t.Address, "labels": map[string]string{labelParticipants: ps}}, &l.t)
}

// ---- the Terminals service

// lasting finds a lasting terminal the caller may use.
func (d *Daemon) lasting(ctx context.Context, v any, c *caller) (*lterm, error) {
	id, err := d.sessionID(v)
	if err != nil {
		return nil, err
	}
	l := d.terms.find(ctx, id)
	if l == nil || !c.mayUse(l.core.role, l.t.participants()) {
		if s, _ := d.sessions.get(id, c, false); s != nil {
			return nil, fmt.Errorf("%w: the session ends with rookeryd: the Terminals methods work on lasting terminals", errPrecondition)
		}
		return nil, fmt.Errorf("%w: no session %s", errNotFound, uuidString(id))
	}
	return l, nil
}

func (d *Daemon) terminalsStatus(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	return d.terminalsStatusValue(ctx), nil
}

func (d *Daemon) terminalsStatusValue(ctx context.Context) value.Struct {
	st := d.hcState()
	f := map[string]any{"available": false, "managed": d.hcManaged(), "path": d.hcPath(), "missing": []any{}}
	if st.Minimum != "" {
		f["minimum"] = st.Minimum
	}
	if !st.CheckedAt.IsZero() {
		f["checkedAt"] = st.CheckedAt
	}
	problem := st.Problem
	if c, err := d.terms.core("agent").get(ctx); err != nil {
		problem = message(err, errUnavailable)
	} else {
		f["available"] = true
		f["version"] = c.hello.Version
		f["generation"] = uint64(c.hello.Generation)
		f["missing"] = strs(c.hello.missing())
		if st.Minimum != "" && versionLess(c.hello.Version, st.Minimum) && problem == "" {
			problem = fmt.Sprintf("the terminal core is %s, older than %s", c.hello.Version, st.Minimum)
		}
	}
	if problem != "" {
		f["problem"] = problem
	}
	return d.t.MustStruct("TerminalsStatus", f)
}

func (d *Daemon) terminalTemplates(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	var r struct {
		Templates []struct {
			Name        string  `json:"name"`
			Description string  `json:"description"`
			Command     string  `json:"command"`
			Error       *string `json:"error"`
		} `json:"templates"`
	}
	if err := d.terms.core("agent").call(ctx, "templates.list", nil, &r); err != nil {
		return nil, err
	}
	out := []any{}
	for _, t := range r.Templates {
		f := map[string]any{"name": t.Name, "description": t.Description, "command": t.Command}
		if t.Error != nil && *t.Error != "" {
			f["error"] = *t.Error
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
	tmpl, task := sval.String(f, "template"), sval.String(f, "task")
	if tmpl != "" {
		if len(argv) > 0 {
			return nil, fmt.Errorf("%w: give a template or a command, not both", errInvalid)
		}
		argv = []string{tmpl}
	}
	if task != "" {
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
	if sp.title == "" && tmpl != "" {
		sp.title = tmpl
	}
	keep, _ := f["keep"].(bool)
	extra := map[string]any{"labels": anyMap(labels), "keep": keep}
	l, err := d.openLasting(ctx, "agent", sp, extra)
	if err != nil {
		return nil, err
	}
	return d.ltermValue(l), nil
}

func anyMap(m map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func secondsOf(ms uint64) any {
	if ms == 0 {
		return nil
	}
	return float64(ms) / 1000
}

type hcWaited struct {
	Ended    bool    `json:"ended"`
	Reason   string  `json:"reason"`
	Status   *string `json:"status"`
	ExitCode *int    `json:"exit_code"`
	Signal   *int    `json:"signal"`
	Turn     uint64  `json:"turn"`
}

func (d *Daemon) waitedValue(w *hcWaited) value.Struct {
	f := map[string]any{"ended": w.Ended, "reason": w.Reason, "turn": w.Turn}
	if w.Status != nil {
		f["status"] = *w.Status
	}
	switch {
	case w.ExitCode != nil:
		f["exitCode"] = int64(*w.ExitCode)
	case w.Signal != nil:
		f["exitCode"] = int64(128 + *w.Signal)
	}
	return d.t.MustStruct("TerminalWaited", f)
}

type hcTurn struct {
	Turn    uint64    `json:"turn"`
	Status  *string   `json:"status"`
	Started *bool     `json:"started"`
	Wait    *hcWaited `json:"wait"`
}

func (d *Daemon) turnValue(t *hcTurn) value.Struct {
	f := map[string]any{"turn": t.Turn}
	if t.Status != nil {
		f["status"] = *t.Status
	}
	if t.Started != nil {
		f["started"] = *t.Started
	}
	if t.Wait != nil {
		f["waited"] = d.waitedValue(t.Wait)
	}
	return d.t.MustStruct("TerminalTurn", f)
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
	p := map[string]any{"terminal": l.t.Address, "text": sval.String(f, "text")}
	if force, _ := f["force"].(bool); force {
		p["force"] = true
	}
	if w, _ := f["wait"].(bool); w {
		p["wait"] = true
	}
	if s := sval.String(f, "onlyIf"); s != "" {
		if s != "idle" && s != "working" {
			return nil, fmt.Errorf("%w: onlyIf is idle or working", errInvalid)
		}
		p["if"] = s
	}
	if t := secondsOf(sval.Uint(f, "timeoutMs")); t != nil {
		p["timeout"] = t
	}
	var r hcTurn
	if err := l.core.call(ctx, "terminal.send", p, &r); err != nil {
		return nil, err
	}
	return d.turnValue(&r), nil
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
	var r hcTurn
	if err := l.core.call(ctx, "terminal.keys", map[string]any{"terminal": l.t.Address, "keys": keys}, &r); err != nil {
		return nil, err
	}
	return d.turnValue(&r), nil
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
	p := map[string]any{"terminal": l.t.Address}
	if o := sval.String(f, "output"); o != "" {
		p["output"] = o
	}
	if t := secondsOf(sval.Uint(f, "timeoutMs")); t != nil {
		p["timeout"] = t
	}
	var r hcWaited
	if err := l.core.call(ctx, "terminal.wait", p, &r); err != nil {
		return nil, err
	}
	return d.waitedValue(&r), nil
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
	p := map[string]any{"terminal": l.t.Address}
	if t := secondsOf(sval.Uint(f, "timeoutMs")); t != nil {
		p["timeout"] = t
	}
	var r struct {
		Outcome string `json:"outcome"`
		Key     string `json:"key"`
	}
	if err := l.core.call(ctx, "terminal.interrupt", p, &r); err != nil {
		return nil, err
	}
	return d.t.MustStruct("TerminalInterrupted", map[string]any{"outcome": r.Outcome, "key": r.Key}), nil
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
	data, err := io.ReadAll(io.LimitReader(readerCtx{ctx, call.Reader(uint64(tok))}, hcPutMax+1))
	if err != nil {
		return nil, err
	}
	if len(data) > hcPutMax {
		return nil, fmt.Errorf("%w: a file put beside a terminal holds at most %d MiB", errInvalid, hcPutMax>>20)
	}
	var r struct {
		Path  string `json:"path"`
		Bytes uint64 `json:"bytes"`
	}
	if err := l.core.call(ctx, "terminal.put", map[string]any{"terminal": l.t.Address, "name": name, "data": base64.StdEncoding.EncodeToString(data)}, &r); err != nil {
		return nil, err
	}
	return d.t.MustStruct("TerminalPlaced", map[string]any{"path": r.Path, "bytes": r.Bytes}), nil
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
	if err := l.core.call(ctx, "terminal.label", map[string]any{"terminal": l.t.Address, "labels": labels}, &l.t); err != nil {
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
	if err := l.core.call(ctx, "terminal.keep", map[string]any{"terminal": l.t.Address, "keep": keep}, &l.t); err != nil {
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
	if l.t.live() {
		if err := l.core.call(ctx, "terminal.kill", map[string]any{"terminal": l.t.Address}, &l.t); err != nil {
			return nil, err
		}
	}
	return d.ltermValue(l), nil
}

func (d *Daemon) terminalsUpdate(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalsUpdate")
	if err != nil {
		return nil, err
	}
	if err := d.updateHC(ctx, sval.String(f, "atLeast")); err != nil {
		return nil, err
	}
	return d.terminalsStatusValue(ctx), nil
}

// connectTerminals is the raw pass-through: it runs `hc connect` as the
// account and relays its stdio, hc's own protocol, unchanged.
func (d *Daemon) connectTerminals(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalsConnect")
	if err != nil {
		return nil, err
	}
	role := roleOf(sval.String(f, "account"))
	if _, err := d.resolve(role); err != nil {
		return nil, err
	}
	prog, err := d.hcProgram()
	if err != nil {
		return nil, err
	}
	ts := d.terms
	ts.mu.Lock()
	if ts.connections >= maxTerminalConnections {
		ts.mu.Unlock()
		return nil, fmt.Errorf("%w: %d terminal core connections already open on this host", errExhausted, maxTerminalConnections)
	}
	ts.connections++
	ts.mu.Unlock()
	defer func() {
		ts.mu.Lock()
		ts.connections--
		ts.mu.Unlock()
	}()
	k := ts.core(role)
	if _, err := k.get(ctx); err != nil {
		return nil, err
	}
	a, _ := d.resolve(role)
	cmd, err := k.command(prog, a)
	if err != nil {
		return nil, err
	}
	var stderr tail
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: hc: %v", errUnavailable, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		// The connection ends with the call; the core and its terminals stay.
		select {
		case <-ctx.Done():
			_ = in.Close()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
			}
		case <-done:
		}
	}()
	if tok, ok := f["data"].(value.Token); ok {
		go func() {
			r := call.Reader(uint64(tok))
			buf := make([]byte, readChunk)
			for {
				n, err := r.ReadContext(ctx, buf)
				if n > 0 {
					if _, werr := in.Write(buf[:n]); werr != nil {
						return
					}
				}
				if err != nil {
					_ = in.Close()
					return
				}
			}
		}()
	}
	w := call.Writer(ctx, 0)
	_, cerr := io.Copy(w, out)
	werr := cmd.Wait()
	close(done)
	if cerr != nil && ctx.Err() == nil {
		return nil, cerr
	}
	if werr != nil && ctx.Err() == nil {
		return nil, fmt.Errorf("%w: hc ended: %v: %s", errUnavailable, werr, stderr.String())
	}
	return nil, w.Close()
}

// ---- watching

// sessionEvent is a change for the watchers.
type sessionEvent struct {
	kind         string // snapshot, changed, removed
	term         *lterm
	local        *hsession
	id           [16]byte
	change       string
	role         string
	participants []string
}

type watcher struct {
	c  *caller
	ch chan sessionEvent
	// lost is set when the watcher fell behind; it gets a new snapshot.
	lost bool
}

func (ts *terminals) publish(ev sessionEvent) {
	ts.wmu.Lock()
	defer ts.wmu.Unlock()
	for w := range ts.watchers {
		if !w.c.mayUse(ev.role, ev.participants) {
			continue
		}
		select {
		case w.ch <- ev:
		default:
			w.lost = true
		}
	}
}

func (ts *terminals) publishSnapshot() {
	ts.wmu.Lock()
	defer ts.wmu.Unlock()
	for w := range ts.watchers {
		w.lost = true
		select {
		case w.ch <- sessionEvent{kind: "snapshot"}:
		default:
		}
	}
}

// localChanged tells the watchers about one of rookeryd's own sessions.
func (d *Daemon) localChanged(s *hsession, kind, change string) {
	if d.terms == nil {
		return
	}
	s.mu.Lock()
	parts := slices.Clone(s.participants)
	s.mu.Unlock()
	d.terms.publish(sessionEvent{kind: kind, local: s, id: s.id, change: change, role: s.role, participants: parts})
}

func (d *Daemon) watchSessions(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	w := &watcher{c: c, ch: make(chan sessionEvent, 256)}
	ts := d.terms
	ts.wmu.Lock()
	ts.watchers[w] = struct{}{}
	ts.wmu.Unlock()
	defer func() {
		ts.wmu.Lock()
		delete(ts.watchers, w)
		ts.wmu.Unlock()
	}()
	snapshot := func() error {
		ts.wmu.Lock()
		w.lost = false
		ts.wmu.Unlock()
		all := d.visibleSessions(ctx, c, false)
		return call.Send(ctx, d.t.MustStruct("SessionEvent", map[string]any{"kind": d.t.Enum("SessionEventKind.snapshot"), "sessions": all}))
	}
	if err := snapshot(); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case ev := <-w.ch:
			ts.wmu.Lock()
			lost := w.lost
			ts.wmu.Unlock()
			if lost || ev.kind == "snapshot" {
				if err := snapshot(); err != nil {
					return nil, err
				}
				continue
			}
			f := map[string]any{"kind": d.t.Enum("SessionEventKind." + ev.kind), "sessions": []any{}}
			if ev.change != "" {
				f["change"] = ev.change
			}
			switch {
			case ev.kind == "removed":
				f["removed"] = value.UUID(ev.id)
			case ev.term != nil:
				f["sessions"] = []any{d.ltermValue(ev.term)}
			case ev.local != nil:
				f["sessions"] = []any{d.sessionValue(ev.local)}
			}
			if err := call.Send(ctx, d.t.MustStruct("SessionEvent", f)); err != nil {
				return nil, err
			}
		}
	}
}

// visibleSessions are the sessions a caller may use, oldest first: all,
// for listAll, regardless.
func (d *Daemon) visibleSessions(ctx context.Context, c *caller, all bool) []any {
	type row struct {
		at time.Time
		v  value.Struct
	}
	var rows []row
	for _, s := range d.sessions.list(c, all) {
		rows = append(rows, row{s.startedAt, d.sessionValue(s)})
	}
	for _, l := range d.terms.list(ctx, d.terms.roles()) {
		if all || c.mayUse(l.core.role, l.t.participants()) {
			rows = append(rows, row{time.UnixMilli(l.t.CreatedMs), d.ltermValue(l)})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].at.Before(rows[j].at) })
	out := []any{}
	for _, r := range rows {
		out = append(out, r.v)
	}
	return out
}
