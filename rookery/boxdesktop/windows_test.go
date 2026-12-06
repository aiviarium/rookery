//go:build linux

package boxdesktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseClientList(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string
	}{
		{"_NET_CLIENT_LIST(WINDOW): window id # 0x400001, 0x400002", []string{"0x400001", "0x400002"}},
		{"_NET_CLIENT_LIST: window id # 0x1", []string{"0x1"}},
		{"_NET_CLIENT_LIST(WINDOW): window id # 42", []string{"42"}},
		{"_NET_CLIENT_LIST(WINDOW): window id #", []string{}},
		{"nothing here", nil},
	} {
		if got := ParseClientList(c.line); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %v, want %v", c.line, got, c.want)
		}
	}
}

func TestParseProps(t *testing.T) {
	out := `WM_CLASS = "apport-gtk", "Apport-gtk"
_NET_WM_NAME = "System program problem detected"
_NET_WM_PID = 4242
`
	w := ParseProps(out)
	if w.Instance != "apport-gtk" || w.Class != "Apport-gtk" || w.Title != "System program problem detected" || w.PID != 4242 {
		t.Fatalf("props: %+v", w)
	}
	// The typed form xprop prints without -notype, a title with an escaped
	// quote, and WM_NAME when there is no _NET_WM_NAME.
	out = `WM_CLASS(STRING) = "update-manager", "Update-manager"
WM_NAME(STRING) = "Update \"now\""
_NET_WM_PID(CARDINAL) = 7
`
	w = ParseProps(out)
	if w.Instance != "update-manager" || w.Class != "Update-manager" || w.Title != `Update "now"` || w.PID != 7 {
		t.Fatalf("typed props: %+v", w)
	}
	if w = ParseProps(""); w != (WindowInfo{}) {
		t.Fatalf("empty props: %+v", w)
	}
}

func writeRules(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRulesOrder(t *testing.T) {
	dir := t.TempDir()
	rulesDir := filepath.Join(dir, "window-rules.d")
	if err := os.Mkdir(rulesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRules(t, filepath.Join(rulesDir, "b.json"), `[{"title": "B", "action": "leave", "name": "b"}]`)
	writeRules(t, filepath.Join(rulesDir, "a.json"), `[{"title": "A", "action": "close", "name": "a"}]`)
	// A rule with no matcher and one with an unknown action are skipped.
	writeRules(t, filepath.Join(rulesDir, "c.json"), `[{"action": "accept"}, {"class": "x", "action": "open", "name": "bad"}, {"class": "x", "action": "accept", "name": "good"}]`)
	file := filepath.Join(dir, "window-rules.json")
	writeRules(t, file, `[{"program": "keyring", "action": "accept", "name": "main"}]`)

	rules, errs := LoadRules(file, rulesDir)
	if len(errs) != 2 {
		t.Fatalf("errors: %v", errs)
	}
	var names []string
	for _, r := range rules {
		names = append(names, r.Name)
	}
	want := []string{"a", "b", "good", "main", "crash-reporter", "crash-reporter", "update-notice"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("rules: %v, want %v", names, want)
	}
}

func TestDefaultsNeverAccept(t *testing.T) {
	rules := defaultRules()
	if len(rules) == 0 {
		t.Fatal("no defaults")
	}
	for _, r := range rules {
		if r.Action == ActionAccept {
			t.Fatalf("a default accepts: %+v", r)
		}
	}
	if r, ok := Match(rules, WindowInfo{Instance: "apport-gtk", Class: "Apport-gtk", Title: "Crash"}); !ok || r.Action != ActionDismiss || r.Name != "crash-reporter" {
		t.Fatalf("apport: %+v %v", r, ok)
	}
	if r, ok := Match(rules, WindowInfo{Class: "Update-notifier"}); !ok || r.Action != ActionDismiss || r.Name != "update-notice" {
		t.Fatalf("update: %+v %v", r, ok)
	}
	if r, ok := Match(rules, WindowInfo{Class: "Terminal", Title: "bash"}); ok || r.Action != ActionLeave {
		t.Fatalf("a plain window matched: %+v %v", r, ok)
	}
}

func TestMatch(t *testing.T) {
	rules := []Rule{
		{Title: "keyring", Action: ActionAccept, Name: "first"},
		{Title: "keyring", Action: ActionClose, Name: "second"},
		{Class: "term", Title: "root", Action: ActionLeave, Name: "both"},
		{Program: "apport", Action: ActionDismiss, Name: "program"},
	}
	for i := range rules {
		if err := rules[i].compile(); err != nil {
			t.Fatal(err)
		}
	}
	if r, ok := Match(rules, WindowInfo{Title: "Unlock keyring"}); !ok || r.Name != "first" {
		t.Fatalf("first match: %+v %v", r, ok)
	}
	if r, ok := Match(rules, WindowInfo{Class: "Terminal", Instance: "term", Title: "root"}); !ok || r.Name != "both" {
		t.Fatalf("all matchers: %+v %v", r, ok)
	}
	if _, ok := Match(rules, WindowInfo{Class: "Terminal", Title: "root"}); ok {
		t.Fatal("a class matcher matched the wrong window")
	}
	if r, ok := Match(rules, WindowInfo{Program: "apport-gtk"}); !ok || r.Name != "program" {
		t.Fatalf("program: %+v %v", r, ok)
	}
	if r, ok := Match(rules, WindowInfo{Class: "Terminal", Title: "bash"}); ok || r.Action != ActionLeave {
		t.Fatalf("no match: %+v %v", r, ok)
	}
}

func TestRuleCacheReloads(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "window-rules.json")
	writeRules(t, file, `[{"title": "A", "action": "leave", "name": "one"}]`)
	mtime := time.Unix(1000, 0)
	if err := os.Chtimes(file, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	cache := &ruleCache{file: file, dir: filepath.Join(dir, "none")}
	rules, _ := cache.current()
	if len(rules) != 4 { // one rule and three defaults
		t.Fatalf("rules: %v", rules)
	}
	writeRules(t, file, `[{"title": "A", "action": "leave", "name": "one"}, {"title": "B", "action": "leave", "name": "two"}]`)
	if err := os.Chtimes(file, mtime.Add(time.Second), mtime.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	rules, _ = cache.current()
	if len(rules) != 5 || rules[1].Name != "two" {
		t.Fatalf("reloaded rules: %v", rules)
	}
}

// actionDesktop records the programs a rule's action runs.
func actionDesktop(t *testing.T, run func(argv []string) error) (*Desktop, *[][]string, *int) {
	t.Helper()
	var calls [][]string
	locks := 0
	d := &Desktop{
		Run: func(_ context.Context, argv []string) ([]byte, error) {
			calls = append(calls, argv)
			if run != nil {
				return nil, run(argv)
			}
			return nil, nil
		},
		Lock: func() (string, func(), error) {
			locks++
			return t.TempDir(), func() {}, nil
		},
		Sleep:   func(time.Duration) {},
		Now:     time.Now,
		TempDir: t.TempDir(),
	}
	return d, &calls, &locks
}

func TestWindowActions(t *testing.T) {
	ctx := context.Background()
	id := "0x400001"

	d, calls, locks := actionDesktop(t, nil)
	if action, err := d.act(ctx, WindowInfo{ID: id}, Rule{Action: ActionDismiss}); err != nil || action != ActionDismiss {
		t.Fatalf("dismiss: %v %v", action, err)
	}
	want := [][]string{
		{"xdotool", "key", "--window", id, "Escape"},
		{"xprop", "-id", id, "-notype", "_NET_WM_PID"},
		{"wmctrl", "-ic", id},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("dismiss ran %v, want %v", *calls, want)
	}
	if *locks != 1 {
		t.Fatalf("dismiss took the lock %d times", *locks)
	}

	// The window closed after Escape: it is not closed again.
	d, calls, _ = actionDesktop(t, func(argv []string) error {
		if argv[0] == "xprop" {
			return errors.New("xprop: no such window")
		}
		return nil
	})
	if action, err := d.act(ctx, WindowInfo{ID: id}, Rule{Action: ActionDismiss}); err != nil || action != ActionDismiss {
		t.Fatalf("dismiss gone: %v %v", action, err)
	}
	if len(*calls) != 2 {
		t.Fatalf("a closed window was closed again: %v", *calls)
	}

	d, calls, locks = actionDesktop(t, nil)
	if action, err := d.act(ctx, WindowInfo{ID: id}, Rule{Action: ActionClose}); err != nil || action != ActionClose {
		t.Fatalf("close: %v %v", action, err)
	}
	if want := [][]string{{"wmctrl", "-ic", id}}; !reflect.DeepEqual(*calls, want) || *locks != 0 {
		t.Fatalf("close ran %v with %d locks, want %v", *calls, *locks, want)
	}

	d, calls, locks = actionDesktop(t, nil)
	if action, err := d.act(ctx, WindowInfo{ID: id}, Rule{Action: ActionAccept}); err != nil || action != ActionAccept {
		t.Fatalf("accept: %v %v", action, err)
	}
	if want := [][]string{{"xdotool", "windowactivate", "--sync", id, "key", "--clearmodifiers", "Return"}}; !reflect.DeepEqual(*calls, want) || *locks != 1 {
		t.Fatalf("accept ran %v with %d locks, want %v", *calls, *locks, want)
	}

	d, calls, _ = actionDesktop(t, nil)
	if action, err := d.act(ctx, WindowInfo{ID: id}, Rule{Action: ActionAccept, Keys: "alt+o"}); err != nil || action != ActionAccept {
		t.Fatalf("accept keys: %v %v", action, err)
	}
	if last := (*calls)[len(*calls)-1]; last[len(last)-1] != "alt+o" {
		t.Fatalf("accept keys: %v", last)
	}

	d, calls, locks = actionDesktop(t, nil)
	if action, err := d.act(ctx, WindowInfo{ID: id}, Rule{Action: ActionLeave}); err != nil || action != ActionLeave {
		t.Fatalf("leave: %v %v", action, err)
	}
	if len(*calls) != 0 || *locks != 0 {
		t.Fatalf("leave ran %v with %d locks", *calls, *locks)
	}
}

func TestWindowActionPaused(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "desktop.paused"), []byte("taken over"), 0o600); err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	d := &Desktop{
		Run: func(_ context.Context, argv []string) ([]byte, error) {
			calls = append(calls, argv)
			return nil, nil
		},
		Lock:  func() (string, func(), error) { return folder, func() {}, nil },
		Sleep: func(time.Duration) {},
		Now:   time.Now,
	}
	for _, action := range []string{ActionDismiss, ActionAccept} {
		got, err := d.act(context.Background(), WindowInfo{ID: "0x1"}, Rule{Action: action})
		if !errors.Is(err, errPaused) || got != ActionLeave {
			t.Fatalf("%s while paused: %q %v", action, got, err)
		}
	}
	if len(calls) != 0 {
		t.Fatalf("a paused desktop ran %v", calls)
	}
}

func TestExecStream(t *testing.T) {
	var lines []string
	err := execStream(context.Background(), []string{"sh", "-c", "printf 'one\\ntwo\\n'"}, func(line string) {
		lines = append(lines, line)
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(lines, ",") != "one,two" {
		t.Fatalf("lines: %v", lines)
	}
}
