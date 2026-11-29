package hosts_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/provisioners"
)

func TestUpdateRemoveAndWatch(t *testing.T) {
	w := newWorld(t)
	web := w.host(t, "web-1", api.HostManaged)
	other, err := w.p.Hosts().Create(w.e.Ctx, api.Host{Name: "db-1", Type: api.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	ht := sval.New(w.ada.Session().PeerFacet(hosts.Name))

	// Watching: every host, synced, then each change.
	ctx, cancel := context.WithTimeout(w.e.Ctx, 30*time.Second)
	defer cancel()
	cc, err := w.ada.Open(ctx, hosts.Name, "Hosts.watch", ht.MustStruct("WatchHosts", map[string]any{"ids": []any{}}), nil)
	if err != nil {
		t.Fatal(err)
	}
	type event struct {
		kind string
		host map[string]any
		id   value.UUID
	}
	next := func() event {
		t.Helper()
		v, err := cc.Recv(ctx)
		if err != nil {
			t.Fatalf("watch: %v", err)
		}
		kind, x := ht.Variant("HostEvent", v)
		e := event{kind: kind}
		switch kind {
		case "changed":
			e.host, _ = ht.Fields("HostInfo", x)
		case "removed":
			e.id, _ = x.(value.UUID)
		}
		return e
	}
	seen := map[string]bool{}
	for e := next(); e.kind != "synced"; e = next() {
		if e.kind != "changed" {
			t.Fatalf("before synced: %v", e)
		}
		seen[e.host["name"].(string)] = true
	}
	if !seen["web-1"] || !seen["db-1"] {
		t.Fatalf("the hosts at the start: %v", seen)
	}

	// Renaming and labels; a name in use is refused.
	up := func(f map[string]any) (any, error) {
		f["id"] = value.UUID(web.ID)
		return w.call(w.ada, hosts.Name, "Hosts.update", func(t *sval.Types) any { return t.MustStruct("HostUpdate", f) })
	}
	out, err := up(map[string]any{"name": "web-2", "labels": map[string]any{"env": "prod"}})
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := ht.Fields("HostInfo", out); f["name"] != "web-2" || sval.StringMap(f["labels"])["env"] != "prod" {
		t.Fatalf("updated: %v", f)
	}
	if _, err := up(map[string]any{"name": "db-1"}); session.Code(err) != status.AlreadyExists {
		t.Fatalf("a name in use: %v", err)
	}
	if _, err := up(map[string]any{"name": "-bad"}); session.Code(err) != status.InvalidArgument {
		t.Fatalf("a bad name: %v", err)
	}
	e := next()
	for e.kind == "changed" && e.host["name"] != "web-2" {
		e = next() // another host's status
	}
	if e.kind != "changed" {
		t.Fatalf("the watch after a rename: %+v", e)
	}
	mo := w.e.Client(testenv.MemberToken)
	if _, err := w.call(mo, hosts.Name, "Hosts.update", func(t *sval.Types) any {
		return t.MustStruct("HostUpdate", map[string]any{"id": value.UUID(web.ID), "name": "mine"})
	}); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a member renames: %v", err)
	}

	// A machine's host goes on its own: the machine stays, without it.
	ps := provisioners.Store{P: w.p}
	res := provisioners.Resource{ID: provisioners.NewID(), Name: "db-1", Kind: "container", Host: &other.ID, State: "running",
		Arguments: map[string]any{}, CreatedAt: time.Now()}
	if err := ps.PutResource(w.e.Ctx, res); err != nil {
		t.Fatal(err)
	}
	rm := func(id [16]byte) [16]byte {
		t.Helper()
		out, err := w.call(w.ada, hosts.Name, "Hosts.remove", func(t *sval.Types) any {
			return t.MustStruct("RemoveHost", map[string]any{"id": value.UUID(id), "destroyMachine": false})
		})
		if err != nil {
			t.Fatal(err)
		}
		return jobID(t, ht, out)
	}
	if j := w.waitJob(t, rm(other.ID)); j.State != api.JobSucceeded {
		t.Fatalf("removing db-1: %s %+v", j.State, j.Failure)
	}
	if _, err := w.p.Hosts().Get(w.e.Ctx, other.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("db-1 is still there: %v", err)
	}
	if r, err := ps.GetResource(w.e.Ctx, res.ID); err != nil || r.Host != nil {
		t.Fatalf("the machine after its host went: %+v %v", r, err)
	}
	// Another host's status may change first; the removal follows.
	e = next()
	for e.kind == "changed" {
		e = next()
	}
	if e.kind != "removed" || e.id != value.UUID(other.ID) {
		t.Fatalf("the watch after a removal: %+v", e)
	}

	// A host with its link and grants.
	if j := w.waitJob(t, rm(web.ID)); j.State != api.JobSucceeded {
		t.Fatalf("removing web-2: %s %+v", j.State, j.Failure)
	}
	if _, err := w.p.HubLinks().Get(w.e.Ctx, hosts.NodeID(web.ID)); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("web-2's hub link: %v", err)
	}
	if _, err := w.call(w.ada, hosts.Name, "Hosts.remove", func(t *sval.Types) any {
		return t.MustStruct("RemoveHost", map[string]any{"id": value.UUID(web.ID), "destroyMachine": false})
	}); session.Code(err) != status.NotFound {
		t.Fatalf("removing it again: %v", err)
	}
}
