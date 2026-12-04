package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/aiviarium/rookery/rookery/term"
)

// Segmentation: the raw tree of a screen, with no knowledge of any
// program. A region (the screen, or the inside of a box) is read top to
// bottom:
//
//  1. Boxes drawn with box-drawing characters become panes, read in turn.
//  2. A long vertical line splits the rows it spans into a left and a
//     right pane.
//  3. Rows are blank, rules (─ ━ ═ ▔ ╌ ┄ …) or content. Runs of rows filled
//     with one background become panes.
//  4. Solid rules split the region into sections, dashed rules split them
//     again. A section of one to four rows between two rules that starts
//     with a prompt glyph or holds the cursor is an input; other sections
//     below a rule are panes.
//  5. Blank rows split the rest into blocks. In a block, numbered lines and
//     lines with a selection marker (❯ › ▶ …) aligned with their siblings
//     become menus or lists, key hints become hints, spinner lines
//     progress, aligned columns tables, bold first lines headings, and the
//     rest is text.
//  6. Then the node under the visible cursor is focused, panes holding a
//     menu become dialogs, and a numbered menu outside any pane joins the
//     text above it and the hint below it in a dialog.

// Segment builds the raw tree of a screen. Ids are provisional (n0, n1, …
// in document order) until a Tracker assigns lasting ones.
func Segment(s *term.Screen) *Tree {
	g := newGrid(s)
	seg := &segmenter{g: g, boxes: g.boxes()}
	full := Rect{0, 0, g.rows, g.cols}
	root := newNode(RoleScreen, full, g.textOf(full), "auto:screen")
	root.Children = seg.region(full, nil)
	seg.postProcess(root)
	n := 0
	for _, x := range root.Walk() {
		x.ID = fmt.Sprintf("n%d", n)
		n++
	}
	root.ID = "screen"
	return &Tree{Root: root, Rows: g.rows, Cols: g.cols, Cursor: g.cursor, Title: s.Title, Alt: s.Alt}
}

type strength int

const (
	solid strength = iota
	dashed
)

type itemKind int

const (
	itemBlank itemKind = iota
	itemRule
	itemLine
	itemBox
	itemFill
)

// item is a row of a region, or a box or a fill spanning rows.
type item struct {
	kind     itemKind
	row      int // the first row; a box's index for itemBox
	end      int // one past the last row of a fill
	strength strength
	label    string
	box      int
}

func (it item) first(s *segmenter) int {
	if it.kind == itemBox {
		return s.boxes[it.box].outer.Row
	}
	return it.row
}

func (it item) last(s *segmenter) int {
	switch it.kind {
	case itemFill:
		return it.end - 1
	case itemBox:
		return s.boxes[it.box].outer.Bottom() - 1
	}
	return it.row
}

// line is what segmentation knows of one row of content in a region.
type line struct {
	row        int
	col0, col1 int // the region's columns
	indent     int // the first non-blank column
	end        int // one past the last non-blank column
	text       string
	marker     rune // a selection marker before the text, or 0
	bodyCol    int  // the column of the text after a marker
	number     string
	style      term.Style
	hint       bool
	progress   bool
	highlight  bool // most cells reverse video or on a background
}

type segmenter struct {
	g     *grid
	boxes []box
}

var (
	markers      = []rune("❯›▶►➤→❱»")
	promptGlyphs = []rune("❯›>➜▶λ$%❱»→")
	entryGlyphs  = []rune("•●⏺⎿└✻✳✶✢✽›❯◆■")
	verticals    = []rune("│┃║┆╎┊▏▕")

	numbered   = regexp.MustCompile(`^(\d{1,2}|[a-zA-Z])[.)]\s+\S`)
	shortcutRe = regexp.MustCompile(`\s\(([A-Za-z0-9]{1,6}|esc|enter|tab)\)\s*$`)
	strongKey  = regexp.MustCompile(`(?i)^(esc|escape|enter|return|ctrl|alt|shift|backspace|pgup|pgdn|f[1-9][0-2]?|[↑↓←→⏎⇧⌥⌘↵?]|\^[a-z]|ctrl\+\S+|alt\+\S+|shift\+\S+|tab|space)(\s*/\s*\S+)?(\s+|$)`)
	keyAction  = regexp.MustCompile(`(?i)(\b(esc|escape|enter|return|tab|space|ctrl\+\w+|\^[a-z]|backspace|shift\+tab)\s+(to|for)\s+\w|\b(press|hit)\s+(any key|esc|escape|enter|return|tab|space|ctrl|\^[a-z]|[a-z]\b))`)
	progressRe = regexp.MustCompile(`(?i)(^[^\p{L}\p{N}\s]{1,2}\s+\p{L}[\p{L}\-' ]{2,40}(…|\.\.\.)|^[^\p{L}\p{N}\s]{1,2}\s+\p{L}+\s+\(\d+[smh]\b|^[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏⣾⣽⣻⢿⡿⣟⣯⣷]\s)`)
	interrupt  = regexp.MustCompile(`(?i)\b(esc|ctrl\+c|\^c) to (interrupt|cancel the turn|stop)\b`)
	segments   = regexp.MustCompile(` · | • | \| |\s{2,}`)
)

func ruleStrength(c rune) (strength, bool) {
	switch c {
	case '─', '━', '═', '▔', '▁', '⎯', '—', '=':
		return solid, true
	case '╌', '╍', '┄', '┅', '┈', '┉', '╴', '╶', '-', '·':
		return dashed, true
	}
	return 0, false
}

func splitSegments(t string) []string {
	var out []string
	for _, s := range segments.Split(t, -1) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func isHintText(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" || utf8.RuneCountInString(t) > 160 {
		return false
	}
	segs := splitSegments(t)
	if len(segs) <= 1 {
		return keyAction.MatchString(t) && utf8.RuneCountInString(t) <= 80
	}
	keyed := 0
	for _, s := range segs {
		if strongKey.MatchString(s) || keyAction.MatchString(s) {
			keyed++
		}
	}
	return keyed >= 1 && keyed*2 >= len(segs)
}

func isProgressText(text string) bool {
	return progressRe.MatchString(strings.TrimSpace(text)) || (interrupt.MatchString(text) && !isHintText(text))
}

func isBusyText(text string) bool { return isProgressText(text) || interrupt.MatchString(text) }

func isChecked(text string) bool {
	return strings.ContainsAny(text, "✔✓☑◉☒") || strings.HasPrefix(text, "[x]") || strings.HasPrefix(text, "[X]") ||
		strings.HasPrefix(text, "(●)")
}

func blankish(c rune) bool { return c == ' ' || c == 0 }

func inHole(holes []Rect, row, col int) bool {
	for _, h := range holes {
		if h.Contains(row, col) {
			return true
		}
	}
	return false
}

func (s *segmenter) ch(row, col int) rune { return s.g.charAt(row, col) }

// lineText is a row's text between two columns, holes blanked.
func (s *segmenter) lineText(row, from, to int, holes []Rect) string {
	hit := false
	for _, h := range holes {
		if h.Row <= row && row < h.Bottom() {
			hit = true
		}
	}
	if !hit {
		return s.g.textRange(row, from, to)
	}
	var b strings.Builder
	for c := from; c < to; c++ {
		if inHole(holes, row, c) {
			b.WriteByte(' ')
		} else if row < s.g.rows && c >= 0 && c < s.g.cols {
			b.WriteString(s.g.text[row][c])
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// dominantStyle is the most frequent style of the non-blank cells of a
// rectangle.
func (s *segmenter) dominantStyle(r Rect) term.Style {
	type count struct {
		st term.Style
		n  int
	}
	var counts []count
	for y := r.Row; y < min(r.Bottom(), s.g.rows); y++ {
		for x := r.Col; x < min(r.Right(), s.g.cols); x++ {
			if blankish(s.ch(y, x)) {
				continue
			}
			st := s.g.styleAt(y, x)
			found := false
			for i := range counts {
				if counts[i].st == st {
					counts[i].n++
					found = true
					break
				}
			}
			if !found {
				counts = append(counts, count{st, 1})
			}
		}
	}
	// The last of equally frequent styles wins.
	best := count{}
	for _, c := range counts {
		if c.n >= best.n {
			best = c
		}
	}
	return best.st
}

func textStyle(st term.Style) TextStyle {
	return TextStyle{Bold: st.Bold, Dim: st.Faint, Italic: st.Italic, Underline: st.Lines > 0, Reverse: st.Reverse, Fg: st.Fg, Bg: st.Bg}
}

// fillBg is the background at least 90% of a row's cells share in a
// region, when it is not the default.
func (s *segmenter) fillBg(row int, r Rect, holes []Rect) string {
	var bgs []string
	var counts []int
	total := 0
	for c := r.Col; c < r.Right(); c++ {
		if inHole(holes, row, c) {
			continue
		}
		total++
		st := s.g.styleAt(row, c)
		bg := st.Bg
		if st.Reverse {
			bg = "reverse"
		}
		if i := slices.Index(bgs, bg); i >= 0 {
			counts[i]++
		} else {
			bgs, counts = append(bgs, bg), append(counts, 1)
		}
	}
	best, n := "", 0
	for i, bg := range bgs {
		if counts[i] >= n {
			best, n = bg, counts[i]
		}
	}
	if best == "" || total == 0 || n*10 < total*9 {
		return ""
	}
	return best
}

var corners = "╭╮╰╯┌┐└┘├┤╔╗╚╝╠╣┏┓┗┛┣┫"

// ruleOf reads a row as a rule, with the text in it as its label.
func (s *segmenter) ruleOf(row int, r Rect, holes []Rect) (strength, string, bool) {
	var chars []rune
	var counts []int
	other := 0
	for c := r.Col; c < r.Right(); c++ {
		if inHole(holes, row, c) {
			continue
		}
		ch := s.ch(row, c)
		if blankish(ch) {
			continue
		}
		if _, ok := ruleStrength(ch); ok {
			if i := slices.Index(chars, ch); i >= 0 {
				counts[i]++
			} else {
				chars, counts = append(chars, ch), append(counts, 1)
			}
		} else {
			other++
		}
	}
	var best rune
	n := 0
	for i, ch := range chars {
		if counts[i] >= n {
			best, n = ch, counts[i]
		}
	}
	if n < 8 || n*2 < r.Cols || n < other*2 {
		return 0, "", false
	}
	t := strings.TrimSpace(s.lineText(row, r.Col, r.Right(), holes))
	// The edge of a box (╭───╮, ├───┤) whose other edges are not visible.
	if rs := []rune(t); len(rs) > 0 && (strings.ContainsRune(corners, rs[0]) || strings.ContainsRune(corners, rs[len(rs)-1])) {
		return 0, "", false
	}
	// ASCII and dots only count when they run unbroken, as ----- does.
	if best == '-' || best == '=' || best == '·' {
		if !strings.Contains(s.lineText(row, r.Col, r.Right(), holes), strings.Repeat(string(best), 8)) {
			return 0, "", false
		}
	}
	text := []rune(s.lineText(row, r.Col, r.Right(), holes))
	for i, c := range text {
		if _, ok := ruleStrength(c); ok && c != '·' {
			text[i] = ' '
		}
	}
	st, _ := ruleStrength(best)
	return st, strings.Join(strings.Fields(string(text)), " "), true
}

func (s *segmenter) line(row int, r Rect, holes []Rect) *line {
	indent, end := -1, r.Col
	for c := r.Col; c < r.Right(); c++ {
		if inHole(holes, row, c) {
			continue
		}
		if !blankish(s.ch(row, c)) {
			if indent < 0 {
				indent = c
			}
			end = c + 1
		}
	}
	if indent < 0 {
		return nil
	}
	// Take in the second column of a wide character at the end.
	if end < r.Right() && s.ch(row, end) == 0 {
		end++
	}
	l := &line{row: row, col0: r.Col, col1: r.Right(), indent: indent, end: end, bodyCol: indent}
	l.text = s.lineText(row, indent, end, holes)
	first := s.ch(row, indent)
	if slices.Contains(markers, first) || first == '>' {
		c := indent + 1
		for c < end && s.ch(row, c) == ' ' {
			c++
		}
		if c > indent+1 && c < end {
			l.marker, l.bodyCol = first, c
		}
	}
	body := s.lineText(row, l.bodyCol, end, holes)
	if m := numbered.FindStringSubmatch(body); m != nil {
		n := m[1]
		digits := strings.Trim(n, "0123456789") == ""
		if digits || strings.Contains(body, ") ") || (len(n) == 1 && n[0] >= 'a' && n[0] <= 'z') {
			// A letter and a dot must read as an option (a. Foo), not I. said.
			l.number = n
		}
	}
	if l.marker == '>' && l.number == "" {
		l.marker, l.bodyCol = 0, indent
	}
	l.style = s.dominantStyle(Rect{row, indent, 1, end - indent})
	l.progress = isProgressText(l.text)
	l.hint = !l.progress && isHintText(l.text)
	rev, total := 0, 0
	for c := indent; c < end; c++ {
		total++
		st := s.g.styleAt(row, c)
		if st.Reverse || st.Bg != "" {
			rev++
		}
	}
	l.highlight = total > 0 && rev*10 >= total*8
	return l
}

// region segments a region; holes are areas to leave out.
func (s *segmenter) region(r Rect, outerHoles []Rect) []*Node {
	if r.Rows <= 0 || r.Cols <= 0 {
		return nil
	}
	// Boxes directly inside the region.
	var inside, top []int
	for i, b := range s.boxes {
		if r.ContainsRect(b.outer) && b.outer != r {
			inside = append(inside, i)
		}
	}
	for _, i := range inside {
		nested := false
		for _, j := range inside {
			if j != i && s.boxes[j].outer.ContainsRect(s.boxes[i].outer) && s.boxes[j].outer != s.boxes[i].outer {
				nested = true
			}
		}
		if !nested {
			top = append(top, i)
		}
	}
	holes := slices.Clone(outerHoles)
	for _, i := range top {
		holes = append(holes, s.boxes[i].outer)
	}
	if split := s.verticalSplit(r, holes); split != nil {
		return split
	}
	var items []item
	var fills []string
	for y := r.Row; y < r.Bottom(); y++ {
		boxAt := -1
		inBox := false
		for _, i := range top {
			o := s.boxes[i].outer
			if o.Row == y && boxAt < 0 {
				boxAt = i
			}
			if o.Row < y && y < o.Bottom() {
				inBox = true
			}
		}
		if boxAt >= 0 {
			items = append(items, item{kind: itemBox, box: boxAt, row: y})
			fills = append(fills, "")
			continue
		}
		l := s.line(y, r, holes)
		if inBox && l == nil {
			fills = append(fills, "")
			continue
		}
		if inBox {
			fills = append(fills, "")
		} else {
			fills = append(fills, s.fillBg(y, r, holes))
		}
		if st, label, ok := s.ruleOf(y, r, holes); ok {
			items = append(items, item{kind: itemRule, row: y, strength: st, label: label})
		} else if l != nil {
			items = append(items, item{kind: itemLine, row: y})
		} else {
			items = append(items, item{kind: itemBlank, row: y})
		}
	}
	items = s.groupFills(items, fills, r)
	return s.layout(items, r, holes, solid)
}

// groupFills makes runs of rows on one background a fill.
func (s *segmenter) groupFills(items []item, fills []string, r Rect) []item {
	fillAt := func(y int) string {
		if y < r.Row || y >= r.Bottom() || y-r.Row >= len(fills) {
			return ""
		}
		return fills[y-r.Row]
	}
	plain := func(it item) bool { return it.kind == itemLine || it.kind == itemBlank }
	var out []item
	for i := 0; i < len(items); {
		y := items[i].first(s)
		bg := ""
		if plain(items[i]) {
			bg = fillAt(y)
		}
		if bg == "" {
			out = append(out, items[i])
			i++
			continue
		}
		j := i
		for j < len(items) && plain(items[j]) && items[j].first(s) == y+(j-i) {
			yj := items[j].first(s)
			same := fillAt(yj) == bg
			// One row on another background inside the fill is a
			// highlight in it.
			highlight := fillAt(yj) != "" && j > i && fillAt(yj+1) == bg && j+1 < len(items) && plain(items[j+1])
			if !same && !highlight {
				break
			}
			j++
		}
		hasText := false
		for _, it := range items[i:j] {
			if it.kind == itemLine {
				hasText = true
			}
		}
		n := j - i
		isolated := func(row int, ok bool) bool {
			if !ok {
				return true
			}
			for _, it := range items {
				if it.first(s) == row {
					if it.kind == itemLine {
						return fillAt(row) != ""
					}
					return true
				}
			}
			return true
		}
		above := y - 1
		below := y + n
		if hasText && (n >= 2 || (isolated(above, above >= r.Row) && isolated(below, below < r.Bottom()))) {
			out = append(out, item{kind: itemFill, row: y, end: y + n})
		} else {
			out = append(out, items[i:j]...)
		}
		i = j
	}
	return out
}

func (s *segmenter) verticalSplit(r Rect, holes []Rect) []*Node {
	if r.Cols < 20 || r.Rows < 3 {
		return nil
	}
	bc, bs, be := -1, 0, 0
	for c := r.Col + 4; c < r.Right()-4; c++ {
		for y := r.Row; y < r.Bottom(); {
			if slices.Contains(verticals, s.ch(y, c)) && !inHole(holes, y, c) {
				start := y
				for y < r.Bottom() && slices.Contains(verticals, s.ch(y, c)) && !inHole(holes, y, c) {
					y++
				}
				if bc < 0 || y-start > be-bs {
					bc, bs, be = c, start, y
				}
			} else {
				y++
			}
		}
	}
	if bc < 0 || be-bs < 3 || (be-bs)*10 < r.Rows*4 {
		return nil
	}
	var out []*Node
	if bs > r.Row {
		out = append(out, s.region(Rect{r.Row, r.Col, bs - r.Row, r.Cols}, holes)...)
	}
	for _, part := range []Rect{{bs, r.Col, be - bs, bc - r.Col}, {bs, bc + 1, be - bs, r.Right() - bc - 1}} {
		children := s.region(part, holes)
		if len(children) == 0 {
			continue
		}
		pane := newNode(RolePane, part, s.g.textOf(part), "auto:vsplit")
		for _, n := range children {
			if n.Role == RoleHeading || n.Role == RoleText {
				pane.Label = strings.TrimSpace(n.FirstLine())
				break
			}
		}
		pane.Children = children
		out = append(out, pane)
	}
	if be < r.Bottom() {
		out = append(out, s.region(Rect{be, r.Col, r.Bottom() - be, r.Cols}, holes)...)
	}
	return out
}

func (s *segmenter) boxNode(i int) *Node {
	b := s.boxes[i]
	n := newNode(RolePane, b.outer, s.g.textOf(b.inner()), "auto:box")
	n.Label = b.title
	n.Children = s.region(b.inner(), nil)
	if b.footer != "" {
		role := RoleText
		if isHintText(b.footer) {
			role = RoleHint
		}
		n.Children = append(n.Children, newNode(role, Rect{b.outer.Bottom() - 1, b.outer.Col, 1, b.outer.Cols}, b.footer, "auto:box-footer"))
	}
	return n
}

// layout lays out items, split first on rules of a strength.
func (s *segmenter) layout(items []item, r Rect, holes []Rect, level strength) []*Node {
	var splits []int
	for i, it := range items {
		if it.kind == itemRule && it.strength == level {
			splits = append(splits, i)
		}
	}
	if len(splits) == 0 {
		if level == solid {
			return s.layout(items, r, holes, dashed)
		}
		return s.blocks(items, r, holes)
	}
	var out []*Node
	bounds := append(append([]int{-1}, splits...), -1)
	for k := 0; k+1 < len(bounds); k++ {
		above, below := bounds[k], bounds[k+1]
		start, end := 0, len(items)
		if above >= 0 {
			start = above + 1
		}
		if below >= 0 {
			end = below
		}
		if above >= 0 {
			rule := items[above]
			rr := Rect{rule.row, r.Col, 1, r.Cols}
			sep := newNode(RoleSeparator, rr, s.lineText(rule.row, r.Col, r.Right(), holes), "auto:rule")
			sep.Label = rule.label
			sep.Style = textStyle(s.dominantStyle(rr))
			out = append(out, sep)
		}
		seg := items[start:end]
		var content []item
		for _, it := range seg {
			if it.kind != itemBlank {
				content = append(content, it)
			}
		}
		if len(content) == 0 {
			continue
		}
		first, last := content[0].first(s), content[len(content)-1].last(s)
		srect := Rect{first, r.Col, last - first + 1, r.Cols}
		cursorIn := s.g.cursor != nil && srect.Contains(s.g.cursor[0], s.g.cursor[1]) && !inHole(holes, s.g.cursor[0], s.g.cursor[1])
		allLines := true
		for _, it := range content {
			if it.kind != itemLine {
				allLines = false
			}
		}
		startsWithPrompt := false
		if content[0].kind == itemLine {
			if l := s.line(content[0].row, r, holes); l != nil && slices.Contains(promptGlyphs, s.ch(l.row, l.indent)) {
				startsWithPrompt = true
			}
		}
		if above >= 0 && below >= 0 && allLines && srect.Rows <= 4 && ((level == solid && startsWithPrompt) || cursorIn) {
			out = append(out, s.inputNode(srect, holes, "auto:rule-input"))
			continue
		}
		children := s.layout(seg, r, holes, dashed)
		if len(children) == 0 {
			continue
		}
		if above >= 0 || len(children) >= 2 {
			source := "auto:rule-below"
			if above >= 0 {
				source = "auto:rule-section"
			}
			pane := newNode(RolePane, srect, s.g.textOf(srect), source)
			if above >= 0 {
				pane.Label = items[above].label
			}
			pane.Children = children
			out = append(out, pane)
		} else {
			out = append(out, children...)
		}
	}
	return out
}

func (s *segmenter) inputNode(r Rect, holes []Rect, source string) *Node {
	var lines []*line
	for y := r.Row; y < r.Bottom(); y++ {
		if l := s.line(y, Rect{y, r.Col, 1, r.Cols}, holes); l != nil {
			lines = append(lines, l)
		}
	}
	col := r.Col
	for i, l := range lines {
		if i == 0 || l.indent < col {
			col = l.indent
		}
	}
	n := newNode(RoleInput, r, s.g.textOf(r), source)
	n.Style = textStyle(s.dominantStyle(r))
	// The value is the text after the prompt glyph, unless it is a dim
	// placeholder.
	var values []string
	placeholder := true
	body := col
	for i, l := range lines {
		from := min(body, l.indent)
		if i == 0 {
			c := l.indent
			if slices.Contains(promptGlyphs, s.ch(l.row, c)) {
				c++
				for c < l.end && s.ch(l.row, c) == ' ' {
					c++
				}
			}
			body, from = c, c
		}
		for c := from; c < l.end; c++ {
			if !blankish(s.ch(l.row, c)) && !s.g.styleAt(l.row, c).Faint {
				placeholder = false
			}
		}
		values = append(values, s.lineText(l.row, from, l.end, holes))
	}
	value := strings.TrimSpace(strings.Join(values, "\n"))
	empty := ""
	if placeholder && value != "" {
		n.Label, n.Value = value, &empty
	} else {
		n.Value = &value
	}
	return n
}

func (s *segmenter) blocks(items []item, r Rect, holes []Rect) []*Node {
	var out []*Node
	var run []*line
	flush := func() {
		if len(run) > 0 {
			out = append(out, s.block(run, r, holes)...)
			run = nil
		}
	}
	for _, it := range items {
		switch it.kind {
		case itemLine:
			if l := s.line(it.row, r, holes); l != nil {
				run = append(run, l)
			}
		case itemBlank:
			flush()
		case itemRule:
			flush()
			rr := Rect{it.row, r.Col, 1, r.Cols}
			sep := newNode(RoleSeparator, rr, s.lineText(it.row, r.Col, r.Right(), holes), "auto:rule")
			sep.Label = it.label
			out = append(out, sep)
		case itemBox:
			flush()
			out = append(out, s.boxNode(it.box))
		case itemFill:
			flush()
			frect := Rect{it.row, r.Col, it.end - it.row, r.Cols}
			var children []*Node
			var buf []*line
			prev := -1
			for y := it.row; y < it.end; y++ {
				l := s.line(y, r, holes)
				if l == nil {
					continue
				}
				if prev >= 0 && l.row > prev+1 {
					children = append(children, s.block(buf, r, holes)...)
					buf = nil
				}
				prev = l.row
				buf = append(buf, l)
			}
			children = append(children, s.block(buf, r, holes)...)
			if len(children) == 1 && children[0].Role == RoleInput {
				children[0].Source = "auto:fill-input"
				out = append(out, children[0])
			} else {
				pane := newNode(RolePane, frect, s.g.textOf(frect), "auto:fill")
				pane.Style = textStyle(s.g.styleAt(it.row, r.Col))
				pane.Children = children
				out = append(out, pane)
			}
		}
	}
	flush()
	return out
}

// listRun is a run of lines read as a menu or a list.
type listRun struct {
	start, end int
	starts     []int
}

// block splits adjacent lines into lists, menus, hints, progress, tables,
// headings and text.
func (s *segmenter) block(lines []*line, r Rect, holes []Rect) []*Node {
	n := len(lines)
	if n == 0 {
		return nil
	}
	var runs []listRun
	used := make([]bool, n)
	// An input and its continuation lines are never options.
	reserved := make([]bool, n)
	if k := s.inputStart(lines); k >= 0 {
		reserved[k] = true
		for j := k + 1; j < n && lines[j].indent > lines[k].indent && !lines[j].hint; j++ {
			reserved[j] = true
		}
	}
	// Numbered options, with continuation lines indented past the number.
	for i := 0; i < n; {
		if lines[i].number == "" {
			i++
			continue
		}
		b := lines[i].bodyCol
		starts := []int{i}
		j := i + 1
		for ; j < n; j++ {
			l := lines[j]
			if (l.number != "" || l.marker != 0) && l.bodyCol == b {
				starts = append(starts, j)
			} else if l.marker == 0 && l.number == "" && l.indent > b && !l.hint {
				// a continuation
			} else {
				break
			}
		}
		if len(starts) >= 2 {
			for k := i; k < j; k++ {
				used[k] = true
			}
			runs = append(runs, listRun{i, j, starts})
			i = j
		} else {
			i++
		}
	}
	// Options without numbers: one line with a marker, the others aligned
	// with its text.
	for i := range n {
		if used[i] || reserved[i] || lines[i].marker == 0 || lines[i].number != "" {
			continue
		}
		b := lines[i].bodyCol
		// With aligned columns, the other options have their second column
		// in the same place.
		second := -1
		if f := s.fieldStarts(lines[i]); len(f) > 1 {
			second = f[1]
		}
		plain := func(l *line) bool {
			return l.marker == 0 && l.number == "" && l.indent == b && !l.hint && !l.progress &&
				(second < 0 || slices.Contains(s.fieldStarts(l), second))
		}
		st := i
		for st > 0 && !used[st-1] && !reserved[st-1] && plain(lines[st-1]) {
			st--
		}
		e := i + 1
		for e < n && !used[e] && !reserved[e] && plain(lines[e]) {
			e++
		}
		count := e - st
		// Two lines where the first fills the width are wrapped text, not a
		// menu.
		wrapped := count == 2 && st == i && lines[i].end*10 >= (lines[i].col1-lines[i].col0)*9
		if count >= 2 && !wrapped {
			for k := st; k < e; k++ {
				used[k] = true
			}
			var starts []int
			for k := st; k < e; k++ {
				starts = append(starts, k)
			}
			runs = append(runs, listRun{st, e, starts})
		}
	}
	// Options shown by a highlight: aligned lines, exactly one highlighted.
	for i := 0; i < n; {
		if used[i] {
			i++
			continue
		}
		ind := lines[i].indent
		j := i
		for j < n && !used[j] && lines[j].indent == ind && !lines[j].hint {
			j++
		}
		if j-i >= 2 {
			hl := 0
			for k := i; k < j; k++ {
				if lines[k].highlight {
					hl++
				}
			}
			if hl == 1 {
				var starts []int
				for k := i; k < j; k++ {
					used[k] = true
					starts = append(starts, k)
				}
				runs = append(runs, listRun{i, j, starts})
			}
			i = j
		} else {
			i++
		}
	}
	slices.SortFunc(runs, func(a, b listRun) int { return a.start - b.start })
	var out []*Node
	k, ri := 0, 0
	for k < n {
		if ri < len(runs) && runs[ri].start == k {
			run := runs[ri]
			out = append(out, s.listNode(lines[run.start:run.end], run.starts, run.start, holes))
			k = run.end
			ri++
			continue
		}
		e := k
		for e < n && !used[e] {
			e++
		}
		out = append(out, s.paragraph(lines[k:e], r, holes)...)
		k = max(e, k+1)
	}
	return out
}

func (s *segmenter) listNode(lines []*line, starts []int, offset int, holes []Rect) *Node {
	col, end := lines[0].indent, lines[0].end
	for _, l := range lines {
		col, end = min(col, l.indent), max(end, l.end)
	}
	bounds := Rect{lines[0].row, col, len(lines), end - col}
	type entry struct {
		n         *Node
		highlight bool
		style     term.Style
	}
	var items []entry
	for idx, st := range starts {
		st -= offset
		e := len(lines)
		if idx+1 < len(starts) {
			e = starts[idx+1] - offset
		}
		first, last := lines[st], lines[e-1]
		iend, icol := first.end, first.indent
		for _, l := range lines[st:e] {
			iend, icol = max(iend, l.end), min(icol, l.indent)
		}
		ib := Rect{first.row, icol, last.row - first.row + 1, iend - icol}
		node := newNode(RoleMenuitem, ib, s.g.textOf(ib), "auto:item")
		body := s.lineText(first.row, first.bodyCol, first.end, holes)
		if first.number != "" {
			node.Key = first.number
			body = strings.TrimLeft(body[len(first.number)+1:], " ")
		}
		node.Columns = splitSegments(body)
		if len(node.Columns) < 2 {
			node.Columns = nil
		}
		label := strings.TrimSpace(body)
		for _, l := range lines[st+1 : e] {
			label += " " + strings.TrimSpace(l.text)
		}
		if m := shortcutRe.FindStringSubmatchIndex(label); m != nil {
			node.Shortcut = label[m[2]:m[3]]
			label = label[:m[0]]
		}
		node.State.Checked = isChecked(label)
		if len(node.Columns) > 0 && e == st+1 {
			node.Label = node.Columns[0]
		} else {
			node.Label = strings.Join(strings.Fields(label), " ")
		}
		node.State.Selected = first.marker != 0
		node.Style = textStyle(first.style)
		items = append(items, entry{node, first.highlight, first.style})
	}
	// Without a marker, the one highlighted item is the selection.
	selected := false
	for _, it := range items {
		selected = selected || it.n.State.Selected
	}
	if !selected && len(items) >= 2 {
		hl := -1
		count := 0
		for i, it := range items {
			if it.highlight {
				hl = i
				count++
			}
		}
		if count == 1 {
			items[hl].n.State.Selected = true
		}
	}
	// Dim items among bright ones are disabled.
	dim := 0
	for _, it := range items {
		if it.style.Faint {
			dim++
		}
	}
	if dim > 0 && len(items)-dim >= 2 {
		for _, it := range items {
			it.n.State.Disabled = it.style.Faint
		}
	}
	selected = false
	for _, it := range items {
		selected = selected || it.n.State.Selected
	}
	role, itemRole, source := RoleList, RoleListitem, "auto:list"
	if selected {
		role, itemRole, source = RoleMenu, RoleMenuitem, "auto:menu"
	}
	list := newNode(role, bounds, s.g.textOf(bounds), source)
	for _, it := range items {
		it.n.Role = itemRole
		list.Children = append(list.Children, it.n)
	}
	return list
}

// inputStart is the line starting with a prompt glyph that holds the
// visible cursor, or whose continuation lines (indented past the glyph)
// hold it, or -1.
func (s *segmenter) inputStart(lines []*line) int {
	if s.g.cursor == nil {
		return -1
	}
	r, c := s.g.cursor[0], s.g.cursor[1]
	k := slices.IndexFunc(lines, func(l *line) bool { return l.row == r })
	if k < 0 {
		return -1
	}
	for j := k; j >= 0; j-- {
		g := lines[j]
		if !slices.Contains(promptGlyphs, s.ch(g.row, g.indent)) {
			continue
		}
		if j == k && c >= g.indent-1 {
			return j
		}
		if j < k {
			all := true
			for _, x := range lines[j+1 : k+1] {
				if x.indent <= g.indent {
					all = false
				}
			}
			if all {
				return j
			}
		}
	}
	return -1
}

func (s *segmenter) paragraph(lines []*line, r Rect, holes []Rect) []*Node {
	var out []*Node
	var buf []*line
	flush := func() {
		if len(buf) > 0 {
			out = append(out, s.textNodes(buf)...)
			buf = nil
		}
	}
	start := s.inputStart(lines)
	for i := 0; i < len(lines); {
		l := lines[i]
		lrect := Rect{l.row, l.indent, 1, l.end - l.indent}
		if start == i {
			flush()
			j := i + 1
			for j < len(lines) && lines[j].indent > l.indent && !lines[j].hint && !lines[j].progress {
				j++
			}
			out = append(out, s.inputNode(Rect{l.row, r.Col, j - i, r.Cols}, holes, "auto:cursor-input"))
			i = j
			continue
		}
		if l.progress || l.hint {
			flush()
			role, src := RoleHint, "auto:hint"
			if l.progress {
				role, src = RoleProgress, "auto:progress"
			}
			n := newNode(role, lrect, l.text, src)
			n.State.Busy = isBusyText(l.text)
			n.Style = textStyle(l.style)
			out = append(out, n)
			i++
			continue
		}
		buf = append(buf, l)
		i++
	}
	flush()
	return out
}

func (s *segmenter) textNodes(lines []*line) []*Node {
	var out []*Node
	// A bold, short first line is a heading.
	if l := lines[0]; l.style.Bold && utf8.RuneCountInString(l.text) <= 60 && !strings.HasSuffix(l.text, ".") {
		h := newNode(RoleHeading, Rect{l.row, l.indent, 1, l.end - l.indent}, l.text, "auto:heading")
		h.Style = textStyle(l.style)
		out = append(out, h)
		lines = lines[1:]
	}
	if len(lines) == 0 {
		return out
	}
	if t := s.table(lines); t != nil {
		return append(out, t)
	}
	col, end := lines[0].indent, lines[0].end
	for _, l := range lines {
		col, end = min(col, l.indent), max(end, l.end)
	}
	first, last := lines[0].row, lines[len(lines)-1].row
	bounds := Rect{first, col, last - first + 1, end - col}
	role, source := RoleText, "auto:text"
	if len(lines) == 1 && first+2 >= s.g.rows {
		role, source = RoleStatus, "auto:status"
	}
	n := newNode(role, bounds, s.g.textOf(bounds), source)
	n.Style = textStyle(s.dominantStyle(bounds))
	return append(out, n)
}

// fieldStarts are the columns where a line's fields start: its text after
// a marker, and every non-blank after two or more spaces.
func (s *segmenter) fieldStarts(l *line) []int {
	starts := []int{l.bodyCol}
	spaces := 0
	for c := l.bodyCol; c < l.end; c++ {
		if s.ch(l.row, c) == ' ' {
			spaces++
			continue
		}
		if spaces >= 2 {
			starts = append(starts, c)
		}
		spaces = 0
	}
	return starts
}

// table reads lines whose fields start in the same columns as a table.
func (s *segmenter) table(lines []*line) *Node {
	if len(lines) < 2 {
		return nil
	}
	var all [][]int
	multi := 0
	for _, l := range lines {
		f := s.fieldStarts(l)
		all = append(all, f)
		if len(f) >= 2 {
			multi++
		}
	}
	if multi*4 < len(lines)*3 {
		return nil
	}
	var cols []int
	for _, f := range all {
		cols = append(cols, f...)
	}
	slices.Sort(cols)
	cols = slices.Compact(cols)
	shared := 0
	for _, c := range cols {
		k := 0
		for _, f := range all {
			if slices.Contains(f, c) {
				k++
			}
		}
		if k*4 >= len(lines)*3 {
			shared++
		}
	}
	if shared < 2 {
		return nil
	}
	col, end := lines[0].indent, lines[0].end
	for _, l := range lines {
		col, end = min(col, l.indent), max(end, l.end)
	}
	first, last := lines[0].row, lines[len(lines)-1].row
	bounds := Rect{first, col, last - first + 1, end - col}
	t := newNode(RoleTable, bounds, s.g.textOf(bounds), "auto:table")
	for _, l := range lines {
		row := newNode(RoleRow, Rect{l.row, l.indent, 1, l.end - l.indent}, l.text, "auto:row")
		row.Columns = splitSegments(l.text)
		row.Style = textStyle(l.style)
		t.Children = append(t.Children, row)
	}
	return t
}

// ---- after segmentation

func hasMenu(n *Node) bool {
	for _, c := range n.Children {
		if c.Role == RoleMenu || (c.Role != RolePane && c.Role != RoleDialog && c.Role.container() && hasMenu(c)) {
			return true
		}
	}
	return false
}

func (s *segmenter) postProcess(root *Node) {
	// Focus: the deepest node holding the visible cursor.
	if s.g.cursor != nil {
		r, c := s.g.cursor[0], s.g.cursor[1]
		var deepest func(n *Node) bool
		deepest = func(n *Node) bool {
			onInput := n.Role == RoleInput && n.Bounds.Row <= r && r < n.Bounds.Bottom()
			if !n.Bounds.Contains(r, c) && !onInput {
				return false
			}
			for _, ch := range n.Children {
				if deepest(ch) {
					return true
				}
			}
			if n.Role != RoleScreen {
				n.State.Focused = true
				return true
			}
			return false
		}
		deepest(root)
	}
	promoteDialogs(root)
	s.groupDialogs(root)
	labelMenus(root)
}

func dialogLabel(n *Node) string {
	for _, x := range n.Walk()[1:] {
		if x.Role == RoleHeading || x.Role == RoleText {
			return strings.TrimSpace(x.FirstLine())
		}
	}
	return ""
}

func promoteDialogs(n *Node) {
	for _, c := range n.Children {
		promoteDialogs(c)
	}
	// A dialog opened by a rule with its options in a section of its own
	// (between dashed rules) is the whole outer section.
	if n.Role == RolePane && n.Source == "auto:rule-section" {
		inner := false
		for _, c := range n.Children {
			if c.Source == "auto:rule-section+dialog" {
				inner = true
			}
		}
		if inner {
			for _, c := range n.Children {
				if c.Source == "auto:rule-section+dialog" {
					c.Role, c.Source = RolePane, "auto:rule-section"
				}
			}
			n.Role, n.Source = RoleDialog, "auto:rule-section+dialog"
			n.Label = dialogLabel(n)
			return
		}
	}
	if n.Role == RolePane && (n.Source == "auto:box" || n.Source == "auto:rule-section" || n.Source == "auto:fill") {
		input, other := false, false
		for _, c := range n.Children {
			input = input || c.Role == RoleInput
			other = other || c.Role == RoleText || c.Role == RoleHeading
		}
		if hasMenu(n) || (input && other && n.Source == "auto:box") {
			n.Role, n.Source = RoleDialog, n.Source+"+dialog"
			n.Label = dialogLabel(n)
		}
	}
}

// groupDialogs groups a numbered menu outside any pane with the text above
// it and the hint below it.
func (s *segmenter) groupDialogs(n *Node) {
	for _, c := range n.Children {
		switch c.Role {
		case RoleDialog, RoleMenu, RoleList, RoleTable:
		default:
			s.groupDialogs(c)
		}
	}
	if n.Role == RoleDialog {
		return
	}
	for i := 0; i < len(n.Children); {
		c := n.Children[i]
		keyed := 0
		for _, x := range c.Children {
			if x.Key != "" {
				keyed++
			}
		}
		if c.Role != RoleMenu || keyed < 2 {
			i++
			continue
		}
		start := i
		for start > 0 && i-start < 6 {
			prev, next := n.Children[start-1], n.Children[start]
			gapOK := prev.Bounds.Bottom()+2 >= next.Bounds.Row
			kindOK := prev.Role == RoleText || prev.Role == RoleHeading
			first := []rune(strings.TrimLeft(prev.Text, " "))
			glyph := len(first) > 0 && slices.Contains(entryGlyphs, first[0])
			if !gapOK || !kindOK || glyph {
				break
			}
			start--
		}
		end := i + 1
		for end < len(n.Children) && end-i <= 2 {
			next, prev := n.Children[end], n.Children[end-1]
			if prev.Bounds.Bottom()+2 < next.Bounds.Row || (next.Role != RoleHint && next.Role != RoleText) {
				break
			}
			end++
			if next.Role == RoleHint {
				break
			}
		}
		// Text below the menu only belongs to it when a hint follows.
		for end > i+1 && n.Children[end-1].Role != RoleHint {
			end--
		}
		members := slices.Clone(n.Children[start:end])
		bounds := members[0].Bounds
		for _, m := range members[1:] {
			bounds = union(bounds, m.Bounds)
		}
		d := newNode(RoleDialog, bounds, s.g.textOf(bounds), "auto:dialog")
		for _, m := range members {
			if m.Role == RoleHeading || m.Role == RoleText {
				d.Label = strings.TrimSpace(m.FirstLine())
				break
			}
		}
		d.Children = members
		n.Children = slices.Concat(n.Children[:start], []*Node{d}, n.Children[end:])
		i = start + 1
	}
}

// labelMenus labels a menu with the question or heading right above it.
func labelMenus(n *Node) {
	for i := 1; i < len(n.Children); i++ {
		c := n.Children[i]
		if (c.Role == RoleMenu || c.Role == RoleList) && c.Label == "" {
			prev := n.Children[i-1]
			if (prev.Role == RoleText || prev.Role == RoleHeading) && prev.Bounds.Bottom()+1 >= c.Bounds.Row {
				ls := strings.Split(prev.Text, "\n")
				c.Label = strings.TrimSpace(ls[len(ls)-1])
			}
		}
	}
	for _, c := range n.Children {
		labelMenus(c)
	}
}
