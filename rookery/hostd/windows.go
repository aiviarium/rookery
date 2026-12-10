//go:build linux

package hostd

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// The window policy's events (rookery.host Desktop). The desktop session's
// watcher reports each window it acts on, box prints it and the host keeps
// the last windowsKept for a client that joins later. Each is logged, so an
// accepted prompt can be traced back to the rule that accepted it.

// windowsKept is how many of the latest windows a watcher gets first.
const windowsKept = 20

// windowEvent is one window that opened and what the policy did with it.
type windowEvent struct {
	window, class, title, program, rule, action string
	pid                                         uint32
	at                                          time.Time
}

// windowsState keeps the last events and tells the watchers of new ones.
type windowsState struct {
	mu   sync.Mutex
	last []windowEvent
	subs map[chan windowEvent]struct{}
}

// reportWindow takes one window from the host's own watcher.
func (d *Daemon) reportWindow(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	if !c.Local {
		return nil, fmt.Errorf("%w: windows are reported on the host's own socket: run box on the host", errDenied)
	}
	f, err := d.input(call, "WindowEvent")
	if err != nil {
		return nil, err
	}
	ev := windowEvent{
		window:  sval.String(f, "window"),
		class:   sval.String(f, "class"),
		title:   sval.String(f, "title"),
		program: sval.String(f, "program"),
		rule:    sval.String(f, "rule"),
		action:  d.t.EnumName(f["action"]),
		pid:     uint32(sval.Uint(f, "pid")),
	}
	switch ev.action {
	case "dismiss", "close", "accept", "leave":
	default:
		return nil, fmt.Errorf("%w: a window's action is dismiss, close, accept or leave", errInvalid)
	}
	if ev.window == "" {
		return nil, fmt.Errorf("%w: a window event needs the window's id", errInvalid)
	}
	if ev.at, _ = f["at"].(time.Time); ev.at.IsZero() {
		ev.at = d.o.Now()
	}
	d.wins.mu.Lock()
	d.wins.last = append(d.wins.last, ev)
	if len(d.wins.last) > windowsKept {
		d.wins.last = append([]windowEvent(nil), d.wins.last[len(d.wins.last)-windowsKept:]...)
	}
	subs := make([]chan windowEvent, 0, len(d.wins.subs))
	for ch := range d.wins.subs {
		subs = append(subs, ch)
	}
	d.wins.mu.Unlock()
	d.log.Info("a window opened", "window", ev.window, "class", ev.class, "rule", ev.rule, "action", ev.action)
	for _, ch := range subs {
		select {
		case ch <- ev:
		default: // a watcher that does not read is skipped; it gets the snapshot when it joins again
		}
	}
	return nil, nil
}

// watchWindows sends the last windows, then each as it is reported, until
// the caller ends the call.
func (d *Daemon) watchWindows(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	ch := make(chan windowEvent, 16)
	d.wins.mu.Lock()
	if d.wins.subs == nil {
		d.wins.subs = map[chan windowEvent]struct{}{}
	}
	d.wins.subs[ch] = struct{}{}
	now := append([]windowEvent(nil), d.wins.last...)
	d.wins.mu.Unlock()
	defer func() {
		d.wins.mu.Lock()
		delete(d.wins.subs, ch)
		d.wins.mu.Unlock()
	}()
	for _, ev := range now {
		if err := call.Send(ctx, d.windowValue(ev)); err != nil {
			return nil, err
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case ev := <-ch:
			if err := call.Send(ctx, d.windowValue(ev)); err != nil {
				return nil, err
			}
		}
	}
}

func (d *Daemon) windowValue(ev windowEvent) any {
	f := map[string]any{"window": ev.window, "class": ev.class, "title": ev.title,
		"action": d.t.Enum("WindowAction." + ev.action), "at": ev.at}
	if ev.program != "" {
		f["program"] = ev.program
	}
	if ev.pid != 0 {
		f["pid"] = uint64(ev.pid)
	}
	if ev.rule != "" {
		f["rule"] = ev.rule
	}
	return d.t.MustStruct("WindowEvent", f)
}
