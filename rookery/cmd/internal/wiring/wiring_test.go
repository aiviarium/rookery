package wiring_test

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/cmd/internal/wiring"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/internal/platformshim"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

// The read-only rookery.hosts on the extension host's pipe: a plugin lists
// hosts only with hosts:view, and cannot change them.
func TestPipeHostsNeedHostsView(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p := platformshim.New(statetest.New(t))
	if _, err := p.Users().Seen(ctx, "user:ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Hosts().Create(ctx, rk.Host{Name: "web-1", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
	// The principal names the plugin: "with" has hosts:view, "bare" none.
	caller := func(_ context.Context, call *session.ServerCall) rk.Actor {
		pr, _ := call.Principal()
		a := rk.Actor{Plugin: pr, Principal: "user:ada"}
		if pr == "with" {
			a.Permissions = []string{"hosts:view"}
		}
		return a
	}
	fs, err := wiring.PipeFacets(p, nil, nil, caller, &wiring.Nodes{})
	if err != nil {
		t.Fatal(err)
	}
	srv := node.New(node.Options{ID: "rookery"})
	var f *node.Facet
	for _, x := range fs {
		if x.Def.Name == hosts.Name {
			f = x
		}
		if _, err := srv.Add(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	if f == nil {
		t.Fatal("the pipe serves no rookery.hosts")
	}
	c, s := mem.Pipe(mem.Options{})
	go func() { _ = srv.Serve(ctx, s, nil) }()
	client := node.New(node.Options{})
	if err := client.Connect(ctx, c, false); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ht := sval.New(&f.Def)
	call := func(plugin, method string, in any) (any, error) {
		o := &session.CallOptions{Metadata: wire.Metadata{}}
		o.Metadata.SetPrincipal(plugin)
		cc, err := client.Open(ctx, hosts.Name, method, in, o)
		if err != nil {
			return nil, err
		}
		return cc.Response(ctx)
	}
	q := ht.MustStruct("HostQuery", map[string]any{"types": []any{}, "states": []any{}, "labels": map[string]any{}})
	if _, err := call("bare", "Hosts.list", q); session.Code(err) != status.PermissionDenied {
		t.Fatalf("a plugin without hosts:view listed hosts: %v", err)
	}
	res, err := call("with", "Hosts.list", q)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := ht.Fields("HostPage", res)
	if hs := sval.List(page, "hosts"); len(hs) != 1 {
		t.Fatalf("hosts: %v", page)
	}
	if _, err := call("with", "Hosts.remove", nil); err == nil {
		t.Fatal("the view removed a host")
	}
}
