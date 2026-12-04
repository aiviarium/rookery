package vt

import (
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// Rookery's additions: what a terminal needs to draw a screen again on a
// fresh terminal (term.Serialize), which upstream keeps private.

func init() {
	// The parser works on bytes, and a byte of 0x80 to 0x9F is a C1
	// control to it, even in the middle of a UTF-8 character inside a
	// string. ✳ (E2 9C B3) in a title is then ST and ends it, and what
	// follows is printed. Terminals that decode UTF-8 first (xterm.js,
	// kitty, ghostty, alacritty) take every byte of a string as its data,
	// and so does this: only BEL, ESC \, CAN and SUB end one. The table is
	// the package's, and this program parses nothing else with it.
	t := parser.Table
	for _, s := range []parser.State{parser.OscStringState, parser.DcsStringState} {
		t.AddOne(0x9C, s, parser.PutAction, s)
	}
	for _, s := range []parser.State{parser.SosStringState, parser.PmStringState, parser.ApcStringState} {
		t.AddRange(0x80, 0xFF, s, parser.PutAction, s)
	}
}

// Screens returns the primary screen and the alternate one. The primary
// screen keeps what it showed while the alternate one is active.
func (e *Emulator) Screens() (primary, alternate *Screen) {
	return &e.scrs[0], &e.scrs[1]
}

// PendingWrap reports whether the cursor sits past the last column: the
// next character printed goes to the start of the next line.
func (e *Emulator) PendingWrap() bool {
	return e.atPhantom
}

// ModeSet reports whether a mode is set.
func (e *Emulator) ModeSet(m ansi.Mode) bool {
	return e.isModeSet(m)
}

// Title returns the window title the program set.
func (e *Emulator) Title() string {
	return e.title
}

// IconName returns the icon name the program set.
func (e *Emulator) IconName() string {
	return e.iconName
}

// WorkingDirectory returns the folder the program reported (OSC 7).
func (e *Emulator) WorkingDirectory() string {
	return e.cwd
}

// Charsets returns the character sets designated as G0 to G3 (nil for
// US ASCII) and which of them GL and GR invoke.
func (e *Emulator) Charsets() (sets [4]CharSet, gl, gr int) {
	return e.charsets, e.gl, e.gr
}

// SavedCursor returns the cursor DECSC saved, with its pen.
func (s *Screen) SavedCursor() Cursor {
	return s.saved
}
