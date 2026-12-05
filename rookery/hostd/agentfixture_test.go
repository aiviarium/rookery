//go:build linux

package hostd_test

import (
	"os"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/internal/agentfixture"
)

// The scripted agent of webdev reports its program status through a real terminal and holder: its status
// follows what it does, and keys and sends drive it.
func TestAgentFixture(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program, err := agentfixture.Install(t.TempDir(), exe)
	if err != nil {
		t.Fatal(err)
	}
	h := start(t)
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
	keys := func(k ...string) {
		t.Helper()
		h.must(t, "Terminals.keys", h.t.MustStruct("TerminalKeys", map[string]any{"session": id, "keys": list(k...)}))
	}
	send := func(text string) {
		t.Helper()
		h.must(t, "Terminals.send", h.t.MustStruct("TerminalSend", map[string]any{"session": id, "text": text, "force": false, "wait": false}))
	}
	shows := func(text string) {
		t.Helper()
		h.e.Eventually("the screen shows "+text, func() bool { return strings.Contains(h.screenText(t, h.ada, id), text) })
	}

	waitState("idle")
	send("hello there")
	shows("You said: hello there")
	waitState("idle")

	// A permission is a dialog, and approving runs the command.
	send("[[approve]]")
	waitState("blocked:permission")
	keys("enter")
	shows("Ran: echo hello")
	waitState("idle")

	send("[[approve]]")
	waitState("blocked:permission")
	keys("esc")
	shows("Denied")
	waitState("idle")

	// A question blocks too, and a pick answers it.
	send("[[ask]]")
	waitState("blocked:question")
	keys("down", "enter")
	shows("Picked Green")
	waitState("idle")

	// A turn that does not end is interrupted.
	send("[[hold]]")
	waitState("working")
	keys("esc")
	shows("Interrupted")
	waitState("idle")

	// The program ends, so its status goes with it.
	send("[[exit 3]]")
	h.e.Eventually("the program ends with its code", func() bool {
		f := h.fields(t, "Session", h.must(t, "Sessions.get", id))
		return f["exitCode"] == int64(3) && f["agent"] == nil
	})
}
