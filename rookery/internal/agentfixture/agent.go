// Package agentfixture is a scripted coding agent with a terminal screen, for tests and for webdev: a
// program, fake-agent. A client of a Rookery host can drive a real terminal and the program status it
// reports (OSC 7501: working while it works, idle at its prompt, blocked at its dialogs) without a model
// or a vendor's program. Rookery ships none of it; webdev and tests install it on the host they make.
//
// The agent draws a screen like the coding agents' (a prompt between two rules, a spinner line while it
// works, numbered dialogs) and does what a prompt's directives say:
//
//	[[approve]]  ask permission to run a command, then say whether it ran
//	[[ask]]      ask which colour, then say which was picked
//	[[hold]]     keep working until Esc
//	[[exit N]]   end the program with code N
//
// A prompt without a directive is answered with "You said: ..." after a short turn.
package agentfixture

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

// Name is the program's name.
const Name = "fake-agent"

// turnTime is how long a turn works before it answers.
const turnTime = 300 * time.Millisecond

const rule = "────────────────────────────────────────────────────────────────────────────────"

var directive = regexp.MustCompile(`\[\[(approve|ask|hold|exit)(?: (\d+))?\]\]`)

// Run is the program: it uses the terminal on standard input and output until it exits, and returns
// its exit code.
func Run() int {
	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		fmt.Fprintln(os.Stderr, Name+": needs a terminal:", err)
		return 2
	}
	defer func() { _ = term.Restore(fd, old) }()
	a := &agent{out: os.Stdout, done: make(chan int, 1)}
	a.write("\x1b[?2004h")
	a.draw()
	go a.read(os.Stdin)
	code := <-a.done
	a.write("\x1b[?2004l\x1b[2J\x1b[H")
	return code
}

type mode int

const (
	idle mode = iota
	working
	approving
	asking
)

type agent struct {
	out  io.Writer
	done chan int

	mu         sync.Mutex
	mode       mode
	prompt     string
	transcript []string
	options    []string
	selected   int
	turn       int
	paste      bool
	ended      bool
	reported   string // the last status body sent
}

func (a *agent) write(s string) { _, _ = io.WriteString(a.out, s) }

// report tells the terminal the program's state, as a Program Status Protocol report (OSC 7501), when it
// changed.
func (a *agent) report(b *strings.Builder) {
	body := "state=idle"
	switch a.mode {
	case working:
		body = "state=working"
	case approving:
		body = "state=blocked:kind=permission"
	case asking:
		body = "state=blocked:kind=question"
	}
	body += ":app=" + Name
	if body != a.reported {
		a.reported = body
		b.WriteString("\x1b]7501;" + body + "\x1b\\")
	}
}

// draw repaints the whole screen as one synchronized update, writing over the last frame: a screen that is
// cleared and drawn again shows a blank one between.
func (a *agent) draw() {
	var b strings.Builder
	a.report(&b)
	b.WriteString("\x1b[?2026h\x1b[H")
	line := func(s string) { b.WriteString(s + "\x1b[K\r\n") }
	line(Name + " v1.0.0")
	line("")
	t := a.transcript
	if len(t) > 10 {
		t = t[len(t)-10:]
	}
	for _, l := range t {
		line(l)
	}
	line("")
	switch a.mode {
	case approving:
		line(rule)
		line(" Do you want to proceed?")
		line("   echo hello")
		a.menu(&b)
		line(" Esc to cancel")
	case asking:
		line(rule)
		line(" ☐ Colour")
		line(" Which colour?")
		a.menu(&b)
		line(rule)
		line(" Enter to select · ↑/↓ to navigate")
	default:
		if a.mode == working {
			line("✢ Working… (esc to interrupt)")
		} else {
			line("")
		}
		line(rule)
		line("❯ " + a.prompt)
		line(rule)
		line("  ? for shortcuts")
	}
	b.WriteString("\x1b[J\x1b[?2026l")
	a.write(b.String())
}

func (a *agent) menu(b *strings.Builder) {
	for i, o := range a.options {
		mark := "  "
		if i == a.selected {
			mark = "❯ "
		}
		fmt.Fprintf(b, " %s%d. %s\x1b[K\r\n", mark, i+1, o)
	}
}

// read parses what is typed: text, Enter, Esc, arrows, Ctrl+U, and a bracketed paste.
func (a *agent) read(in io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := in.Read(buf)
		if n > 0 {
			a.input(string(buf[:n]))
		}
		if err != nil {
			a.end(1)
			return
		}
	}
}

func (a *agent) input(s string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for len(s) > 0 && !a.ended {
		switch {
		case strings.HasPrefix(s, "\x1b[200~"):
			a.paste, s = true, s[6:]
		case strings.HasPrefix(s, "\x1b[201~"):
			a.paste, s = false, s[6:]
		case strings.HasPrefix(s, "\x1b[A"):
			a.move(-1)
			s = s[3:]
		case strings.HasPrefix(s, "\x1b[B"):
			a.move(1)
			s = s[3:]
		case strings.HasPrefix(s, "\x1b[") || strings.HasPrefix(s, "\x1bO"):
			// Another sequence: skip to its final byte.
			i := 2
			for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
				i++
			}
			s = s[min(i+1, len(s)):]
		case s[0] == 0x1b:
			a.escape()
			s = s[1:]
		case a.paste && (s[0] == '\r' || s[0] == '\n'):
			a.prompt += " "
			s = s[1:]
		case s[0] == '\r' || s[0] == '\n':
			a.enter()
			s = s[1:]
		case s[0] == 0x15: // Ctrl+U
			a.prompt = ""
			s = s[1:]
		case s[0] == 0x03: // Ctrl+C
			a.finish(130)
			return
		case s[0] >= '1' && s[0] <= '9' && (a.mode == approving || a.mode == asking):
			if i := int(s[0] - '1'); i < len(a.options) {
				a.selected = i
			}
			s = s[1:]
		case s[0] >= 0x20 && s[0] != 0x7f:
			if a.mode == idle || a.mode == working {
				a.prompt += string(s[0])
			}
			s = s[1:]
		case s[0] == 0x7f && a.prompt != "":
			a.prompt = a.prompt[:len(a.prompt)-1]
			s = s[1:]
		default:
			s = s[1:]
		}
	}
	if !a.ended {
		a.draw()
	}
}

func (a *agent) move(d int) {
	if a.mode == approving || a.mode == asking {
		a.selected = (a.selected + d + len(a.options)) % len(a.options)
	}
}

func (a *agent) escape() {
	switch a.mode {
	case working:
		a.turn++ // the turn's end no longer counts
		a.transcript = append(a.transcript, "● Interrupted")
		a.mode = idle
	case approving:
		a.transcript = append(a.transcript, "● Denied")
		a.mode = idle
	case asking:
		a.transcript = append(a.transcript, "● No colour picked")
		a.mode = idle
	}
}

func (a *agent) enter() {
	switch a.mode {
	case idle:
		text := strings.TrimSpace(a.prompt)
		a.prompt = ""
		if text == "" {
			return
		}
		a.transcript = append(a.transcript, "› "+text)
		a.start(text)
	case approving:
		a.transcript = append(a.transcript, "● Ran: echo hello")
		a.mode = idle
	case asking:
		a.transcript = append(a.transcript, "● Picked "+a.options[a.selected])
		a.mode = idle
	}
}

// start begins a turn for a prompt.
func (a *agent) start(text string) {
	a.turn++
	turn := a.turn
	a.mode = working
	d := directive.FindStringSubmatch(text)
	if d == nil {
		a.later(turn, turnTime, func() { a.say("You said: " + text) })
		return
	}
	switch d[1] {
	case "approve":
		a.later(turn, turnTime, func() { a.dialog(approving, []string{"Yes", "No"}) })
	case "ask":
		a.later(turn, turnTime, func() { a.dialog(asking, []string{"Red", "Green", "Blue"}) })
	case "hold":
	case "exit":
		code, _ := strconv.Atoi(d[2])
		go a.finishLocked(code)
	}
}

func (a *agent) dialog(m mode, options []string) {
	a.mode, a.options, a.selected = m, options, 0
}

func (a *agent) say(s string) {
	a.transcript = append(a.transcript, "● "+s)
	a.mode = idle
}

// later runs f under the lock after d, unless the turn was ended or replaced meanwhile.
func (a *agent) later(turn int, d time.Duration, f func()) {
	time.AfterFunc(d, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.ended || a.turn != turn || a.mode != working {
			return
		}
		f()
		a.draw()
	})
}

func (a *agent) finishLocked(code int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.finish(code)
}

func (a *agent) finish(code int) {
	if !a.ended {
		a.ended = true
		a.done <- code
	}
}

func (a *agent) end(code int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.finish(code)
}
