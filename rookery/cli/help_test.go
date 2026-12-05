package cli

import (
	"bytes"
	"context"
	"encoding/json"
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

// TestJSON: the reference as data has every command once, in its group,
// with its flags.
func TestJSON(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Run(context.Background(), &Env{Stdout: &out, Stderr: &errb}, []string{"help", "--json"}); code != 0 {
		t.Fatalf("help --json exited %d: %s", code, errb.String())
	}
	var ref Reference
	if err := json.Unmarshal(out.Bytes(), &ref); err != nil {
		t.Fatal(err)
	}
	seen := map[string]CommandRef{}
	for _, g := range ref.Groups {
		for _, c := range g.Commands {
			seen[c.Name] = c
		}
	}
	for _, c := range commands() {
		if _, ok := seen[c.name]; !ok {
			t.Errorf("no %s", c.name)
		}
	}
	if len(seen) != len(commands()) {
		t.Errorf("%d commands in the reference, want %d", len(seen), len(commands()))
	}
	if ref.Groups[0].Title != "Signing in" || ref.Groups[0].Commands[0].Name != "login" {
		t.Errorf("first group: %+v", ref.Groups[0])
	}
	found := false
	for _, f := range seen["mesh invite"].Flags {
		found = found || (f.Name == "expires" && f.Value == "DURATION")
	}
	if !found {
		t.Errorf("mesh invite has no --expires DURATION: %+v", seen["mesh invite"].Flags)
	}
}
