//go:build linux

package boxdesktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The window policy: rules over the windows that open on the shared
// desktop, and the watcher that acts on them. The session starts
// `box desktop watch-windows` after XFCE, and it tells each window it acts
// on to rookeryd.

// The actions a rule can take.
const (
	ActionDismiss = "dismiss"
	ActionClose   = "close"
	ActionAccept  = "accept"
	ActionLeave   = "leave"
)

// Rule is one line of the window policy: the matchers it needs, the action
// it takes and its name. A rule needs at least one matcher, and all the
// matchers it gives must match the window.
type Rule struct {
	// Class, Title and Program are regular expressions over WM_CLASS (its
	// instance or class), the title and the program that owns the window.
	Class   string `json:"class,omitempty"`
	Title   string `json:"title,omitempty"`
	Program string `json:"program,omitempty"`
	// Action is dismiss, close, accept or leave.
	Action string `json:"action"`
	// Keys is the key chord accept presses; Return when empty.
	Keys string `json:"keys,omitempty"`
	// Name says which rule matched, for the log and the event.
	Name string `json:"name,omitempty"`

	class, title, program *regexp.Regexp
}

func (r *Rule) compile() error {
	if r.Class == "" && r.Title == "" && r.Program == "" {
		return errors.New("a rule needs a class, title or program matcher")
	}
	switch r.Action {
	case ActionDismiss, ActionClose, ActionAccept, ActionLeave:
	case "":
		return errors.New("a rule needs an action")
	default:
		return fmt.Errorf("action %q is not dismiss, close, accept or leave", r.Action)
	}
	for _, m := range []struct {
		name string
		re   string
		want **regexp.Regexp
	}{
		{"class", r.Class, &r.class},
		{"title", r.Title, &r.title},
		{"program", r.Program, &r.program},
	} {
		if m.re == "" {
			continue
		}
		re, err := regexp.Compile(m.re)
		if err != nil {
			return fmt.Errorf("%s: %w", m.name, err)
		}
		*m.want = re
	}
	return nil
}

// matches reports whether every matcher a rule gives matches the window.
// A class regex matches either part of WM_CLASS, which tools choose from.
func (r *Rule) matches(w WindowInfo) bool {
	if r.class != nil && !r.class.MatchString(w.Class) && !r.class.MatchString(w.Instance) {
		return false
	}
	if r.title != nil && !r.title.MatchString(w.Title) {
		return false
	}
	return r.program == nil || r.program.MatchString(w.Program)
}

// WindowInfo is one window's attributes as xprop gives them.
type WindowInfo struct {
	ID       string
	Class    string
	Instance string
	Title    string
	PID      uint32
	Program  string
}

// ParseClientList reads the windows out of a line of `xprop -root -spy
// _NET_CLIENT_LIST`, such as
// `_NET_CLIENT_LIST(WINDOW): window id # 0x400001, 0x400002`.
func ParseClientList(line string) []string {
	i := strings.Index(line, "window id #")
	if i < 0 {
		return nil
	}
	ids := []string{}
	for _, f := range strings.Split(line[i+len("window id #"):], ",") {
		if id := strings.TrimSpace(f); windowID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// ParseProps reads xprop's answer for one window: WM_CLASS, the title from
// _NET_WM_NAME or WM_NAME, and _NET_WM_PID. It takes both the typed and
// -notype forms, `WM_CLASS(STRING) = "a", "b"` and `WM_CLASS = "a", "b"`.
func ParseProps(out string) WindowInfo {
	w := WindowInfo{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		name := strings.TrimSpace(line[:eq])
		if i := strings.IndexByte(name, '('); i >= 0 {
			name = name[:i]
		}
		value := strings.TrimSpace(line[eq+1:])
		switch name {
		case "WM_CLASS":
			if parts := quotedList(value); len(parts) > 0 {
				w.Instance = parts[0]
				w.Class = parts[len(parts)-1]
			}
		case "_NET_WM_NAME":
			w.Title = quoted(value)
		case "WM_NAME":
			if w.Title == "" {
				w.Title = quoted(value)
			}
		case "_NET_WM_PID":
			if n, err := strconv.ParseUint(unquoted(value), 10, 32); err == nil {
				w.PID = uint32(n)
			}
		}
	}
	return w
}

// quotedList reads xprop's comma-separated quoted strings.
func quotedList(s string) []string {
	var out []string
	for len(s) > 0 {
		s = strings.TrimLeft(s, " \t,")
		if s == "" {
			break
		}
		if s[0] != '"' {
			break
		}
		v, rest, ok := readQuoted(s)
		if !ok {
			break
		}
		out = append(out, v)
		s = rest
	}
	return out
}

func quoted(s string) string {
	if v, _, ok := readQuoted(strings.TrimSpace(s)); ok {
		return v
	}
	return unquoted(s)
}

func unquoted(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// readQuoted reads one xprop quoted string, which escapes `"` and `\`.
func readQuoted(s string) (value, rest string, ok bool) {
	if s == "" || s[0] != '"' {
		return "", s, false
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			}
		case '"':
			return b.String(), s[i+1:], true
		default:
			b.WriteByte(s[i])
		}
	}
	return "", s, false
}

// LoadRules reads the window policy in order: the JSON files of dir, sorted
// by name, then file, then the built-in defaults. A rule that cannot be used
// is skipped and named in errs, so one bad drop-in does not take the policy
// away.
func LoadRules(file, dir string) ([]Rule, []error) {
	var rules []Rule
	var errs []error
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, fmt.Errorf("%s: %w", dir, err))
	}
	// os.ReadDir sorts by name, which is the order plugins install in.
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		rs, es := readRules(path)
		rules, errs = append(rules, rs...), append(errs, es...)
	}
	if b, err := os.ReadFile(file); err == nil {
		rs, es := compileRules(b, file)
		rules, errs = append(rules, rs...), append(errs, es...)
	} else if !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, fmt.Errorf("%s: %w", file, err))
	}
	return append(rules, defaultRules()...), errs
}

func readRules(path string) ([]Rule, []error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, []error{fmt.Errorf("%s: %w", path, err)}
	}
	return compileRules(b, path)
}

func compileRules(b []byte, source string) ([]Rule, []error) {
	var raw []Rule
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, []error{fmt.Errorf("%s: %w", source, err)}
	}
	var rules []Rule
	var errs []error
	for i := range raw {
		if err := raw[i].compile(); err != nil {
			errs = append(errs, fmt.Errorf("%s: rule %d: %w", source, i+1, err))
			continue
		}
		rules = append(rules, raw[i])
	}
	return rules, errs
}

// defaultRules are the policy every host has: crash reporters and update
// notices are dismissed, and nothing else happens. A default never accepts.
func defaultRules() []Rule {
	rules := []Rule{
		{Class: `(?i)^apport`, Action: ActionDismiss, Name: "crash-reporter"},
		{Title: `(?i)system program problem detected`, Action: ActionDismiss, Name: "crash-reporter"},
		{Class: `(?i)update-notifier|update-manager`, Action: ActionDismiss, Name: "update-notice"},
	}
	for i := range rules {
		_ = rules[i].compile()
	}
	return rules
}

// Match takes the first rule that matches the window. A window no rule
// matches is left alone.
func Match(rules []Rule, w WindowInfo) (Rule, bool) {
	for _, r := range rules {
		if r.matches(w) {
			return r, true
		}
	}
	return Rule{Action: ActionLeave}, false
}

// ruleCache keeps the rules while their files and folder stay unchanged.
type ruleCache struct {
	file, dir string
	stamp     string
	rules     []Rule
	loaded    bool
}

// current answers the policy now, rereading it when a file changed.
func (c *ruleCache) current() ([]Rule, []error) {
	st := ruleStamp(c.file, c.dir)
	if c.loaded && st == c.stamp {
		return c.rules, nil
	}
	c.stamp = st
	rules, errs := LoadRules(c.file, c.dir)
	c.rules, c.loaded = rules, true
	return rules, errs
}

// ruleStamp says what the policy is made of now: the folder, its files and
// the setting file, with their times and sizes.
func ruleStamp(file, dir string) string {
	var b strings.Builder
	add := func(path string) {
		if st, err := os.Stat(path); err == nil {
			fmt.Fprintf(&b, "%s:%d:%d;", path, st.ModTime().UnixNano(), st.Size())
		} else {
			b.WriteString(path + ":;")
		}
	}
	add(file)
	add(dir)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			add(filepath.Join(dir, e.Name()))
		}
	}
	return b.String()
}

// WatchWindows watches the desktop and acts on each window that appears:
// it reads the policy, matches a window's class, title and program, takes
// the action, and reports the event. It runs until ctx ends.
func (d *Desktop) WatchWindows(ctx context.Context, report Reporter) error {
	cache := &ruleCache{file: RulesFile, dir: RulesDir}
	seen := map[string]bool{}
	return d.Stream(ctx, []string{"xprop", "-root", "-spy", "_NET_CLIENT_LIST"}, func(line string) {
		ids := ParseClientList(line)
		if ids == nil {
			return
		}
		next := make(map[string]bool, len(ids))
		for _, id := range ids {
			next[id] = true
			if seen[id] {
				continue
			}
			if ev, ok := d.windowEvent(ctx, id, cache); ok && report != nil {
				if err := report(ctx, ev); err != nil {
					fmt.Fprintf(os.Stderr, "box desktop watch-windows: report %s: %v\n", ev.Window, err)
				}
			}
		}
		seen = next
	})
}

// windowEvent reads one window's attributes, acts on it and says what it
// did. A window that is gone by the time it is read is skipped.
func (d *Desktop) windowEvent(ctx context.Context, id string, cache *ruleCache) (WindowEvent, bool) {
	out, err := d.run(ctx, "xprop", "-id", id, "-notype", "WM_CLASS", "_NET_WM_NAME", "WM_NAME", "_NET_WM_PID")
	if err != nil {
		return WindowEvent{}, false
	}
	w := ParseProps(string(out))
	w.ID = id
	if w.PID != 0 {
		w.Program = programOf(w.PID)
	}
	rules, errs := cache.current()
	for _, err := range errs {
		fmt.Fprintf(os.Stderr, "box desktop watch-windows: %v\n", err)
	}
	r, _ := Match(rules, w)
	action, err := d.act(ctx, w, r)
	if err != nil {
		fmt.Fprintf(os.Stderr, "box desktop watch-windows: %s %s: %v\n", w.ID, r.Action, err)
		action = ActionLeave
	}
	return WindowEvent{Window: id, Class: w.Class, Title: w.Title, Program: w.Program, PID: w.PID,
		Rule: r.Name, Action: action, At: d.Now()}, true
}

// act takes a rule's action on a window. Accept and dismiss send input, so
// they hold the desktop lock and refuse while a person has paused it.
func (d *Desktop) act(ctx context.Context, w WindowInfo, r Rule) (string, error) {
	switch r.Action {
	case ActionLeave:
		return ActionLeave, nil
	case ActionClose:
		return ActionClose, d.closeWindow(ctx, w.ID)
	case ActionDismiss, ActionAccept:
		folder, release, err := d.Lock()
		if err != nil {
			return ActionLeave, err
		}
		defer release()
		if _, err := os.Stat(filepath.Join(folder, paused)); err == nil {
			return ActionLeave, errPaused
		}
		if r.Action == ActionDismiss {
			return ActionDismiss, d.dismiss(ctx, w.ID)
		}
		return ActionAccept, d.accept(ctx, w.ID, r.Keys)
	}
	return ActionLeave, fmt.Errorf("unknown action %q", r.Action)
}

func (d *Desktop) dismiss(ctx context.Context, id string) error {
	if _, err := d.run(ctx, "xdotool", "key", "--window", id, "Escape"); err != nil {
		return err
	}
	d.Sleep(time.Second)
	if _, err := d.run(ctx, "xprop", "-id", id, "-notype", "_NET_WM_PID"); err == nil {
		_, err = d.run(ctx, "wmctrl", "-ic", id)
		return err
	}
	return nil
}

func (d *Desktop) closeWindow(ctx context.Context, id string) error {
	_, err := d.run(ctx, "wmctrl", "-ic", id)
	return err
}

func (d *Desktop) accept(ctx context.Context, id, keys string) error {
	if keys == "" {
		keys = "Return"
	}
	_, err := d.run(ctx, "xdotool", "windowactivate", "--sync", id, "key", "--clearmodifiers", keys)
	return err
}

// programOf is the program that owns a window, as the kernel names it.
func programOf(pid uint32) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// execStream runs a program until it ends, calling line for each line of
// its output.
func execStream(ctx context.Context, argv []string, line func(string)) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", argv[0], err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line(sc.Text())
	}
	err = sc.Err()
	if werr := cmd.Wait(); err == nil {
		err = werr
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("command %s: %v: %s", shown(argv), err, strings.TrimSpace(errOut.String()))
	}
	return nil
}
