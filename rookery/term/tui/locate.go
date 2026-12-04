package tui

import (
	"regexp"
	"strings"
)

// Finding text and nodes, as Playwright's getByText does. A row is split
// into pieces on box-drawing characters and on runs of two or more spaces:
// Exact matches a whole piece, Contains and Regex match anywhere in a row.
// A no-break space on the screen matches a space.

// TextQuery is text to find on a screen.
type TextQuery struct {
	Exact    string
	Contains string
	Regex    *regexp.Regexp
	// Within limits the matches to a rectangle.
	Within *Rect
}

// TextMatch is text found on a screen.
type TextMatch struct {
	Row   int    `json:"row"`
	Col   int    `json:"col"`
	Width int    `json:"width"`
	Text  string `json:"text"`
}

// rowText is part of a row with each byte's column.
type rowMap struct {
	text string
	cols []int // the column of each byte of text
	end  int
}

func newRowMap(g *grid, row, from, to int) rowMap {
	var b strings.Builder
	var cols []int
	for c := from; c < min(to, g.cols); c++ {
		t := g.text[row][c]
		if t == "" {
			if c == from {
				t = " "
			} else {
				continue
			}
		}
		for range len(t) {
			cols = append(cols, c)
		}
		b.WriteString(t)
	}
	return rowMap{b.String(), cols, min(to, g.cols)}
}

func (m rowMap) match(row, start, end int, text string) TextMatch {
	col := m.end
	if start < len(m.cols) {
		col = m.cols[start]
	}
	after := m.end
	if end < len(m.cols) {
		after = m.cols[end]
	}
	return TextMatch{Row: row, Col: col, Width: after - col, Text: text}
}

func separator(r rune) bool { return r >= 0x2500 && r <= 0x259f }

// pieces are the byte ranges of a row's pieces.
func pieces(text string) [][2]int {
	var out [][2]int
	start, spaces := -1, 0
	for i, c := range text {
		switch {
		case separator(c):
			if start >= 0 {
				out = append(out, [2]int{start, i})
				start = -1
			}
			spaces = 0
		case c == ' ':
			spaces++
			if spaces >= 2 && start >= 0 {
				out = append(out, [2]int{start, i - 1})
				start = -1
			}
		default:
			if start < 0 {
				start = i
			}
			spaces = 0
		}
	}
	if start >= 0 {
		out = append(out, [2]int{start, len(text)})
	}
	var trimmed [][2]int
	for _, p := range out {
		e := p[0] + len(strings.TrimRight(text[p[0]:p[1]], " "))
		if p[0] < e {
			trimmed = append(trimmed, [2]int{p[0], e})
		}
	}
	return trimmed
}

func locate(g *grid, q TextQuery) []TextMatch {
	area := Rect{0, 0, g.rows, g.cols}
	if q.Within != nil {
		if r, ok := area.Intersect(*q.Within); ok {
			area = r
		} else {
			return nil
		}
	}
	exact := strings.TrimSpace(q.Exact)
	var out []TextMatch
	for row := area.Row; row < min(area.Bottom(), g.rows); row++ {
		m := newRowMap(g, row, area.Col, area.Right())
		switch {
		case exact != "":
			for _, p := range pieces(m.text) {
				if piece := m.text[p[0]:p[1]]; strings.TrimSpace(piece) == exact {
					s := p[0] + len(piece) - len(strings.TrimLeft(piece, " "))
					out = append(out, m.match(row, s, s+len(exact), exact))
				}
			}
		case q.Contains != "":
			for i := 0; ; {
				j := strings.Index(m.text[i:], q.Contains)
				if j < 0 {
					break
				}
				s := i + j
				out = append(out, m.match(row, s, s+len(q.Contains), q.Contains))
				i = s + len(q.Contains)
			}
		case q.Regex != nil:
			for _, loc := range q.Regex.FindAllStringIndex(m.text, -1) {
				if loc[0] < loc[1] {
					out = append(out, m.match(row, loc[0], loc[1], m.text[loc[0]:loc[1]]))
				}
			}
		}
	}
	return out
}

// Query finds nodes; every field given must hold.
type Query struct {
	Tag  string
	Role Role
	ID   string
	// Text is a part of the node's text or label, in any case.
	Text string
}

// Find is the nodes of a tree a query matches, top first.
func Find(t *Tree, q Query) []*Node {
	var out []*Node
	text := strings.ToLower(q.Text)
	for _, n := range t.Nodes() {
		if (q.Tag != "" && !n.HasTag(q.Tag)) || (q.Role != "" && n.Role != q.Role) || (q.ID != "" && n.ID != q.ID) {
			continue
		}
		if text != "" && !strings.Contains(strings.ToLower(n.Text), text) && !strings.Contains(strings.ToLower(n.Label), text) {
			continue
		}
		out = append(out, n)
	}
	return out
}
