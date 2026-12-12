package facet

import (
	"context"
	"encoding/hex"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/rk"
)

// SpaceLinks is what the facets that list things by space use of the
// platform's spaces: data.Storage is one. A link says a space holds a
// thing by its resource (rookery.projects.spaces.link), and gives no level on it.
type SpaceLinks interface {
	LinkSpace(ctx context.Context, a rk.Actor, n data.NewLink) (data.Link, error)
	SpaceLinks(ctx context.Context, a rk.Actor, q data.LinkQuery) (data.LinkPage, error)
	ForgetLinks(ctx context.Context, uri string) error
}

// LinkedIDs answers the ids of the resources of a scheme, such as host,
// that are linked to a space the actor may view. A space they may not view
// is rk.ErrNotFound. A server with no spaces links nothing.
func (d Deps) LinkedIDs(ctx context.Context, a rk.Actor, space [16]byte, scheme string) (map[[16]byte]bool, error) {
	out := map[[16]byte]bool{}
	err := d.eachLink(ctx, a, data.LinkQuery{Space: &space, Scheme: scheme}, func(l data.Link) {
		if id, ok := resourceID(l.URI, scheme); ok {
			out[id] = true
		}
	})
	return out, err
}

// SpaceSubjects is the space itself and the resources linked directly to
// it. Their names restrict a query, without granting access to any of them.
func (d Deps) SpaceSubjects(ctx context.Context, a rk.Actor, space [16]byte) ([]string, error) {
	if d.Spaces == nil {
		return nil, rk.ErrNotFound
	}
	out := []string{"space://" + hex.EncodeToString(space[:])}
	err := d.eachLink(ctx, a, data.LinkQuery{Space: &space}, func(l data.Link) {
		out = append(out, l.URI)
	})
	return out, err
}

// SpacesOf answers the spaces a resource is linked to that the actor may
// view, by id.
func (d Deps) SpacesOf(ctx context.Context, a rk.Actor, uri string) ([][16]byte, error) {
	var out [][16]byte
	err := d.eachLink(ctx, a, data.LinkQuery{URI: uri}, func(l data.Link) {
		out = append(out, l.Space)
	})
	return out, err
}

func (d Deps) eachLink(ctx context.Context, a rk.Actor, q data.LinkQuery, visit func(data.Link)) error {
	if d.Spaces == nil {
		return nil
	}
	q.Limit = data.MaxLinks
	for {
		p, err := d.Spaces.SpaceLinks(ctx, a, q)
		if err != nil {
			return err
		}
		for _, l := range p.Links {
			visit(l)
		}
		if p.Next == "" {
			return nil
		}
		q.After = p.Next
	}
}

// ForgetLinks drops the links to a resource that is gone, from every space.
func (d Deps) ForgetLinks(ctx context.Context, uri string) error {
	if d.Spaces == nil {
		return nil
	}
	return d.Spaces.ForgetLinks(ctx, uri)
}

// resourceID reads the id of a resource such as host://<32 hex digits>.
func resourceID(uri, scheme string) ([16]byte, bool) {
	var id [16]byte
	rest, ok := strings.CutPrefix(uri, scheme+"://")
	if !ok || len(rest) != 32 {
		return id, false
	}
	_, err := hex.Decode(id[:], []byte(rest))
	return id, err == nil
}
