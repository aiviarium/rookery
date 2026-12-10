//go:build linux

package hostd_test

import (
	"os"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/internal/agentfixture"
)

// The scripted agent runs in a real terminal and holder, and keys and sends drive it.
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

	keys := func(k ...string) {
		t.Helper()
		h.must(t, "Terminals.keys", h.t.MustStruct("TerminalKeys", map[string]any{"session": id, "keys": list(k...)}))
	}
	send := func(text string) {
		t.Helper()
		h.must(t, "Terminals.send", h.t.MustStruct("TerminalSend", map[string]any{"session": id, "force": false, "text": text, "wait": false}))
	}
	shows := func(text string) {
		t.Helper()
		h.e.Eventually("the screen shows "+text, func() bool { return strings.Contains(h.screenText(t, h.ada, id), text) })
	}

	shows("fake-agent")
	send("hello there")
	shows("You said: hello there")

	// A permission is a dialog, and approving runs the command.
	send("[[approve]]")
	shows("Do you want to proceed?")
	keys("enter")
	shows("Ran: echo hello")

	send("[[approve]]")
	shows("Do you want to proceed?")
	keys("esc")
	shows("Denied")

	// A question is a dialog too, and a pick answers it.
	send("[[ask]]")
	shows("Which colour?")
	keys("down", "enter")
	shows("Picked Green")

	// A turn that does not end is interrupted.
	send("[[hold]]")
	keys("esc")
	shows("Interrupted")

	// The program ends with its code.
	send("[[exit 3]]")
	h.e.Eventually("the program ends with its code", func() bool {
		return h.fields(t, "Session", h.must(t, "Sessions.get", id))["exitCode"] == int64(3)
	})
}
