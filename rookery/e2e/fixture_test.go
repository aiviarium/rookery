//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// The ready server of TestMachines, in this process: a hub, `rookery
// serve` with the platform's facets on the fake platform and the mesh's control host (the
// lighthouse) in user space on 127.0.0.1, as the media's boot test runs
// it. The containers cannot reach this machine (firewalld refuses the
// bridge), so the node carries the lighthouse's UDP port on every
// address of its own with an Incus proxy device, and the invite names
// the lighthouse at the node's address: the node, the machines in it and
// the VM on the bridge all reach it there.

// lighthousePort is the port the node carries the lighthouse on.
const lighthousePort = 4300

// fixture is the in-process server; the CLI reaches it as ada, an admin.
type fixture struct {
	e *testenv.Env
	// lighthouse is the control host's UDP address here.
	lighthouse string
}

// startFixture starts the server, its lighthouse named at public.
func startFixture(t *testing.T, public string, life time.Duration) *fixture {
	e := testenv.NewFor(t, life)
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
	// The platform's facets (rookery.jobs and the rest), as rookery serve
	// builds them.
	o.PlatformFacets = func(d facet.Deps) ([]*node.Facet, error) {
		return facets.Build(facets.Deps{Platform: d.Platform, Log: d.Log,
			Caller: func(ctx context.Context, call *session.ServerCall) api.Actor {
				c := d.Caller(ctx, call)
				return api.Actor{Principal: c.Principal, Local: c.Local}
			}})
	}
	o.Mesh = e.MeshOptions(m, authority.HubAccess{URL: "https://" + nebcfg.HubName + ":7443/sparrow/wt", Pin: pin})
	o.Mesh.Config.Lighthouses = []nebcfg.Lighthouse{{Overlay: meshtest.ControlAddr.String(), Public: []string{public}}}
	e.Serve(o, true)
	return &fixture{e: e, lighthouse: m.LighthouseListen}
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

// carryLighthouse adds the proxy device that carries the lighthouse on
// every address of the box.
func (f *fixture) carryLighthouse(t *testing.T, box string) {
	t.Helper()
	_, port, err := net.SplitHostPort(f.lighthouse)
	if err != nil {
		t.Fatal(err)
	}
	incus(t, "config", "device", "add", box, "lighthouse", "proxy", "bind=container",
		fmt.Sprintf("listen=udp:0.0.0.0:%d", lighthousePort), "connect=udp:127.0.0.1:"+port)
}
