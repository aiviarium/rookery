package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// TestMarkdown: the command reference names every command, and reads
// the flags of a command that takes its words first.
func TestMarkdown(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Run(context.Background(), &Env{Stdout: &out, Stderr: &errb}, []string{"help", "--markdown"}); code != 0 {
		t.Fatalf("help --markdown exited %d: %s", code, errb.String())
	}
	for _, c := range commands() {
		if !strings.Contains(out.String(), "### `rookery "+c.name+"`") {
			t.Errorf("no heading for %s", c.name)
		}
	}
	for _, want := range []string{"| `--expires DURATION` |", "| `--terminal` | open: a terminal", "## Signing in"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in the reference", want)
		}
	}
}
