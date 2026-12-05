package meshclient_test

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/transport/webtransport"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/internal/race"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/meshclient"
)

type sizes struct {
	net.PacketConn
	mu  *sync.Mutex
	max *int
}

func (s sizes) WriteTo(b []byte, a net.Addr) (int, error) {
	s.mu.Lock()
	if len(b) > *s.max {
		*s.max = len(b)
	}
	s.mu.Unlock()
	return s.PacketConn.WriteTo(b, a)
}

// TestJoinAndRenewOverTheMesh: a person's machine joins with an invite
// and reaches the hub over WebTransport through Nebula in user space, as
// the CLI does, then renews, which claims the machine.
func TestJoinAndRenewOverTheMesh(t *testing.T) {
	race.SkipNebula(t)
	e := testenv.New(t)
	m := meshtest.New(t)
	ln, err := m.Control.Listen(meshtest.HubPort)
	if err != nil {
		t.Fatal(err)
	}
	pc, err := m.Control.ListenUDP(meshtest.HubPort)
	if err != nil {
		t.Fatal(err)
	}
	pin := e.ServeOver(ln, pc, nebcfg.HubName)
	o := e.ServeOptions()
	o.Mesh = e.MeshOptions(m, authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: pin})
	s, _ := e.Serve(o, true)
	inv, err := s.Mesh().NewInvite(e.Ctx, authority.InviteRequest{Kind: "person", Label: "ada", By: testenv.AdminPrincipal})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	start := time.Now()
	j, err := meshclient.Join(ctx, inv.Token, dir, meshclient.JoinOptions{Hostname: "ada-laptop", Listen: "127.0.0.1:0", Timers: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("joined in %v at %s", time.Since(start).Round(time.Millisecond), j.Address)
	if j.Client.Hub != "https://hub.mesh.internal:7443" || j.Client.Mesh != dir || j.Issuer != "https://id.mesh.internal" {
		t.Fatalf("joined: %+v", j)
	}
	if meshclient.Claimed(dir) {
		t.Fatal("a machine that only joined is claimed")
	}
	if due, err := meshclient.Due(dir, time.Now()); err != nil || due {
		t.Fatalf("a new certificate is due: %v %v", due, err)
	}
	if due, _ := meshclient.Due(dir, time.Now().Add(16*24*time.Hour)); !due {
		t.Fatal("a certificate past half its life is not due")
	}

	mn, err := meshclient.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mn.Close()
	var mu sync.Mutex
	maxSize := 0
	mn.WrapPacketConn = func(p net.PacketConn) net.PacketConn { return sizes{p, &mu, &maxSize} }
	conn, err := hubclient.Dial(ctx, j.Client.Hub, pin, mn)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := conn.(*webtransport.Conn); !ok {
		t.Fatalf("the CLI reached the hub over %T, not WebTransport", conn)
	}
	mu.Lock()
	if maxSize == 0 || maxSize > 1252 {
		t.Fatalf("the largest QUIC datagram over the mesh was %d bytes; want at most 1252", maxSize)
	}
	t.Logf("largest QUIC datagram over the mesh: %d bytes", maxSize)
	mu.Unlock()
	n := node.New(node.Options{Auth: &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, testenv.AdminToken)}})
	if err := n.Connect(ctx, conn, false); err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	e.Eventually("rookery.mesh is listed", func() bool { return testenv.Sees(n, meshclient.Facet) })
	fp, err := meshclient.Renew(ctx, n, dir, mn)
	if err != nil {
		t.Fatal(err)
	}
	if !meshclient.Claimed(dir) {
		t.Fatal("the renewal did not claim the machine")
	}
	rec, err := o.State.Mesh().Certificate(ctx, fp)
	if err != nil || rec.Principal != testenv.AdminPrincipal {
		t.Fatalf("the renewed certificate: %+v %v", rec, err)
	}
	// The session still works after Nebula reloaded with the new key.
	res, err := n.Call(ctx, meshclient.Facet, "Ca.status", nil)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := sval.New(n.Session().PeerFacet(meshclient.Facet)).Fields("CaStatus", res)
	if st["network"] != meshtest.Network.String() {
		t.Fatalf("status: %v", st)
	}
	// And a new connection with the new certificate.
	conn2, err := hubclient.Dial(ctx, j.Client.Hub, pin, mn)
	if err != nil {
		t.Fatalf("after the renewal: %v", err)
	}
	_ = conn2.Close(0, "")
}
