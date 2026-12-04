package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/term"
)

// Automation drives a terminal through its tree: it waits for conditions
// and runs a profile's actions. Its owner feeds it settled screens with
// Update, and it types through write. An action never types into a screen
// it did not expect: its require is checked first, every step that waits
// waits on the tree, never on a fixed sleep, and its expect is checked
// afterwards. A failure is an *Error that holds the tree it failed on.
type Automation struct {
	write func(ctx context.Context, b []byte) error

	mu      sync.Mutex
	tr      *Tracker
	start   time.Time
	screen  *term.Screen
	changed chan struct{}
	closed  bool
}

// Snapshot is what an automation knows at one moment.
type Snapshot struct {
	Profile string
	Version string
	State   string
	States  []string
	// Since is when the current state began.
	Since        time.Time
	Unrecognised bool
	Tree         *Tree
	// Offset is the output offset of the screen the tree is of.
	Offset uint64
	Frames int
}

// ErrorKind says what failed.
type ErrorKind string

// What can fail.
const (
	ErrRequire   ErrorKind = "require"
	ErrStep      ErrorKind = "step"
	ErrExpect    ErrorKind = "expect"
	ErrTimeout   ErrorKind = "timeout"
	ErrClosed    ErrorKind = "closed"
	ErrNoProfile ErrorKind = "no_profile"
	ErrAction    ErrorKind = "action"
	ErrInput     ErrorKind = "input"
)

// Error is a failed wait or action, with the tree it failed on.
type Error struct {
	Kind    ErrorKind
	Action  string
	Step    int // from 1, for ErrStep
	Message string
	State   string
	Tree    string // the tree rendered
}

func (e *Error) Error() string {
	var b strings.Builder
	if e.Action != "" {
		b.WriteString("action " + e.Action + ": ")
	}
	switch e.Kind {
	case ErrStep:
		fmt.Fprintf(&b, "step %d failed: ", e.Step)
	case ErrRequire, ErrExpect:
		b.WriteString(string(e.Kind) + " failed: ")
	}
	b.WriteString(e.Message)
	if e.State != "" {
		b.WriteString(" (state " + e.State + ")")
	}
	return b.String()
}

// Report is what an action did.
type Report struct {
	Action      string
	StateBefore string
	StateAfter  string
	Steps       int
	Took        time.Duration
}

// NewAutomation follows a terminal with a profile, or with none.
func NewAutomation(p *Profile, write func(ctx context.Context, b []byte) error) *Automation {
	return &Automation{write: write, tr: NewTracker(p), start: time.Now(), changed: make(chan struct{})}
}

// Update reads a settled screen; it reports whether the state changed.
func (a *Automation) Update(s *term.Screen) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return false
	}
	changed := a.tr.Update(time.Since(a.start), s)
	a.screen = s
	close(a.changed)
	a.changed = make(chan struct{})
	return changed
}

// Close ends the automation: its waits fail.
func (a *Automation) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.closed {
		a.closed = true
		close(a.changed)
	}
}

// Profile is the automation's profile, with its variants applied, or nil.
func (a *Automation) Profile() *Profile {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tr.Profile()
}

// State is the current state.
func (a *Automation) State() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tr.State()
}

// Snapshot is what the automation knows now.
func (a *Automation) Snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshotLocked()
}

func (a *Automation) snapshotLocked() Snapshot {
	s := Snapshot{Version: a.tr.Version(), State: a.tr.State(), States: a.tr.States(), Since: a.start.Add(a.tr.Since()),
		Unrecognised: a.tr.Unrecognised(), Tree: a.tr.Tree(), Frames: a.tr.Frames()}
	if p := a.tr.Profile(); p != nil {
		s.Profile = p.ID()
	}
	if a.screen != nil {
		s.Offset = a.screen.Offset
	}
	return s
}

// Locate finds text on the last screen.
func (a *Automation) Locate(q TextQuery) []TextMatch {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tr.Locate(q)
}

func (a *Automation) fail(kind ErrorKind, action string, step int, msg string) *Error {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := &Error{Kind: kind, Action: action, Step: step, Message: msg, State: a.tr.State()}
	if t := a.tr.Tree(); t != nil {
		e.Tree = t.Render()
	}
	return e
}

// check evaluates a condition now, with the channel that closes at the
// next screen.
func (a *Automation) check(c *Cond, before map[string]string) (<-chan struct{}, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.changed, a.closed, a.tr.Check(c, before)
}

// Wait waits until a condition holds, for its hold if it has one, at most
// timeout. state: X means the current state is X.
func (a *Automation) Wait(ctx context.Context, c *Cond, timeout time.Duration) (Snapshot, error) {
	return a.wait(ctx, c, timeout, nil)
}

func (a *Automation) wait(ctx context.Context, c *Cond, timeout time.Duration, before map[string]string) (Snapshot, error) {
	deadline := time.Now().Add(timeout)
	var hold time.Duration
	if c.Hold != nil {
		hold = time.Duration(*c.Hold)
	}
	var heldSince time.Time
	for {
		changed, closed, why := a.check(c, before)
		if why == nil {
			if heldSince.IsZero() {
				heldSince = time.Now()
			}
			if time.Since(heldSince) >= hold {
				return a.Snapshot(), nil
			}
		} else {
			heldSince = time.Time{}
		}
		if closed {
			return Snapshot{}, a.fail(ErrClosed, "", 0, "the terminal is gone")
		}
		// While it holds, wake when the hold is up even if nothing changes.
		wake := deadline
		if !heldSince.IsZero() && heldSince.Add(hold).Before(wake) {
			wake = heldSince.Add(hold)
		}
		t := time.NewTimer(time.Until(wake))
		select {
		case <-changed:
			t.Stop()
		case <-ctx.Done():
			t.Stop()
			return Snapshot{}, ctx.Err()
		case <-t.C:
			if !wake.Before(deadline) {
				msg := "the condition did not hold"
				if why != nil {
					msg = why.Error()
				} else if hold > 0 {
					msg = fmt.Sprintf("held for %s of %s", time.Since(heldSince).Round(time.Millisecond), hold)
				}
				return Snapshot{}, a.fail(ErrTimeout, "", 0, fmt.Sprintf("after %s: %s", timeout, msg))
			}
		}
	}
}

// Defaults of actions.
const (
	DefaultExpect     = 10 * time.Second
	DefaultSelect     = 5 * time.Second
	DefaultSelectHold = 200 * time.Millisecond
	// requireSlack is how much longer than its hold a require may take to
	// hold.
	requireSlack = 2 * time.Second
)

// Act runs a profile's action with variables.
func (a *Automation) Act(ctx context.Context, name string, vars map[string]string) (Report, error) {
	started := time.Now()
	p := a.Profile()
	if p == nil {
		return Report{}, a.fail(ErrNoProfile, name, 0, "no profile knows the program in this terminal")
	}
	act, err := p.Compile(name, vars)
	if err != nil {
		return Report{}, a.fail(ErrAction, name, 0, err.Error())
	}
	rep := Report{Action: name, StateBefore: a.State(), Steps: len(act.Steps)}
	a.mu.Lock()
	before := a.tr.TagTexts()
	a.mu.Unlock()
	if r := act.Require; r != nil {
		var err error
		switch {
		case r.Within != nil:
			_, err = a.Wait(ctx, r, time.Duration(*r.Within))
		case r.Hold != nil:
			_, err = a.Wait(ctx, r, time.Duration(*r.Hold)+requireSlack)
		default:
			if _, _, why := a.check(r, nil); why != nil {
				err = a.fail(ErrRequire, name, 0, why.Error())
			}
		}
		if err != nil {
			return rep, retag(err, ErrRequire, name, 0)
		}
	}
	for i, st := range act.Steps {
		if err := a.step(ctx, st); err != nil {
			return rep, retag(err, ErrStep, name, i+1)
		}
	}
	if e := act.Expect; e != nil {
		within := DefaultExpect
		if e.Within != nil {
			within = time.Duration(*e.Within)
		}
		if _, err := a.wait(ctx, e, within, before); err != nil {
			return rep, retag(err, ErrExpect, name, 0)
		}
	}
	rep.StateAfter, rep.Took = a.State(), time.Since(started)
	return rep, nil
}

func retag(err error, kind ErrorKind, action string, step int) error {
	if e, ok := err.(*Error); ok {
		e.Kind, e.Action, e.Step = kind, action, step
		return e
	}
	return err
}

func (a *Automation) modes() term.Modes {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.screen == nil {
		return term.Modes{}
	}
	return a.screen.Modes
}

func (a *Automation) input(ctx context.Context, b []byte) error {
	if err := a.write(ctx, b); err != nil {
		return a.fail(ErrInput, "", 0, err.Error())
	}
	return nil
}

// Keys presses named keys, encoded for the program's modes.
func (a *Automation) Keys(ctx context.Context, keys []string) error {
	b, err := term.EncodeKeys(keys, a.modes())
	if err != nil {
		return a.fail(ErrInput, "", 0, err.Error())
	}
	return a.input(ctx, b)
}

// Type types text as keys would: under the kitty protocol's report-all
// mode each character is encoded as a key.
func (a *Automation) Type(ctx context.Context, text string) error {
	m := a.modes()
	if m.Kitty&kittyAllAsEscapes == 0 {
		return a.input(ctx, []byte(text))
	}
	var keys []string
	for _, r := range text {
		switch r {
		case '\r', '\n':
			keys = append(keys, "enter")
		case '\t':
			keys = append(keys, "tab")
		case ' ':
			keys = append(keys, "space")
		case '+':
			keys = append(keys, "+")
		default:
			keys = append(keys, string(r))
		}
	}
	return a.Keys(ctx, keys)
}

const kittyAllAsEscapes = 8

// Paste pastes text, bracketed when the program asked.
func (a *Automation) Paste(ctx context.Context, text string) error {
	return a.input(ctx, term.Paste(text, a.modes()))
}

func (a *Automation) step(ctx context.Context, st Step) error {
	switch st.Kind {
	case StepKey:
		return a.Keys(ctx, st.Keys)
	case StepType:
		return a.Type(ctx, st.Text)
	case StepPaste:
		return a.Paste(ctx, st.Text)
	case StepWait:
		_, err := a.Wait(ctx, st.Wait, st.Timeout)
		return err
	case StepSelect:
		return a.Select(ctx, MenuRef{Tag: st.Select.In}, st.Select)
	}
	return fmt.Errorf("no step %s", st.Kind)
}

// MenuRef names a menu by its tag or its id.
type MenuRef struct {
	Tag string
	ID  string
}

func (m MenuRef) String() string {
	if m.Tag != "" {
		return "the menu tagged " + m.Tag
	}
	return "the menu " + m.ID
}

// Select moves a menu's selection onto an item, one arrow key at a time,
// waiting for the selection to move after each, then presses Enter when
// asked.
func (a *Automation) Select(ctx context.Context, menu MenuRef, sel *SelectStep) error {
	timeout, hold := DefaultSelect, DefaultSelectHold
	if sel.Timeout != nil {
		timeout = time.Duration(*sel.Timeout)
	}
	if sel.Hold != nil {
		hold = time.Duration(*sel.Hold)
	}
	deadline := time.Now().Add(timeout)
	lastPress := -1
	var atTarget time.Time
	for {
		a.mu.Lock()
		changed, closed := a.changed, a.closed
		var m *Node
		if t := a.tr.Tree(); t != nil {
			if menu.Tag != "" {
				m = t.FindTag(menu.Tag)
			} else {
				m = t.ByID(menu.ID)
			}
		}
		want, cur, perr := -1, -1, error(nil)
		if m != nil {
			items := m.Items()
			want, perr = pick(items, sel)
			cur = m.SelectedIndex()
		}
		a.mu.Unlock()
		if closed {
			return a.fail(ErrClosed, "", 0, "the terminal is gone")
		}
		switch {
		case perr != nil:
			return a.fail(ErrStep, "", 0, perr.Error())
		case m != nil && cur >= 0 && cur == want:
			if atTarget.IsZero() {
				atTarget = time.Now()
			}
			if time.Since(atTarget) >= hold {
				if sel.Confirm {
					return a.Keys(ctx, []string{"enter"})
				}
				return nil
			}
		case m != nil && cur >= 0 && cur != lastPress:
			atTarget = time.Time{}
			key := "up"
			if want > cur {
				key = "down"
			}
			if err := a.Keys(ctx, []string{key}); err != nil {
				return err
			}
			lastPress = cur
		default:
			atTarget = time.Time{}
		}
		wake := deadline
		if !atTarget.IsZero() && atTarget.Add(hold).Before(wake) {
			wake = atTarget.Add(hold)
		}
		t := time.NewTimer(time.Until(wake))
		select {
		case <-changed:
			t.Stop()
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
			if !wake.Before(deadline) {
				return a.fail(ErrTimeout, "", 0, fmt.Sprintf("the selection in %s did not reach its item in %s", menu, timeout))
			}
		}
	}
}

// pick is the index of the item a select step names.
func pick(items []*Node, sel *SelectStep) (int, error) {
	names := func() string {
		var l []string
		for _, it := range items {
			l = append(l, it.Display())
		}
		return strings.Join(l, " | ")
	}
	if sel.Index != nil {
		i := int(*sel.Index)
		if i < 0 {
			i += len(items)
		}
		if i < 0 || i >= len(items) {
			return -1, fmt.Errorf("no option %d; the options: %s", *sel.Index, names())
		}
		return i, nil
	}
	want := sel.Option
	if want == "" {
		want = sel.Label
	}
	if sel.Option != "" {
		for i, it := range items {
			if it.Key == want || it.Shortcut == want {
				return i, nil
			}
		}
	}
	w := strings.ToLower(want)
	for i, it := range items {
		if strings.Contains(strings.ToLower(it.Display()), w) {
			return i, nil
		}
	}
	for i, it := range items {
		if strings.Contains(strings.ToLower(it.Text), w) {
			return i, nil
		}
	}
	return -1, fmt.Errorf("no option %q; the options: %s", want, names())
}
