//go:build linux

package hostd

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/session"
)

// The queue for heavy commands (rookery.host Queue): agents on one host
// take turns. It orders work and limits nothing. A command asks for a
// tier; the host's /etc/rookery/queue.json says how many of each run at
// once. A place is held while the acquiring call is open.

// defaultQueueMax is the longest timeout a host allows unless it says
// otherwise.
const defaultQueueMax = 2 * time.Hour

// queueConfig is the host's queue.json.
type queueConfig struct {
	Tiers        map[string]int `json:"tiers"`
	MaxTimeoutMs uint64         `json:"maxTimeoutMs"`
}

// defaultQueueConfig sizes the tiers for the host: heavy for a quarter
// of the processors, medium for half, at least one each.
func defaultQueueConfig(cpus int) (map[string]int, time.Duration) {
	return map[string]int{"heavy": max(1, cpus/4), "medium": max(1, cpus/2)}, defaultQueueMax
}

type qentry struct {
	id       uint64
	command  string
	pid      uint32
	account  string
	since    time.Time
	timeout  time.Duration
	granted  chan struct{} // closed when it holds a place
	moved    chan struct{} // signalled when its position may have changed
	released bool
}

type qtier struct {
	name    string
	limit   int
	running []*qentry
	waiting []*qentry
}

type queue struct {
	log  *slog.Logger
	path string // queue.json; empty: the defaults
	cpus int
	now  func() time.Time
	// after starts a timer; tests replace it to end a timeout by hand.
	after func(d time.Duration) (<-chan time.Time, func())

	mu       sync.Mutex
	loaded   bool
	fromFile bool
	mtime    time.Time
	size     int64
	max      time.Duration
	tiers    map[string]*qtier
	watchers map[*queueWatcher]struct{}
	nextID   uint64
}

type queueWatcher struct{ ch chan struct{} }

func newQueue(path string, log *slog.Logger, now func() time.Time) *queue {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if now == nil {
		now = time.Now
	}
	return &queue{log: log, path: path, cpus: runtime.NumCPU(), now: now,
		after: func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(d)
			return t.C, func() { t.Stop() }
		},
		tiers: map[string]*qtier{}, watchers: map[*queueWatcher]struct{}{}}
}

// reload rereads queue.json when it changed (and at the first call).
func (q *queue) reload() {
	var st os.FileInfo
	if q.path != "" {
		st, _ = os.Stat(q.path)
	}
	if st == nil {
		if !q.loaded || q.fromFile {
			q.fromFile = false
			q.apply(defaultQueueConfig(q.cpus))
		}
		return
	}
	if q.loaded && q.fromFile && st.ModTime().Equal(q.mtime) && st.Size() == q.size {
		return
	}
	q.mtime, q.size, q.fromFile = st.ModTime(), st.Size(), true
	var cfg queueConfig
	b, err := os.ReadFile(q.path)
	if err == nil {
		err = json.Unmarshal(b, &cfg)
	}
	if err != nil {
		q.log.Warn("cannot read the queue's configuration", "path", q.path, "err", err)
		if !q.loaded {
			q.apply(defaultQueueConfig(q.cpus))
		}
		return
	}
	tiers, mx := defaultQueueConfig(q.cpus)
	if len(cfg.Tiers) > 0 {
		tiers = cfg.Tiers
	}
	if cfg.MaxTimeoutMs > 0 {
		mx = time.Duration(cfg.MaxTimeoutMs) * time.Millisecond
	}
	q.apply(tiers, mx)
}

// apply sets the tiers and the longest timeout. A tier that left the
// configuration stays while commands are in it, and takes no more.
func (q *queue) apply(limits map[string]int, mx time.Duration) {
	q.loaded, q.max = true, mx
	for name, t := range q.tiers {
		if _, ok := limits[name]; !ok {
			t.limit = 0
			if len(t.running)+len(t.waiting) == 0 {
				delete(q.tiers, name)
			}
		}
	}
	for name, n := range limits {
		t := q.tiers[name]
		if t == nil {
			t = &qtier{name: name}
			q.tiers[name] = t
		}
		t.limit = max(1, n)
	}
	for _, t := range q.tiers {
		q.promote(t)
	}
	q.notify()
}

// promote grants places to the commands at the front of a tier.
func (q *queue) promote(t *qtier) {
	for len(t.waiting) > 0 && len(t.running) < t.limit {
		e := t.waiting[0]
		t.waiting = t.waiting[1:]
		e.since = q.now()
		t.running = append(t.running, e)
		close(e.granted)
	}
}

// notify wakes the watchers; a slow one gets the latest state only.
func (q *queue) notify() {
	for w := range q.watchers {
		select {
		case w.ch <- struct{}{}:
		default:
		}
	}
}

// names lists the tiers the host offers.
func (q *queue) names() string {
	var ns []string
	for n, t := range q.tiers {
		if t.limit > 0 {
			ns = append(ns, n)
		}
	}
	sort.Strings(ns)
	return strings.Join(ns, ", ")
}

type queueReq struct {
	tier    string
	timeout time.Duration
	command string
	pid     uint32
	account string
	running bool
}

type queueEvent struct {
	kind     string // waiting, granted, expired
	position *uint32
	running  uint32
	limit    uint32
	max      time.Duration
}

// join puts a command in its tier, which grants a place at once when
// there is room (or the command already runs).
func (q *queue) join(r queueReq) (*qtier, *qentry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.reload()
	t := q.tiers[r.tier]
	if t == nil || t.limit == 0 {
		return nil, nil, fmt.Errorf("%w: there is no tier %q; the tiers are %s", errInvalid, r.tier, q.names())
	}
	if r.timeout <= 0 {
		return nil, nil, fmt.Errorf("%w: a queued command needs --timeout", errInvalid)
	}
	if r.timeout > q.max {
		r.timeout = q.max
	}
	q.nextID++
	e := &qentry{id: q.nextID, command: r.command, pid: r.pid, account: r.account, since: q.now(), timeout: r.timeout,
		granted: make(chan struct{}), moved: make(chan struct{}, 1)}
	if r.running {
		// Already running, after rookeryd restarted: it keeps its place.
		t.running = append(t.running, e)
		close(e.granted)
	} else {
		t.waiting = append(t.waiting, e)
		q.promote(t)
	}
	q.notify()
	return t, e, nil
}

// leave takes a command out of its tier and grants what that frees.
func (q *queue) leave(t *qtier, e *qentry) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if e.released {
		return
	}
	e.released = true
	t.running = without(t.running, e)
	t.waiting = without(t.waiting, e)
	q.promote(t)
	for _, w := range t.waiting {
		select {
		case w.moved <- struct{}{}:
		default:
		}
	}
	if t.limit == 0 && len(t.running)+len(t.waiting) == 0 {
		delete(q.tiers, t.name)
	}
	q.notify()
}

func without(l []*qentry, e *qentry) []*qentry {
	for i, x := range l {
		if x == e {
			return append(l[:i:i], l[i+1:]...)
		}
	}
	return l
}

// event describes a command's standing now; a waiting event has its
// position, and none when the command holds a place already.
func (q *queue) event(kind string, t *qtier, e *qentry) queueEvent {
	q.mu.Lock()
	defer q.mu.Unlock()
	ev := queueEvent{kind: kind, running: uint32(len(t.running)), limit: uint32(t.limit), max: q.max}
	if kind == "waiting" {
		for i, x := range t.waiting {
			if x == e {
				p := uint32(i)
				ev.position = &p
			}
		}
	}
	return ev
}

// run holds a command's place and tells its progress through send,
// until ctx ends (it returns ctx's error) or the command has run for its
// timeout (it sends expired and returns nil). The place is free after.
func (q *queue) run(ctx context.Context, r queueReq, send func(queueEvent) error) error {
	t, e, err := q.join(r)
	if err != nil {
		return err
	}
	defer q.leave(t, e)
	last := -1
	for held := false; !held; {
		ev := q.event("waiting", t, e)
		if ev.position == nil {
			break // granted
		}
		if int(*ev.position) != last {
			last = int(*ev.position)
			if err := send(ev); err != nil {
				return err
			}
		}
		select {
		case <-e.granted:
			held = true
		case <-e.moved:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := send(q.event("granted", t, e)); err != nil {
		return err
	}
	expiry, stop := q.after(e.timeout)
	defer stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-expiry:
		_ = send(q.event("expired", t, e))
		return nil
	}
}

type qtierState struct {
	name    string
	limit   int
	running []qentry
	waiting []qentry
}

// snapshot is every tier and what is in it.
func (q *queue) snapshot() []qtierState {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.reload()
	var out []qtierState
	for _, t := range q.tiers {
		s := qtierState{name: t.name, limit: t.limit}
		for _, e := range t.running {
			s.running = append(s.running, qentry{id: e.id, command: e.command, pid: e.pid, account: e.account, since: e.since, timeout: e.timeout})
		}
		for _, e := range t.waiting {
			s.waiting = append(s.waiting, qentry{id: e.id, command: e.command, pid: e.pid, account: e.account, since: e.since, timeout: e.timeout})
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func (q *queue) watch() (*queueWatcher, func()) {
	w := &queueWatcher{ch: make(chan struct{}, 1)}
	q.mu.Lock()
	q.watchers[w] = struct{}{}
	q.mu.Unlock()
	return w, func() {
		q.mu.Lock()
		delete(q.watchers, w)
		q.mu.Unlock()
	}
}

// ---- the methods

func (d *Daemon) queueAcquire(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	if !c.Local {
		return nil, fmt.Errorf("%w: places in the queue are given on the host's own socket: run box on the host", errDenied)
	}
	f, err := d.input(call, "QueueRequest")
	if err != nil {
		return nil, err
	}
	r := queueReq{account: strings.TrimPrefix(c.Principal, "local:")}
	r.tier, _ = f["tier"].(string)
	r.command, _ = f["command"].(string)
	ms, _ := f["timeoutMs"].(uint64)
	r.timeout = time.Duration(ms) * time.Millisecond
	pid, _ := f["pid"].(uint64)
	r.pid = uint32(pid)
	r.running, _ = f["running"].(bool)
	err = d.queue.run(ctx, r, func(ev queueEvent) error {
		m := map[string]any{"kind": d.t.Enum("QueueEventKind." + ev.kind), "running": uint64(ev.running), "limit": uint64(ev.limit),
			"maxTimeoutMs": uint64(ev.max.Milliseconds())}
		if ev.position != nil {
			m["position"] = uint64(*ev.position)
		}
		return call.Send(ctx, d.t.MustStruct("QueueEvent", m))
	})
	return nil, err
}

func (d *Daemon) queueValue(tiers []qtierState) any {
	entries := func(l []qentry) []any {
		out := make([]any, 0, len(l))
		for _, e := range l {
			out = append(out, d.t.MustStruct("QueueEntry", map[string]any{"id": e.id, "command": e.command, "pid": uint64(e.pid),
				"account": e.account, "since": e.since, "timeoutMs": uint64(e.timeout.Milliseconds())}))
		}
		return out
	}
	ts := make([]any, 0, len(tiers))
	for _, t := range tiers {
		ts = append(ts, d.t.MustStruct("QueueTier", map[string]any{"name": t.name, "limit": uint64(t.limit),
			"running": entries(t.running), "waiting": entries(t.waiting)}))
	}
	return d.t.MustStruct("QueueState", map[string]any{"tiers": ts})
}

func (d *Daemon) queueList(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	return d.queueValue(d.queue.snapshot()), nil
}

func (d *Daemon) queueWatch(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	w, done := d.queue.watch()
	defer done()
	for {
		if err := call.Send(ctx, d.queueValue(d.queue.snapshot())); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-w.ch:
		}
	}
}
