package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/term"
)

// screenOf draws text (rows joined with \n, escape sequences allowed) on
// a terminal of a size, with the cursor at cursor or hidden.
func screenOf(t *testing.T, text string, rows, cols int, cursor *[2]int) *term.Screen {
	t.Helper()
	e := term.NewEmulator(cols, rows, nil)
	defer e.Close()
	e.Write([]byte(strings.ReplaceAll(text, "\n", "\r\n")))
	if cursor != nil {
		e.Write(fmt.Appendf(nil, "\x1b[%d;%dH", cursor[0]+1, cursor[1]+1))
	} else {
		e.Write([]byte("\x1b[?25l"))
	}
	return e.Screen(0)
}

func treeOf(t *testing.T, text string, rows, cols int) *Tree {
	return Segment(screenOf(t, text, rows, cols, nil))
}

func TestHintsAndProgress(t *testing.T) {
	for _, s := range []string{"Esc to cancel · Tab to amend", "enter continue · esc skip", "Press enter to confirm or esc to cancel",
		"⏸ manual mode on · ? for shortcuts · ← for agents", "? help  esc back  ↑/↓ move  enter open  n new"} {
		if !isHintText(s) {
			t.Errorf("%q is a hint", s)
		}
	}
	for _, s := range []string{"the end of the file", "Enter your name", "◐ medium · /effort"} {
		if isHintText(s) {
			t.Errorf("%q is no hint", s)
		}
	}
	for _, s := range []string{"✢ Thinking…", "* Julienning… (1s · ↓ 20 tokens)", "• Working (0s • esc to interrupt)"} {
		if !isProgressText(s) {
			t.Errorf("%q is progress", s)
		}
	}
	if isProgressText("✻ Sautéed for 1s · done 7:08 PM") {
		t.Error("a finished line is no progress")
	}
}

func TestNumberedMenuWithAMarkerAndAWrappedItem(t *testing.T) {
	tr := treeOf(t, " Do you want to proceed?\n ❯ 1. Yes\n   2. Yes, and always allow\n      access from here\n   3. No\n\n Esc to cancel", 8, 40)
	menus := tr.WithRole(RoleMenu)
	if len(menus) != 1 {
		t.Fatalf("menus:\n%s", tr.Render())
	}
	m := menus[0]
	if len(m.Children) != 3 || !m.Children[0].State.Selected || m.Children[1].Label != "Yes, and always allow access from here" ||
		m.Children[2].Key != "3" || m.Label != "Do you want to proceed?" {
		t.Fatalf("the menu:\n%s", tr.Render())
	}
	d := tr.WithRole(RoleDialog)
	if len(d) != 1 || d[0].Children[len(d[0].Children)-1].Role != RoleHint {
		t.Fatalf("the dialog:\n%s", tr.Render())
	}
}

func TestRulesMakeAnInputAndADialog(t *testing.T) {
	rule := strings.Repeat("─", 40)
	tr := treeOf(t, "hello\n"+rule+"\n❯ hi\n"+rule+"\n  ? for shortcuts", 5, 40)
	in := tr.WithRole(RoleInput)
	if len(in) != 1 || *in[0].Value != "hi" || in[0].Source != "auto:rule-input" || len(tr.WithRole(RoleSeparator)) != 2 {
		t.Fatalf("the input:\n%s", tr.Render())
	}
	tr = treeOf(t, "log\n"+rule+"\n Pick one\n   No\n ❯ Yes\n\n Enter to confirm · Esc to cancel", 7, 40)
	d := tr.WithRole(RoleDialog)
	if len(d) != 1 || d[0].Label != "Pick one" || tr.WithRole(RoleMenu)[0].SelectedIndex() != 1 {
		t.Fatalf("the dialog:\n%s", tr.Render())
	}
}

func TestBoxesAndTables(t *testing.T) {
	tr := treeOf(t, "╭─ Title ──────╮\n│ some text    │\n╰──────────────╯\n  a     first\n  bb    second\n  ccc   third", 6, 20)
	b := tr.Root.Children[0]
	if b.Role != RolePane || b.Label != "Title" || b.Children[0].Text != "some text" {
		t.Fatalf("the box:\n%s", tr.Render())
	}
	tb := tr.WithRole(RoleTable)
	if len(tb) != 1 || len(tb[0].Children) != 3 || strings.Join(tb[0].Children[1].Columns, "|") != "bb|second" {
		t.Fatalf("the table:\n%s", tr.Render())
	}
}

func TestInputWithTheCursorOnAWrappedLine(t *testing.T) {
	tr := Segment(screenOf(t, "› first line of a long\n  prompt here\n  and more", 3, 30, &[2]int{1, 13}))
	in := tr.WithRole(RoleInput)
	if len(in) != 1 || *in[0].Value != "first line of a long\nprompt here\nand more" || !in[0].State.Focused {
		t.Fatalf("the input:\n%s", tr.Render())
	}
}

func TestAWrappedMarkerLineIsNoMenu(t *testing.T) {
	long := strings.TrimRight("› "+strings.Repeat("word ", 7), " ")
	if tr := treeOf(t, long+"\n  more words", 2, 38); len(tr.WithRole(RoleMenu)) != 0 {
		t.Fatalf("a menu:\n%s", tr.Render())
	}
}

func TestStylesMakeHeadingsAndHighlights(t *testing.T) {
	tr := treeOf(t, "\x1b[1mSettings\x1b[0m\nsome words here\n\n  Light\n  \x1b[7mDark \x1b[0m\n  System", 6, 30)
	if h := tr.WithRole(RoleHeading); len(h) != 1 || h[0].Text != "Settings" || !h[0].Style.Bold {
		t.Fatalf("the heading:\n%s", tr.Render())
	}
	m := tr.WithRole(RoleMenu)
	if len(m) != 1 || m[0].SelectedIndex() != 1 {
		t.Fatalf("the highlighted menu:\n%s", tr.Render())
	}
}

func TestLocate(t *testing.T) {
	s := screenOf(t, "│ Yes  No │\n Yes, please\n界界 hello\n❯\u00a0Count from 1", 4, 20, nil)
	g := newGrid(s)
	exact := locate(g, TextQuery{Exact: "Yes"})
	if len(exact) != 1 || exact[0] != (TextMatch{0, 2, 3, "Yes"}) {
		t.Fatalf("exact: %v", exact)
	}
	if m := locate(g, TextQuery{Exact: "No"}); len(m) != 1 || m[0].Col != 7 {
		t.Fatalf("No: %v", m)
	}
	if m := locate(g, TextQuery{Exact: "Yes  No"}); len(m) != 0 {
		t.Fatalf("two pieces: %v", m)
	}
	if m := locate(g, TextQuery{Contains: "hello"}); len(m) != 1 || m[0].Col != 5 || m[0].Width != 5 {
		t.Fatalf("after wide characters: %v", m)
	}
	if m := locate(g, TextQuery{Contains: "界"}); len(m) != 2 || m[1].Col != 2 || m[1].Width != 2 {
		t.Fatalf("wide: %v", m)
	}
	if m := locate(g, TextQuery{Contains: "❯ Count", Within: &Rect{3, 0, 1, 20}}); len(m) != 1 || m[0].Col != 0 {
		t.Fatalf("a no-break space: %v", m)
	}
}

const testProfile = `
profile: {id: test, unrecognised-after: 3s, match: {command: tool, version: ">=1"}}
node:
  - tag: prompt
    where: {role: input, contains-cursor: true}
  - tag: approval
    role: dialog
    lines: {from: "Do you want", to: "Esc to"}
  - tag: choices
    inside: approval
    where: {role: menu}
state:
  - name: awaiting-approval
    when: {exists: approval}
  - name: idle
    when: {exists: prompt, not: [awaiting-approval]}
action:
  - name: submit
    require: {state: idle}
    steps:
      - paste: $text
      - wait: {text-in: prompt, contains: $text}
      - key: enter
      - select: {in: choices, index: $n}
    expect: {state: working, within: 5s}
variant:
  - version: ">=3"
    state:
      - name: idle
        when: {exists: prompt}
`

func TestProfilesLabelAndEvaluate(t *testing.T) {
	p, err := ParseProfile([]byte(testProfile), "test")
	if err != nil {
		t.Fatal(err)
	}
	if p.UnrecognisedAfter().Seconds() != 3 || !p.Matches("tool", "1.2") || p.Matches("tool", "0.9") {
		t.Fatalf("the profile: %+v", p.Meta)
	}
	rule := strings.Repeat("─", 30)
	tr := NewTracker(p)
	tr.Update(0, screenOf(t, "hi\n"+rule+"\n❯ abc\n"+rule, 4, 30, &[2]int{2, 5}))
	if n := tr.Tree().FindTag("prompt"); n == nil || *n.Value != "abc" || tr.State() != "idle" {
		t.Fatalf("idle:\n%s", tr.Tree().Render())
	}
	tr.Update(1, screenOf(t, "log\n Do you want to proceed?\n ❯ 1. Yes\n   2. No\n\n Esc to cancel", 6, 30, nil))
	a := tr.Tree().FindTag("approval")
	if a == nil || a.Role != RoleDialog || a.Bounds.Row != 1 || len(tr.Tree().FindTag("choices").Items()) != 2 || tr.State() != "awaiting-approval" {
		t.Fatalf("approval (%s):\n%s", tr.State(), tr.Tree().Render())
	}
	act, err := p.Compile("submit", map[string]string{"text": "hello: world", "n": "1"})
	if err != nil {
		t.Fatal(err)
	}
	if act.Steps[0].Text != "hello: world" || act.Steps[1].Wait.Contains != "hello: world" || int(*act.Steps[3].Select.Index) != 1 {
		t.Fatalf("the action: %+v", act.Steps)
	}
	if _, err := p.Compile("submit", map[string]string{"text": "x"}); err == nil || !strings.Contains(err.Error(), "$n") {
		t.Fatalf("a missing variable: %v", err)
	}
	if v := p.ActionDef("submit").Variables(); len(v) != 2 {
		t.Fatalf("variables: %v", v)
	}
	for _, bad := range []string{
		strings.Replace(testProfile, "key: enter", "key: hyper+q", 1),
		strings.Replace(testProfile, "role: dialog", "role: window", 1),
		strings.Replace(testProfile, `from: "Do you want"`, `from: "(unclosed"`, 1),
		strings.Replace(testProfile, "exists: approval", "exist: approval", 1),
		strings.Replace(testProfile, `">=3"`, `"about three"`, 1),
	} {
		if _, err := ParseProfile([]byte(bad), "bad"); err == nil {
			t.Errorf("a bad profile reads:\n%s", bad)
		}
	}
	// A variant replaces a state for the versions it names.
	if w := p.Resolve("3.0.1").State[1].When; w.Not != nil {
		t.Fatal("the variant did not apply")
	}
	if w := p.Resolve("2.0").State[1].When; w.Not == nil {
		t.Fatal("the variant applied to an older version")
	}
}

func TestVersions(t *testing.T) {
	for _, c := range []struct {
		v, r string
		in   bool
	}{{"2.1.325", ">=2.0", true}, {"2.1.325", ">=2.1, <2.2", true}, {"2.2.0", ">=2.1, <2.2", false}, {"2.1.325", "=2.1", true}, {"v0.167.1", ">=0.160", true}} {
		if versionInRange(c.v, c.r) != c.in {
			t.Errorf("%s in %s: %v", c.v, c.r, !c.in)
		}
	}
}

func TestBuiltinProfilesRead(t *testing.T) {
	ps := Builtin()
	if len(ps) != 2 {
		t.Fatalf("profiles: %d", len(ps))
	}
	dir := t.TempDir()
	l := LoadLibrary(dir)
	if l.For("claude") == nil || l.For("codex") == nil || l.For("bash") != nil || len(l.Problems) != 0 {
		t.Fatalf("library: %+v", l)
	}
}
