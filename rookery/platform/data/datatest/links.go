package datatest

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
)

func hostURI(n byte) string { return "host://" + strings.Repeat(fmt.Sprintf("%02x", n), 16) }

// spaceLinks checks the links of a space: one for each space and resource,
// made and taken away by whoever manages the space, read by whoever may
// view it (storage.access.space_links).
func spaceLinks(t *testing.T, open func() Backend) {
	e := setup(t, open)
	ctx, host := e.ctx, hostURI(1)
	l := must[data.Link](t)(e.d.LinkSpace(ctx, e.ann, data.NewLink{Space: e.space, URI: host, Label: " build host "}))
	if l.Space != e.space || l.URI != host || l.Label != "build host" || l.CreatedBy != "user:ann" || l.CreatedAt.IsZero() {
		t.Fatalf("a link %+v", l)
	}
	// Linking again changes the label and nothing else.
	again := must[data.Link](t)(e.d.LinkSpace(ctx, e.ann, data.NewLink{Space: e.space, URI: host, Label: "dev box"}))
	if again.Label != "dev box" || !again.CreatedAt.Equal(l.CreatedAt) || again.CreatedBy != l.CreatedBy {
		t.Fatalf("linked again %+v after %+v", again, l)
	}
	list := func(a api.Actor, q data.LinkQuery) []data.Link {
		t.Helper()
		return must[data.LinkPage](t)(e.d.SpaceLinks(ctx, a, q)).Links
	}
	if got := list(e.ann, data.LinkQuery{Space: &e.space}); len(got) != 1 || got[0].Label != "dev box" {
		t.Fatalf("one link for a space and a resource: %+v", got)
	}
	cleared := must[data.Link](t)(e.d.LinkSpace(ctx, e.ann, data.NewLink{Space: e.space, URI: host}))
	if cleared.Label != "" {
		t.Fatalf("a link with no label %+v", cleared)
	}

	// Whoever does not manage the space may not link, and one who may not view it finds nothing.
	_, err := e.d.LinkSpace(ctx, e.bob, data.NewLink{Space: e.space, URI: hostURI(2)})
	is(t, err, api.ErrNotFound, "bob links in a space he cannot view")
	_, err = e.d.SpaceLinks(ctx, e.bob, data.LinkQuery{Space: &e.space})
	is(t, err, api.ErrNotFound, "bob reads the links of a space he cannot view")
	must[api.ResourceGrant](t)(e.st.Access().Grant(ctx, api.ResourceGrant{Resource: spaceURI(e.space), Principal: "user:bob", Level: api.LevelUse}))
	_, err = e.d.LinkSpace(ctx, e.bob, data.NewLink{Space: e.space, URI: hostURI(2)})
	is(t, err, api.ErrDenied, "bob links with use")
	is(t, e.d.UnlinkSpace(ctx, e.bob, e.space, host), api.ErrDenied, "bob unlinks with use")
	if got := list(e.bob, data.LinkQuery{Space: &e.space}); len(got) != 1 {
		t.Fatalf("bob reads the links with use: %+v", got)
	}
	must[api.ResourceGrant](t)(e.st.Access().Grant(ctx, api.ResourceGrant{Resource: spaceURI(e.space), Principal: "user:bob", Level: api.LevelManage}))
	must[data.Link](t)(e.d.LinkSpace(ctx, e.bob, data.NewLink{Space: e.space, URI: hostURI(2), Label: "second"}))
	if got := list(e.ann, data.LinkQuery{Space: &e.space}); len(got) != 2 || got[1].CreatedBy != "user:bob" {
		t.Fatalf("bob's link %+v", got)
	}

	// What is no resource, and a query that names nothing, are refused.
	for _, uri := range []string{"", "host", "host://", "://x", "Host://x", "host://" + strings.Repeat("x", 500)} {
		_, err = e.d.LinkSpace(ctx, e.ann, data.NewLink{Space: e.space, URI: uri})
		is(t, err, api.ErrInvalid, "the resource "+uri)
	}
	_, err = e.d.LinkSpace(ctx, e.ann, data.NewLink{Space: e.space, URI: hostURI(3), Label: strings.Repeat("é", data.MaxLabel+1)})
	is(t, err, api.ErrInvalid, "a long label")
	must[data.Link](t)(e.d.LinkSpace(ctx, e.ann, data.NewLink{Space: e.space, URI: hostURI(3), Label: strings.Repeat("é", data.MaxLabel)}))
	_, err = e.d.SpaceLinks(ctx, e.ann, data.LinkQuery{})
	is(t, err, api.ErrInvalid, "a query that names neither a space nor a resource")
	_, err = e.d.SpaceLinks(ctx, e.ann, data.LinkQuery{Space: &e.space, Scheme: "no spaces"})
	is(t, err, api.ErrInvalid, "a scheme with a space in it")
	_, err = e.d.SpaceLinks(ctx, e.ann, data.LinkQuery{Space: &e.space, After: "x"})
	is(t, err, api.ErrInvalid, "a cursor that is none")

	// Taking a link away that is not there is done, and the others stay.
	is(t, e.d.UnlinkSpace(ctx, e.ann, e.space, host), nil, "unlink")
	is(t, e.d.UnlinkSpace(ctx, e.ann, e.space, host), nil, "unlink again")
	if got := list(e.ann, data.LinkQuery{Space: &e.space}); len(got) != 2 || got[0].URI != hostURI(2) {
		t.Fatalf("after unlink %+v", got)
	}
	is(t, e.d.UnlinkSpace(ctx, e.ann, e.space, "host://"), api.ErrInvalid, "unlink a resource that is none")
	// Linking gives nobody a level on the thing.
	if lv := must[api.Level](t)(e.st.Access().Level(ctx, "user:bob", nil, hostURI(2))); lv != api.LevelNone {
		t.Fatalf("a link grants a level: %v", lv)
	}
}

// linksPaged checks the pages of links: in code point order, each after the
// position of the one before, of a scheme when asked, and of a resource
// only in the spaces the caller may view (storage.access.links_paged).
func linksPaged(t *testing.T, open func() Backend) {
	e := setup(t, open)
	ctx := e.ctx
	// Addresses that differ in case and beyond ASCII, which both backends order by code point.
	uris := []string{"host://b", "host://B", "host://a", "host://é", "machine://x", "machine://X", "repo://1"}
	for _, u := range uris {
		must[data.Link](t)(e.d.LinkSpace(ctx, e.ann, data.NewLink{Space: e.space, URI: u}))
	}
	want := slices.Clone(uris)
	slices.SortFunc(want, func(a, b string) int { return bytes.Compare([]byte(a), []byte(b)) })
	pages := func(a api.Actor, q data.LinkQuery) (uris []string, n int) {
		t.Helper()
		for {
			p := must[data.LinkPage](t)(e.d.SpaceLinks(ctx, a, q))
			n++
			for _, l := range p.Links {
				uris = append(uris, l.URI)
			}
			if p.Next == "" {
				return uris, n
			}
			if len(p.Links) == 0 {
				t.Fatal("a page with no links has a next")
			}
			q.After = p.Next
		}
	}
	got, n := pages(e.ann, data.LinkQuery{Space: &e.space, Limit: 3})
	if !slices.Equal(got, want) || n != 3 {
		t.Fatalf("pages of 3 gave %v in %d pages, want %v", got, n, want)
	}
	if got, n = pages(e.ann, data.LinkQuery{Space: &e.space, Limit: 7}); !slices.Equal(got, want) || n != 1 {
		t.Fatalf("a full page gave %v in %d pages", got, n)
	}
	if got, _ = pages(e.ann, data.LinkQuery{Space: &e.space, Scheme: "host", Limit: 2}); !slices.Equal(got, want[:4]) {
		t.Fatalf("the scheme host: %v", got)
	}
	if got, _ = pages(e.ann, data.LinkQuery{Space: &e.space, Scheme: "hos"}); len(got) != 0 {
		t.Fatalf("a scheme is a whole scheme: %v", got)
	}

	// One resource in three spaces, of which bob may view the one with the highest id: a page of one
	// holds it, though the two before it are raw links of the page.
	mk := func(name string) [16]byte {
		return must[data.Space](t)(e.d.CreateSpace(ctx, e.ann, data.NewSpace{Name: name, Kind: "board"})).ID
	}
	spaces := [][16]byte{mk("One"), mk("Two"), mk("Three")}
	slices.SortFunc(spaces, func(a, b [16]byte) int { return bytes.Compare(a[:], b[:]) })
	shared := hostURI(9)
	for _, s := range spaces {
		must[data.Link](t)(e.d.LinkSpace(ctx, e.ann, data.NewLink{Space: s, URI: shared}))
	}
	must[api.ResourceGrant](t)(e.st.Access().Grant(ctx, api.ResourceGrant{Resource: spaceURI(spaces[2]), Principal: "user:bob", Level: api.LevelView}))
	p := must[data.LinkPage](t)(e.d.SpaceLinks(ctx, e.bob, data.LinkQuery{URI: shared, Limit: 1}))
	if len(p.Links) != 1 || p.Links[0].Space != spaces[2] || p.Next != "" {
		t.Fatalf("bob's page of the resource %+v", p)
	}
	all := must[data.LinkPage](t)(e.d.SpaceLinks(ctx, e.ann, data.LinkQuery{URI: shared}))
	if len(all.Links) != 3 || all.Links[0].Space != spaces[0] || all.Links[2].Space != spaces[2] {
		t.Fatalf("ann's links of the resource, by space %+v", all)
	}
	// The same, one at a time.
	if got, n := pages(e.ann, data.LinkQuery{URI: shared, Limit: 1}); len(got) != 3 || n != 3 {
		t.Fatalf("pages of one: %v in %d", got, n)
	}
}

// linksForgotten checks that a resource that is gone takes its links with
// it, from every space (storage.access.links_forgotten).
func linksForgotten(t *testing.T, open func() Backend) {
	e := setup(t, open)
	ctx := e.ctx
	other := must[data.Space](t)(e.d.CreateSpace(ctx, e.ann, data.NewSpace{Name: "Other", Kind: "board"})).ID
	gone, kept := hostURI(1), hostURI(2)
	for _, s := range [][16]byte{e.space, other} {
		for _, u := range []string{gone, kept} {
			must[data.Link](t)(e.d.LinkSpace(ctx, e.ann, data.NewLink{Space: s, URI: u}))
		}
	}
	is(t, e.d.ForgetLinks(ctx, gone), nil, "forget")
	is(t, e.d.ForgetLinks(ctx, gone), nil, "forget again")
	is(t, e.d.ForgetLinks(ctx, hostURI(7)), nil, "forget a resource that was never linked")
	if p := must[data.LinkPage](t)(e.d.SpaceLinks(ctx, e.ann, data.LinkQuery{URI: gone})); len(p.Links) != 0 {
		t.Fatalf("links to a resource that is gone: %+v", p.Links)
	}
	if p := must[data.LinkPage](t)(e.d.SpaceLinks(ctx, e.ann, data.LinkQuery{URI: kept})); len(p.Links) != 2 {
		t.Fatalf("the links of another resource: %+v", p.Links)
	}
}
