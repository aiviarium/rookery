//go:build linux

package hostd_test

import (
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/transport"

	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/internal/race"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/rk"
)

// TestMoveToTheEdge: a server that keeps an earlier release's mesh tells
// a host that links over the mesh the edge's hub URL, the host relinks
// there in place, keeping its id and credential, and the server counts it
// as moved; an offline host waits.
func TestMoveToTheEdge(t *testing.T) {
	race.SkipNebula(t)
	t.Parallel()
	e := testenv.New(t)
	m := meshtest.New(t)
	hub, port, pin := edge(t, e, false)
	pinBytes, _ := hex.DecodeString(pin)
	o := e.ServeOptions()
	o.Mesh = e.MeshOptions(m, authority.HubAccess{URL: "https://hub.mesh.internal:7443/sparrow/wt", Pin: pinBytes})
	o.EdgeURL = hub
	o.MoveEvery = 100 * time.Millisecond
	web, err := o.State.Hosts().Create(e.Ctx, rk.Host{Name: "web-1", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.State.Hosts().Create(e.Ctx, rk.Host{Name: "away-1", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
	nodeID := authority.HostNode(web.ID)
	link, err := hubctl.EnsureLink(e.Ctx, o.State, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := e.Serve(o, true)

	l := hostd.SingleLayout(t.TempDir())
	id := &hostd.Identity{ID: strings.TrimPrefix(nodeID, "host."), Name: "web-1", Hub: "https://hub.mesh.internal:7443", Pin: pin}
	var mu sync.Mutex
	var dialed []string
	ho := hostd.Options{Layout: l, Version: "test", Log: e.Log, Identity: id, Credential: link.Credential,
		BackoffMin: 10 * time.Millisecond, BackoffMax: 100 * time.Millisecond,
		// The mesh's name is not resolvable here: both URLs reach the
		// test's edge, and the link records the URL it dialed.
		DialURL: func(ctx context.Context, u, _ string) (transport.Conn, error) {
			mu.Lock()
			dialed = append(dialed, u)
			mu.Unlock()
			l, err := hubclient.DialLink(ctx, hub, pinBytes, hubclient.LinkOptions{WebSocketPort: port})
			if err != nil {
				return nil, err
			}
			return l.Conn, nil
		}}
	d, err := hostd.New(ho)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(e.Ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	e.Eventually("web-1 moves to the edge", func() bool {
		mv := s.MeshMove()
		return mv != nil && slices.Contains(mv.Moved, "web-1")
	})
	mv := s.MeshMove()
	if len(mv.Waiting) != 1 || mv.Waiting[0].Host != "away-1" || mv.Waiting[0].Reason != "offline" || mv.Blocked != "" {
		t.Fatalf("move %+v", mv)
	}
	got, err := hostd.LoadIdentity(l.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hub != hub || !slices.Contains(got.HubFallbacks, "https://hub.mesh.internal:7443") || got.ID != id.ID {
		t.Fatalf("identity %+v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if dialed[0] != "https://hub.mesh.internal:7443" || dialed[len(dialed)-1] != hub {
		t.Fatalf("dialed %v", dialed)
	}
}
