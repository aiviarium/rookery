package serve

import (
	"context"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

// LocalFacet is the facet only the local socket publishes (rookery.local).
const LocalFacet = "rookery.local"

func (s *Server) localFacet() (*node.Facet, error) {
	t := sval.New(conform.Facet(interfaces.Local, LocalFacet))
	return conform.Bind(interfaces.Local, LocalFacet, map[string]session.Handler{
		"Local.status": session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			v := s.Status()
			out := map[string]any{"leader": v.Leader, "linked": v.Linked, "revision": v.Revision,
				"commits": uint64(v.Commits), "version": s.o.Version}
			if !v.Since.IsZero() {
				out["leaderSince"] = v.Since
			}
			return t.Struct("Status", out)
		}),
	})
}
