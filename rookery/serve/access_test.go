package serve_test

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
)

// A member lists hosts, and a grant on a host reaches the hub at once,
// not on the next resync.
func TestAccessReachesTheHub(t *testing.T) {
	e := testenv.New(t)
	p := e.State
	h, err := p.Hosts().Create(e.Ctx, rk.Host{Name: "forge", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	nodeID := hosts.NodeID(h.ID)
	link, err := hubctl.EnsureLink(e.Ctx, p, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	o := e.ServeOptions()
	o.Hub.Resync = time.Hour
	e.Serve(o, true)

	b := node.NewFacet(nodeID, "1.0.0")
	b.Service("Ping").Method("ping", node.String, node.String, session.HandlerFunc(func(context.Context, *session.ServerCall) (any, error) { return "pong", nil }))
	f, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	n := node.New(node.Options{ID: nodeID, Auth: &wire.Auth{Scheme: "link", Credentials: cbor.AppendText(nil, string(link.Credential))}, Logger: e.Log})
	if _, err := n.Add(e.Ctx, f); err != nil {
		t.Fatal(err)
	}
	conn, _ := e.Dial(e.Ctx)
	if err := n.Connect(e.Ctx, conn, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)

	mo := e.Client(testenv.MemberToken)
	ctx, cancel := context.WithTimeout(e.Ctx, 10*time.Second)
	defer cancel()
	if _, err := mo.Call(ctx, "rookery.hosts", "Hosts.list", sval.New(mo.Session().PeerFacet("rookery.hosts")).MustStruct("HostQuery", map[string]any{"types": []any{}, "states": []any{}, "labels": map[string]any{}})); err != nil {
		t.Fatalf("a member lists hosts: %v", err)
	}
	if testenv.Sees(mo, nodeID) {
		t.Fatal("a member sees a host before any grant")
	}
	if _, err := p.Access().Grant(e.Ctx, rk.ResourceGrant{Resource: "host://" + nodeID[len("host."):], Principal: testenv.MemberPrincipal, Level: rk.LevelView}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	e.Eventually("the member sees the host", func() bool { return testenv.Sees(e.Client(testenv.MemberToken), nodeID) })
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("the grant took %v", d)
	}
}
