package facets

import (
	"context"
	"errors"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/api"
)

// rookery.groups serves the platform's groups: who is in a group, directly
// or through nesting, and the groups that hold a principal. Reading is for
// everyone who may call the facet; making, deleting and changing groups is
// for administrators. A group is named by its principal, group:<name>.
type groupsFacet struct{ base }

func buildGroups(d Deps) (*node.Facet, error) {
	f := &groupsFacet{newBase(d, interfaces.Groups, "rookery.groups")}
	return f.bind(interfaces.Groups, "rookery.groups", map[string]handler{
		"Groups.list":         f.list,
		"Groups.get":          f.get,
		"Groups.members":      f.members,
		"Groups.of":           f.of,
		"Groups.create":       f.create,
		"Groups.delete":       f.delete,
		"Groups.addMember":    f.addMember,
		"Groups.removeMember": f.removeMember,
	})
}

func (f *groupsFacet) groupOut(g api.Group) value.Struct {
	return f.mustStruct("Group", map[string]any{"principal": g.Principal, "name": g.Name,
		"description": opt(g.Description), "builtin": g.Builtin, "members": uint64(g.Members)})
}

func (f *groupsFacet) groupsOut(gs []api.Group) []any {
	out := make([]any, len(gs))
	for i, g := range gs {
		out[i] = f.groupOut(g)
	}
	return out
}

func (f *groupsFacet) membersOut(ms []api.Member) []any {
	out := make([]any, len(ms))
	for i, m := range ms {
		out[i] = f.mustStruct("Member", map[string]any{"principal": m.Principal, "name": opt(m.Name), "via": m.Via})
	}
	return out
}

// principalIn is a request that is one principal.
func principalIn(call *session.ServerCall) (string, error) {
	in, err := call.Input()
	if err != nil {
		return "", err
	}
	p, _ := in.(string)
	return p, nil
}

func (f *groupsFacet) notFound(what, name string, err error) error {
	if errors.Is(err, api.ErrNotFound) {
		return f.t.NotFound(what, name)
	}
	return err
}

func (f *groupsFacet) list(ctx context.Context, _ *session.ServerCall, _ caller) (any, error) {
	gs, err := f.d.Platform.Groups().List(ctx)
	if err != nil {
		return nil, err
	}
	return f.groupsOut(gs), nil
}

func (f *groupsFacet) get(ctx context.Context, call *session.ServerCall, _ caller) (any, error) {
	p, err := principalIn(call)
	if err != nil {
		return nil, err
	}
	g, ms, err := f.d.Platform.Groups().Get(ctx, p)
	if err != nil {
		return nil, f.notFound("group", p, err)
	}
	return f.mustStruct("GroupDetail", map[string]any{"group": f.groupOut(g), "members": f.membersOut(ms)}), nil
}

func (f *groupsFacet) members(ctx context.Context, call *session.ServerCall, _ caller) (any, error) {
	p, err := principalIn(call)
	if err != nil {
		return nil, err
	}
	ms, err := f.d.Platform.Groups().Members(ctx, p)
	if err != nil {
		return nil, f.notFound("group", p, err)
	}
	return f.membersOut(ms), nil
}

func (f *groupsFacet) of(ctx context.Context, call *session.ServerCall, _ caller) (any, error) {
	p, err := principalIn(call)
	if err != nil {
		return nil, err
	}
	gs, err := f.d.Platform.Groups().Of(ctx, p)
	if err != nil {
		return nil, err
	}
	return f.groupsOut(gs), nil
}

func (f *groupsFacet) create(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	in, err := f.input(call, "CreateGroup")
	if err != nil {
		return nil, err
	}
	name := sval.String(in, "name")
	g, err := f.d.Platform.Groups().Create(ctx, name, sval.String(in, "description"))
	f.audit(ctx, c, "rookery.groups.create", "group:"+name, nil, err)
	if err != nil {
		return nil, err
	}
	return f.groupOut(g), nil
}

func (f *groupsFacet) delete(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	p, err := principalIn(call)
	if err != nil {
		return nil, err
	}
	err = f.d.Platform.Groups().Delete(ctx, p)
	f.audit(ctx, c, "rookery.groups.delete", p, nil, err)
	return nil, err
}

func (f *groupsFacet) membership(call *session.ServerCall) (group, member string, err error) {
	in, err := f.input(call, "Membership")
	if err != nil {
		return "", "", err
	}
	return sval.String(in, "group"), sval.String(in, "member"), nil
}

func (f *groupsFacet) addMember(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	g, m, err := f.membership(call)
	if err != nil {
		return nil, err
	}
	err = f.d.Platform.Groups().AddMember(ctx, g, m)
	f.audit(ctx, c, "rookery.groups.addMember", g, api.Values{"member": m}, err)
	return nil, err
}

func (f *groupsFacet) removeMember(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	if err := needAdmin(c); err != nil {
		return nil, err
	}
	g, m, err := f.membership(call)
	if err != nil {
		return nil, err
	}
	err = f.d.Platform.Groups().RemoveMember(ctx, g, m)
	f.audit(ctx, c, "rookery.groups.removeMember", g, api.Values{"member": m}, err)
	return nil, err
}
