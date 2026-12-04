package term

import (
	"fmt"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/aiviarium/rookery/rookery/term/vt"
)

type cell = uv.Cell

func cellAt(s *vt.Screen, x, y int) *cell { return s.CellAt(x, y) }

// painter writes cells, keeping track of the pen and the link so each
// changes only when it has to.
type painter struct {
	b   strings.Builder
	pen Style
}

func (p *painter) setPen(s Style) {
	if s.Link != p.pen.Link || s.LinkID != p.pen.LinkID {
		p.b.WriteString(linkSeq(s))
	}
	look, was := s, p.pen
	look.Link, look.LinkID, was.Link, was.LinkID = "", "", "", ""
	if look != was {
		p.b.WriteString(look.SGR())
	}
	p.pen = s
}

func (p *painter) cup(row, col int) { fmt.Fprintf(&p.b, "\x1b[%d;%dH", row+1, col+1) }

// cells writes a row from where the cursor is, leaving out its trailing
// blank cells of the default style.
func (p *painter) cells(at func(x int) *cell, cols int) {
	end := 0
	for x := 0; x < cols; {
		c := at(x)
		w := 1
		if c != nil && c.Content != "" {
			w = max(c.Width, 1)
		}
		if c != nil && (c.Content != " " && c.Content != "" || !styleOf(&c.Style, &c.Link).IsZero()) {
			end = x + w
		}
		x += w
	}
	for x := 0; x < end; {
		c := at(x)
		w := 1
		var st Style
		content := " "
		if c != nil {
			st = styleOf(&c.Style, &c.Link)
			if c.Content != "" {
				content = c.Content
				w = max(c.Width, 1)
			}
		}
		p.setPen(st)
		p.b.WriteString(content)
		x += w
	}
}

// Serialize returns the bytes that draw the terminal again on a fresh
// terminal of its size: up to history lines of scrollback (negative: all
// it keeps), the primary screen, behind the alternate one when that is
// active, the cursor, the scroll region, the saved cursor, the pen, the
// modes, the character sets and the title. A viewer that joins gets these,
// then the output that follows. Tab stops and the palette are not kept.
func (e *Emulator) Serialize(history int) []byte {
	var p painter
	cols, rows := e.Size()
	primary, alt := e.vt.Screens()
	inAlt := e.vt.IsAltScreen()

	// Scrollback and the primary screen, as lines, so the viewer scrolls
	// the scrollback into its own.
	sb := primary.Scrollback()
	n := sb.Len()
	from := 0
	if history >= 0 && n > history {
		from = n - history
	}
	first := true
	newline := func() {
		if !first {
			p.b.WriteString("\r\n")
		}
		first = false
	}
	for i := from; i < n; i++ {
		l := sb.Line(i)
		newline()
		p.cells(func(x int) *cell {
			if x >= len(l) {
				return nil
			}
			return &l[x]
		}, len(l))
	}
	for y := range rows {
		newline()
		p.cells(func(x int) *cell { return cellAt(primary, x, y) }, cols)
	}

	scr := primary
	if inAlt {
		c := primary.Cursor()
		p.cup(c.Y, c.X)
		p.setPen(Style{})
		p.b.WriteString("\x1b[?1049h")
		for y := range rows {
			p.cup(y, 0)
			p.cells(func(x int) *cell { return cellAt(alt, x, y) }, cols)
		}
		scr = alt
	}
	p.setPen(Style{})

	region := scr.ScrollRegion()
	top := region.Min.Y
	if top != 0 || region.Max.Y != rows {
		fmt.Fprintf(&p.b, "\x1b[%d;%dr", top+1, region.Max.Y)
	}
	if sc := scr.SavedCursor(); sc != (vt.Cursor{}) {
		p.cup(sc.Y, sc.X)
		p.setPen(styleOf(&sc.Pen, &sc.Link))
		p.b.WriteString("\x1b7")
	}
	row := 0
	if e.vt.ModeSet(ansi.ModeOrigin) {
		p.b.WriteString("\x1b[?6h")
		row = -top
	}
	c := scr.Cursor()
	if e.vt.PendingWrap() && c.X == cols-1 {
		// Writing the last cell again leaves the viewer waiting to wrap
		// too.
		x := cols - 1
		if t := cellAt(scr, x, c.Y); t != nil && t.Content == "" && x > 0 {
			if w := cellAt(scr, x-1, c.Y); w != nil && w.Width == 2 {
				x--
			}
		}
		p.cup(c.Y+row, x)
		t := cellAt(scr, x, c.Y)
		content := " "
		var st Style
		if t != nil {
			st = styleOf(&t.Style, &t.Link)
			if t.Content != "" {
				content = t.Content
			}
		}
		p.setPen(st)
		p.b.WriteString(content)
	} else {
		p.cup(c.Y+row, c.X)
	}
	p.setPen(styleOf(&c.Pen, &c.Link))

	p.b.WriteString(e.modeSeqs(c))
	return []byte(p.b.String())
}

// decModes are the private modes a program may set and a viewer has to
// know, in the order they are set again.
var decModes = []int{1, 9, 1000, 1002, 1003, 1004, 1005, 1006, 1015, 1016, 2004, 2031, 2048, 9001}

// modeSeqs sets the modes, the cursor's look, the keyboard protocols, the
// character sets and the title.
func (e *Emulator) modeSeqs(c vt.Cursor) string {
	var b strings.Builder
	for _, m := range decModes {
		if e.vt.ModeSet(ansi.DECMode(m)) {
			fmt.Fprintf(&b, "\x1b[?%dh", m)
		}
	}
	if e.vt.ModeSet(ansi.ModeNumericKeypad) {
		b.WriteString("\x1b=")
	}
	if !e.vt.ModeSet(ansi.ModeAutoWrap) {
		b.WriteString("\x1b[?7l")
	}
	if e.vt.ModeSet(ansi.ModeInsertReplace) {
		b.WriteString("\x1b[4h")
	}
	if e.vt.ModeSet(ansi.ModeLineFeedNewLine) {
		b.WriteString("\x1b[20h")
	}
	if c.Hidden {
		b.WriteString("\x1b[?25l")
	}
	if c.Style != vt.CursorBlock || c.Steady {
		// DECSCUSR: 1 and 2 a block, 3 and 4 an underline, 5 and 6 a bar;
		// odd ones blink.
		n := int(c.Style)*2 + 1
		if c.Steady {
			n++
		}
		fmt.Fprintf(&b, "\x1b[%d q", n)
	}
	for _, f := range e.kitty[e.screenIndex()] {
		fmt.Fprintf(&b, "\x1b[>%du", f)
	}
	if e.modOther > 0 {
		fmt.Fprintf(&b, "\x1b[>4;%dm", e.modOther)
	}
	sets, gl, _ := e.vt.Charsets()
	for i, cs := range sets {
		if d := designator(cs); d != 0 {
			fmt.Fprintf(&b, "\x1b%c%c", "()*+"[i], d)
		}
	}
	switch gl {
	case 1:
		b.WriteByte(0x0e) // SO
	case 2:
		b.WriteString("\x1bn") // LS2
	case 3:
		b.WriteString("\x1bo") // LS3
	}
	if t := printable(e.vt.IconName()); t != "" && t != e.vt.Title() {
		b.WriteString("\x1b]1;" + t + "\x07")
	}
	if t := printable(e.vt.Title()); t != "" {
		b.WriteString("\x1b]2;" + t + "\x07")
	}
	if d := printable(e.vt.WorkingDirectory()); d != "" {
		b.WriteString("\x1b]7;" + d + "\x1b\\")
	}
	return b.String()
}

// designator is the final byte that designates a character set, 0 for US
// ASCII, which is every set's default.
func designator(cs vt.CharSet) byte {
	switch {
	case cs == nil:
		return 0
	case cs['q'] == vt.SpecialDrawing['q']:
		return '0'
	case cs['$'] == vt.UK['$']:
		return 'A'
	}
	return 0
}

// printable drops control characters, which would end or break a string
// sequence.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
}
