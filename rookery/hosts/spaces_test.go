package hosts_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// A host is in the spaces that link it by its address, lists by space and
// shows its spaces, and leaves them when it is removed
// (rookery.hosts.hosts_in_spaces).
func TestHostsInSpaces(t *testing.T) {
	w := newWorldIn(t, func(e *testenv.Env, o *serve.Options) { e.WithPlatform(o) })
	web, err := w.p.Hosts().Create(w.e.Ctx, rk.Host{Name: "web-1", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	db, err := w.p.Hosts().Create(w.e.Ctx, rk.Host{Name: "db-1", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))
	st := sval.New(w.ada.Session().PeerFacet("rookery.spaces"))
	space := func(name string) value.UUID {
		t.Helper()
		v, err := w.call(w.ada, "rookery.spaces", "Spaces.create", func(t *sval.Types) any {
			return t.MustStruct("CreateSpace", map[string]any{"name": name, "kind": "project"})
		})
		if err != nil {
			t.Fatal(err)
		}
		f, _ := st.Fields("SpaceInfo", v)
		return f["id"].(value.UUID)
	}
	lab, empty := space("Lab"), space("Empty")
	if _, err := w.call(w.ada, "rookery.spaces", "Spaces.link", func(t *sval.Types) any {
		return t.MustStruct("LinkSpace", map[string]any{"space": lab, "uri": hosts.Resource(web.ID), "label": "front"})
	}); err != nil {
		t.Fatal(err)
	}

	list := func(as string, q map[string]any) ([]map[string]any, error) {
		t.Helper()
		q["types"], q["states"], q["labels"] = []any{}, []any{}, map[string]any{}
		v, err := w.call(w.e.Client(as), hosts.Name, "Hosts.list", func(t *sval.Types) any { return t.MustStruct("HostQuery", q) })
		if err != nil {
			return nil, err
		}
		page, _ := ht.Fields("HostPage", v)
		var out []map[string]any
		for _, x := range sval.List(page, "hosts") {
			f, _ := ht.Fields("HostInfo", x)
			out = append(out, f)
		}
		return out, nil
	}
	names := func(hs []map[string]any) (out []string) {
		for _, h := range hs {
			out = append(out, h["name"].(string))
		}
		return out
	}

	got, err := list(testenv.AdminToken, map[string]any{"space": lab})
	if err != nil || len(got) != 1 || got[0]["name"] != "web-1" {
		t.Fatalf("the hosts of the lab: %v, %v", names(got), err)
	}
	if spaces := sval.List(got[0], "spaces"); len(spaces) != 1 || spaces[0] != lab {
		t.Fatalf("web-1 shows its spaces: %v", got[0]["spaces"])
	}
	if got, err = list(testenv.AdminToken, map[string]any{"space": empty}); err != nil || len(got) != 0 {
		t.Fatalf("the hosts of a space with none: %v, %v", names(got), err)
	}
	all, err := list(testenv.AdminToken, map[string]any{})
	if err != nil || len(all) != 2 {
		t.Fatalf("every host without the filter: %v, %v", names(all), err)
	}
	for _, h := range all {
		if h["name"] == "db-1" && len(sval.List(h, "spaces")) != 0 {
			t.Fatalf("db-1 is in no space: %v", h["spaces"])
		}
	}
	// A space the caller cannot see is not found, like any resource they may not view.
	if _, err := list(testenv.MemberToken, map[string]any{"space": lab}); session.Code(err) != status.NotFound {
		t.Fatalf("a member lists the hosts of a space they do not see: %v", err)
	}
	if _, err := list(testenv.AdminToken, map[string]any{"space": value.UUID{1}}); session.Code(err) != status.NotFound {
		t.Fatalf("the hosts of a space that is none: %v", err)
	}

	// Removing a host drops its links, in every space, and not the others'.
	links := func(uri string) []any {
		t.Helper()
		v, err := w.call(w.ada, "rookery.spaces", "Spaces.links", func(t *sval.Types) any {
			return t.MustStruct("SpaceLinkQuery", map[string]any{"uri": uri})
		})
		if err != nil {
			t.Fatal(err)
		}
		p, _ := st.Fields("SpaceLinkPage", v)
		return sval.List(p, "links")
	}
	if _, err := w.call(w.ada, "rookery.spaces", "Spaces.link", func(t *sval.Types) any {
		return t.MustStruct("LinkSpace", map[string]any{"space": empty, "uri": hosts.Resource(web.ID)})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.call(w.ada, "rookery.spaces", "Spaces.link", func(t *sval.Types) any {
		return t.MustStruct("LinkSpace", map[string]any{"space": lab, "uri": hosts.Resource(db.ID)})
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(links(hosts.Resource(web.ID))); n != 2 {
		t.Fatalf("web-1 is in %d spaces, want 2", n)
	}
	out, err := w.call(w.ada, hosts.Name, "Hosts.remove", func(t *sval.Types) any {
		return t.MustStruct("RemoveHost", map[string]any{"id": value.UUID(web.ID), "destroyMachine": false})
	})
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, ht, out)); j.State != rk.JobSucceeded {
		t.Fatalf("removing web-1: %s %+v", j.State, j.Failure)
	}
	if n := len(links(hosts.Resource(web.ID))); n != 0 {
		t.Fatalf("the removed host is still in %d spaces", n)
	}
	if n := len(links(hosts.Resource(db.ID))); n != 1 {
		t.Fatalf("db-1 is in %d spaces after another host went, want 1", n)
	}
}
