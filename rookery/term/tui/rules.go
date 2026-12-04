package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Label applies a profile's node rules to a raw tree, in order, each to the
// tree the rules before it left.
func (p *Profile) Label(t *Tree, g *grid) {
	for i := range p.Node {
		applyRule(&p.Node[i], t, g)
	}
}

func rowText(g *grid, row int, r Rect) string { return g.textRange(row, r.Col, r.Right()) }

func regionText(g *grid, r Rect) string {
	var lines []string
	for y := r.Row; y < r.Bottom(); y++ {
		lines = append(lines, rowText(g, y, r))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

func applyRule(rule *NodeRule, t *Tree, g *grid) {
	name := rule.Name
	if name == "" {
		name = rule.Tag
	}
	type scope struct {
		id   string
		rect Rect
	}
	var scopes []scope
	if rule.Inside != "" {
		for _, n := range t.Tagged(rule.Inside) {
			scopes = append(scopes, scope{n.ID, n.Bounds})
		}
	} else {
		scopes = []scope{{t.Root.ID, t.Root.Bounds}}
	}
	if l := rule.Lines; l != nil {
		for _, sc := range scopes {
			r := sc.rect
			from := -1
			for y := r.Row; y < r.Bottom(); y++ {
				if l.From.MatchString(rowText(g, y, r)) {
					from = y
					if !l.Last {
						break
					}
				}
			}
			if from < 0 {
				continue
			}
			to := -1
			switch {
			case l.To != nil:
				for y := from; y < r.Bottom(); y++ {
					if l.To.MatchString(rowText(g, y, r)) {
						to = y
						break
					}
				}
			case l.Through != nil:
				for y := r.Bottom() - 1; y >= from; y-- {
					if l.Through.MatchString(rowText(g, y, r)) {
						to = y
						break
					}
				}
			default:
				for y := r.Bottom() - 1; y >= from; y-- {
					if strings.TrimSpace(rowText(g, y, r)) != "" {
						to = y
						break
					}
				}
			}
			if to < 0 {
				continue
			}
			rect := Rect{from, r.Col, to - from + 1, r.Cols}
			role := rule.Role
			if role == "" {
				role = RolePane
			}
			n := newNode(role, rect, regionText(g, rect), "profile:"+name)
			n.ID = fmt.Sprintf("p-%s-%d", rule.Tag, from)
			n.addTag(rule.Tag)
			if rule.Label != nil {
				if m := rule.Label.FindStringSubmatch(n.Text); len(m) > 1 {
					n.Label = strings.TrimSpace(m[1])
				}
			}
			if rule.Where != nil && !nodeMatches(rule.Where, n, t) {
				continue
			}
			insertGroup(t.Root, n)
			// A group's rows read as items (a question's options, split by a
			// rule).
			if rule.Item != nil {
				splitItems(n, rule.Item, g, name)
			}
			if rule.First {
				break
			}
		}
		return
	}
	if rule.Where == nil {
		return
	}
	var hits []*Node
	for _, sc := range scopes {
		root := t.ByID(sc.id)
		if root == nil {
			continue
		}
		for _, n := range root.Walk()[1:] {
			if nodeMatches(rule.Where, n, t) && !slices.Contains(hits, n) {
				hits = append(hits, n)
			}
		}
	}
	if rule.First && len(hits) > 1 {
		hits = hits[:1]
	}
	if rule.Last && len(hits) > 1 {
		hits = hits[len(hits)-1:]
	}
	src := "+profile:" + name
	for _, n := range hits {
		n.addTag(rule.Tag)
		if !strings.Contains(n.Source, src) {
			n.Source += src
		}
		if rule.Role != "" {
			n.Role = rule.Role
		}
		if rule.Label != nil {
			if m := rule.Label.FindStringSubmatch(n.Text); len(m) > 1 {
				n.Label = strings.TrimSpace(m[1])
			}
		}
		if rule.Item != nil {
			splitItems(n, rule.Item, g, name)
		}
	}
}

// insertGroup puts a node into the deepest container holding its rows,
// where it adopts the children whose rows it covers.
func insertGroup(root, n *Node) {
	r := n.Bounds
	parent := root
	for {
		next := -1
		for i, c := range parent.Children {
			if c.Role.container() && c.Bounds.Row <= r.Row && c.Bounds.Bottom() >= r.Bottom() &&
				(c.Bounds.Row != r.Row || c.Bounds.Bottom() != r.Bottom()) {
				next = i
				break
			}
		}
		if next < 0 {
			break
		}
		parent = parent.Children[next]
	}
	inside := func(c *Node) bool { return c.Bounds.Row >= r.Row && c.Bounds.Bottom() <= r.Bottom() }
	pos := slices.IndexFunc(parent.Children, inside)
	if pos < 0 {
		pos = slices.IndexFunc(parent.Children, func(c *Node) bool { return c.Bounds.Row >= r.Row })
		if pos < 0 {
			pos = len(parent.Children)
		}
	}
	var out []*Node
	inserted := false
	for i, c := range parent.Children {
		if inside(c) {
			n.Children = append(n.Children, c)
			continue
		}
		if !inserted && i >= pos {
			out = append(out, n)
			inserted = true
		}
		out = append(out, c)
	}
	if !inserted {
		out = append(out, n)
	}
	parent.Children = out
}

var itemKey = regexp.MustCompile(`^\s*\S?\s*(\d{1,2})[.)]\s`)

func lineMatches(m *LineMatcher, g *grid, row int, r Rect, text string) bool {
	if m.StartsWith != "" && !strings.HasPrefix(strings.TrimLeft(text, " "), m.StartsWith) {
		return false
	}
	if m.Matches != nil && !m.Matches.MatchString(text) {
		return false
	}
	var cells int
	count := func(f func(x int) bool) bool {
		k := 0
		cells = 0
		for x := r.Col; x < r.Right(); x++ {
			if blankish(g.charAt(row, x)) {
				continue
			}
			cells++
			if f(x) {
				k++
			}
		}
		return cells > 0 && k*2 > cells
	}
	if m.Reverse != nil && count(func(x int) bool { return g.styleAt(row, x).Reverse }) != *m.Reverse {
		return false
	}
	if m.Bold != nil && count(func(x int) bool { return g.styleAt(row, x).Bold }) != *m.Bold {
		return false
	}
	if m.Fg != "" && !count(func(x int) bool { return g.styleAt(row, x).Fg == m.Fg }) {
		return false
	}
	return true
}

func splitItems(n *Node, spec *ItemSpec, g *grid, rule string) {
	r := n.Bounds
	itemRole := RoleMenuitem
	if n.Role == RoleList {
		itemRole = RoleListitem
	}
	var items []*Node
	open := false
	for y := r.Row; y < r.Bottom(); y++ {
		text := rowText(g, y, r)
		t := strings.TrimSpace(text)
		if t == "" {
			open = false
			continue
		}
		if strings.Trim(t, "─━═╌┄┈▔▁- ") == "" || (spec.Ignore != nil && spec.Ignore.MatchString(text)) {
			continue
		}
		if spec.LineMatches.MatchString(text) {
			it := newNode(itemRole, Rect{y, r.Col, 1, r.Cols}, t, "profile:"+rule)
			if spec.SelectedWhen != nil {
				it.State.Selected = lineMatches(spec.SelectedWhen, g, y, r, text)
			}
			re := itemKey
			if spec.Key != nil {
				re = spec.Key.Regexp
			}
			if m := re.FindStringSubmatch(text); len(m) > 1 {
				it.Key = m[1]
			}
			switch {
			case spec.Label != nil:
				it.Label = t
				if m := spec.Label.FindStringSubmatch(text); len(m) > 1 {
					it.Label = strings.TrimSpace(m[1])
				}
			default:
				body := strings.TrimLeft(strings.TrimLeft(strings.TrimLeft(text, " "), "❯›>▶►➤→"), " ")
				if m := itemKey.FindStringSubmatch(text); len(m) > 1 {
					if i := strings.Index(body, m[1]); i >= 0 {
						body = body[i+len(m[1])+1:]
					}
				}
				it.Label = strings.TrimSpace(body)
			}
			items = append(items, it)
			open = true
		} else if open && len(items) > 0 {
			last := items[len(items)-1]
			last.Bounds.Rows++
			last.Text += "\n" + t
			if last.Label != "" {
				last.Label += " " + t
			}
		}
	}
	for i, it := range items {
		it.ID = fmt.Sprintf("%s-item%d", n.ID, i)
	}
	n.Children = items
}
