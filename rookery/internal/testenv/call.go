package testenv

import (
	"context"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/mem"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Call calls a method of a facet as a client, building the input from the
// types of the facet the peer published; a facet it does not see is
// not_found.
func (e *Env) Call(n *node.Node, facet, method string, in func(t *sval.Types) any) (any, error) {
	ctx, cancel := context.WithTimeout(e.Ctx, 15*time.Second)
	defer cancel()
	var v any
	pf := n.Session().PeerFacet(facet)
	if pf == nil {
		return nil, &session.Error{Code: status.NotFound, Message: "no facet " + facet}
	}
	if in != nil {
		v = in(sval.New(pf))
	}
	return n.Call(ctx, facet, method, v)
}

// Types are the types of a facet a client sees.
func Types(n *node.Node, facet string) *sval.Types { return sval.New(n.Session().PeerFacet(facet)) }

// Actor is who the calls of a Direct facet act for; set it between calls.
type Actor struct {
	mu sync.Mutex
	a  rk.Actor
}

// Set changes the actor.
func (x *Actor) Set(a rk.Actor) { x.mu.Lock(); x.a = a; x.mu.Unlock() }

// Get is the actor now: the Caller of a facet's Deps.
func (x *Actor) Get(context.Context, *session.ServerCall) rk.Actor {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.a
}

// Direct serves facets on a node of their own and connects a client to it
// over memory, with no hub, for tests of who may call what.
func (e *Env) Direct(fs ...*node.Facet) *node.Node {
	e.T.Helper()
	srv := node.New(node.Options{ID: "rookery"})
	for _, f := range fs {
		if _, err := srv.Add(e.Ctx, f); err != nil {
			e.T.Fatal(err)
		}
	}
	c, s := mem.Pipe(mem.Options{})
	go func() { _ = srv.Serve(e.Ctx, s, nil) }()
	client := node.New(node.Options{})
	if err := client.Connect(e.Ctx, c, false); err != nil {
		e.T.Fatal(err)
	}
	e.T.Cleanup(client.Close)
	return client
}
