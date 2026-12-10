package hubctl

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/aiviarium/sparrow/go/admin"

	mstore "github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// A failed machine keeps its host record, but its enrolled hub node is not
// adopted: the failed join revoked the invite, and a retry mints a fresh one
// (rookery.machines.failed_keeps_resources, retry_skips_done_steps).
func TestAdoptEnrolledSkipsAFailedMachine(t *testing.T) {
	ctx := context.Background()
	p := storetest.New(t)
	x, err := p.Hosts().Create(ctx, rk.Host{Name: "studio", Type: rk.HostManaged})
	if err != nil {
		t.Fatal(err)
	}
	// hosts.NodeID, without the import cycle of the hosts package.
	node := "host." + hex.EncodeToString(x.ID[:])
	m := mstore.Machine{ID: mstore.NewID(), Name: "studio", Provisioner: "host.ff.prov.incus", Host: &x.ID,
		Lifecycle: mstore.Failed, FailedWork: mstore.Create}
	ms := mstore.Store{P: p}
	if err := ms.Put(ctx, m); err != nil {
		t.Fatal(err)
	}
	c := New(Options{State: p, EnrolledSecret: func(string) ([]byte, bool) { return []byte("credential"), true }})
	doc := &admin.Config{Nodes: map[string]*admin.NodeConfig{
		node: {Link: admin.DialIn(EnrolledPrefix + "0123456789abcdef")},
	}}
	adopt := func() error { return c.adoptEnrolled(ctx, doc) }
	if err := adopt(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.HubLinks().Get(ctx, node); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("a failed machine's node was adopted: %v", err)
	}
	// A retried machine adopts its node as before.
	m.Lifecycle, m.FailedWork = "", ""
	if err := ms.Put(ctx, m); err != nil {
		t.Fatal(err)
	}
	if err := adopt(); err != nil {
		t.Fatal(err)
	}
	if l, err := p.HubLinks().Get(ctx, node); err != nil || l.Node != node {
		t.Fatalf("the retried machine's node: %+v, %v", l, err)
	}
}
