//go:build linux

package hostd_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"golang.org/x/term"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hostd"
)

// picker is a small full-screen program: a menu of three colours moved
// with the arrow keys and chosen with Enter, then a prompt between two
// rules that answers each line with "got: LINE".
func picker() {
	if st, err := term.MakeRaw(0); err == nil {
		defer func() { _ = term.Restore(0, st) }()
	}
	options := []string{"Red", "Green", "Blue"}
	sel, chosen, typed, answer := 0, "", "", ""
	draw := func() {
		var b strings.Builder
		b.WriteString("\x1b[?1049h\x1b[H\x1b[2J")
		if chosen == "" {
			b.WriteString(" Pick a colour\r\n")
			for i, o := range options {
				mark := "  "
				if i == sel {
					mark = "❯ "
				}
				fmt.Fprintf(&b, " %s%d. %s\r\n", mark, i+1, o)
			}
			b.WriteString("\r\n Enter to select · Esc to cancel\x1b[?25l")
		} else {
			rule := strings.Repeat("─", 60)
			fmt.Fprintf(&b, "chose %s\r\n%s\r\n%s\r\n❯ %s\r\n%s\x1b[?25h\x1b[4;%dH", chosen, answer, rule, typed, rule, 3+len(typed))
		}
		_, _ = os.Stdout.WriteString(b.String())
	}
	draw()
	buf := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return
		}
		in := string(buf[:n])
		switch {
		case chosen == "" && (in == "\x1b[B" || in == "\x1bOB"):
			sel = min(sel+1, len(options)-1)
		case chosen == "" && (in == "\x1b[A" || in == "\x1bOA"):
			sel = max(sel-1, 0)
		case chosen == "" && in == "\r":
			chosen = options[sel]
		case chosen != "" && in == "\r":
			answer, typed = "got: "+typed, ""
		case chosen != "":
			typed += in
		}
		draw()
	}
}

const pickerProfile = `
profile:
  id: picker
  name: Picker
  match: {command: picker}
  agent: {choosing: question, idle: idle}
node:
  - tag: choices
    where: {role: menu}
  - tag: prompt
    where: {role: input, source: "auto:rule-input"}
state:
  - name: choosing
    when: {exists: choices}
  - name: idle
    when: {exists: prompt}
action:
  - name: choose
    description: Pick a colour.
    require: {state: choosing, hold: 20ms, within: 50ms}
    steps:
      - select: {in: choices, option: $option, hold: 20ms}
      - key: enter
    expect: {state: idle, within: 5s}
  - name: submit
    require: {state: idle}
    steps:
      - type: $text
      - wait: {text-in: prompt, contains: $text}
      - key: enter
    expect: {empty: prompt, within: 5s}
`

// A terminal's screen reads as a labelled tree through the profile of its
// program: its state, its menu and prompt, waits on it, and actions that
// select, type and check what the screen shows.
func TestTerminalTrees(t *testing.T) {
	profiles := t.TempDir()
	if err := os.WriteFile(filepath.Join(profiles, "picker.yaml"), []byte(pickerProfile), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "broken.yaml"), []byte("profile: {name: no id}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(bin, "picker")); err != nil {
		t.Fatal(err)
	}
	h := startWith(t, func(o *hostd.Options) { o.ProfileDir = profiles })
	run := func() any {
		s := h.fields(t, "Session", h.must(t, "Terminals.run", h.t.MustStruct("TerminalRun", map[string]any{"command": list(filepath.Join(bin, "picker")),
			"env": map[string]any{}, "labels": map[string]any{}, "keep": false})))
		t.Cleanup(func() { _, _ = h.call("Sessions.close", s["id"]) })
		return s["id"]
	}
	id := run()

	// The menu, the state, and the agent's word for it.
	var tree map[string]any
	h.e.Eventually("the picker draws its menu", func() bool {
		tree = h.fields(t, "TerminalTree", h.must(t, "Terminals.tree", h.t.MustStruct("TerminalTreeRequest", map[string]any{"session": id})))
		return tree["state"] == "choosing"
	})
	if tree["profile"] != "picker" || tree["alt"] != true {
		t.Fatalf("the tree: %v", tree)
	}
	var items []map[string]any
	for _, n := range sval.List(tree, "nodes") {
		nf := h.fields(t, "TerminalNode", n)
		if nf["role"] == "menuitem" {
			items = append(items, nf)
		}
	}
	if len(items) != 3 || items[1]["label"] != "Green" || items[1]["key"] != "2" || strList(sval.List(items[0], "states"))[0] != "selected" {
		t.Fatalf("the items: %v", items)
	}
	h.e.Eventually("the session says the program waits on a question", func() bool {
		a := h.fields(t, "Session", h.must(t, "Sessions.get", id))["agent"]
		if a == nil {
			return false
		}
		af := h.fields(t, "TerminalAgent", a)
		return af["state"] == "blocked" && af["blockedOn"] == "question" && af["app"] == "picker"
	})
	if _, err := h.call("Terminals.send", h.t.MustStruct("TerminalSend", map[string]any{"session": id, "text": "x", "force": false, "wait": false})); session.Code(err) != status.FailedPrecondition {
		t.Fatalf("sending to a program that waits on a person: %v", err)
	}
	loc := h.fields(t, "TerminalLocated", h.must(t, "Terminals.locate", h.t.MustStruct("TerminalLocate", map[string]any{"session": id,
		"tag": "choices", "contains": "Green"})))
	if len(sval.List(loc, "nodes")) != 1 || len(sval.List(loc, "matches")) != 1 {
		t.Fatalf("located: %v", loc)
	}
	m := h.fields(t, "TerminalTextMatch", sval.List(loc, "matches")[0])
	if m["row"] != uint64(2) || m["col"] != uint64(6) || m["width"] != uint64(5) {
		t.Fatalf("Green is at %v", m)
	}

	// Actions: choose a colour, then submit a line.
	acted := h.fields(t, "TerminalActed", h.must(t, "Terminals.act", h.t.MustStruct("TerminalAct", map[string]any{"session": id,
		"action": "choose", "vars": map[string]any{"option": "green"}})))
	if acted["stateBefore"] != "choosing" || acted["stateAfter"] != "idle" || acted["steps"] != uint64(2) {
		t.Fatalf("choose: %v", acted)
	}
	cond := h.fields(t, "TerminalCondition", h.must(t, "Terminals.waitFor", h.t.MustStruct("TerminalWaitFor", map[string]any{"session": id,
		"text": "chose Green", "tag": "prompt", "settled": false, "timeoutMs": uint64(5000)})))
	if cond["met"] != true || cond["state"] != "idle" {
		t.Fatalf("waiting for the prompt: %v", cond)
	}
	if _, err := h.call("Terminals.act", h.t.MustStruct("TerminalAct", map[string]any{"session": id, "action": "submit", "vars": map[string]any{}})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("an action without its variable: %v", err)
	}
	_, err = h.call("Terminals.act", h.t.MustStruct("TerminalAct", map[string]any{"session": id, "action": "choose", "vars": map[string]any{"option": "red"}}))
	if session.Code(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "require failed") || !strings.Contains(err.Error(), "input") {
		t.Fatalf("an action the screen does not allow: %v", err)
	}
	h.must(t, "Terminals.act", h.t.MustStruct("TerminalAct", map[string]any{"session": id, "action": "submit", "vars": map[string]any{"text": "hello there"}}))
	cond = h.fields(t, "TerminalCondition", h.must(t, "Terminals.waitFor", h.t.MustStruct("TerminalWaitFor", map[string]any{"session": id,
		"condition": `{any-text-matches: "got: hello there", empty: prompt}`, "settled": false, "holdMs": uint64(50), "timeoutMs": uint64(5000)})))
	if cond["met"] != true {
		t.Fatalf("the answer: %v", cond)
	}
	cond = h.fields(t, "TerminalCondition", h.must(t, "Terminals.waitFor", h.t.MustStruct("TerminalWaitFor", map[string]any{"session": id,
		"state": "choosing", "settled": false, "timeoutMs": uint64(200)})))
	if cond["met"] != false || !strings.Contains(fmt.Sprint(cond["why"]), "not choosing") {
		t.Fatalf("a wait that times out: %v", cond)
	}
	if _, err := h.call("Terminals.waitFor", h.t.MustStruct("TerminalWaitFor", map[string]any{"session": id, "condition": "{nonsense: 1}", "settled": false})); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a condition that is none: %v", err)
	}

	// select works on any menu, without an action.
	other := run()
	h.e.Eventually("the second picker draws its menu", func() bool {
		tr := h.fields(t, "TerminalTree", h.must(t, "Terminals.tree", h.t.MustStruct("TerminalTreeRequest", map[string]any{"session": other})))
		return tr["state"] == "choosing"
	})
	h.must(t, "Terminals.select", h.t.MustStruct("TerminalSelect", map[string]any{"session": other, "menu": "choices", "index": int64(-1), "confirm": true}))
	cond = h.fields(t, "TerminalCondition", h.must(t, "Terminals.waitFor", h.t.MustStruct("TerminalWaitFor", map[string]any{"session": other,
		"text": "chose Blue", "settled": false, "timeoutMs": uint64(5000)})))
	if cond["met"] != true {
		t.Fatalf("select: %v", cond)
	}

	// The profiles the host knows, and the one it cannot read.
	ps := h.must(t, "Terminals.profiles", nil).([]any)
	got := map[string]map[string]any{}
	for _, p := range ps {
		pf := h.fields(t, "TerminalProfile", p)
		got[pf["id"].(string)] = pf
	}
	if got["claude-code"] == nil || got["codex"] == nil || got["picker"]["command"] != "picker" || len(sval.List(got["picker"], "actions")) != 2 {
		t.Fatalf("profiles: %v", got)
	}
	broken := got[filepath.Join(profiles, "broken.yaml")]
	if broken == nil || broken["error"] == nil {
		t.Fatalf("the broken profile: %v", got)
	}
}
