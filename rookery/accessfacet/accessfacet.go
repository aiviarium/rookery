// Package accessfacet is the facet rookery.access (interface
// rookery.access@1): who may do what on resources such as host://<hex>.
// Granting and revoking need manage on the resource, and change what the
// hub lets people reach.
package accessfacet

import (
	"context"
	"errors"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

type accessFacet struct{ facet.Base }

// Name is the facet's name.
const Name = "rookery.access"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &accessFacet{facet.NewBase(d, interfaces.Access, Name)}
	return f.Bind(map[string]facet.Handler{
		"Access.grant":   f.grant,
		"Access.revoke":  f.revoke,
		"Access.grants":  f.grants,
		"Access.level":   f.level_,
		"Access.filter":  f.filter,
		"Access.levelOf": f.levelOf,
	})
}

func (f *accessFacet) grantOut(g rk.ResourceGrant) value.Struct {
	return f.Struct("Grant", map[string]any{"principal": g.Principal, "resource": g.Resource,
		"level": f.LevelOut(g.Level), "createdAt": g.CreatedAt, "createdBy": g.CreatedBy})
}

func (f *accessFacet) grant(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "GrantRequest")
	if err != nil {
		return nil, err
	}
	g := rk.ResourceGrant{Resource: sval.String(in, "resource"), Principal: sval.String(in, "principal"), CreatedBy: c.Principal}
	if g.Level, err = f.LevelIn(in["level"]); err != nil {
		return nil, err
	}
	if err := f.Need(ctx, c, g.Resource, rk.LevelManage); err != nil {
		return nil, err
	}
	out, err := f.D.State.Access().Grant(ctx, g)
	f.Audit(ctx, c, "rookery.access.grant", g.Resource, rk.Values{"principal": g.Principal, "level": g.Level.String()}, err)
	if err != nil {
		return nil, err
	}
	return f.grantOut(out), nil
}

func (f *accessFacet) revoke(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "RevokeRequest")
	if err != nil {
		return nil, err
	}
	resource, principal := sval.String(in, "resource"), sval.String(in, "principal")
	if err := f.Need(ctx, c, resource, rk.LevelManage); err != nil {
		return nil, err
	}
	err = f.D.State.Access().Revoke(ctx, resource, principal)
	f.Audit(ctx, c, "rookery.access.revoke", resource, rk.Values{"principal": principal}, err)
	if errors.Is(err, rk.ErrNotFound) {
		return nil, f.T.NotFound("grant", principal+" on "+resource)
	}
	return nil, err
}

func (f *accessFacet) uri(call *session.ServerCall) (string, error) {
	in, err := call.Input()
	if err != nil {
		return "", err
	}
	s, _ := in.(string)
	if s == "" {
		return "", facet.Invalid("a resource is a URI")
	}
	return s, nil
}

func (f *accessFacet) grants(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	resource, err := f.uri(call)
	if err != nil {
		return nil, err
	}
	if err := f.Need(ctx, c, resource, rk.LevelManage); err != nil {
		return nil, err
	}
	gs, err := f.D.State.Access().Grants(ctx, resource)
	if err != nil {
		return nil, err
	}
	list := func(l []rk.ResourceGrant) []any {
		out := make([]any, len(l))
		for i, g := range l {
			out[i] = f.grantOut(g)
		}
		return out
	}
	return f.Struct("GrantList", map[string]any{"resource": resource, "owner": facet.Opt(gs.Owner),
		"grants": list(gs.Grants), "inherited": list(gs.Inherited)}), nil
}

func (f *accessFacet) held(resource string, l rk.Level) value.Struct {
	return f.Struct("Held", map[string]any{"resource": resource, "level": f.LevelOut(l)})
}

func (f *accessFacet) level_(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	resource, err := f.uri(call)
	if err != nil {
		return nil, err
	}
	l, err := f.Level(ctx, c, resource)
	if err != nil {
		return nil, err
	}
	return f.held(resource, l), nil
}

func (f *accessFacet) filter(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "FilterRequest")
	if err != nil {
		return nil, err
	}
	l, err := f.LevelIn(in["level"])
	if err != nil {
		return nil, err
	}
	rs := facet.Strings(sval.List(in, "resources"))
	if len(rs) > 1000 {
		return nil, facet.Invalid("filter at most 1000 resources, not %d", len(rs))
	}
	if c.Admin {
		return facet.ToAny(rs), nil
	}
	// What the principal, its groups and * hold, as everywhere else.
	out := []string{}
	for _, r := range rs {
		have, err := f.Level(ctx, c, r)
		if err != nil {
			return nil, err
		}
		if have >= l {
			out = append(out, r)
		}
	}
	return facet.ToAny(out), nil
}

func (f *accessFacet) levelOf(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "LevelOfRequest")
	if err != nil {
		return nil, err
	}
	resource, principal := sval.String(in, "resource"), sval.String(in, "principal")
	if err := f.Need(ctx, c, resource, rk.LevelManage); err != nil {
		return nil, err
	}
	l, err := f.D.State.Access().Level(ctx, principal, nil, resource)
	if err != nil {
		return nil, err
	}
	return f.held(resource, l), nil
}
