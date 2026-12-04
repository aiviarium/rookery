package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/term"
)

// picker is a small program: a menu of three options moved with the arrow
// keys and chosen with Enter, after which it shows a prompt that echoes
// what is typed. It redraws its screen after every input, as programs do.
type picker struct {
	mu     sync.Mutex
	a      *Automation
	sel    int
	chosen string
	typed  string
	writes int
	out    chan *term.Screen
}

var options = []string{"Red", "Green", "Blue"}

func (p *picker) draw() *term.Screen {
	e := term.NewEmulator(40, 8, nil)
	defer e.Close()
	var b strings.Builder
	if p.chosen == "" {
		b.WriteString(" Pick a colour\r\n")
		for i, o := range options {
			mark := "  "
			if i == p.sel {
				mark = "❯ "
			}
			fmt.Fprintf(&b, " %s%d. %s\r\n", mark, i+1, o)
		}
		b.WriteString("\r\n Enter to select · Esc to cancel\x1b[?25l")
	} else {
		rule := strings.Repeat("─", 40)
		fmt.Fprintf(&b, "chose %s\r\n%s\r\n❯ %s\r\n%s", p.chosen, rule, p.typed, rule)
		fmt.Fprintf(&b, "\x1b[3;%dH", 3+len(p.typed))
	}
	e.Write([]byte(b.String()))
	return e.Screen(0)
}

func (p *picker) write(_ context.Context, b []byte) error {
	p.mu.Lock()
	p.writes++
	s := string(b)
	switch {
	case p.chosen != "":
		p.typed += s
	case s == "\x1b[B" || s == "\x1bOB":
		p.sel = min(p.sel+1, len(options)-1)
	case s == "\x1b[A" || s == "\x1bOA":
		p.sel = max(p.sel-1, 0)
	case s == "\r":
		p.chosen = options[p.sel]
	}
	screen := p.draw()
	p.mu.Unlock()
	// The screen settles a moment after the input, as a live one does,
	// screens in order.
	p.out <- screen
	return nil
}

const pickerProfile = `
profile: {id: picker}
node:
  - tag: choices
    where: {role: menu}
  - tag: prompt
    where: {role: input, source: "auto:rule-input"}
state:
  - name: choosing
    when: {exists: choices}
  - name: idle
    when: {exists: prompt}
action:
  - name: choose
    require: {state: choosing, hold: 50ms}
    steps:
      - select: {in: choices, option: $option, hold: 20ms}
      - key: enter
    expect: {state: idle, within: 2s}
  - name: submit
    require: {state: idle}
    steps:
      - type: $text
      - wait: {text-in: prompt, contains: $text}
        timeout: 2s
    expect: {changed: prompt, within: 2s}
  - name: back
    require: {state: choosing}
    steps:
      - key: esc
`

func newPicker(t *testing.T) (*picker, *Automation) {
	t.Helper()
	prof, err := ParseProfile([]byte(pickerProfile), "picker")
	if err != nil {
		t.Fatal(err)
	}
	p := &picker{out: make(chan *term.Screen, 64)}
	p.a = NewAutomation(prof, p.write)
	p.a.Update(p.draw())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for s := range p.out {
			p.a.Update(s)
		}
	}()
	t.Cleanup(func() {
		close(p.out)
		<-done
		p.a.Close()
	})
	return p, p.a
}

func ctxFor(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// An action waits for its require, moves a menu's selection one key at a
// time, and checks its expect; another types and waits for the echo.
func TestActions(t *testing.T) {
	p, a := newPicker(t)
	ctx := ctxFor(t)
	if s := a.Snapshot(); s.State != "choosing" || s.Profile != "picker" {
		t.Fatalf("snapshot: %+v", s)
	}
	rep, err := a.Act(ctx, "choose", map[string]string{"option": "blue"})
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	chosen := p.chosen
	p.mu.Unlock()
	if rep.StateBefore != "choosing" || rep.StateAfter != "idle" || chosen != "Blue" {
		t.Fatalf("report %+v, chosen %q", rep, chosen)
	}
	if _, err := a.Act(ctx, "submit", map[string]string{"text": "hello"}); err != nil {
		t.Fatal(err)
	}
	if m := a.Locate(TextQuery{Contains: "hello"}); len(m) != 1 || m[0].Row != 2 {
		t.Fatalf("located: %v", m)
	}
	// A require that does not hold fails at once, with the tree.
	_, err = a.Act(ctx, "back", nil)
	var e *Error
	if !errors.As(err, &e) || e.Kind != ErrRequire || !strings.Contains(e.Tree, "input") {
		t.Fatalf("a require that does not hold: %v", err)
	}
	if _, err := a.Act(ctx, "nope", nil); !errors.As(err, &e) || e.Kind != ErrAction {
		t.Fatalf("an unknown action: %v", err)
	}
}

// A wait times out with why, and a select names the options it has.
func TestWaitsAndSelectsFail(t *testing.T) {
	_, a := newPicker(t)
	ctx := ctxFor(t)
	_, err := a.Wait(ctx, &Cond{State: Strings{"idle"}}, 50*time.Millisecond)
	var e *Error
	if !errors.As(err, &e) || e.Kind != ErrTimeout || !strings.Contains(e.Message, "the state is not idle") {
		t.Fatalf("a wait that times out: %v", err)
	}
	err = a.Select(ctx, MenuRef{Tag: "choices"}, &SelectStep{Option: "purple"})
	if !errors.As(err, &e) || !strings.Contains(e.Message, "Red | Green | Blue") {
		t.Fatalf("a select of an option that is none: %v", err)
	}
	// Select by index from the end, and confirm.
	if err := a.Select(ctx, MenuRef{Tag: "choices"}, &SelectStep{Index: ptr(Index(-2)), Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Wait(ctx, &Cond{State: Strings{"idle"}}, 2*time.Second); err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }
