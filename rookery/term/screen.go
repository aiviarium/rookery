package term

import (
	"strings"
)

// Screen is what a terminal shows at one moment: its rows of styled text,
// the cursor and the modes the program set. It is a copy, safe to keep,
// and travels as JSON between the terminal holder and rookeryd.
type Screen struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
	// Lines are the visible rows, top first.
	Lines []Line `json:"lines"`
	// History is scrollback above them, oldest first, when asked for.
	History []Line `json:"history,omitempty"`
	Cursor  Cursor `json:"cursor"`
	// Alt is set while the program draws on the alternate screen.
	Alt   bool   `json:"alt,omitempty"`
	Title string `json:"title,omitempty"`
	// Cwd is the folder the program reported with OSC 7.
	Cwd   string `json:"cwd,omitempty"`
	Modes Modes  `json:"modes"`
	// Offset is the output offset the screen shows: every byte before it
	// is drawn.
	Offset uint64 `json:"offset"`
}

// Line is one row: runs of cells drawn alike. Blank cells are spaces;
// trailing blank cells of the default style are left out.
type Line struct {
	Runs []Run `json:"r,omitempty"`
}

// Run is cells of one style. A wide character's two columns are one
// character of the text.
type Run struct {
	Text  string `json:"t"`
	Style *Style `json:"s,omitempty"`
}

// Cursor is where the next character goes and how the cursor looks.
type Cursor struct {
	Row    int  `json:"row"`
	Col    int  `json:"col"`
	Hidden bool `json:"hidden,omitempty"`
	// Shape is 0 block, 1 underline or 2 bar.
	Shape int  `json:"shape,omitempty"`
	Blink bool `json:"blink,omitempty"`
}

// Modes are what the program asked of the keyboard and the mouse, which
// decide how input is encoded for it.
type Modes struct {
	AppCursor      bool `json:"appCursor,omitempty"`
	AppKeypad      bool `json:"appKeypad,omitempty"`
	BracketedPaste bool `json:"bracketedPaste,omitempty"`
	// Newline is set when Enter sends CR LF (LNM).
	Newline bool `json:"newline,omitempty"`
	// Mouse is the tracking mode: 0 none, 9, 1000, 1002 or 1003.
	Mouse    int  `json:"mouse,omitempty"`
	MouseSGR bool `json:"mouseSgr,omitempty"`
	Focus    bool `json:"focus,omitempty"`
	// Kitty is the kitty keyboard protocol's flags, 0 when it is off.
	Kitty int `json:"kitty,omitempty"`
	// ModifyOtherKeys is xterm's modifyOtherKeys level, 0 when off.
	ModifyOtherKeys int `json:"modifyOtherKeys,omitempty"`
	// Synchronizing is set while the program is in a synchronized update
	// (mode 2026): the screen is half drawn, and readers wait for its end.
	Synchronizing bool `json:"synchronizing,omitempty"`
}

// Text is the line's text, without styles.
func (l Line) Text() string {
	var b strings.Builder
	for _, r := range l.Runs {
		b.WriteString(r.Text)
	}
	return strings.TrimRight(b.String(), " ")
}

// ANSI is the line with escape sequences for its styles, ending in a reset
// when it set one.
func (l Line) ANSI() string {
	var b strings.Builder
	styled := false
	for _, r := range l.Runs {
		switch {
		case r.Style != nil:
			b.WriteString(r.Style.SGR())
			styled = true
		case styled:
			b.WriteString("\x1b[0m")
			styled = false
		}
		b.WriteString(r.Text)
	}
	if styled {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// Text is the visible rows as text, a line each, trailing blank lines
// left out.
func (s *Screen) Text() string {
	lines := make([]string, len(s.Lines))
	for i, l := range s.Lines {
		lines[i] = l.Text()
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// Contains reports whether the visible rows show a text, which may not
// span rows.
func (s *Screen) Contains(text string) bool {
	for _, l := range s.Lines {
		if strings.Contains(l.Text(), text) {
			return true
		}
	}
	return false
}
