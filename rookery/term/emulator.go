// Package term is Rookery's terminal core: a headless emulator that keeps a
// terminal's screen (vt, a copy of charmbracelet/x/vt), the bytes that draw
// that screen again on a fresh terminal (Serialize), a bounded ring of raw
// output, and the encoding of named keys for the modes a program set.
// rookeryd's terminal holder (term/holder) runs programs on PTYs with it.
package term

import (
	"bytes"
	"fmt"
	"io"
	"strconv"

	"github.com/charmbracelet/x/ansi"

	"github.com/aiviarium/rookery/rookery/term/vt"
)

// HistoryLines is how many lines of scrollback an emulator keeps.
const HistoryLines = 5000

// kittyDepth bounds each screen's stack of kitty keyboard flags.
const kittyDepth = 16

// Emulator is a terminal's state, fed with what its program writes. It is
// not safe for concurrent use.
type Emulator struct {
	vt *vt.Emulator
	// The kitty keyboard protocol's flags, a stack per screen (primary,
	// alternate), which upstream does not keep.
	kitty    [2][]int
	modOther int
	done     chan struct{}
}

// NewEmulator makes an emulator of a size. The emulator answers a
// program's queries (device attributes, the cursor's position) by calling
// reply from a goroutine of its own, with no lock of the caller's held:
// reply must not block on the caller.
func NewEmulator(cols, rows int, reply func([]byte)) *Emulator {
	e := &Emulator{vt: vt.NewEmulator(cols, rows), done: make(chan struct{})}
	e.vt.SetScrollbackSize(HistoryLines)
	e.kittyHandlers()
	go func() {
		defer close(e.done)
		buf := make([]byte, 4096)
		for {
			n, err := e.vt.Read(buf)
			if n > 0 && reply != nil {
				reply(append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				return
			}
		}
	}()
	return e
}

// Close stops the emulator's reply goroutine.
func (e *Emulator) Close() {
	_ = e.vt.Close()
	<-e.done
}

// Write feeds output to the emulator.
func (e *Emulator) Write(p []byte) {
	_, _ = e.vt.Write(p)
}

// Resize gives the emulator a new size.
func (e *Emulator) Resize(cols, rows int) {
	if cols == e.vt.Width() && rows == e.vt.Height() {
		return
	}
	e.vt.Resize(cols, rows)
}

// Size is the emulator's columns and rows.
func (e *Emulator) Size() (cols, rows int) { return e.vt.Width(), e.vt.Height() }

// Title is the window title the program set.
func (e *Emulator) Title() string { return e.vt.Title() }

func (e *Emulator) screenIndex() int {
	if e.vt.IsAltScreen() {
		return 1
	}
	return 0
}

// kittyFlags are the current screen's kitty keyboard flags.
func (e *Emulator) kittyFlags() int {
	s := e.kitty[e.screenIndex()]
	if len(s) == 0 {
		return 0
	}
	return s[len(s)-1]
}

// kittyHandlers keeps the kitty keyboard protocol's flags
// (https://sw.kovidgoyal.net/kitty/keyboard-protocol/) and answers its
// query, as upstream does not.
func (e *Emulator) kittyHandlers() {
	e.vt.RegisterCsiHandler(ansi.Command('>', 0, 'u'), func(p ansi.Params) bool {
		f, _, _ := p.Param(0, 0)
		i := e.screenIndex()
		e.kitty[i] = append(e.kitty[i], f)
		if len(e.kitty[i]) > kittyDepth {
			e.kitty[i] = e.kitty[i][1:]
		}
		return true
	})
	e.vt.RegisterCsiHandler(ansi.Command('<', 0, 'u'), func(p ansi.Params) bool {
		n, _, _ := p.Param(0, 1)
		i := e.screenIndex()
		e.kitty[i] = e.kitty[i][:max(0, len(e.kitty[i])-max(n, 1))]
		return true
	})
	e.vt.RegisterCsiHandler(ansi.Command('=', 0, 'u'), func(p ansi.Params) bool {
		f, _, _ := p.Param(0, 0)
		mode, _, _ := p.Param(1, 1)
		i := e.screenIndex()
		if len(e.kitty[i]) == 0 {
			e.kitty[i] = []int{0}
		}
		top := &e.kitty[i][len(e.kitty[i])-1]
		switch mode {
		case 1:
			*top = f
		case 2:
			*top |= f
		case 3:
			*top &^= f
		}
		return true
	})
	e.vt.RegisterCsiHandler(ansi.Command('?', 0, 'u'), func(ansi.Params) bool {
		_, _ = io.WriteString(e.vt.InputPipe(), fmt.Sprintf("\x1b[?%du", e.kittyFlags()))
		return true
	})
	// xterm's modifyOtherKeys, resource 4 of XTMODKEYS.
	e.vt.RegisterCsiHandler(ansi.Command('>', 0, 'm'), func(p ansi.Params) bool {
		r, _, ok := p.Param(0, -1)
		if !ok || r == -1 {
			e.modOther = 0
			return true
		}
		if r == 4 {
			e.modOther, _, _ = p.Param(1, 0)
		}
		return true
	})
	// A full reset forgets them too; upstream's own handler then runs.
	e.vt.RegisterEscHandler('c', func() bool {
		e.kitty = [2][]int{}
		e.modOther = 0
		return false
	})
}

// Synchronizing reports whether the program is in a synchronized update
// (mode 2026): the screen is half drawn until it ends.
func (e *Emulator) Synchronizing() bool { return e.vt.ModeSet(ansi.ModeSynchronizedOutput) }

// Modes are the input modes the program set now.
func (e *Emulator) Modes() Modes {
	m := Modes{AppCursor: e.vt.ModeSet(ansi.ModeCursorKeys), AppKeypad: e.vt.ModeSet(ansi.ModeNumericKeypad),
		BracketedPaste: e.vt.ModeSet(ansi.ModeBracketedPaste), Newline: e.vt.ModeSet(ansi.ModeLineFeedNewLine), MouseSGR: e.vt.ModeSet(ansi.ModeMouseExtSgr),
		Focus: e.vt.ModeSet(ansi.ModeFocusEvent), Kitty: e.kittyFlags(), ModifyOtherKeys: e.modOther,
		Synchronizing: e.Synchronizing()}
	for _, mm := range []struct {
		mode ansi.Mode
		n    int
	}{{ansi.ModeMouseX10, 9}, {ansi.ModeMouseNormal, 1000}, {ansi.ModeMouseButtonEvent, 1002}, {ansi.ModeMouseAnyEvent, 1003}} {
		if e.vt.ModeSet(mm.mode) {
			m.Mouse = mm.n
		}
	}
	return m
}

// Screen is a copy of what the terminal shows, with up to history lines
// of scrollback (negative: all it keeps).
func (e *Emulator) Screen(history int) *Screen {
	cols, rows := e.Size()
	primary, alt := e.vt.Screens()
	scr := primary
	if e.vt.IsAltScreen() {
		scr = alt
	}
	s := &Screen{Cols: cols, Rows: rows, Alt: e.vt.IsAltScreen(), Title: e.vt.Title(), Cwd: e.vt.WorkingDirectory(), Modes: e.Modes()}
	for y := range rows {
		s.Lines = append(s.Lines, lineOf(func(x int) *cell { return cellAt(scr, x, y) }, cols))
	}
	if history != 0 {
		sb := primary.Scrollback()
		n := sb.Len()
		from := 0
		if history > 0 && n > history {
			from = n - history
		}
		for i := from; i < n; i++ {
			l := sb.Line(i)
			s.History = append(s.History, lineOf(func(x int) *cell {
				if x >= len(l) {
					return nil
				}
				return &l[x]
			}, len(l)))
		}
	}
	c := scr.Cursor()
	s.Cursor = Cursor{Row: c.Y, Col: c.X, Hidden: c.Hidden, Shape: int(c.Style), Blink: !c.Steady}
	return s
}

// lineOf turns cells into runs. A nil or empty cell is blank, but for the
// columns a wide character covers.
func lineOf(at func(x int) *cell, cols int) Line {
	var l Line
	var text []byte
	var cur Style
	flush := func() {
		if len(text) == 0 {
			return
		}
		r := Run{Text: string(text)}
		if !cur.IsZero() {
			st := cur
			r.Style = &st
		}
		l.Runs = append(l.Runs, r)
		text = text[:0]
	}
	for x := 0; x < cols; {
		c := at(x)
		w := 1
		var st Style
		content := " "
		if c != nil && c.Content != "" {
			content = c.Content
			w = max(c.Width, 1)
		}
		if c != nil {
			st = styleOf(&c.Style, &c.Link)
		}
		if st != cur {
			flush()
			cur = st
		}
		text = append(text, content...)
		x += w
	}
	flush()
	// Trailing blanks of the default style are left out.
	for len(l.Runs) > 0 {
		last := &l.Runs[len(l.Runs)-1]
		if last.Style != nil {
			break
		}
		last.Text = trimSpaces(last.Text)
		if last.Text != "" {
			break
		}
		l.Runs = l.Runs[:len(l.Runs)-1]
	}
	if len(l.Runs) == 0 {
		l.Runs = nil
	}
	return l
}

func trimSpaces(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	return s
}

// HandleOSC calls fn with the body of each OSC sequence numbered cmd (what
// follows "cmd;"), from the goroutine that feeds the emulator, while it is
// fed. fn must not call the emulator.
func (e *Emulator) HandleOSC(cmd int, fn func(body []byte)) {
	prefix := strconv.Itoa(cmd)
	e.vt.RegisterOscHandler(cmd, func(data []byte) bool {
		body, _ := bytes.CutPrefix(data, []byte(prefix))
		body, _ = bytes.CutPrefix(body, []byte(";"))
		fn(body)
		return true
	})
}
