package facet

import (
	"context"
	"fmt"
	"slices"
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
	return a.Trusted() || (a.Plugin == "" && slices.Contains(a.Groups, rk.AdminGroup))
}

// Caller is who a call acts for, and whether they administer.
type Caller struct {
	rk.Actor
	Admin bool
}

// Who is the caller of a call on a facet that checks names and levels
// itself. A plugin's host half serving no one is its own namespace; the
// others are named by a principal of the hub: user:<sub> or node:<id>.
func (d Deps) Who(ctx context.Context, call *session.ServerCall) (Caller, error) {
	a := d.Caller(ctx, call)
	if a.Trusted() {
		return Caller{Actor: a, Admin: true}, nil
	}
	if a.ForPlugin() && a.Principal == "" {
		return Caller{Actor: a}, nil
	}
	if !strings.HasPrefix(a.Principal, "user:") && !strings.HasPrefix(a.Principal, "node:") {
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
	return "user." + strings.TrimPrefix(c.Principal, "user:")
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

// pluginNeeds is the permission of plugin.json a plugin's host half needs
// to call a facet. A facet that is not here is refused to plugins, except
// those of pluginFree.
var pluginNeeds = map[string]string{
	"rookery.jobs":    "jobs",
	"rookery.secrets": "secrets:read",
	"rookery.hosts":   "hosts:view",
}

// pluginFree are the facets every plugin may call: what they hold is the
// plugin's own (its audit entries).
var pluginFree = map[string]bool{"rookery.audit": true}

// PluginMay checks that a plugin's manifest asks for the permission a
// method (Service.method) of rookery.jobs, .access, .audit, .secrets or
// .hosts needs. Plugins call no other facet through this check.
func PluginMay(a rk.Actor, facet, method string) error {
	need, ok := pluginNeeds[facet]
	if !ok {
		if pluginFree[facet] {
			return nil
		}
		return session.Errorf(status.PermissionDenied, "a plugin does not call %s", facet)
	}
	if slices.Contains(a.Permissions, need) {
		return nil
	}
	return session.Errorf(status.PermissionDenied, "plugin %s calls %s %s, which needs the permission %s in its plugin.json", a.Plugin, facet, method, need)
}

// AccessLevel is a caller's level on a resource: the highest of what the
// grants give the principal, each group the hub forwarded and *.
func (d Deps) AccessLevel(ctx context.Context, a rk.Actor, resource string) (rk.Level, error) {
	who := make([]string, 0, len(a.Groups)+2)
	if a.Principal != "" {
		who = append(who, a.Principal)
	}
	who = append(who, a.Groups...)
	who = append(who, "*")
	l := rk.LevelNone
	for _, p := range who {
		g, err := d.State.Access().Level(ctx, p, resource)
		if err != nil {
			return rk.LevelNone, fmt.Errorf("level of %s on %s: %w", p, resource, err)
		}
		l = max(l, g)
	}
	return l, nil
}
