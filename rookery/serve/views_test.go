package serve_test

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/viewsiface"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/internal/testenv"
)

// The hub hands out the authored view of each facet that has one: a signed-in
// administrator opens the main view and a named one of rookery.hosts,
// rookery.machines and rookery.jobs, and every action in them names a method
// the facet has. This is the message a renderer draws from.
func TestHubHandsOutTheAuthoredViews(t *testing.T) {
	e := testenv.New(t)
	e.Serve(e.ServeOptions(), true)
	cli := e.Client(testenv.AdminToken)

	open := func(facet, view string) *viewsiface.View {
		t.Helper()
		ctx, cancel := context.WithTimeout(e.Ctx, 15*time.Second)
		defer cancel()
		var id uint64
		e.Eventually("the hub offers sparrow.views and "+facet, func() bool {
			s := cli.Session()
			if s == nil || s.PeerFacet(facet) == nil {
				return false
			}
			f := s.PeerFacet(viewsiface.FacetName)
			if f == nil {
				return false
			}
			id = f.ID
			return true
		})
		req := cbor.AppendText(cbor.AppendText(cbor.AppendArrayHead(nil, 2), facet), view)
		cc, err := cli.Session().OpenRaw(ctx, session.RawRequest{FacetID: id, MethodID: viewsiface.MethodOpen, Input: req}, nil)
		if err != nil {
			t.Fatalf("open %s %q: %v", facet, view, err)
		}
		// The first message is the view as the hub holds it now.
		m, err := cc.RecvRaw(ctx)
		if err != nil {
			t.Fatalf("open %s %q: %v", facet, view, err)
		}
		item, ok := m.Message.(*wire.Item)
		if !ok {
			t.Fatalf("open %s %q: got %T, want a view", facet, view, m.Message)
		}
		u, err := viewsiface.DecodeUpdate(item.Value)
		if err != nil {
			t.Fatal(err)
		}
		if u.Tag != viewsiface.UpdateView {
			t.Fatal("the first view update is not a view")
		}
		return &u.View
	}

	for _, c := range []struct{ facet, view, title string }{
		{"rookery.hosts", "", "Hosts"},
		{"rookery.hosts", "host", "Host"},
		{"rookery.machines", "", "Machines"},
		{"rookery.machines", "machine", "Machine"},
		{"rookery.jobs", "", "Jobs"},
		{"rookery.jobs", "job", "Job"},
	} {
		if v := open(c.facet, c.view); v.Title != c.title || len(v.Body) == 0 {
			t.Errorf("%s %q: title %q with %d elements, want %q", c.facet, c.view, v.Title, len(v.Body), c.title)
		}
	}
}
