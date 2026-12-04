package tui

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// squash drops whitespace, so text compares across wrapping.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

func nodeMatches(m *Matcher, n *Node, t *Tree) bool {
	if len(m.Role) > 0 && !slices.Contains(m.Role, n.Role) {
		return false
	}
	if m.Tag != "" && !n.HasTag(m.Tag) {
		return false
	}
	if m.Source != "" && !strings.HasPrefix(n.Source, m.Source) {
		return false
	}
	if m.Box != nil && strings.HasPrefix(n.Source, "auto:box") != *m.Box {
		return false
	}
	if m.ContainsCursor != nil && t.cursorIn(n) != *m.ContainsCursor {
		return false
	}
	for _, f := range []struct {
		want *bool
		have bool
	}{{m.Focused, n.State.Focused}, {m.Selected, n.State.Selected}, {m.Busy, n.State.Busy}, {m.Bold, n.Style.Bold},
		{m.Dim, n.Style.Dim}, {m.Italic, n.Style.Italic}, {m.Reverse, n.Style.Reverse}} {
		if f.want != nil && *f.want != f.have {
			return false
		}
	}
	switch m.Position {
	case "top":
		if n.Bounds.Row*3 >= t.Rows {
			return false
		}
	case "bottom":
		if n.Bounds.Bottom()*3 <= t.Rows*2 {
			return false
		}
	}
	if m.TextMatches != nil && !m.TextMatches.MatchString(n.Text) {
		return false
	}
	if m.TextContains != "" && !strings.Contains(squash(n.Text), squash(m.TextContains)) {
		return false
	}
	if m.StartsWith != "" && !strings.HasPrefix(strings.TrimLeftFunc(n.Text, unicode.IsSpace), m.StartsWith) {
		return false
	}
	if m.FirstLineMatch != nil && !m.FirstLineMatch.MatchString(n.FirstLine()) {
		return false
	}
	if m.LabelMatches != nil && (n.Label == "" || !m.LabelMatches.MatchString(n.Label)) {
		return false
	}
	if m.ValueMatches != nil && (n.Value == nil || !m.ValueMatches.MatchString(*n.Value)) {
		return false
	}
	if m.Fg != "" && n.Style.Fg != m.Fg {
		return false
	}
	if m.Bg != "" && n.Style.Bg != m.Bg {
		return false
	}
	if (m.MinRows > 0 && n.Bounds.Rows < m.MinRows) || (m.MaxRows > 0 && n.Bounds.Rows > m.MaxRows) {
		return false
	}
	if m.Below != "" {
		if x := t.FindTag(m.Below); x == nil || n.Bounds.Row < x.Bounds.Bottom() {
			return false
		}
	}
	if m.Above != "" {
		if x := t.FindTag(m.Above); x == nil || n.Bounds.Bottom() > x.Bounds.Row {
			return false
		}
	}
	if m.Has != nil && !slices.ContainsFunc(n.Walk()[1:], func(d *Node) bool { return nodeMatches(m.Has, d, t) }) {
		return false
	}
	if m.Not != nil && nodeMatches(m.Not, n, t) {
		return false
	}
	if len(m.Any) > 0 && !slices.ContainsFunc(m.Any, func(x Matcher) bool { return nodeMatches(&x, n, t) }) {
		return false
	}
	return true
}

// Ctx is what a condition is evaluated against.
type Ctx struct {
	Tree *Tree
	// Text is the screen's rows joined with \n.
	Text string
	// Seen are the states that have been current.
	Seen map[string]bool
	// Before is, in an action, the text of each tag's first node when it
	// started, for changed.
	Before map[string]string
}

// tagTexts are the text of each tag's first node.
func tagTexts(t *Tree) map[string]string {
	out := map[string]string{}
	for _, n := range t.Nodes() {
		for _, tag := range n.Tags {
			if _, ok := out[tag]; !ok {
				out[tag] = n.Text
			}
		}
	}
	return out
}

// eval checks a condition; isState answers state: X. The error says why it
// does not hold.
func eval(c *Cond, ctx *Ctx, isState func(string) bool) error {
	t := ctx.Tree
	if len(c.State) > 0 && !slices.ContainsFunc(c.State, isState) {
		return fmt.Errorf("the state is not %s", strings.Join(c.State, " or "))
	}
	for _, tag := range c.Exists {
		if t.FindTag(tag) == nil {
			return fmt.Errorf("no node is tagged %s", tag)
		}
	}
	for _, tag := range c.NotExists {
		if t.FindTag(tag) != nil {
			return fmt.Errorf("a node is tagged %s", tag)
		}
	}
	if c.Find != nil && !slices.ContainsFunc(t.Nodes(), func(n *Node) bool { return nodeMatches(c.Find, n, t) }) {
		return fmt.Errorf("no node matches find")
	}
	if c.AnyTextMatches != nil && !c.AnyTextMatches.MatchString(ctx.Text) {
		return fmt.Errorf("the screen does not match %q", c.AnyTextMatches.String())
	}
	if c.NoTextMatches != nil && c.NoTextMatches.MatchString(ctx.Text) {
		return fmt.Errorf("the screen matches %q", c.NoTextMatches.String())
	}
	if c.TitleMatches != nil && !c.TitleMatches.MatchString(t.Title) {
		return fmt.Errorf("the title does not match %q", c.TitleMatches.String())
	}
	if c.AltScreen != nil && t.Alt != *c.AltScreen {
		return fmt.Errorf("alt-screen is %v", t.Alt)
	}
	if c.CursorVisible != nil && (t.Cursor != nil) != *c.CursorVisible {
		return fmt.Errorf("cursor-visible is %v", t.Cursor != nil)
	}
	if c.Focused != "" {
		ok := slices.ContainsFunc(t.Tagged(c.Focused), func(n *Node) bool {
			return slices.ContainsFunc(n.Walk(), func(d *Node) bool { return d.State.Focused }) ||
				(t.Cursor != nil && n.Bounds.Contains(t.Cursor[0], t.Cursor[1]))
		})
		if !ok {
			return fmt.Errorf("%s is not focused", c.Focused)
		}
	}
	if c.TextIn != "" {
		n := t.FindTag(c.TextIn)
		if n == nil {
			return fmt.Errorf("no node is tagged %s", c.TextIn)
		}
		v := n.value()
		if c.Contains != "" && !strings.Contains(squash(v), squash(c.Contains)) {
			return fmt.Errorf("%s holds %q, not %q", c.TextIn, v, c.Contains)
		}
		if c.Matches != nil && !c.Matches.MatchString(v) {
			return fmt.Errorf("%s holds %q, which does not match %q", c.TextIn, v, c.Matches.String())
		}
	}
	if c.Empty != "" {
		n := t.FindTag(c.Empty)
		if n == nil {
			return fmt.Errorf("no node is tagged %s", c.Empty)
		}
		if strings.TrimSpace(n.value()) != "" {
			return fmt.Errorf("%s is not empty: %q", c.Empty, n.value())
		}
	}
	if c.SelectedIn != "" {
		n := t.FindTag(c.SelectedIn)
		if n == nil {
			return fmt.Errorf("no node is tagged %s", c.SelectedIn)
		}
		sel := n.SelectedIndex()
		if c.Index != nil && sel != int(*c.Index) {
			return fmt.Errorf("%s selects item %d, not %d", c.SelectedIn, sel, *c.Index)
		}
		if c.Label != "" && (sel < 0 || !strings.Contains(strings.ToLower(n.Items()[sel].Display()), strings.ToLower(c.Label))) {
			return fmt.Errorf("%s does not select %q", c.SelectedIn, c.Label)
		}
	}
	if c.Changed != "" {
		if ctx.Before == nil {
			return fmt.Errorf("changed only holds in an action")
		}
		if n := t.FindTag(c.Changed); n != nil {
			if before, ok := ctx.Before[c.Changed]; ok && before == n.Text {
				return fmt.Errorf("%s has not changed", c.Changed)
			}
		}
	}
	if c.UntilSeen != "" && ctx.Seen[c.UntilSeen] {
		return fmt.Errorf("%s was seen", c.UntilSeen)
	}
	if c.Seen != "" && !ctx.Seen[c.Seen] {
		return fmt.Errorf("%s was not seen yet", c.Seen)
	}
	if c.Not != nil {
		for _, s := range c.Not.States {
			if isState(s) {
				return fmt.Errorf("the state %s holds", s)
			}
		}
		if c.Not.Cond != nil && eval(c.Not.Cond, ctx, isState) == nil {
			return fmt.Errorf("the not condition holds")
		}
	}
	for i := range c.All {
		if err := eval(&c.All[i], ctx, isState); err != nil {
			return err
		}
	}
	if len(c.Any) > 0 {
		var why []string
		for i := range c.Any {
			err := eval(&c.Any[i], ctx, isState)
			if err == nil {
				return nil
			}
			why = append(why, err.Error())
		}
		return fmt.Errorf("none of: %s", strings.Join(why, "; "))
	}
	return nil
}

// Eval is which states hold.
type Eval struct {
	// Holding are the states whose rules hold, in profile order.
	Holding []string
	// Current is the first of them, or "".
	Current string
}

// Evaluate finds the states that hold. A state's rule can refer to other
// states by name, and a state with several rules holds when one does; the
// current state is the first rule, in order, that holds.
func (p *Profile) Evaluate(ctx *Ctx) Eval {
	memo := map[string]bool{}
	busy := map[string]bool{}
	var holds func(name string) bool
	holds = func(name string) bool {
		if v, ok := memo[name]; ok {
			return v
		}
		if busy[name] {
			return false
		}
		busy[name] = true
		v := false
		for i := range p.State {
			if p.State[i].Name == name && eval(&p.State[i].When, ctx, holds) == nil {
				v = true
				break
			}
		}
		delete(busy, name)
		memo[name] = v
		return v
	}
	var e Eval
	for i := range p.State {
		r := &p.State[i]
		if !holds(r.Name) {
			continue
		}
		if e.Current == "" && eval(&r.When, ctx, holds) == nil {
			e.Current = r.Name
		}
		if !slices.Contains(e.Holding, r.Name) {
			e.Holding = append(e.Holding, r.Name)
		}
	}
	return e
}
