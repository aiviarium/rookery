//go:build linux

package hostd

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"
	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/term/tui"
)

// The Terminals methods on trees.

const (
	waitForDefault = 30 * time.Second
	selectDefault  = tui.DefaultSelect
	// actMax bounds an action, whose own waits bound it too.
	actMax = 10 * time.Minute
)

// treeFor finds a terminal the caller may use and its tree.
func (d *Daemon) treeFor(ctx context.Context, f map[string]any, c *caller) (*lterm, *tree, error) {
	l, err := d.lasting(ctx, f["session"], c)
	if err != nil {
		return nil, nil, err
	}
	t, err := d.terms.tree(ctx, l, sval.String(f, "profile"))
	if err != nil {
		return nil, nil, err
	}
	return l, t, nil
}

func (d *Daemon) nodeValue(n *tui.Node, parent string) value.Struct {
	states := []any{}
	for _, s := range []struct {
		on   bool
		name string
	}{{n.State.Focused, "focused"}, {n.State.Selected, "selected"}, {n.State.Disabled, "disabled"}, {n.State.Busy, "busy"}, {n.State.Checked, "checked"}} {
		if s.on {
			states = append(states, s.name)
		}
	}
	f := map[string]any{"id": n.ID, "role": string(n.Role), "text": n.Text, "states": states, "tags": strs(n.Tags), "source": n.Source,
		"columns": strs(n.Columns), "bounds": d.t.MustStruct("TermRect", map[string]any{"row": uint64(n.Bounds.Row), "col": uint64(n.Bounds.Col),
			"rows": uint64(n.Bounds.Rows), "cols": uint64(n.Bounds.Cols)})}
	for k, v := range map[string]string{"parent": parent, "label": n.Label, "key": n.Key, "shortcut": n.Shortcut} {
		if v != "" {
			f[k] = v
		}
	}
	if n.Value != nil {
		f["value"] = *n.Value
	}
	return d.t.MustStruct("TerminalNode", f)
}

// nodesValue is a tree's nodes in document order, each with its parent.
func (d *Daemon) nodesValue(root *tui.Node) []any {
	out := []any{}
	var walk func(n *tui.Node, parent string)
	walk = func(n *tui.Node, parent string) {
		out = append(out, d.nodeValue(n, parent))
		for _, c := range n.Children {
			walk(c, n.ID)
		}
	}
	walk(root, "")
	return out
}

func (d *Daemon) treeValue(s tui.Snapshot) value.Struct {
	f := map[string]any{"states": strs(s.States), "unrecognised": s.Unrecognised, "nodes": []any{}, "alt": false,
		"size": d.termSize(0, 0), "offset": s.Offset}
	for k, v := range map[string]string{"profile": s.Profile, "version": s.Version, "state": s.State} {
		if v != "" {
			f[k] = v
		}
	}
	if t := s.Tree; t != nil {
		f["nodes"], f["alt"], f["size"] = d.nodesValue(t.Root), t.Alt, d.termSize(t.Rows, t.Cols)
		if t.Title != "" {
			f["title"] = t.Title
		}
		if t.Cursor != nil {
			f["cursorRow"], f["cursorCol"] = uint64(t.Cursor[0]), uint64(t.Cursor[1])
		}
	}
	return d.t.MustStruct("TerminalTree", f)
}

func (d *Daemon) terminalTree(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalTreeRequest")
	if err != nil {
		return nil, err
	}
	_, t, err := d.treeFor(ctx, f, c)
	if err != nil {
		return nil, err
	}
	return d.treeValue(t.auto.Snapshot()), nil
}

func (d *Daemon) terminalLocate(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalLocate")
	if err != nil {
		return nil, err
	}
	var q tui.TextQuery
	q.Exact, q.Contains = sval.String(f, "exact"), sval.String(f, "contains")
	if re := sval.String(f, "regex"); re != "" {
		if q.Regex, err = regexp.Compile(re); err != nil {
			return nil, fmt.Errorf("%w: the regular expression: %v", errInvalid, err)
		}
	}
	_, t, err := d.treeFor(ctx, f, c)
	if err != nil {
		return nil, err
	}
	nodes, matches := []any{}, []any{}
	nq := tui.Query{Tag: sval.String(f, "tag"), Role: tui.Role(sval.String(f, "role")), ID: sval.String(f, "id"), Text: sval.String(f, "text")}
	if nq != (tui.Query{}) {
		if tr := t.auto.Snapshot().Tree; tr != nil {
			parents := map[*tui.Node]string{}
			for _, n := range tr.Nodes() {
				for _, ch := range n.Children {
					parents[ch] = n.ID
				}
			}
			for _, n := range tui.Find(tr, nq) {
				nodes = append(nodes, d.nodeValue(n, parents[n]))
			}
		}
	}
	if q.Exact != "" || q.Contains != "" || q.Regex != nil {
		for _, m := range t.auto.Locate(q) {
			matches = append(matches, d.t.MustStruct("TerminalTextMatch", map[string]any{"row": uint64(m.Row), "col": uint64(m.Col),
				"width": uint64(m.Width), "text": m.Text}))
		}
	}
	return d.t.MustStruct("TerminalLocated", map[string]any{"nodes": nodes, "matches": matches}), nil
}

// condition reads a wait's fields as one condition of the profile's
// language.
func condition(f map[string]any) (*tui.Cond, error) {
	c := &tui.Cond{}
	if src := sval.String(f, "condition"); src != "" {
		if err := decodeCond(src, c); err != nil {
			return nil, err
		}
	}
	var all []tui.Cond
	if s := sval.String(f, "state"); s != "" {
		all = append(all, tui.Cond{State: tui.Strings{s}})
	}
	if s := sval.String(f, "tag"); s != "" {
		all = append(all, tui.Cond{Exists: tui.Strings{s}})
	}
	for k, matches := range map[string]bool{"text": true, "gone": false} {
		s := sval.String(f, k)
		if s == "" {
			continue
		}
		re := &tui.Re{Regexp: regexp.MustCompile(regexp.QuoteMeta(s))}
		if matches {
			all = append(all, tui.Cond{AnyTextMatches: re})
		} else {
			all = append(all, tui.Cond{NoTextMatches: re})
		}
	}
	c.All = append(c.All, all...)
	if ms := sval.Uint(f, "holdMs"); ms > 0 {
		h := tui.Dur(time.Duration(ms) * time.Millisecond)
		c.Hold = &h
	}
	return c, nil
}

func decodeCond(src string, c *tui.Cond) error {
	d := yaml.NewDecoder(strings.NewReader(src))
	d.KnownFields(true)
	if err := d.Decode(c); err != nil {
		return fmt.Errorf("%w: the condition: %v", errInvalid, err)
	}
	return nil
}

func (d *Daemon) terminalWaitFor(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalWaitFor")
	if err != nil {
		return nil, err
	}
	cond, err := condition(f)
	if err != nil {
		return nil, err
	}
	l, t, err := d.treeFor(ctx, f, c)
	if err != nil {
		return nil, err
	}
	timeout := waitForDefault
	if ms := sval.Uint(f, "timeoutMs"); ms > 0 {
		timeout = min(time.Duration(ms)*time.Millisecond, waitMax)
	}
	deadline := time.Now().Add(timeout)
	out := func(met bool, why string) (any, error) {
		s := t.auto.Snapshot()
		v := map[string]any{"met": met, "states": strs(s.States), "offset": s.Offset}
		if why != "" {
			v["why"] = why
		}
		if s.State != "" {
			v["state"] = s.State
		}
		return d.t.MustStruct("TerminalCondition", v), nil
	}
	if settled, _ := f["settled"].(bool); settled {
		for {
			st, _, changed := d.terms.state(l)
			if st == "idle" {
				break
			}
			if !d.sleepUntil(ctx, changed, deadline, time.Second) {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return out(false, "the program still writes")
			}
		}
	}
	if _, err := t.auto.Wait(ctx, cond, time.Until(deadline)); err != nil {
		var te *tui.Error
		if errors.As(err, &te) {
			return out(false, te.Message)
		}
		return nil, err
	}
	return out(true, "")
}

// actErr gives a failed action rookeryd's error, with the tree it failed
// on.
func actErr(err error) error {
	var te *tui.Error
	if !errors.As(err, &te) {
		return err
	}
	msg := te.Error()
	if te.Tree != "" {
		msg += "\n" + te.Tree
	}
	switch te.Kind {
	case tui.ErrAction:
		return fmt.Errorf("%w: %s", errInvalid, msg)
	case tui.ErrClosed:
		return fmt.Errorf("%w: %s", errNotFound, msg)
	case tui.ErrInput:
		return fmt.Errorf("%w: %s", errUnavailable, msg)
	}
	return fmt.Errorf("%w: %s", errPrecondition, msg)
}

func (d *Daemon) terminalAct(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalAct")
	if err != nil {
		return nil, err
	}
	l, t, err := d.treeFor(ctx, f, c)
	if err != nil {
		return nil, err
	}
	if !l.live() {
		return nil, fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	ctx, cancel := context.WithTimeout(ctx, actMax)
	defer cancel()
	rep, err := t.auto.Act(ctx, sval.String(f, "action"), sval.StringMap(f["vars"]))
	if err != nil {
		return nil, actErr(err)
	}
	v := map[string]any{"action": rep.Action, "steps": uint64(rep.Steps), "tookMs": uint64(rep.Took.Milliseconds())}
	if rep.StateBefore != "" {
		v["stateBefore"] = rep.StateBefore
	}
	if rep.StateAfter != "" {
		v["stateAfter"] = rep.StateAfter
	}
	return d.t.MustStruct("TerminalActed", v), nil
}

func (d *Daemon) terminalSelect(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "TerminalSelect")
	if err != nil {
		return nil, err
	}
	sel := &tui.SelectStep{Label: sval.String(f, "label"), Option: sval.String(f, "option")}
	sel.Confirm, _ = f["confirm"].(bool)
	if i, ok := f["index"].(int64); ok {
		x := tui.Index(i)
		sel.Index = &x
	}
	if sel.Index == nil && sel.Label == "" && sel.Option == "" {
		return nil, fmt.Errorf("%w: give index, label or option", errInvalid)
	}
	if ms := sval.Uint(f, "timeoutMs"); ms > 0 {
		to := tui.Dur(min(time.Duration(ms)*time.Millisecond, waitMax))
		sel.Timeout = &to
	}
	l, t, err := d.treeFor(ctx, f, c)
	if err != nil {
		return nil, err
	}
	if !l.live() {
		return nil, fmt.Errorf("%w: the session has ended", errPrecondition)
	}
	menu := tui.MenuRef{Tag: sval.String(f, "menu")}
	if tr := t.auto.Snapshot().Tree; tr != nil && tr.ByID(menu.Tag) != nil {
		menu = tui.MenuRef{ID: menu.Tag}
	}
	if err := t.auto.Select(ctx, menu, sel); err != nil {
		return nil, actErr(err)
	}
	return d.treeValue(t.auto.Snapshot()), nil
}

func (d *Daemon) terminalProfiles(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	lib := d.terms.library()
	out := []any{}
	for _, p := range lib.Profiles {
		actions := []any{}
		for i := range p.Action {
			a := &p.Action[i]
			v := map[string]any{"name": a.Name, "variables": strs(a.Variables())}
			if a.Description != "" {
				v["description"] = a.Description
			}
			actions = append(actions, d.t.MustStruct("TerminalProfileAction", v))
		}
		v := map[string]any{"id": p.ID(), "source": p.Source, "states": strs(p.StateNames()), "actions": actions}
		for k, s := range map[string]string{"name": p.Meta.Name, "description": p.Meta.Description, "command": p.Meta.Match.Command,
			"version": p.Meta.Match.Version} {
			if s != "" {
				v[k] = s
			}
		}
		out = append(out, d.t.MustStruct("TerminalProfile", v))
	}
	for _, problem := range lib.Problems {
		file, why, _ := strings.Cut(problem, ": ")
		out = append(out, d.t.MustStruct("TerminalProfile", map[string]any{"id": file, "source": file, "states": []any{}, "actions": []any{},
			"error": why}))
	}
	return out, nil
}
