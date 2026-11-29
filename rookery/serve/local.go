package serve

import (
	"context"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"
)

// LocalFacet is the facet only the local socket publishes: this server's
// own state, for `rookery server status` and `doctor` on the server. It
// is not an interface of the hub; nothing outside the CLI on the same
// machine depends on it.
const LocalFacet = "rookery.local"

func (s *Server) localFacet() *node.Facet {
	b := node.NewFacet(LocalFacet, "1.0.0")
	st := b.Struct("Status",
		node.Field("leader", node.Bool),
		node.Field("linked", node.Bool),
		node.Field("revision", node.Uint),
		node.Field("commits", node.Uint),
		node.Field("version", node.String),
		node.OptionalField("leaderSince", node.Timestamp))
	b.Service("Local").Method("status", node.Unit, st, func(ctx context.Context, call *session.ServerCall) (any, error) {
		v := s.Status()
		out := value.Struct{0: v.Leader, 1: v.Linked, 2: v.Revision, 3: uint64(v.Commits), 4: s.o.Version}
		if !v.Since.IsZero() {
			out[5] = v.Since
		}
		return out, nil
	}, node.Idempotent())
	return b.MustBuild()
}
