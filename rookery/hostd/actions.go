package hostd

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

// Action is an action of the host, as actions.json declares it (the
// profile's apply writes that file); a few are built in.
type Action struct {
	Name  string `json:"name"`
	Label string `json:"label,omitempty"`
	Help  string `json:"help,omitempty"`
	Group string `json:"group,omitempty"`
	// User is the account it runs as: agent (the default), operator or
	// root.
	User     string `json:"user,omitempty"`
	Terminal bool   `json:"terminal,omitempty"`
	// Agent lets the agent run it: its level is use, else manage.
	Agent bool `json:"agent,omitempty"`
	// Changes says it changes something.
	Changes bool `json:"changes,omitempty"`
	// Extends names actions whose session this one joins as a step.
	Extends   []string         `json:"extends,omitempty"`
	Confirm   string           `json:"confirm,omitempty"`
	Arguments []ActionArgument `json:"arguments,omitempty"`
	// Run is a shell script.
	Run string `json:"run"`
}

// ActionArgument is one argument of an action, passed to it as the
// variable ROOKERY_ARG_<NAME>.
type ActionArgument struct {
	Name     string   `json:"name"`
	Label    string   `json:"label,omitempty"`
	Help     string   `json:"help,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	Required bool     `json:"required,omitempty"`
	Default  string   `json:"default,omitempty"`
	Values   []string `json:"values,omitempty"`
	// Choices is a shell command whose lines are the values to offer.
	Choices string `json:"choices,omitempty"`
	Secret  bool   `json:"secret,omitempty"`
}

// Built-in actions, which actions.json may replace by name.
var builtinActions = []Action{
	{Name: "status", Label: "Status", Help: "What the host is and how it is doing.", Group: "Host", Agent: true, Run: `echo "Host        $(hostname)"
echo "Type        ${ROOKERY_HOST_TYPE:-managed}"
echo "Uptime      $(uptime -p 2>/dev/null || cut -d' ' -f1 /proc/uptime)"
echo "Load        $(cut -d' ' -f1-3 /proc/loadavg)"
df -hP / | awk 'NR==2 {print "Disk        " $3 " of " $2 " used (" $5 ")"}'
free -h 2>/dev/null | awk '/^Mem:/ {print "Memory      " $3 " of " $2 " used"}'
true`},
	{Name: "update", Label: "Update the system", Help: "Updates the system's packages.", Group: "Host", User: "root", Changes: true, Terminal: true,
		Run: `export DEBIAN_FRONTEND=noninteractive
apt-get update -q && apt-get -y -q -o Dpkg::Options::=--force-confold upgrade`},
	{Name: "reboot", Label: "Reboot", Help: "Restarts the host in two seconds.", Group: "Power", User: "root", Changes: true,
		Confirm: "Reboot the host? Its sessions end.", Run: `systemd-run --quiet --on-active=2 systemctl reboot && echo "Rebooting in two seconds."`},
}

func (d *Daemon) actions() ([]Action, error) {
	var file []Action
	if err := readJSON(d.layout.Actions, &file); err != nil {
		return nil, err
	}
	out := []Action{}
	seen := map[string]bool{}
	for _, a := range file {
		seen[a.Name] = true
	}
	for _, a := range builtinActions {
		if !seen[a.Name] {
			out = append(out, a)
		}
	}
	return append(out, file...), nil
}

func (d *Daemon) action(name string) (*Action, []Action, error) {
	all, err := d.actions()
	if err != nil {
		return nil, nil, err
	}
	for i := range all {
		if all[i].Name == name {
			return &all[i], all, nil
		}
	}
	return nil, nil, fmt.Errorf("%w: the host has no action %s", errNotFound, name)
}

func (a *Action) level() string {
	if a.Agent {
		return "use"
	}
	return "manage"
}

var argKinds = map[string]bool{"text": true, "longText": true, "secret": true, "number": true, "boolean": true, "choice": true,
	"size": true, "path": true, "list": true}

func (d *Daemon) actionInfo(a Action) value.Struct {
	args := []any{}
	for _, g := range a.Arguments {
		kind := g.Kind
		if g.Secret {
			kind = "secret"
		} else if !argKinds[kind] {
			kind = "text"
			if len(g.Values) > 0 || g.Choices != "" {
				kind = "choice"
			}
		}
		label := g.Label
		if label == "" {
			label = g.Name
		}
		f := map[string]any{"name": g.Name, "label": label, "kind": d.t.Enum("ArgumentKind." + kind), "required": g.Required}
		if g.Help != "" {
			f["description"] = g.Help
		}
		if g.Default != "" {
			f["default"] = textValue(d.t, g.Default)
		}
		if len(g.Values) > 0 {
			cs := []any{}
			for _, v := range g.Values {
				cs = append(cs, textValue(d.t, v))
			}
			f["choices"] = cs
		}
		args = append(args, d.t.MustStruct("Argument", f))
	}
	label := a.Label
	if label == "" {
		label = a.Name
	}
	f := map[string]any{"name": a.Name, "label": label, "arguments": args, "level": d.t.Enum("Level." + a.level()), "changes": a.Changes}
	if a.Help != "" {
		f["description"] = a.Help
	}
	if a.Confirm != "" {
		f["confirm"] = a.Confirm
	}
	return d.t.MustStruct("ActionInfo", f)
}

// textValue is a Value holding text.
func textValue(t *sval.Types, s string) value.Union { return t.MustUnion("Value", "text", s) }

// valueText reads a Value as text for a variable.
func valueText(t *sval.Types, v any) string {
	name, x := t.Variant("Value", v)
	switch name {
	case "null", "":
		if x == nil {
			return ""
		}
	case "bool":
		if b, _ := x.(bool); b {
			return "true"
		}
		return "false"
	case "list":
		l, _ := x.([]any)
		var out []string
		for _, e := range l {
			out = append(out, valueText(t, e))
		}
		return strings.Join(out, "\n")
	case "bytes":
		b, _ := x.([]byte)
		return string(b)
	}
	return fmt.Sprint(x)
}

func (d *Daemon) listActions(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	all, err := d.actions()
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, a := range all {
		if c.Local && !c.Manage && !a.Agent {
			continue
		}
		if len(a.Extends) > 0 && a.Run != "" && a.Label == "" {
			continue // a step of another action
		}
		out = append(out, d.actionInfo(a))
	}
	return out, nil
}

var argName = regexp.MustCompile(`[^A-Za-z0-9]`)

func (d *Daemon) runAction(privileged bool) handler {
	return func(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
		f, err := d.input(call, "RunAction")
		if err != nil {
			return nil, err
		}
		a, all, err := d.action(sval.String(f, "name"))
		if err != nil {
			return nil, err
		}
		if !privileged && !a.Agent {
			return nil, fmt.Errorf("%w: %s needs manage on the host; run it with Actions.runPrivileged", errDenied, a.Name)
		}
		env := map[string]string{"ROOKERY_ACTION": a.Name, "ROOKERY_HOST_TYPE": d.id.Type, "ROOKERY_CALLER": c.Principal}
		given := map[string]string{}
		if m, ok := f["arguments"]; ok {
			for k, v := range valueMap(m) {
				given[k] = valueText(d.t, v)
			}
		}
		known := map[string]bool{}
		for _, g := range a.Arguments {
			known[g.Name] = true
			v, ok := given[g.Name]
			if !ok {
				v = g.Default
			}
			if g.Required && v == "" {
				return nil, d.t.Invalid([]string{"arguments", g.Name}, fmt.Sprintf("%s needs %s", a.Name, g.Name))
			}
			env["ROOKERY_ARG_"+strings.ToUpper(argName.ReplaceAllString(g.Name, "_"))] = v
		}
		for k := range given {
			if !known[k] {
				return nil, d.t.Invalid([]string{"arguments", k}, fmt.Sprintf("%s takes no argument %s", a.Name, k))
			}
		}
		var steps []step
		for _, x := range append([]Action{*a}, extending(all, a.Name)...) {
			acc, err := d.resolve(x.User)
			if err != nil {
				return nil, err
			}
			steps = append(steps, step{name: x.Name, account: acc, role: roleOf(x.User), argv: []string{shell(), "-c", x.Run}, env: env})
		}
		kind := "process"
		if a.Terminal {
			kind = "terminal"
		}
		sp := spec{kind: kind, title: a.Label, command: []string{a.Name}, owner: c.Principal, action: a.Name, rows: defaultRows, cols: defaultCols,
			closeIn: true, steps: steps}
		if sp.title == "" {
			sp.title = a.Name
		}
		if tf, ok := f["terminal"]; ok && tf != nil {
			sz, _ := d.t.Fields("TermSize", tf)
			sp.rows, sp.cols = clampSize(sval.Uint(sz, "rows"), defaultRows), clampSize(sval.Uint(sz, "cols"), defaultCols)
		}
		s, err := d.sessions.start(sp)
		if err != nil {
			return nil, err
		}
		return d.sessionValue(s), nil
	}
}

func extending(all []Action, name string) []Action {
	var out []Action
	for _, a := range all {
		for _, e := range a.Extends {
			if e == name {
				out = append(out, a)
			}
		}
	}
	return out
}

func shell() string {
	if fileExists("/bin/bash") {
		return "/bin/bash"
	}
	return "/bin/sh"
}

// valueMap reads a ValueMap as the value package decodes it.
func valueMap(v any) map[string]any {
	out := map[string]any{}
	switch m := v.(type) {
	case map[string]any:
		return m
	case cbor.Map:
		for _, p := range m {
			if k, ok := p.Key.(string); ok {
				out[k] = p.Value
			}
		}
	}
	return out
}

func (d *Daemon) actionChoices(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "ChoicesRequest")
	if err != nil {
		return nil, err
	}
	a, _, err := d.action(sval.String(f, "action"))
	if err != nil {
		return nil, err
	}
	name := sval.String(f, "argument")
	for _, g := range a.Arguments {
		if g.Name != name {
			continue
		}
		out := []any{}
		for _, v := range g.Values {
			out = append(out, textValue(d.t, v))
		}
		if g.Choices == "" {
			return out, nil
		}
		acc, err := d.resolve(a.User)
		if err != nil {
			return nil, err
		}
		env := map[string]string{}
		for k, v := range valueMap(f["arguments"]) {
			env["ROOKERY_ARG_"+strings.ToUpper(argName.ReplaceAllString(k, "_"))] = valueText(d.t, v)
		}
		r, err := d.runToEnd(ctx, acc, roleOf(a.User), []string{shell(), "-c", g.Choices}, "", env, nil, 15*time.Second)
		if err != nil {
			return nil, err
		}
		if r.code != 0 {
			return nil, fmt.Errorf("%w: the choices of %s failed: %s", errPrecondition, name, strings.TrimSpace(string(r.stderr)))
		}
		for _, l := range strings.Split(string(r.stdout), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				out = append(out, textValue(d.t, l))
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("%w: %s has no argument %s", errNotFound, a.Name, name)
}
