package facet

import (
	"context"
	"fmt"
	"strings"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/rk"
)

// IsAdmin reports whether an actor administers Rookery's jobs, access,
// audit and secrets: the local socket and Rookery itself, and people the
// hub forwards in group:admin. A plugin's call never is, even for an
// administrator.
func IsAdmin(a rk.Actor) bool {
	return a.Trusted() || (a.Plugin == "" && rk.InAdminGroup(a.Principal, a.Groups))
}

// Caller is who a call acts for, and whether they administer.
type Caller struct {
	rk.Actor
	Admin bool
}

// Who is the caller of a call on a facet that checks names and levels
// itself. A plugin's host half serving no one is its own namespace; the
// others are named by a principal of the hub: user:<sub>, node:<id>, or
// key:<fingerprint> for a program acting for itself.
func (d Deps) Who(ctx context.Context, call *session.ServerCall) (Caller, error) {
	a := d.Caller(ctx, call)
	if a.Trusted() {
		return Caller{Actor: a, Admin: true}, nil
	}
	if a.ForPlugin() && a.Principal == "" {
		return Caller{Actor: a}, nil
	}
	if !strings.HasPrefix(a.Principal, "user:") && !strings.HasPrefix(a.Principal, "node:") && !strings.HasPrefix(a.Principal, "key:") {
		return Caller{}, session.Errorf(status.Unauthenticated, "the call names no principal")
	}
	return Caller{Actor: a, Admin: IsAdmin(a)}, nil
}

// Namespace is the prefix of the caller's own names, "" for one who may
// use any: an administrator.
func (c Caller) Namespace() string {
	if c.Admin {
		return ""
	}
	if c.Plugin != "" {
		return c.Plugin
	}
	if id, ok := strings.CutPrefix(c.Principal, "node:"); ok {
		return id
	}
	if fp, ok := strings.CutPrefix(c.Principal, "key:"); ok {
		return "key." + fp
	}
	return rk.UserNamespace(c.Principal)
}

// Own checks that a name is the caller's: in the caller's namespace and a
// dot, or any for an administrator.
func (c Caller) Own(what, name string) error {
	if name == "" {
		return session.Errorf(status.InvalidArgument, "the %s has no name", what)
	}
	ns := c.Namespace()
	if ns == "" || strings.HasPrefix(name, ns+".") {
		return nil
	}
	return session.Errorf(status.PermissionDenied, "%s %q is not in %s's namespace, %s.*", what, name, c.Principal, ns)
}

// OwnsNamespace reports whether the caller is a namespace's owner or an
// administrator.
func (c Caller) OwnsNamespace(ns string) bool {
	n := c.Namespace()
	return n == "" || n == ns
}

// PluginNamespace refuses a plugin's host half another plugin's namespace.
func (c Caller) PluginNamespace(ns string) error {
	if c.Plugin != "" && ns != c.Plugin {
		return session.Errorf(status.PermissionDenied, "the plugin %s reaches its own namespace, not %s", c.Plugin, ns)
	}
	return nil
}

// By is who a change is recorded as made by.
func (c Caller) By() string {
	if c.Plugin != "" && c.Principal == "" {
		return "plugin:" + c.Plugin
	}
	return c.Principal
}

// pluginFree are the facets every plugin may call: what they hold is the
// plugin's own (its audit entries).
var pluginFree = map[string]bool{"rookery.audit": true}

// PluginMay refuses a plugin every facet but those of pluginFree: no plugin
// code runs on the server, and a plugin's one permission, machines:apply,
// is for its features on hosts.
func PluginMay(a rk.Actor, facet, method string) error {
	if pluginFree[facet] {
		return nil
	}
	return session.Errorf(status.PermissionDenied, "a plugin does not call %s", facet)
}

// AccessLevel is a caller's level on a resource: that of its principal set,
// the principal, the groups the hub forwarded and the groups that hold
// either, and what grants to * gives any caller, a key or a plugin too.
func (d Deps) AccessLevel(ctx context.Context, a rk.Actor, resource string) (rk.Level, error) {
	l := rk.LevelNone
	if a.Principal != "" {
		var err error
		if l, err = d.State.Access().Level(ctx, a.Principal, a.Groups, resource); err != nil {
			return rk.LevelNone, fmt.Errorf("level of %s on %s: %w", a.Principal, resource, err)
		}
	}
	all, err := d.State.Access().Level(ctx, "*", nil, resource)
	if err != nil {
		return rk.LevelNone, fmt.Errorf("level of * on %s: %w", resource, err)
	}
	return max(l, all), nil
}
