package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/aiviarium/rookery/rookery/term"
)

// grid is a screen as cells: each cell's text, its first character (0 for
// the second column of a wide character) and its style.
type grid struct {
	rows, cols int
	text       [][]string
	ch         [][]rune
	st         [][]term.Style
	cursor     *[2]int
	screen     *term.Screen
}

var blank = term.Style{}

func newGrid(s *term.Screen) *grid {
	g := &grid{rows: s.Rows, cols: s.Cols, screen: s}
	for y := range s.Rows {
		text := make([]string, s.Cols)
		ch := make([]rune, s.Cols)
		st := make([]term.Style, s.Cols)
		for x := range ch {
			text[x], ch[x] = " ", ' '
		}
		if y < len(s.Lines) {
			x := 0
			for _, r := range s.Lines[y].Runs {
				style := blank
				if r.Style != nil {
					style = *r.Style
				}
				b := []byte(r.Text)
				for len(b) > 0 && x < s.Cols {
					cluster, w := ansi.FirstGraphemeCluster(b, ansi.GraphemeWidth)
					if len(cluster) == 0 {
						break
					}
					b = b[len(cluster):]
					w = max(w, 1)
					c := string(cluster)
					if c == "\u00a0" {
						// A no-break space reads as a space.
						c = " "
					}
					text[x], ch[x], st[x] = c, []rune(c)[0], style
					for i := 1; i < w && x+i < s.Cols; i++ {
						text[x+i], ch[x+i], st[x+i] = "", 0, style
					}
					x += w
				}
			}
		}
		g.text, g.ch, g.st = append(g.text, text), append(g.ch, ch), append(g.st, st)
	}
	if !s.Cursor.Hidden {
		g.cursor = &[2]int{s.Cursor.Row, s.Cursor.Col}
	}
	return g
}

func (g *grid) charAt(row, col int) rune {
	if row < 0 || row >= g.rows || col < 0 || col >= g.cols {
		return ' '
	}
	return g.ch[row][col]
}

func (g *grid) styleAt(row, col int) term.Style {
	if row < 0 || row >= g.rows || col < 0 || col >= g.cols {
		return blank
	}
	return g.st[row][col]
}

// textRange is the text of a row's columns, trailing spaces trimmed.
func (g *grid) textRange(row, from, to int) string {
	if row < 0 || row >= g.rows {
		return ""
	}
	var b strings.Builder
	for c := max(from, 0); c < min(to, g.cols); c++ {
		b.WriteString(g.text[row][c])
	}
	return strings.TrimRight(b.String(), " ")
}

// textOf is a rectangle's text, rows joined with \n, blank rows at either
// end left out.
func (g *grid) textOf(r Rect) string {
	var lines []string
	for y := r.Row; y < min(r.Bottom(), g.rows); y++ {
		lines = append(lines, g.textRange(y, r.Col, r.Right()))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	return strings.Join(lines, "\n")
}

// lines are every row's text.
func (g *grid) lines() []string {
	out := make([]string, g.rows)
	for y := range g.rows {
		out[y] = g.textRange(y, 0, g.cols)
	}
	return out
}

// box is a box drawn with box-drawing characters.
type box struct {
	outer  Rect
	title  string
	footer string
}

func (b box) inner() Rect {
	return Rect{b.outer.Row + 1, b.outer.Col + 1, max(b.outer.Rows-2, 0), max(b.outer.Cols-2, 0)}
}

func isTopLeft(c rune) bool     { return strings.ContainsRune("┌╭╔┏╒╓┍┎", c) }
func isTopRight(c rune) bool    { return strings.ContainsRune("┐╮╗┓╕╖┑┒", c) }
func isBottomLeft(c rune) bool  { return strings.ContainsRune("└╰╚┗╘╙┕┖", c) }
func isBottomRight(c rune) bool { return strings.ContainsRune("┘╯╝┛╛╜┙┚", c) }
func isHorizontal(c rune) bool {
	return strings.ContainsRune("─━═┄┅┈┉╌╍┬┴┼╤╧╥╨╦╩┯┷╪╫╬", c)
}
func isVerticalEdge(c rune) bool {
	return strings.ContainsRune("│┃║┆┇┊┋╎╏├┤╟╢╠╣┼┝┥┠┨╞╡", c)
}

// borderText is the text along a border, its border characters removed.
func (g *grid) borderText(row, from, to int) string {
	t := []rune(g.textRange(row, from, to))
	for i, c := range t {
		if isHorizontal(c) {
			t[i] = ' '
		}
	}
	return strings.Join(strings.Fields(string(t)), " ")
}

// boxes are every drawn box, outermost and topmost first.
func (g *grid) boxes() []box {
	var out []box
	for r := range g.rows {
		for c := range g.cols {
			if !isTopLeft(g.charAt(r, c)) {
				continue
			}
			right := -1
			for x := c + 1; x < g.cols; x++ {
				ch := g.charAt(r, x)
				if isTopRight(ch) {
					right = x
					break
				}
				if isTopLeft(ch) || isBottomLeft(ch) || isBottomRight(ch) || isVerticalEdge(ch) {
					break
				}
			}
			if right < 0 {
				continue
			}
			bottom := -1
			for y := r + 1; y < g.rows; y++ {
				ch := g.charAt(y, c)
				if isBottomLeft(ch) {
					bottom = y
					break
				}
				if !isVerticalEdge(ch) {
					break
				}
			}
			if bottom < 0 || !isBottomRight(g.charAt(bottom, right)) {
				continue
			}
			ok := true
			for y := r + 1; y < bottom; y++ {
				if !isVerticalEdge(g.charAt(y, right)) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			out = append(out, box{outer: Rect{r, c, bottom - r + 1, right - c + 1}, title: g.borderText(r, c+1, right),
				footer: g.borderText(bottom, c+1, right)})
		}
	}
	return out
}
