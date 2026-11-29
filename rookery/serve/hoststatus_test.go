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
)

// The leader records the hosts' last-seen times: a host whose node is
// connected gets one in the store, a host never connected none.
func TestHostStatus(t *testing.T) {
	e := testenv.New(t)
	p := e.Backend.Open()
	h, err := p.Hosts().Create(e.Ctx, api.Host{Name: "forge", Type: api.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	idle, err := p.Hosts().Create(e.Ctx, api.Host{Name: "idle", Type: api.HostNest})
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
}
