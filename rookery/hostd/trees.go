//go:build linux

package hostd

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/term"
	"github.com/aiviarium/rookery/rookery/term/holder"
	"github.com/aiviarium/rookery/rookery/term/tui"
)

// Terminal trees (rookery/term/tui): rookeryd follows a terminal's screen
// as a labelled tree, through the profile of the program in its
// foreground. A terminal is followed from the first call that asks for its
// tree, and on its own once a program a profile knows starts working in
// it; from then on rookeryd reads the screen again each time the output
// settles, so ids stay stable and the state is current.

// ProfileDir is where a host keeps more terminal profiles, a YAML file
// each, which features put there. A profile with a built-in's id replaces
// it.
const ProfileDir = EtcDir + "/tui.d"

// Settling: a screen is read once
// output has been quiet a moment, or a while after it changed, but not in
// the middle of a synchronized update unless it runs long.
const (
	settleQuiet = 50 * time.Millisecond
	settleMax   = 300 * time.Millisecond
	syncWait    = 150 * time.Millisecond
)

// tree follows one terminal's tree.
type tree struct {
	ts   *terminals
	link *holderLink
	id   [16]byte
	auto *tui.Automation

	mu        sync.Mutex
	closed    bool
	dirty     time.Time // the first output since the last screen read
	lastOut   time.Time
	syncSince time.Time
	timer     *time.Timer
	reading   sync.Mutex
}

func (d *Daemon) profileDir() string {
	if d.o.ProfileDir != "" {
		return d.o.ProfileDir
	}
	return ProfileDir
}

func (ts *terminals) library() *tui.Library { return tui.LoadLibrary(ts.d.profileDir()) }

// treeOf is the tree rookeryd follows for a terminal, or nil.
func (ts *terminals) treeOf(id [16]byte) *tree {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.trees[id]
}

// follow returns the tree of a terminal, made the first time, with its
// screen read now. profile names a profile, or "" for the one of the
// program in the foreground.
func (ts *terminals) tree(ctx context.Context, l *lterm, profile string) (*tree, error) {
	id := l.id()
	t := ts.treeOf(id)
	if t != nil && (profile == "" || profileOf(t.auto) == profile) {
		return t, t.read(ctx)
	}
	lib := ts.library()
	var p *tui.Profile
	switch {
	case profile != "":
		if p = lib.Get(profile); p == nil {
			return nil, fmt.Errorf("%w: no profile %q; Terminals.profiles lists them", errInvalid, profile)
		}
	case l.info.Foreground != nil:
		p = lib.For(l.info.Foreground.Name)
	}
	t = &tree{ts: ts, link: l.link, id: id}
	t.auto = tui.NewAutomation(p, func(ctx context.Context, b []byte) error {
		_, err := t.terminal().call(ctx, &holder.Request{Op: "write", Data: b})
		return err
	})
	if err := t.read(ctx); err != nil {
		return nil, err
	}
	ts.mu.Lock()
	old := ts.trees[id]
	if old != nil && (profile == "" || profileOf(old.auto) == profile) {
		// Another call made it meanwhile: callers share one.
		ts.mu.Unlock()
		t.close()
		return old, nil
	}
	ts.trees[id] = t
	ts.mu.Unlock()
	if old != nil {
		old.close()
	}
	return t, nil
}

func profileOf(a *tui.Automation) string {
	if p := a.Profile(); p != nil {
		return p.ID()
	}
	return ""
}

func (t *tree) terminal() *lterm {
	return &lterm{link: t.link, info: &holder.Info{ID: uuidString(t.id)}}
}

// read reads the screen now, once the program is out of a synchronized
// update or it has run long.
func (t *tree) read(ctx context.Context) error {
	t.reading.Lock()
	defer t.reading.Unlock()
	started := time.Now()
	for {
		r, err := t.terminal().call(ctx, &holder.Request{Op: "screen"})
		if err != nil {
			return err
		}
		if !r.Screen.Modes.Synchronizing || time.Since(started) >= syncWait {
			t.update(r.Screen)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (t *tree) update(s *term.Screen) {
	if t.auto.Update(s) && t.ts.d.agentState(t) != "" {
		go t.ts.statusChanged(t.id, t.link)
	}
}

// output notes output, and has the screen read once it settles.
func (t *tree) output() {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.lastOut = now
	if t.dirty.IsZero() {
		t.dirty = now
	}
	t.scheduleLocked()
}

func (t *tree) scheduleLocked() {
	if t.closed || t.dirty.IsZero() {
		return
	}
	at := t.lastOut.Add(settleQuiet)
	if m := t.dirty.Add(settleMax); m.Before(at) {
		at = m
	}
	if !t.syncSince.IsZero() {
		if s := t.syncSince.Add(syncWait); s.Before(at) {
			at = s
		}
	}
	if t.timer == nil {
		t.timer = time.AfterFunc(time.Until(at), t.settle)
	} else {
		t.timer.Reset(time.Until(at))
	}
}

// settle reads the screen once output has settled.
func (t *tree) settle() {
	ctx, cancel := context.WithTimeout(t.ts.ctx, holderCallTime)
	defer cancel()
	r, err := t.terminal().call(ctx, &holder.Request{Op: "screen"})
	t.mu.Lock()
	if t.closed || err != nil {
		t.dirty = time.Time{}
		t.mu.Unlock()
		return
	}
	if r.Screen.Modes.Synchronizing && (t.syncSince.IsZero() || time.Since(t.syncSince) < syncWait) {
		if t.syncSince.IsZero() {
			t.syncSince = time.Now()
		}
		t.scheduleLocked()
		t.mu.Unlock()
		return
	}
	t.dirty, t.syncSince = time.Time{}, time.Time{}
	t.mu.Unlock()
	t.update(r.Screen)
}

func (t *tree) close() {
	t.mu.Lock()
	t.closed = true
	if t.timer != nil {
		t.timer.Stop()
	}
	t.mu.Unlock()
	t.auto.Close()
}

// forget stops following a terminal.
func (ts *terminals) forget(id [16]byte) {
	ts.mu.Lock()
	t := ts.trees[id]
	delete(ts.trees, id)
	ts.mu.Unlock()
	if t != nil {
		t.close()
	}
}

// autoFollow follows a terminal whose foreground program a profile knows,
// so its state is known without anyone asking for its tree.
func (ts *terminals) autoFollow(l *lterm) {
	if ts.treeOf(l.id()) != nil || l.info.Foreground == nil || !l.live() {
		return
	}
	if ts.library().For(l.info.Foreground.Name) == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ts.ctx, holderCallTime)
	defer cancel()
	if _, err := ts.tree(ctx, l, ""); err != nil && !errors.Is(err, context.Canceled) {
		ts.d.log.Debug("following a terminal's tree failed", "session", l.info.ID, "err", err)
	}
}

// agentState is a followed terminal's state in an agent's words (working,
// idle, permission, question or auth), when its profile maps the current
// state, or "".
func (d *Daemon) agentState(t *tree) string {
	p := t.auto.Profile()
	if p == nil {
		return ""
	}
	return p.Meta.Agent[t.auto.State()]
}
