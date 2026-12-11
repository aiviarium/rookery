package facets

import (
	"context"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/platform/data"
)

// rookery.spaces: the spaces rows and documents live in (platform/data).
// A person's personal space is made on their first look at their spaces;
// sign-in can make it sooner with data.EnsurePersonal. Others' personal
// spaces are never listed, and are not found unless the caller is an
// administrator.
type spacesFacet struct{ base }

func buildSpaces(d Deps) (*node.Facet, error) {
	if d.Data == nil {
		return nil, nil
	}
	f := &spacesFacet{newBase(d, interfaces.Spaces, "rookery.spaces")}
	return f.bind(interfaces.Spaces, "rookery.spaces", map[string]handler{
		"Spaces.list":   f.list,
		"Spaces.get":    f.get,
		"Spaces.create": f.create,
		"Spaces.update": f.update,
		"Spaces.kinds":  f.kinds,
		"Spaces.link":   f.link,
		"Spaces.unlink": f.unlink,
		"Spaces.links":  f.links,
	})
}

func (f *spacesFacet) spaceOut(s data.Space) value.Struct {
	m := map[string]any{"id": value.UUID(s.ID), "slug": s.Slug, "filesPath": "/" + s.Slug, "name": s.Name, "kind": s.Kind,
		"owner": s.Owner, "personal": s.Personal, "createdAt": s.CreatedAt, "level": f.levelOut(s.Level),
		"description": opt(s.Description), "archived": s.Archived, "key": opt(s.Key), "uri": SpaceURI(s.ID)}
	if s.Parent != nil {
		m["parent"] = value.UUID(*s.Parent)
	}
	return f.mustStruct("SpaceInfo", m)
}

func (f *spacesFacet) list(ctx context.Context, _ *session.ServerCall, c caller) (any, error) {
	ss, err := f.d.Data.Spaces(ctx, c.Actor)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = f.spaceOut(s)
	}
	return out, nil
}

func (f *spacesFacet) get(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	var ref data.SpaceRef
	name, v := f.t.Variant("SpaceRef", in)
	switch name {
	case "id":
		id, ok := uuidIn(v)
		if !ok {
			return nil, invalid("a space id is a UUID")
		}
		ref.ID = &id
	case "slug":
		ref.Slug, _ = v.(string)
		if ref.Slug == "" {
			return nil, invalid("an empty slug")
		}
	case "personal":
		ref.Personal = true
	default:
		return nil, invalid("a space is named by id, slug or personal")
	}
	s, err := f.d.Data.Space(ctx, c.Actor, ref)
	if err != nil {
		return nil, err
	}
	return f.spaceOut(s), nil
}

func (f *spacesFacet) create(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "CreateSpace")
	if err != nil {
		return nil, err
	}
	n := data.NewSpace{Name: sval.String(in, "name"), Slug: sval.String(in, "slug"), Kind: sval.String(in, "kind"),
		Description: sval.String(in, "description"), Key: sval.String(in, "key")}
	if id, ok := uuidIn(in["parent"]); ok {
		n.Parent = &id
	}
	s, err := f.d.Data.CreateSpace(ctx, c.Actor, n)
	if err != nil {
		return nil, err
	}
	return f.spaceOut(s), nil
}

func (f *spacesFacet) update(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "UpdateSpace")
	if err != nil {
		return nil, err
	}
	id, ok := uuidIn(in["id"])
	if !ok {
		return nil, invalid("a space id is a UUID")
	}
	var ch data.SpaceChange
	str := func(k string) *string {
		if s, ok := in[k].(string); ok {
			return &s
		}
		return nil
	}
	ch.Name, ch.Slug, ch.Description = str("name"), str("slug"), str("description")
	if b, ok := in["archived"].(bool); ok {
		ch.Archived = &b
	}
	if p, ok := uuidIn(in["parent"]); ok {
		ch.Parent = &p
	}
	ch.TopLevel, _ = in["topLevel"].(bool)
	s, err := f.d.Data.UpdateSpace(ctx, c.Actor, id, ch)
	if err != nil {
		return nil, err
	}
	return f.spaceOut(s), nil
}

func (f *spacesFacet) kinds(ctx context.Context, _ *session.ServerCall, _ caller) (any, error) {
	ks, err := f.d.Data.SpaceKinds(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(ks))
	for i, k := range ks {
		out[i] = f.mustStruct("SpaceKind", map[string]any{"kind": k.Kind, "app": k.App, "label": k.Label, "description": opt(k.Description)})
	}
	return out, nil
}

func (f *spacesFacet) linkOut(l data.Link) value.Struct {
	return f.mustStruct("SpaceLink", map[string]any{"space": value.UUID(l.Space), "uri": l.URI, "label": opt(l.Label),
		"createdBy": l.CreatedBy, "createdAt": l.CreatedAt})
}

func (f *spacesFacet) link(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "LinkSpace")
	if err != nil {
		return nil, err
	}
	space, ok := uuidIn(in["space"])
	if !ok {
		return nil, invalid("a space id is a UUID")
	}
	l, err := f.d.Data.LinkSpace(ctx, c.Actor, data.NewLink{Space: space, URI: sval.String(in, "uri"), Label: sval.String(in, "label")})
	if err != nil {
		return nil, err
	}
	return f.linkOut(l), nil
}

func (f *spacesFacet) unlink(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "UnlinkSpace")
	if err != nil {
		return nil, err
	}
	space, ok := uuidIn(in["space"])
	if !ok {
		return nil, invalid("a space id is a UUID")
	}
	return nil, f.d.Data.UnlinkSpace(ctx, c.Actor, space, sval.String(in, "uri"))
}

func (f *spacesFacet) links(ctx context.Context, call *session.ServerCall, c caller) (any, error) {
	in, err := f.input(call, "SpaceLinkQuery")
	if err != nil {
		return nil, err
	}
	q := data.LinkQuery{URI: sval.String(in, "uri"), Scheme: sval.String(in, "scheme"),
		Limit: int(min(sval.Uint(in, "limit"), data.MaxLinks)), After: cursorIn(in["after"])}
	if id, ok := uuidIn(in["space"]); ok {
		q.Space = &id
	}
	p, err := f.d.Data.SpaceLinks(ctx, c.Actor, q)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(p.Links))
	for i, l := range p.Links {
		out[i] = f.linkOut(l)
	}
	return f.mustStruct("SpaceLinkPage", map[string]any{"links": out, "next": cursorOut(p.Next)}), nil
}
