package serve_test

import (
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/serve"
)

// The leader runs hosts.status as a platform job, under its lease, and a
// host whose node is connected gets a last-seen time in the store.
func TestHostStatusJob(t *testing.T) {
	e := testenv.New(t)
	p := e.Backend.Open()
	h, err := p.Hosts().Create(e.Ctx, api.Host{Name: "forge", Type: api.HostNode})
	if err != nil {
		t.Fatal(err)
	}
	idle, err := p.Hosts().Create(e.Ctx, api.Host{Name: "idle", Type: api.HostNode})
	if err != nil {
		t.Fatal(err)
	}
	link, err := hubctl.EnsureLink(e.Ctx, p, hosts.NodeID(h.ID))
	if err != nil {
		t.Fatal(err)
	}
	o := e.ServeOptions()
	o.HostStatusEvery = 100 * time.Millisecond
	s, _ := e.Serve(o, true)

	// The host's node dials in with its link.
	e.Eventually("the hub knows the host's node", func() bool {
		_, _, ok := s.Node(hosts.NodeID(h.ID))
		return ok
	})
	n := node.New(node.Options{ID: hosts.NodeID(h.ID), Auth: &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, string(link.Credential))}, Logger: e.Log})
	conn, _ := e.Dial(e.Ctx)
	if err := n.Connect(e.Ctx, conn, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)

	e.Eventually("the connected host has a last-seen time", func() bool {
		got, err := p.Hosts().Get(e.Ctx, h.ID)
		return err == nil && got.LastSeenAt != nil
	})
	if got, _ := p.Hosts().Get(e.Ctx, idle.ID); got.LastSeenAt != nil {
		t.Fatalf("a host never connected was seen at %v", got.LastSeenAt)
	}
	page, err := p.Jobs().List(e.Ctx, api.JobQuery{Kinds: []string{serve.HostStatusKind}, States: []api.JobState{api.JobSucceeded}})
	if err != nil || len(page.Jobs) == 0 {
		t.Fatalf("no host status job succeeded: %v", err)
	}
	j := page.Jobs[0]
	if j.CreatedBy != api.System.Principal || j.Result == nil {
		t.Fatalf("the job: %+v", j)
	}
	// One job per interval, however often it is enqueued.
	if len(page.Jobs) > 1 && page.Jobs[0].CreatedAt.Sub(page.Jobs[1].CreatedAt) < 50*time.Millisecond {
		t.Fatalf("two jobs in one interval: %v and %v", page.Jobs[0].CreatedAt, page.Jobs[1].CreatedAt)
	}
	if l, err := p.Leases().Inspect(e.Ctx, serve.HostStatusKind); err != nil || l != nil && l.ExpiresAt.Before(time.Now()) {
		t.Fatalf("the lease: %+v %v", l, err)
	}
}
