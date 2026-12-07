//go:build e2e

package e2e

import (
	"context"
	"encoding/hex"
	"net"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

// The ready server of TestMachines, in this process: a hub and `rookery
// serve` on the fake platform, with the hub listening for hosts' links on
// 127.0.0.1, over QUIC and WebSocket on one port, as the edge does. The
// containers cannot reach this machine (firewalld refuses the bridge), so
// the nest carries that port, TCP and UDP, on every address of its own with
// Incus proxy devices, and the host invites name the hub at the nest's
// address: the nest, the machines in it and the VM on the bridge all reach
// it there.

// fixture is the in-process server; the CLI reaches it as ada, an admin.
type fixture struct {
	e *testenv.Env
	// port is the hub's TCP and UDP port here, and url its edge URL in the
	// host invites.
	port, url string
}

// startFixture starts the server, its hub named at the address nest.
func startFixture(t *testing.T, nest string, life time.Duration) *fixture {
	e := testenv.NewFor(t, life)
	ln, pc, port := listenHub(t)
	pin := e.ServeOver(ln, pc, nest)
	o := e.ServeOptions()
	url := "https://" + net.JoinHostPort(nest, port)
	o.EdgeURL, o.EdgeAddress, o.EdgeName = url, nest, nest
	o.HubPin = func() (string, error) { return hex.EncodeToString(pin), nil }
	e.Serve(o, true)
	return &fixture{e: e, port: port, url: url}
}

// listenHub listens on loopback for TCP and UDP on the same free port.
func listenHub(t *testing.T) (net.Listener, net.PacketConn, string) {
	t.Helper()
	for range 20 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, port, err := net.SplitHostPort(ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		pc, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", port))
		if err == nil {
			return ln, pc, port
		}
		_ = ln.Close()
	}
	t.Fatal("no port is free for the hub on both TCP and UDP")
	return nil, nil, ""
}

// Connect is how the CLI reaches the hub here.
func (f *fixture) Connect(ctx context.Context) (*node.Node, error) {
	n := node.New(node.Options{Auth: &wire.Auth{Scheme: "bearer", Credentials: cbor.AppendText(nil, testenv.AdminToken)}, Logger: f.e.Log})
	conn, err := f.e.Dial(ctx)
	if err != nil {
		return nil, err
	}
	if err := n.Connect(ctx, conn, false); err != nil {
		return nil, err
	}
	return n, nil
}

// carryHub adds the proxy devices that carry the hub's port, TCP and UDP,
// on every address of the box.
func (f *fixture) carryHub(t *testing.T, box string) {
	t.Helper()
	for _, p := range []string{"tcp", "udp"} {
		incus(t, "config", "device", "add", box, "hub"+p, "proxy", "bind=container",
			"listen="+p+":0.0.0.0:"+f.port, "connect="+p+":127.0.0.1:"+f.port)
	}
}
