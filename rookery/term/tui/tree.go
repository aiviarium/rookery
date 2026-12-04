// Package tui reads a terminal's screen as a labelled tree: in effect an
// accessibility tree for terminal programs.
//
//	screen ─> Segment ─> raw tree ─> profile rules ─> labelled tree ─> states
//
// Segment builds the raw tree with no knowledge of any program: boxes,
// rules and the regions between them, background fills, vertical splits,
// option lists with a selection marker, aligned columns, key hints, progress
// lines and the input line that holds the cursor. A Profile, declared in
// YAML for one program, tags and corrects that tree, names its states and
// defines its actions. A Tracker follows a terminal frame by frame, keeps
// node ids stable across frames and finds the current state.
package tui

import (
	"strings"
)

// Rect is a rectangle of cells.
type Rect struct {
	Row  int `json:"row"`
	Col  int `json:"col"`
	Rows int `json:"rows"`
	Cols int `json:"cols"`
}

// Bottom is one past the last row.
func (r Rect) Bottom() int { return r.Row + r.Rows }

// Right is one past the last column.
func (r Rect) Right() int { return r.Col + r.Cols }

// Contains reports whether a cell is inside.
func (r Rect) Contains(row, col int) bool {
	return row >= r.Row && row < r.Bottom() && col >= r.Col && col < r.Right()
}

// ContainsRect reports whether another rectangle is inside.
func (r Rect) ContainsRect(o Rect) bool {
	return o.Row >= r.Row && o.Bottom() <= r.Bottom() && o.Col >= r.Col && o.Right() <= r.Right()
}

// Intersect is the overlap of two rectangles, and whether there is one.
func (r Rect) Intersect(o Rect) (Rect, bool) {
	row, col := max(r.Row, o.Row), max(r.Col, o.Col)
	bottom, right := min(r.Bottom(), o.Bottom()), min(r.Right(), o.Right())
	if bottom <= row || right <= col {
		return Rect{}, false
	}
	return Rect{row, col, bottom - row, right - col}, true
}

func union(a, b Rect) Rect {
	row, col := min(a.Row, b.Row), min(a.Col, b.Col)
	return Rect{row, col, max(a.Bottom(), b.Bottom()) - row, max(a.Right(), b.Right()) - col}
}

// Role is what a node is, as far as interaction goes.
type Role string

// The roles.
const (
	RoleScreen    Role = "screen"
	RolePane      Role = "pane"
	RoleDialog    Role = "dialog"
	RoleInput     Role = "input"
	RoleMenu      Role = "menu"
	RoleMenuitem  Role = "menuitem"
	RoleList      Role = "list"
	RoleListitem  Role = "listitem"
	RoleTable     Role = "table"
	RoleRow       Role = "row"
	RoleText      Role = "text"
	RoleHeading   Role = "heading"
	RoleStatus    Role = "status"
	RoleProgress  Role = "progress"
	RoleHint      Role = "hint"
	RoleScroll    Role = "scroll"
	RoleSeparator Role = "separator"
)

// AllRoles are every role, for checking a profile.
var AllRoles = []Role{RoleScreen, RolePane, RoleDialog, RoleInput, RoleMenu, RoleMenuitem, RoleList, RoleListitem, RoleTable,
	RoleRow, RoleText, RoleHeading, RoleStatus, RoleProgress, RoleHint, RoleScroll, RoleSeparator}

// container reports whether a role holds other nodes rather than text of its
// own.
func (r Role) container() bool {
	switch r {
	case RoleScreen, RolePane, RoleDialog, RoleMenu, RoleList, RoleTable:
		return true
	}
	return false
}

// NodeState is a node's interaction state.
type NodeState struct {
	// Focused: the visible cursor is in it.
	Focused bool `json:"focused,omitempty"`
	// Selected: the selected item of a menu, marked with a glyph such as ❯
	// or highlighted.
	Selected bool `json:"selected,omitempty"`
	// Disabled: drawn dim among siblings that are not.
	Disabled bool `json:"disabled,omitempty"`
	// Busy: a spinner or a running timer.
	Busy bool `json:"busy,omitempty"`
	// Checked: ticked, as ✔, [x] or ◉.
	Checked bool `json:"checked,omitempty"`
}

// TextStyle is the dominant style of a node's text.
type TextStyle struct {
	Bold      bool   `json:"bold,omitempty"`
	Dim       bool   `json:"dim,omitempty"`
	Italic    bool   `json:"italic,omitempty"`
	Underline bool   `json:"underline,omitempty"`
	Reverse   bool   `json:"reverse,omitempty"`
	Fg        string `json:"fg,omitempty"`
	Bg        string `json:"bg,omitempty"`
}

// Node is one node of a tree.
type Node struct {
	// ID stays the same across frames once a Tracker assigned it.
	ID    string `json:"id"`
	Role  Role   `json:"role"`
	Label string `json:"label,omitempty"`
	// Text is the text in the node's bounds, rows joined with \n.
	Text     string    `json:"text"`
	Bounds   Rect      `json:"bounds"`
	State    NodeState `json:"state"`
	Children []*Node   `json:"children,omitempty"`
	// Tags come from profile rules.
	Tags []string `json:"tags,omitempty"`
	// Source names the rule that made the node, auto:<rule> for
	// segmentation, then +profile:<rule> for each profile rule that tagged
	// it.
	Source string `json:"source"`
	// Value is an input's text without its prompt glyph or placeholder.
	Value *string `json:"value,omitempty"`
	// Key is the number or letter shown before an item (1 in "1. Yes").
	Key string `json:"key,omitempty"`
	// Shortcut is a key shown after an item (y in "Yes, proceed (y)").
	Shortcut string `json:"shortcut,omitempty"`
	// Columns are the texts of an item's or a row's aligned columns.
	Columns []string  `json:"columns,omitempty"`
	Style   TextStyle `json:"style"`
}

func newNode(role Role, bounds Rect, text, source string) *Node {
	return &Node{Role: role, Bounds: bounds, Text: text, Source: source}
}

// HasTag reports whether a profile rule tagged the node.
func (n *Node) HasTag(tag string) bool {
	for _, t := range n.Tags {
		if t == tag {
			return true
		}
	}
	return false
}

func (n *Node) addTag(tag string) {
	if !n.HasTag(tag) {
		n.Tags = append(n.Tags, tag)
	}
}

// FirstLine is the first line of the node's text.
func (n *Node) FirstLine() string {
	l, _, _ := strings.Cut(n.Text, "\n")
	return l
}

// Walk is the node and its descendants, depth first.
func (n *Node) Walk() []*Node {
	out := []*Node{n}
	for _, c := range n.Children {
		out = append(out, c.Walk()...)
	}
	return out
}

// Items are a menu's or a list's items.
func (n *Node) Items() []*Node {
	var out []*Node
	for _, c := range n.Children {
		switch c.Role {
		case RoleMenuitem, RoleListitem, RoleRow:
			out = append(out, c)
		}
	}
	return out
}

// SelectedIndex is the index of the selected item, or -1.
func (n *Node) SelectedIndex() int {
	for i, c := range n.Items() {
		if c.State.Selected {
			return i
		}
	}
	return -1
}

// Display is the text an item stands for: its label, or its text.
func (n *Node) Display() string {
	if n.Label != "" {
		return n.Label
	}
	return n.Text
}

// value is what conditions compare: an input's value, or the text.
func (n *Node) value() string {
	if n.Value != nil {
		return *n.Value
	}
	return n.Text
}

// Tree is the tree of one screen.
type Tree struct {
	Root *Node `json:"root"`
	Rows int   `json:"rows"`
	Cols int   `json:"cols"`
	// Cursor is the visible cursor's row and column; absent when hidden.
	Cursor *[2]int `json:"cursor,omitempty"`
	Title  string  `json:"title,omitempty"`
	Alt    bool    `json:"alt,omitempty"`
}

// Nodes are every node, depth first.
func (t *Tree) Nodes() []*Node { return t.Root.Walk() }

// ByID is the node with an id, or nil.
func (t *Tree) ByID(id string) *Node {
	for _, n := range t.Nodes() {
		if n.ID == id {
			return n
		}
	}
	return nil
}

// Tagged are the nodes with a tag, top first.
func (t *Tree) Tagged(tag string) []*Node {
	var out []*Node
	for _, n := range t.Nodes() {
		if n.HasTag(tag) {
			out = append(out, n)
		}
	}
	return out
}

// FindTag is the first node with a tag, or nil.
func (t *Tree) FindTag(tag string) *Node {
	for _, n := range t.Nodes() {
		if n.HasTag(tag) {
			return n
		}
	}
	return nil
}

// WithRole are the nodes of a role.
func (t *Tree) WithRole(r Role) []*Node {
	var out []*Node
	for _, n := range t.Nodes() {
		if n.Role == r {
			out = append(out, n)
		}
	}
	return out
}

// cursorIn reports whether the visible cursor is in a node: in its bounds,
// or anywhere on an input's rows.
func (t *Tree) cursorIn(n *Node) bool {
	if t.Cursor == nil {
		return false
	}
	r, c := t.Cursor[0], t.Cursor[1]
	return n.Bounds.Contains(r, c) || (n.Role == RoleInput && n.Bounds.Row <= r && r < n.Bounds.Bottom())
}

// Render prints a tree as indented text, for errors and for people.
func (t *Tree) Render() string {
	var b strings.Builder
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		b.WriteString(strings.Repeat("  ", depth))
		b.WriteString(string(n.Role) + " " + n.ID)
		if len(n.Tags) > 0 {
			b.WriteString(" [" + strings.Join(n.Tags, " ") + "]")
		}
		if n.Label != "" {
			b.WriteString(" label=" + quote(n.Label))
		}
		if n.Value != nil {
			b.WriteString(" value=" + quote(*n.Value))
		}
		if n.Role != RoleScreen && len(n.Children) == 0 {
			b.WriteString(" " + quote(n.FirstLine()))
		}
		b.WriteString("\n")
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(t.Root, 0)
	return b.String()
}

func quote(s string) string {
	if len(s) > 60 {
		s = s[:60] + "…"
	}
	return "\"" + s + "\""
}
