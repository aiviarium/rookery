//go:build linux

package hostd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// An actor is who a file call acts as: the agent for the methods at use,
// or the account a method ending in As names, at manage, which the hub
// checks before the call comes here.
type actor struct {
	d *Daemon
	// name is the account as the caller named it; a is nil for the
	// agent, which run resolves.
	name  string
	role  string // agent, operator, root or user
	a     *Account
	roots []root
}

func (d *Daemon) agentActor() *actor {
	return &actor{d: d, name: "agent", role: "agent", roots: d.roots()}
}

// actorOf resolves an account callers name for the file methods: root,
// agent, operator or any account of the host.
func (d *Daemon) actorOf(name string) (*actor, error) {
	r := d.record()
	role := "user"
	switch name {
	case "", "agent", r.agent():
		return d.agentActor(), nil
	case "root":
		role = "root"
	case "operator":
		role = "operator"
	default:
		if r.Operator != "" && name == r.Operator {
			role = "operator"
		}
	}
	var a *Account
	var err error
	if role == "user" {
		if d.layout.Single {
			return nil, fmt.Errorf("%w: a rookeryd in single mode acts as its own account only: name agent, operator or root", errInvalid)
		}
		if strings.ContainsAny(name, "/:\x00") {
			return nil, fmt.Errorf("%w: %q is no account name", errInvalid, name)
		}
		a, err = lookupAccount(name)
	} else {
		a, err = d.resolve(name)
	}
	if err != nil {
		return nil, err
	}
	x := &actor{d: d, name: name, role: role, a: a}
	home := ""
	if filepath.IsAbs(a.Home) {
		home = filepath.Clean(a.Home)
	}
	switch role {
	case "root":
		x.roots = d.rootsWith(root{}, true)
		if len(x.roots) == 0 && home != "" {
			// Single mode: root is rookeryd's own account, at home.
			x.roots = []root{{path: home, writable: true, label: "The home of " + a.Name}}
		}
	case "operator":
		x.roots = d.rootsWith(root{path: home, writable: true, label: "The operator's home"}, false)
	default:
		x.roots = d.rootsWith(root{path: home, writable: true, label: "The home of " + a.Name}, false)
	}
	return x, nil
}

// run runs fn as the actor's account.
func (x *actor) run(fn func() error) error {
	a := x.a
	if a == nil {
		var err error
		if a, err = x.d.resolve("agent"); err != nil {
			return err
		}
	}
	return x.d.asAccount(a, fn)
}

// who names the actor in errors.
func (x *actor) who() string {
	if x.a == nil {
		return "the agent"
	}
	return x.a.Name
}

func (x *actor) fsErr(p string, err error) error { return fsErr(x.who(), p, err) }

// logChange puts a change made as an account other than the agent in the
// journal, with who asked for it.
func (x *actor) logChange(what, path string, c *caller) {
	if x.a == nil {
		return
	}
	x.d.log.Info(what, "path", path, "as", x.a.Name, "by", c.Principal)
}

// fileInput reads a file method's input as typ, and who it acts as: the
// account it names when as, else the agent.
func (d *Daemon) fileInput(call *session.ServerCall, typ string, as bool) (map[string]any, *actor, error) {
	f, err := d.input(call, typ)
	if err != nil {
		return nil, nil, err
	}
	if !as {
		return f, d.agentActor(), nil
	}
	x, err := d.actorOf(sval.String(f, "account"))
	if err != nil {
		return nil, nil, err
	}
	return f, x, nil
}

// Passwd is where the host's accounts are listed.
var Passwd = "/etc/passwd"

// People's accounts have uids from 1000 to below 60000, as Debian and
// Ubuntu hand them out.
const firstUID, lastUID = 1000, 60000

// fileAccounts lists what the file methods may act as: root, the agent,
// the operator, then the people's accounts by name.
func (d *Daemon) fileAccounts(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	out := []any{}
	seen := map[string]bool{}
	add := func(name string) {
		x, err := d.actorOf(name)
		if err != nil {
			return
		}
		a := x.a
		if a == nil {
			if a, err = d.resolve("agent"); err != nil {
				return
			}
		}
		if seen[a.Name] && !d.layout.Single {
			return
		}
		seen[a.Name] = true
		roots := []any{}
		for _, r := range x.roots {
			roots = append(roots, d.t.MustStruct("FileRoot", map[string]any{"path": r.path, "writable": r.writable, "label": r.label}))
		}
		out = append(out, d.t.MustStruct("LocalAccount", map[string]any{"name": name, "user": a.Name, "uid": uint64(a.UID), "home": a.Home, "roots": roots}))
	}
	add("root")
	add("agent")
	if d.record().Operator != "" {
		add("operator")
	}
	if !d.layout.Single {
		for _, n := range peopleAccounts(Passwd) {
			add(n)
		}
	}
	return out, nil
}

// peopleAccounts reads the names of the people's accounts from a passwd
// file, sorted.
func peopleAccounts(file string) []string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Split(sc.Text(), ":")
		if len(p) < 7 || p[0] == "" || strings.HasPrefix(p[0], "#") {
			continue
		}
		uid, err := strconv.ParseUint(p[2], 10, 32)
		if err != nil || uid < firstUID || uid >= lastUID {
			continue
		}
		out = append(out, p[0])
	}
	sort.Strings(out)
	return out
}
