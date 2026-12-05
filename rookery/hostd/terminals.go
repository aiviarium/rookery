//go:build linux

package hostd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"

	"github.com/aiviarium/rookery/rookery/term/holder"
	"github.com/aiviarium/rookery/rookery/term/tui"
)

// Terminals outlive rookeryd. Each account terminals run as has a terminal
// holder (rookery/term/holder): the rookery program run as that account,
// which owns the PTYs, their programs and their emulators. On a host
// rookeryd starts it as a transient systemd unit of its own, so neither a
// restart of rookeryd nor an update of it touches it; rookeryd finds it
// again on its socket, in a folder only root and the account reach. Who
// opened a terminal, its title and who adopted it are labels on it, so
// rookeryd keeps nothing of its own about terminals.
//
// A holder keeps the program it started from until it holds no terminals:
// rookeryd then has it quit and starts the current one.

// Labels rookeryd keeps on a terminal.
const (
	labelOwner        = "rookery.owner"
	labelTitle        = "rookery.title"
	labelParticipants = "rookery.participants"
	labelTemplate     = "rookery.template"
	labelPrefix       = "rookery."
)

// Holders' folders, and how long one has to come up.
const (
	TerminalsDir   = SocketDir + "/terminals"
	HolderUnit     = "rookery-terminals-"
	holderStartup  = 15 * time.Second
	holderCallTime = 30 * time.Second
	// SettleAfter is how long a terminal is quiet before its program is
	// counted idle.
	SettleAfter = 2 * time.Second
)

// termRoles are the accounts terminals run as, by role.
var termRoles = []string{"agent", "operator", "root"}

// agentApps are coding agents' process names: a terminal whose
// foreground program is one is shown as an agent, working while it
// writes and idle once quiet.
var agentApps = map[string]bool{"claude": true, "codex": true, "opencode": true, "gemini": true, "aider": true, "goose": true,
	"amp": true, "crush": true, "cursor-agent": true, "copilot": true, "qwen": true, "pi": true}

// terminals reaches the holders and tells the watchers of changes.
type terminals struct {
	d *Daemon

	// lmu serializes reaching and starting holders, which takes a while;
	// mu guards the maps.
	lmu   sync.Mutex
	mu    sync.Mutex
	links map[string]*holderLink // by role
	where map[[16]byte]string    // a terminal's role
	act   map[[16]byte]*activity
	trees map[[16]byte]*tree
	lib   *tui.Library
	libAt time.Time

	wmu      sync.Mutex
	watchers map[*watcher]struct{}

	ctx    context.Context
	cancel context.CancelFunc
}

func newTerminals(d *Daemon) *terminals {
	ctx, cancel := context.WithCancel(context.Background())
	return &terminals{d: d, links: map[string]*holderLink{}, where: map[[16]byte]string{}, act: map[[16]byte]*activity{},
		trees: map[[16]byte]*tree{}, watchers: map[*watcher]struct{}{}, ctx: ctx, cancel: cancel}
}

func (ts *terminals) shutdown() {
	ts.cancel()
	ts.mu.Lock()
	trees := ts.trees
	ts.trees = map[[16]byte]*tree{}
	ts.mu.Unlock()
	for _, t := range trees {
		t.close()
	}
}

// profiles is the host's library of terminal profiles, read again at most
// every few seconds, as it is asked for whenever a session is shown.
func (ts *terminals) profiles() *tui.Library {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.lib == nil || time.Since(ts.libAt) > 5*time.Second {
		ts.lib, ts.libAt = ts.library(), time.Now()
	}
	return ts.lib
}

// holderLink is rookeryd's connection to one holder: its client, what it
// said of itself, and the events it follows.
type holderLink struct {
	role   string
	client *holder.Client
	hello  holder.Hello
	done   chan struct{} // closed when its events end
}

func (l *holderLink) alive() bool {
	select {
	case <-l.done:
		return false
	default:
		return true
	}
}

// dir is a role's holder's folder. In single mode it is under the state
// folder, or under the temporary folder when that would make the socket's
// path too long for a Unix socket.
func (ts *terminals) dir(role string) string {
	if !ts.d.layout.Single {
		return filepath.Join(TerminalsDir, role)
	}
	dir := filepath.Join(ts.d.layout.State, "terminals", role)
	if len(dir)+len(holder.SocketName)+1 > 100 {
		sum := sha256.Sum256([]byte(ts.d.layout.State))
		dir = filepath.Join(os.TempDir(), "rookeryd-"+hex.EncodeToString(sum[:6]), role)
	}
	return dir
}

// link is a role's holder, started when start is set and none answers.
// Without one it answers nil and no error.
func (ts *terminals) link(ctx context.Context, role string, start bool) (*holderLink, error) {
	if l := ts.cached(role); l != nil {
		return l, nil
	}
	ts.lmu.Lock()
	defer ts.lmu.Unlock()
	if l := ts.cached(role); l != nil {
		return l, nil
	}
	c := &holder.Client{Socket: filepath.Join(ts.dir(role), holder.SocketName)}
	h, err := hello(ctx, c)
	if err == nil && h.Terminals == 0 && h.Build != ts.d.buildHex() {
		// An idle holder of another build quits, and this one's starts.
		_, _ = c.Do(ctx, &holder.Request{Op: "quit"})
		h, err = nil, errors.New("retired")
		ts.waitGone(ctx, c)
	}
	if err != nil {
		if !start {
			return nil, nil
		}
		if err := ts.spawn(ctx, role); err != nil {
			return nil, err
		}
		if h, err = ts.waitReady(ctx, c); err != nil {
			return nil, err
		}
	}
	if h.Protocol != holder.Protocol {
		return nil, fmt.Errorf("%w: the terminal holder of %s speaks protocol %d, rookeryd %d; its terminals keep running, but rookeryd cannot reach them",
			errUnavailable, role, h.Protocol, holder.Protocol)
	}
	l := &holderLink{role: role, client: c, hello: *h, done: make(chan struct{})}
	ev, err := c.Events(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: the terminal holder of %s: %v", errUnavailable, role, err)
	}
	ts.mu.Lock()
	ts.links[role] = l
	ts.mu.Unlock()
	go ts.follow(l, ev)
	return l, nil
}

// retire has a holder of another build quit once it holds no terminals;
// the next terminal starts one of rookeryd's build.
func (ts *terminals) retire(l *holderLink) {
	ctx, cancel := context.WithTimeout(ts.ctx, holderCallTime)
	defer cancel()
	ts.lmu.Lock()
	defer ts.lmu.Unlock()
	if h, err := hello(ctx, l.client); err != nil || h.Terminals > 0 {
		return
	}
	if _, err := l.client.Do(ctx, &holder.Request{Op: "quit"}); err == nil {
		ts.d.log.Info("a terminal holder of an earlier build quit", "account", l.role, "version", l.hello.Version)
		ts.waitGone(ctx, l.client)
	}
}

func (ts *terminals) cached(role string) *holderLink {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if l := ts.links[role]; l != nil && l.alive() {
		return l
	}
	return nil
}

func hello(ctx context.Context, c *holder.Client) (*holder.Hello, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, err := c.Do(ctx, &holder.Request{Op: "hello"})
	if err != nil {
		return nil, err
	}
	return r.Hello, nil
}

func (ts *terminals) waitReady(ctx context.Context, c *holder.Client) (*holder.Hello, error) {
	deadline := time.Now().Add(holderStartup)
	for {
		h, err := hello(ctx, c)
		if err == nil {
			return h, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: the terminal holder did not answer on %s within %s: %v (journalctl -u '%s*')",
				errUnavailable, c.Socket, holderStartup, err, HolderUnit)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// waitGone waits a moment for a holder that quit to let go of its socket.
func (ts *terminals) waitGone(ctx context.Context, c *holder.Client) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if _, err := hello(ctx, c); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// spawn starts a role's holder: as a transient unit of systemd's on a
// host, a process of its own session in single mode, or Options.Holder.
func (ts *terminals) spawn(ctx context.Context, role string) error {
	d := ts.d
	a, err := d.resolve(role)
	if err != nil {
		return err
	}
	dir := ts.dir(role)
	if err := ts.prepare(dir, a); err != nil {
		return err
	}
	if d.o.Holder != nil {
		return d.o.Holder(role, dir, d.buildHex())
	}
	prog, err := d.program()
	if err != nil {
		return err
	}
	if d.o.Program == "" && strings.HasSuffix(prog, ".test") {
		// A test binary started as the holder would run its tests again.
		return fmt.Errorf("%w: %s is a test binary, not the rookery program: give hostd.Options a Holder", errUnavailable, prog)
	}
	args := []string{prog, "terminals-holder", "--dir", dir, "--build", d.buildHex()}
	if d.systemd() {
		unit := HolderUnit + role
		// A unit left failed by an earlier holder keeps its name taken.
		_, _ = d.systemctl(ctx, "systemctl", "reset-failed", unit+".service")
		run := []string{"--unit=" + unit, "--description=Rookery's terminals as " + a.Name, "--collect", "--quiet",
			"--uid=" + strconv.FormatUint(uint64(a.UID), 10), "--gid=" + strconv.FormatUint(uint64(a.GID), 10),
			"--working-directory=" + a.Home, "--"}
		if _, err := d.systemctl(ctx, "systemd-run", append(run, args...)...); err != nil {
			return fmt.Errorf("%w: starting the terminal holder: %v", errUnavailable, err)
		}
		return nil
	}
	logf, err := os.OpenFile(filepath.Join(dir, "holder.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr, cmd.Dir = logf, logf, a.Home
	// A session of its own: what ends rookeryd's does not reach it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%w: starting the terminal holder: %v", errUnavailable, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// prepare makes a holder's folder: the account's, in a parent others may
// pass through but not list.
func (ts *terminals) prepare(dir string, a *Account) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o711); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if !ts.d.layout.Single && os.Getuid() == 0 {
		if a.UID > math.MaxInt32 || a.GID > math.MaxInt32 {
			return fmt.Errorf("%w: the account %s has the uid %d and gid %d", errInvalid, a.Name, a.UID, a.GID)
		}
		if err := os.Chown(dir, int(a.UID), int(a.GID)); err != nil {
			return err
		}
	}
	return os.Chmod(dir, 0o700)
}

// buildHex is the build rookeryd runs, which it starts holders with.
func (d *Daemon) buildHex() string {
	b, err := d.build()
	if err != nil {
		return d.o.Version
	}
	return hex.EncodeToString(b)
}

// lterm is a terminal as rookeryd found it in its holder.
type lterm struct {
	link *holderLink
	info *holder.Info
}

func (l *lterm) role() string { return l.link.role }

func (l *lterm) id() [16]byte {
	id, _ := parseUUID(l.info.ID)
	return id
}

func (l *lterm) live() bool { return l.info.Running() }

func (l *lterm) participants() []string {
	var out []string
	if o := l.info.Labels[labelOwner]; o != "" {
		out = append(out, o)
	}
	for _, p := range strings.Fields(l.info.Labels[labelParticipants]) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// call makes a request of a terminal's holder and keeps what it answers
// of the terminal.
func (l *lterm) call(ctx context.Context, req *holder.Request) (*holder.Response, error) {
	req.ID = l.info.ID
	ctx, cancel := context.WithTimeout(ctx, holderCallTime)
	defer cancel()
	r, err := l.link.client.Do(ctx, req)
	if err != nil {
		return nil, holderErr(err)
	}
	if r.Info != nil {
		l.info = r.Info
	}
	return r, nil
}

// holderErr gives a holder's error one of rookeryd's.
func holderErr(err error) error {
	switch {
	case errors.Is(err, holder.ErrNotFound):
		return fmt.Errorf("%w: %v", errNotFound, err)
	case errors.Is(err, holder.ErrInvalid):
		return fmt.Errorf("%w: %v", errInvalid, err)
	case errors.Is(err, holder.ErrPrecondition):
		return fmt.Errorf("%w: %v", errPrecondition, err)
	case errors.Is(err, holder.ErrExhausted):
		return fmt.Errorf("%w: %v", errExhausted, err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	var he *holder.Error
	if errors.As(err, &he) {
		return err
	}
	return fmt.Errorf("%w: the terminal holder: %v", errUnavailable, err)
}

func parseUUID(s string) ([16]byte, error) {
	var id [16]byte
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != 16 {
		return id, fmt.Errorf("%w: %q is not a UUID", errInvalid, s)
	}
	copy(id[:], b)
	return id, nil
}

// list is every terminal of the holders that run.
func (ts *terminals) list(ctx context.Context) []*lterm {
	var out []*lterm
	for _, role := range termRoles {
		l, err := ts.link(ctx, role, false)
		if err != nil || l == nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, holderCallTime)
		r, err := l.client.Do(cctx, &holder.Request{Op: "list"})
		cancel()
		if err != nil {
			continue
		}
		for i := range r.Terminals {
			t := &lterm{link: l, info: &r.Terminals[i]}
			ts.note(t)
			out = append(out, t)
		}
	}
	return out
}

func (ts *terminals) note(l *lterm) {
	ts.mu.Lock()
	ts.where[l.id()] = l.role()
	ts.mu.Unlock()
}

// find is the terminal with an id, or nil.
func (ts *terminals) find(ctx context.Context, id [16]byte) *lterm {
	ts.mu.Lock()
	role, ok := ts.where[id]
	ts.mu.Unlock()
	if ok {
		if l, err := ts.link(ctx, role, false); err == nil && l != nil {
			t := &lterm{link: l, info: &holder.Info{ID: uuidString(id)}}
			if _, err := t.call(ctx, &holder.Request{Op: "get"}); err == nil {
				return t
			}
		}
	}
	for _, t := range ts.list(ctx) {
		if t.id() == id {
			return t
		}
	}
	return nil
}

// running counts the terminals whose programs run.
func (ts *terminals) running(ctx context.Context) int {
	n := 0
	for _, t := range ts.list(ctx) {
		if t.live() {
			n++
		}
	}
	return n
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
	t := l.info
	account := l.role()
	if a, err := d.resolve(l.role()); err == nil {
		account = a.Name
	}
	owner := t.Labels[labelOwner]
	if owner == "" {
		owner = "local:" + account
	}
	title := t.Labels[labelTitle]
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
	for _, p := range l.participants() {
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
		"owner": owner, "participants": parts, "startedAt": t.Created, "outputBytes": t.Output, "size": d.termSize(t.Rows, t.Cols),
		"lasting": true, "labels": labels, "keep": t.Keep}
	if title != "" {
		f["title"] = title
	}
	if t.Dir != "" {
		f["cwd"] = t.Dir
	}
	if t.Running() {
		f["state"] = d.t.Enum("SessionState.running")
	} else {
		f["state"] = d.t.Enum("SessionState.exited")
		f["endedAt"] = *t.Finished
	}
	if t.ExitCode != nil {
		f["exitCode"] = int64(*t.ExitCode)
	}
	if tmpl := t.Labels[labelTemplate]; tmpl != "" {
		f["template"] = tmpl
	}
	if a := d.terms.agentOf(l); a != nil {
		f["agent"] = a
	}
	return d.t.MustStruct("Session", f)
}

// ---- activity

// activity follows whether a terminal's program works: it writes, or it
// has been quiet for SettleAfter. A turn ends each time it goes quiet.
type activity struct {
	working bool
	since   time.Time
	turn    uint64
	output  uint64
	timer   *time.Timer
	// changed is closed and replaced at every change, and pulse at every
	// output, for waiters.
	changed chan struct{}
	pulse   chan struct{}
}

func newActivity(since time.Time) *activity {
	return &activity{since: since, changed: make(chan struct{}), pulse: make(chan struct{})}
}

// pulse is a channel that closes when the terminal next writes.
func (ts *terminals) pulse(l *lterm) <-chan struct{} {
	a := ts.activityOf(l.id(), l.info)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return a.pulse
}

func (ts *terminals) settle() time.Duration {
	if ts.d.o.Settle > 0 {
		return ts.d.o.Settle
	}
	return SettleAfter
}

// activityOf is a terminal's activity, made from what its holder knows
// when rookeryd has not followed it yet.
func (ts *terminals) activityOf(id [16]byte, info *holder.Info) *activity {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	a := ts.act[id]
	if a == nil {
		a = newActivity(info.LastOutput)
		a.output = info.Output
		if a.since.IsZero() {
			a.since = info.Created
		}
		if info.Running() && time.Since(info.LastOutput) < ts.settle() {
			a.working = true
			a.timer = time.AfterFunc(ts.settle()-time.Since(info.LastOutput), func() { ts.quiet(id) })
		}
		ts.act[id] = a
	}
	return a
}

// wrote follows a terminal's output event.
func (ts *terminals) wrote(id [16]byte, offset uint64, l *holderLink) {
	ts.mu.Lock()
	a := ts.act[id]
	if a == nil {
		a = newActivity(time.Now())
		ts.act[id] = a
	}
	a.output = offset
	close(a.pulse)
	a.pulse = make(chan struct{})
	started := !a.working
	if started {
		a.working, a.since = true, time.Now()
		close(a.changed)
		a.changed = make(chan struct{})
	}
	if a.timer != nil {
		a.timer.Reset(ts.settle())
	} else {
		a.timer = time.AfterFunc(ts.settle(), func() { ts.quiet(id) })
	}
	t := ts.trees[id]
	ts.mu.Unlock()
	if t != nil {
		t.output()
	}
	if started {
		go ts.started(id, l)
	}
}

// started looks at a terminal that started writing: a program a profile
// knows is followed from now on, and watchers hear of an agent at work.
func (ts *terminals) started(id [16]byte, l *holderLink) {
	t := &lterm{link: l, info: &holder.Info{ID: uuidString(id)}}
	ctx, cancel := context.WithTimeout(ts.ctx, holderCallTime)
	defer cancel()
	if _, err := t.call(ctx, &holder.Request{Op: "get"}); err != nil {
		return
	}
	ts.autoFollow(t)
	ts.statusChanged(id, l)
}

// quiet ends a terminal's turn once it has been quiet long enough.
func (ts *terminals) quiet(id [16]byte) {
	ts.mu.Lock()
	a := ts.act[id]
	if a == nil || !a.working {
		ts.mu.Unlock()
		return
	}
	a.working, a.since = false, time.Now()
	a.turn++
	close(a.changed)
	a.changed = make(chan struct{})
	role := ts.where[id]
	l := ts.links[role]
	ts.mu.Unlock()
	if l != nil {
		ts.statusChanged(id, l)
	}
}

// statusChanged tells the watchers that an agent's state changed.
func (ts *terminals) statusChanged(id [16]byte, l *holderLink) {
	ts.wmu.Lock()
	n := len(ts.watchers)
	ts.wmu.Unlock()
	if n == 0 {
		return
	}
	t := &lterm{link: l, info: &holder.Info{ID: uuidString(id)}}
	ctx, cancel := context.WithTimeout(ts.ctx, holderCallTime)
	defer cancel()
	if _, err := t.call(ctx, &holder.Request{Op: "get"}); err != nil || !ts.isAgent(t.info) {
		return
	}
	ts.publish(sessionEvent{kind: "changed", term: t, change: "status", role: l.role, participants: t.participants()})
}

// isAgent reports whether a terminal's foreground program is a coding
// agent: one a profile with agent states is for, or one of agentApps.
func (ts *terminals) isAgent(i *holder.Info) bool {
	if !i.Running() || i.Foreground == nil {
		return false
	}
	if p := ts.profiles().For(i.Foreground.Name); p != nil && len(p.Meta.Agent) > 0 {
		return true
	}
	return agentApps[i.Foreground.Name]
}

// agentOf is what the program in a terminal reports about its work; for
// a program that reports nothing, what a coding agent in it seems to do
// from its process name and its output, or nil.
func (ts *terminals) agentOf(l *lterm) value.Struct {
	if s := l.info.Status; s != nil && l.live() {
		title := s.Title
		if title == "" {
			title = l.info.Labels[labelTitle]
		}
		if title == "" {
			title = l.info.Title
		}
		f := map[string]any{"state": s.State, "since": s.Since, "source": s.Source}
		if s.Kind != "" {
			f["blockedOn"] = s.Kind
		}
		if s.Msg != "" {
			f["message"] = s.Msg
		}
		if title != "" {
			f["title"] = title
		}
		if s.App != "" {
			f["app"] = s.App
		}
		if s.Progress != nil {
			f["progress"] = uint64(*s.Progress)
		}
		return ts.d.t.MustStruct("TerminalAgent", f)
	}
	if !ts.isAgent(l.info) {
		return nil
	}
	a := ts.activityOf(l.id(), l.info)
	ts.mu.Lock()
	state, since := "idle", a.since
	if a.working {
		state = "working"
	}
	t := ts.trees[l.id()]
	ts.mu.Unlock()
	blockedOn := ""
	if t != nil {
		// The profile's state, when it maps it, over activity.
		switch s := ts.d.agentState(t); s {
		case "working", "idle":
			state, since = s, t.auto.Snapshot().Since
		case "permission", "question", "auth":
			state, blockedOn, since = "blocked", s, t.auto.Snapshot().Since
		}
	}
	f := map[string]any{"state": state, "app": l.info.Foreground.Name, "since": since}
	if blockedOn != "" {
		f["blockedOn"] = blockedOn
	}
	if l.info.Title != "" {
		f["title"] = l.info.Title
	}
	return ts.d.t.MustStruct("TerminalAgent", f)
}

// ---- watching

// follow turns a holder's events into session events while they last.
func (ts *terminals) follow(l *holderLink, ev *holder.Events) {
	defer close(l.done)
	stop := context.AfterFunc(ts.ctx, func() { _ = ev.Close() })
	defer stop()
	defer ev.Close()
	for {
		e, err := ev.Next()
		if err != nil {
			if ts.ctx.Err() == nil {
				ts.d.log.Warn("lost the terminal holder's events", "account", l.role, "err", err)
				ts.publishSnapshot()
			}
			return
		}
		id, err := parseUUID(e.ID)
		if err != nil && e.Kind != "lost" {
			continue
		}
		switch e.Kind {
		case "lost":
			ts.publishSnapshot()
		case "output":
			ts.wrote(id, e.Offset, l)
		case "removed":
			ts.mu.Lock()
			delete(ts.where, id)
			if a := ts.act[id]; a != nil && a.timer != nil {
				a.timer.Stop()
			}
			delete(ts.act, id)
			ts.mu.Unlock()
			ts.forget(id)
			ts.publish(sessionEvent{kind: "removed", id: id, change: "removed", role: l.role})
			if l.hello.Build != ts.d.buildHex() {
				go ts.retire(l)
			}
		case "created", "changed":
			if e.Info == nil {
				continue
			}
			t := &lterm{link: l, info: e.Info}
			ts.note(t)
			change := e.Change
			if e.Kind == "created" {
				change = "created"
			}
			ts.publish(sessionEvent{kind: "changed", term: t, change: change, role: l.role, participants: t.participants()})
		}
	}
}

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

// session is the session a change is about, which a snapshot has none of.
func (ev sessionEvent) session() ([16]byte, bool) {
	switch {
	case ev.term != nil:
		return ev.term.id(), true
	case ev.local != nil:
		return ev.local.id, true
	case ev.kind == "removed":
		return ev.id, true
	}
	return [16]byte{}, false
}

type watcher struct {
	c  *caller
	ch chan sessionEvent
	// only is the sessions a watcher asked for, or nil for every one it may use.
	only map[[16]byte]bool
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
		if id, ok := ev.session(); ok && w.only != nil && !w.only[id] {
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
	return d.watch(ctx, call, c, nil)
}

// watchOnly is watchSessions for the sessions the caller names.
func (d *Daemon) watchOnly(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "WatchSessions")
	if err != nil {
		return nil, err
	}
	only := map[[16]byte]bool{}
	for _, v := range sval.List(f, "sessions") {
		id, err := d.sessionID(v)
		if err != nil {
			return nil, err
		}
		only[id] = true
	}
	if len(only) == 0 {
		return nil, fmt.Errorf("%w: name at least one session to watch", errInvalid)
	}
	return d.watch(ctx, call, c, only)
}

// watch sends the sessions the caller may use, all or only those named, then each change.
func (d *Daemon) watch(ctx context.Context, call *session.ServerCall, c *caller, only map[[16]byte]bool) (any, error) {
	w := &watcher{c: c, ch: make(chan sessionEvent, 256), only: only}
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
		if only != nil {
			all = slices.DeleteFunc(all, func(v any) bool {
				f, _ := d.t.Fields("Session", v)
				id, _ := f["id"].(value.UUID)
				return !only[id]
			})
		}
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
	for _, l := range d.terms.list(ctx) {
		if all || c.mayUse(l.role(), l.participants()) {
			rows = append(rows, row{l.info.Created, d.ltermValue(l)})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].at.Before(rows[j].at) })
	out := []any{}
	for _, r := range rows {
		out = append(out, r.v)
	}
	return out
}
