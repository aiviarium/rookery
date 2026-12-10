package hosts_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Inviting, renaming and a profile's save go in the audit record under the
// host, with its name.
func TestHostChangesAreAudited(t *testing.T) {
	w, _ := newEnrolWorld(t)
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))
	out, err := w.call(w.ada, hosts.Name, "Hosts.invite", func(t *sval.Types) any {
		return t.MustStruct("HostInviteRequest", map[string]any{"name": "studio",
			"type": t.Enum("HostType.managed"), "features": []any{}, "labels": map[string]any{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := ht.Fields("HostInvited", out)
	hi, _ := ht.Fields("HostInfo", inv["host"])
	id := hi["id"].(value.UUID)
	if _, err := w.call(w.ada, hosts.Name, "Hosts.update", func(t *sval.Types) any {
		return t.MustStruct("HostUpdate", map[string]any{"id": id, "name": "studio-2"})
	}); err != nil {
		t.Fatal(err)
	}
	forge := w.host(t, "forge", rk.HostNest)
	if _, err := w.call(w.ada, "rookery.profiles", "Profiles.put", func(t *sval.Types) any {
		return t.MustStruct("PutProfile", map[string]any{"host": value.UUID(forge.ID), "base": uint64(0), "profile": t.MustStruct("ProfileDraft",
			map[string]any{"type": t.Enum("HostType.nest"), "settings": map[string]any{}, "features": []any{}})})
	}); err != nil {
		t.Fatal(err)
	}

	page, err := w.p.Audit().List(w.e.Ctx, rk.AuditQuery{Actions: []string{"host.*", "profile.*"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]rk.AuditEntry{}
	for _, e := range page.Entries {
		got[e.Action] = e
	}
	studio := hosts.Resource([16]byte(id))
	for action, want := range map[string]struct{ subject, name string }{
		"host.invite":  {studio, "studio"},
		"host.update":  {studio, "studio-2"},
		"profile.save": {hosts.Resource(forge.ID), "forge"},
	} {
		e, ok := got[action]
		if !ok {
			t.Fatalf("no %s in %+v", action, page.Entries)
		}
		if e.Subject != want.subject || e.Details["name"] != want.name || e.Actor == "" {
			t.Fatalf("%s: %+v", action, e)
		}
	}
	if e := got["host.invite"]; len(e.Details) != 2 {
		t.Fatalf("the invite's details hold more than its type and name: %+v", e.Details)
	}
}
