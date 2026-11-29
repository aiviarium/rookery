package bulk_test

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/internal/bulk"
)

func TestCredit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b := node.NewFacet("srv.credit", "1.0.0")
	b.Service("S").Method("credit", node.Unit, node.Uint, func(ctx context.Context, call *session.ServerCall) (any, error) {
		return call.CallerCredit(), nil
	})
	srv := node.New(node.Options{ID: "srv", Session: bulk.Configure})
	if _, err := srv.Add(ctx, b.MustBuild()); err != nil {
		t.Fatal(err)
	}
	c, s := mem.Pipe(mem.Options{})
	go func() { _ = srv.Serve(ctx, s, nil) }()
	cl := node.New(node.Options{})
	if err := cl.Connect(ctx, c, true); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	cc, err := cl.Open(ctx, "srv.credit", "S.credit", nil, bulk.CallOptions())
	if err != nil {
		t.Fatal(err)
	}
	v, err := cc.Response(ctx)
	if err != nil || v.(uint64) != bulk.Credit {
		t.Fatalf("the callee may send %v (%v); want %d", v, err, bulk.Credit)
	}
	var cfg session.Config
	bulk.Configure(&cfg)
	if l, _ := cfg.Params.Get(wire.ParamLeaseCredit); l != bulk.Credit {
		t.Fatalf("lease credit %d", l)
	}
}
