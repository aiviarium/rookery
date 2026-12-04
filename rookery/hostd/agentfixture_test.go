//go:build linux

package hostd_test

import (
	"os"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/cmd/webdev/agentfixture"
	"github.com/aiviarium/rookery/rookery/hostd"
)

// The scripted agent of webdev is read by its profile through a real terminal and holder: its states
// follow what it does, its dialogs have their options, and the profile's actions drive it.
func TestAgentFixture(t *testing.T) {
	profiles := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := agentfixture.Install(profiles, t.TempDir(), exe)
	if err != nil {
		t.Fatal(err)
	}
	h := startWith(t, func(o *hostd.Options) { o.ProfileDir = profiles })
	for _, p := range h.must(t, "Terminals.profiles", nil).([]any) {
		if f := h.fields(t, "TerminalProfile", p); f["id"] == "fake-agent" && f["error"] != nil {
			t.Fatalf("the profile does not load: %v", f["error"])
		}
	}
	s := h.fields(t, "Session", h.must(t, "Terminals.run", h.t.MustStruct("TerminalRun", map[string]any{"command": list(program),
		"env": map[string]any{}, "labels": map[string]any{}, "keep": false})))
	id := s["id"]

	// state is the agent state of the terminal, with what it is blocked on.
	state := func() string {
		a := h.fields(t, "Session", h.must(t, "Sessions.get", id))["agent"]
		if a == nil {
			return ""
		}
		f := h.fields(t, "TerminalAgent", a)
		if f["blockedOn"] != nil {
			return f["state"].(string) + ":" + f["blockedOn"].(string)
		}
		return f["state"].(string)
	}
	waitState := func(want string) {
		t.Helper()
		h.e.Eventually("the agent is "+want, func() bool { return state() == want })
	}
	act := func(action string, vars map[string]any) {
		t.Helper()
		v := map[string]any{}
		for k, x := range vars {
			v[k] = x
		}
		h.must(t, "Terminals.act", h.t.MustStruct("TerminalAct", map[string]any{"session": id, "action": action, "vars": v}))
	}
	shows := func(text string) {
		t.Helper()
		h.e.Eventually("the screen shows "+text, func() bool { return strings.Contains(h.screenText(t, h.ada, id), text) })
	}

	waitState("idle")
	act("submit", map[string]any{"text": "hello there"})
	shows("You said: hello there")
	waitState("idle")

	// A permission is a dialog with its options, and approving runs the command.
	act("submit", map[string]any{"text": "[[approve]]"})
	waitState("blocked:permission")
	tree := h.fields(t, "TerminalTree", h.must(t, "Terminals.tree", h.t.MustStruct("TerminalTreeRequest", map[string]any{"session": id})))
	if n := tagged(h, t, tree, "choices"); len(n) != 2 {
		t.Fatalf("the permission's options: %v", n)
	}
	act("approve", nil)
	shows("Ran: echo hello")
	waitState("idle")

	act("submit", map[string]any{"text": "[[approve]]"})
	waitState("blocked:permission")
	act("deny", nil)
	shows("Denied")
	waitState("idle")

	// A question has options, and a pick answers it.
	act("submit", map[string]any{"text": "[[ask]]"})
	waitState("blocked:question")
	act("choose", map[string]any{"option": "Green"})
	shows("Picked Green")
	waitState("idle")

	// A turn that does not end is interrupted.
	act("submit", map[string]any{"text": "[[hold]]"})
	waitState("working")
	act("interrupt", nil)
	shows("Interrupted")
	waitState("idle")

	// A prompt of several lines is one prompt.
	act("submit-paste", map[string]any{"text": "first\nsecond"})
	shows("You said: first second")
	waitState("idle")

	// The program ends, so there is no state for an action to expect: the prompt is sent without waiting.
	h.must(t, "Terminals.send", h.t.MustStruct("TerminalSend", map[string]any{"session": id, "text": "[[exit 3]]", "force": false, "wait": false}))
	h.e.Eventually("the program ends with its code", func() bool {
		f := h.fields(t, "Session", h.must(t, "Sessions.get", id))
		return f["exitCode"] == int64(3)
	})
}

// tagged are the labels of the children of the first node a tree tags tag.
func tagged(h *host, t *testing.T, tree map[string]any, tag string) []string {
	t.Helper()
	var parent any
	nodes := sval.List(tree, "nodes")
	for _, x := range nodes {
		n := h.fields(t, "TerminalNode", x)
		for _, tg := range strList(sval.List(n, "tags")) {
			if tg == tag && parent == nil {
				parent = n["id"]
			}
		}
	}
	var out []string
	for _, x := range nodes {
		n := h.fields(t, "TerminalNode", x)
		if parent != nil && n["parent"] == parent {
			out = append(out, sval.String(n, "label"))
		}
	}
	return out
}
