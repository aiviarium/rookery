//go:build linux

package hostd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type queued struct {
	events chan queueEvent
	done   chan error
	cancel context.CancelFunc
}

func (q *queue) start(t *testing.T, r queueReq) *queued {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := &queued{events: make(chan queueEvent, 16), done: make(chan error, 1), cancel: cancel}
	go func() {
		h.done <- q.run(ctx, r, func(ev queueEvent) error { h.events <- ev; return nil })
	}()
	return h
}

func (h *queued) next(t *testing.T) queueEvent {
	t.Helper()
	select {
	case ev := <-h.events:
		return ev
	case err := <-h.done:
		// The call sends its last event before it returns, and select
		// picks either when both are ready: take the event, and keep the
		// end for whoever reads done next.
		select {
		case ev := <-h.events:
			h.done <- err
			return ev
		default:
		}
		t.Fatalf("the call ended: %v", err)
	}
	return queueEvent{}
}

func testQueue(t *testing.T, config string) (*queue, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "queue.json")
	if config != "" {
		if err := os.WriteFile(path, []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	q := newQueue(path, nil, nil)
	q.cpus = 8
	return q, path
}

func req(tier string) queueReq {
	return queueReq{tier: tier, timeout: time.Minute, command: "cargo build", pid: 10, account: "agent"}
}

func TestQueueFIFOWithOnePlace(t *testing.T) {
	q, _ := testQueue(t, `{"tiers":{"heavy":1}}`)
	a := q.start(t, req("heavy"))
	if ev := a.next(t); ev.kind != "granted" || ev.running != 1 || ev.limit != 1 {
		t.Fatalf("first: %+v", ev)
	}
	b := q.start(t, req("heavy"))
	if ev := b.next(t); ev.kind != "waiting" || ev.position == nil || *ev.position != 0 {
		t.Fatalf("second: %+v", ev)
	}
	c := q.start(t, req("heavy"))
	if ev := c.next(t); ev.kind != "waiting" || *ev.position != 1 {
		t.Fatalf("third: %+v", ev)
	}
	a.cancel()
	if err := <-a.done; !errors.Is(err, context.Canceled) {
		t.Fatalf("first ended with %v", err)
	}
	if ev := b.next(t); ev.kind != "granted" {
		t.Fatalf("second after the first left: %+v", ev)
	}
	if ev := c.next(t); ev.kind != "waiting" || *ev.position != 0 {
		t.Fatalf("third moves up: %+v", ev)
	}
	tiers := q.snapshot()
	if len(tiers) != 1 || len(tiers[0].running) != 1 || len(tiers[0].waiting) != 1 || tiers[0].running[0].account != "agent" {
		t.Fatalf("state: %+v", tiers)
	}
}

func TestQueueRefusals(t *testing.T) {
	q, _ := testQueue(t, `{"tiers":{"heavy":1,"medium":2}}`)
	_, _, err := q.join(req("huge"))
	if !errors.Is(err, errInvalid) || !strings.Contains(err.Error(), "heavy, medium") {
		t.Fatalf("unknown tier: %v", err)
	}
	r := req("heavy")
	r.timeout = 0
	if _, _, err := q.join(r); !errors.Is(err, errInvalid) || !strings.Contains(err.Error(), "--timeout") {
		t.Fatalf("no timeout: %v", err)
	}
}

func TestQueueClampsTheTimeout(t *testing.T) {
	q, _ := testQueue(t, `{"tiers":{"heavy":1},"maxTimeoutMs":5000}`)
	timers := make(chan time.Duration, 1)
	q.after = func(d time.Duration) (<-chan time.Time, func()) { timers <- d; return make(chan time.Time), func() {} }
	r := req("heavy")
	r.timeout = time.Hour
	a := q.start(t, r)
	ev := a.next(t)
	if ev.kind != "granted" || ev.max != 5*time.Second {
		t.Fatalf("granted: %+v", ev)
	}
	if got := <-timers; got != 5*time.Second {
		t.Fatalf("the timer ran %v", got)
	}
}

func TestQueueExpiryFreesThePlace(t *testing.T) {
	q, _ := testQueue(t, `{"tiers":{"heavy":1}}`)
	fire := make(chan time.Time)
	q.after = func(d time.Duration) (<-chan time.Time, func()) { return fire, func() {} }
	a := q.start(t, req("heavy"))
	a.next(t)
	b := q.start(t, req("heavy"))
	if ev := b.next(t); ev.kind != "waiting" {
		t.Fatalf("second: %+v", ev)
	}
	fire <- time.Time{}
	if ev := a.next(t); ev.kind != "expired" {
		t.Fatalf("first: %+v", ev)
	}
	if err := <-a.done; err != nil {
		t.Fatalf("first ended with %v", err)
	}
	if ev := b.next(t); ev.kind != "granted" {
		t.Fatalf("second after expiry: %+v", ev)
	}
}

func TestQueueRunningCommandKeepsItsPlaceOverCapacity(t *testing.T) {
	q, _ := testQueue(t, `{"tiers":{"heavy":1}}`)
	a := q.start(t, req("heavy"))
	a.next(t)
	r := req("heavy")
	r.running = true
	b := q.start(t, r)
	if ev := b.next(t); ev.kind != "granted" || ev.running != 2 || ev.limit != 1 {
		t.Fatalf("a running command: %+v", ev)
	}
	c := q.start(t, req("heavy"))
	if ev := c.next(t); ev.kind != "waiting" {
		t.Fatalf("a new command waits: %+v", ev)
	}
	a.cancel()
	<-a.done
	select {
	case ev := <-c.events:
		t.Fatalf("one place freed, two commands still run: %+v", ev)
	default:
	}
}

func TestQueueRereadsItsConfigurationWhenItChanges(t *testing.T) {
	q, path := testQueue(t, `{"tiers":{"heavy":1}}`)
	a := q.start(t, req("heavy"))
	a.next(t)
	b := q.start(t, req("heavy"))
	if ev := b.next(t); ev.kind != "waiting" {
		t.Fatalf("second: %+v", ev)
	}
	if err := os.WriteFile(path, []byte(`{"tiers":{"heavy":2}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if tiers := q.snapshot(); tiers[0].limit != 2 {
		t.Fatalf("limit %d", tiers[0].limit)
	}
	if ev := b.next(t); ev.kind != "granted" {
		t.Fatalf("second after the limit grew: %+v", ev)
	}
}

func TestQueueDefaultsWithoutAFile(t *testing.T) {
	q, _ := testQueue(t, "")
	q.cpus = 2
	tiers := q.snapshot()
	if len(tiers) != 2 || tiers[0].name != "heavy" || tiers[0].limit != 1 || tiers[1].name != "medium" || tiers[1].limit != 1 {
		t.Fatalf("defaults for 2 processors: %+v", tiers)
	}
	q.cpus = 16
	q.loaded = false
	tiers = q.snapshot()
	if tiers[0].limit != 4 || tiers[1].limit != 8 || q.max != 2*time.Hour {
		t.Fatalf("defaults for 16 processors: %+v max %v", tiers, q.max)
	}
}

func TestQueueWatcherGetsTheLatestState(t *testing.T) {
	q, _ := testQueue(t, `{"tiers":{"heavy":1}}`)
	w, done := q.watch()
	defer done()
	a := q.start(t, req("heavy"))
	a.next(t)
	<-w.ch
	if tiers := q.snapshot(); len(tiers[0].running) != 1 {
		t.Fatalf("state: %+v", tiers)
	}
}
