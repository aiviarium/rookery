package term

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Style is how a cell is drawn. Colors are a palette index ("0" to
// "255") or "#rrggbb"; empty is the terminal's default.
type Style struct {
	Fg        string `json:"fg,omitempty"`
	Bg        string `json:"bg,omitempty"`
	Underline string `json:"ul,omitempty"` // the underline's color
	// Lines is the underline: 1 single, 2 double, 3 curly, 4 dotted, 5
	// dashed.
	Lines   uint8  `json:"u,omitempty"`
	Bold    bool   `json:"b,omitempty"`
	Faint   bool   `json:"f,omitempty"`
	Italic  bool   `json:"i,omitempty"`
	Blink   bool   `json:"k,omitempty"`
	Reverse bool   `json:"r,omitempty"`
	Conceal bool   `json:"c,omitempty"`
	Strike  bool   `json:"s,omitempty"`
	Link    string `json:"l,omitempty"` // an OSC 8 hyperlink's URI
	// LinkID is the hyperlink's id= parameter, which joins the cells of
	// one link across lines.
	LinkID string `json:"li,omitempty"`
}

// IsZero reports whether the style is the default one.
func (s Style) IsZero() bool { return s == Style{} }

// styleOf converts the emulator's style and link.
func styleOf(st *uv.Style, l *uv.Link) Style {
	s := Style{Fg: colorName(st.Fg), Bg: colorName(st.Bg), Underline: colorName(st.UnderlineColor), Lines: uint8(st.Underline),
		Bold: st.Attrs&uv.AttrBold != 0, Faint: st.Attrs&uv.AttrFaint != 0, Italic: st.Attrs&uv.AttrItalic != 0,
		Blink: st.Attrs&(uv.AttrBlink|uv.AttrRapidBlink) != 0, Reverse: st.Attrs&uv.AttrReverse != 0,
		Conceal: st.Attrs&uv.AttrConceal != 0, Strike: st.Attrs&uv.AttrStrikethrough != 0}
	if l != nil && l.URL != "" {
		s.Link = l.URL
		for _, p := range strings.Split(l.Params, ":") {
			if id, ok := strings.CutPrefix(p, "id="); ok {
				s.LinkID = id
			}
		}
	}
	return s
}

func colorName(c color.Color) string {
	switch c := c.(type) {
	case nil:
		return ""
	case ansi.BasicColor:
		return strconv.Itoa(int(c))
	case ansi.IndexedColor:
		return strconv.Itoa(int(c))
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

// sgrColor appends the parameters that set a color: base is 30 for the
// foreground, 40 for the background and 0 for the underline's.
func sgrColor(b *strings.Builder, base int, c string) {
	if c == "" {
		return
	}
	if strings.HasPrefix(c, "#") && len(c) == 7 {
		v, err := strconv.ParseUint(c[1:], 16, 32)
		if err != nil {
			return
		}
		lead := base + 8
		if base == 0 {
			lead = 58
		}
		fmt.Fprintf(b, ";%d;2;%d;%d;%d", lead, v>>16, v>>8&0xff, v&0xff)
		return
	}
	n, err := strconv.Atoi(c)
	if err != nil || n < 0 || n > 255 {
		return
	}
	switch {
	case base != 0 && n < 8:
		fmt.Fprintf(b, ";%d", base+n)
	case base != 0 && n < 16:
		fmt.Fprintf(b, ";%d", base+60+n-8)
	case base == 0:
		fmt.Fprintf(b, ";58;5;%d", n)
	default:
		fmt.Fprintf(b, ";%d;5;%d", base+8, n)
	}
}

// SGR is the sequence that sets exactly this style, from a reset. The
// hyperlink is not part of it.
func (s Style) SGR() string {
	var b strings.Builder
	b.WriteString("\x1b[0")
	for _, a := range []struct {
		on bool
		n  string
	}{{s.Bold, "1"}, {s.Faint, "2"}, {s.Italic, "3"}, {s.Blink, "5"}, {s.Reverse, "7"}, {s.Conceal, "8"}, {s.Strike, "9"}} {
		if a.on {
			b.WriteString(";" + a.n)
		}
	}
	switch {
	case s.Lines == 1:
		b.WriteString(";4")
	case s.Lines > 1:
		// The extended form, colon-separated, as kitty and xterm.js read it.
		fmt.Fprintf(&b, ";4:%d", s.Lines)
	}
	sgrColor(&b, 30, s.Fg)
	sgrColor(&b, 40, s.Bg)
	sgrColor(&b, 0, s.Underline)
	b.WriteString("m")
	return b.String()
}

// linkSeq is the OSC 8 sequence that starts (or, empty, ends) a link.
func linkSeq(s Style) string {
	if s.Link == "" {
		return "\x1b]8;;\x1b\\"
	}
	params := ""
	if s.LinkID != "" {
		params = "id=" + s.LinkID
	}
	return "\x1b]8;" + params + ";" + s.Link + "\x1b\\"
}
