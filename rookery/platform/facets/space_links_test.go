package facets_test

import (
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"
)

// Spaces.link, unlink and links, as the facet answers them: the codes, the
// paging fields and who sees what (rookery.projects.spaces.link_needs_manage,
// rookery.projects.spaces.links_listed).
func TestSpaceLinks(t *testing.T) {
	e, _ := newDataEnv(t)
	sp := e.ty("rookery.spaces")
	s := e.fields("rookery.spaces", "SpaceInfo", e.must(mo, "rookery.spaces", "Spaces.create", sp.MustStruct("CreateSpace", map[string]any{"name": "Team", "kind": "board"})))
	space := s["id"].(value.UUID)
	host, machine := "host://"+strings.Repeat("0a", 16), "machine://"+strings.Repeat("0b", 16)
	link := func(as, uri, label string) (any, error) {
		in := map[string]any{"space": space, "uri": uri}
		if label != "" {
			in["label"] = label
		}
		return e.call(as, "rookery.spaces", "Spaces.link", sp.MustStruct("LinkSpace", in))
	}
	links := func(as string, q map[string]any) (map[string]any, error) {
		out, err := e.call(as, "rookery.spaces", "Spaces.links", sp.MustStruct("SpaceLinkQuery", q))
		if err != nil {
			return nil, err
		}
		return e.fields("rookery.spaces", "SpaceLinkPage", out), nil
	}

	out, err := link(mo, host, "build host")
	if err != nil {
		t.Fatal(err)
	}
	l := e.fields("rookery.spaces", "SpaceLink", out)
	if l["space"] != space || l["uri"] != host || l["label"] != "build host" || l["createdBy"] != mo || l["createdAt"] == nil {
		t.Fatalf("the link %v", l)
	}
	if _, err := link(mo, machine, ""); err != nil {
		t.Fatal(err)
	}

	// By space, a page at a time; by resource; by scheme.
	p, err := links(mo, map[string]any{"space": space, "limit": uint64(1)})
	if err != nil {
		t.Fatal(err)
	}
	first := e.fields("rookery.spaces", "SpaceLink", p["links"].([]any)[0])
	if len(p["links"].([]any)) != 1 || first["uri"] != host || p["next"] == nil {
		t.Fatalf("the first page %v", p)
	}
	p, err = links(mo, map[string]any{"space": space, "limit": uint64(1), "after": p["next"]})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.fields("rookery.spaces", "SpaceLink", p["links"].([]any)[0]); got["uri"] != machine || p["next"] != nil {
		t.Fatalf("the last page %v", p)
	}
	if p, err = links(mo, map[string]any{"uri": machine}); err != nil || len(p["links"].([]any)) != 1 {
		t.Fatalf("the spaces of a machine %v, %v", p, err)
	}
	if p, err = links(mo, map[string]any{"space": space, "scheme": "host"}); err != nil || len(p["links"].([]any)) != 1 {
		t.Fatalf("the hosts of a space %v, %v", p, err)
	}

	// A person who may not view the space finds nothing of it, and one who may not manage it may not change it.
	_, err = link(hst, host, "")
	wantCode(t, "a stranger links", err, status.NotFound)
	_, err = links(hst, map[string]any{"space": space})
	wantCode(t, "a stranger reads", err, status.NotFound)
	if p, err = links(hst, map[string]any{"uri": host}); err != nil || len(p["links"].([]any)) != 0 {
		t.Fatalf("a stranger finds the links of a resource in no space they view: %v, %v", p, err)
	}
	_, err = link(mo, "not a resource", "")
	wantCode(t, "an address that is none", err, status.InvalidArgument)
	_, err = links(mo, map[string]any{})
	wantCode(t, "a query of nothing", err, status.InvalidArgument)
	_, err = e.call(hst, "rookery.spaces", "Spaces.unlink", sp.MustStruct("UnlinkSpace", map[string]any{"space": space, "uri": host}))
	wantCode(t, "a stranger unlinks", err, status.NotFound)

	// Taking away is done twice over, and the administrator may too.
	for _, as := range []string{mo, ada} {
		if _, err := e.call(as, "rookery.spaces", "Spaces.unlink", sp.MustStruct("UnlinkSpace", map[string]any{"space": space, "uri": host})); err != nil {
			t.Fatalf("unlink as %s: %v", as, err)
		}
	}
	if p, err = links(mo, map[string]any{"space": space}); err != nil || len(p["links"].([]any)) != 1 {
		t.Fatalf("after unlink %v, %v", p, err)
	}
}
