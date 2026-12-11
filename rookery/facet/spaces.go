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
	SpaceLinks(ctx context.Context, a rk.Actor, q data.LinkQuery) (data.LinkPage, error)
	ForgetLinks(ctx context.Context, uri string) error
}

// LinkedIDs answers the ids of the resources of a scheme, such as host,
// that are linked to a space the actor may view. A space they may not view
// is rk.ErrNotFound. A server with no spaces links nothing.
func (d Deps) LinkedIDs(ctx context.Context, a rk.Actor, space [16]byte, scheme string) (map[[16]byte]bool, error) {
	out := map[[16]byte]bool{}
	if d.Spaces == nil {
		return out, nil
	}
	q := data.LinkQuery{Space: &space, Scheme: scheme, Limit: data.MaxLinks}
	for {
		p, err := d.Spaces.SpaceLinks(ctx, a, q)
		if err != nil {
			return nil, err
		}
		for _, l := range p.Links {
			if id, ok := resourceID(l.URI, scheme); ok {
				out[id] = true
			}
		}
		if p.Next == "" {
			return out, nil
		}
		q.After = p.Next
	}
}

// SpacesOf answers the spaces a resource is linked to that the actor may
// view, by id.
func (d Deps) SpacesOf(ctx context.Context, a rk.Actor, uri string) ([][16]byte, error) {
	if d.Spaces == nil {
		return nil, nil
	}
	var out [][16]byte
	q := data.LinkQuery{URI: uri, Limit: data.MaxLinks}
	for {
		p, err := d.Spaces.SpaceLinks(ctx, a, q)
		if err != nil {
			return nil, err
		}
		for _, l := range p.Links {
			out = append(out, l.Space)
		}
		if p.Next == "" {
			return out, nil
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
