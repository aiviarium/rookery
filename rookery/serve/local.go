package serve

import (
	"context"
	"errors"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hosts"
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
		"Local.enrolNest": session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			return s.enrolNest(ctx, t, call)
		}),
	})
}

// enrolNest adds this server as a nest of its own (`rookery server
// install --nest`). The host gets a hub link and a profile, but no mesh
// certificate or address: its rookeryd runs beside the server's own
// Nebula, as the control host.
func (s *Server) enrolNest(ctx context.Context, t *sval.Types, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := t.Fields("NestRequest", in)
	if err != nil {
		return nil, err
	}
	a := s.Mesh()
	if a == nil {
		return nil, &session.Error{Code: status.FailedPrecondition, Message: "this server has no mesh"}
	}
	hub, err := a.Config().Hub()
	if err != nil {
		return nil, &session.Error{Code: status.FailedPrecondition, Message: "the hub's address is not known yet: " + err.Error()}
	}
	var features []string
	for _, v := range sval.List(r, "features") {
		if f, _ := v.(string); f != "" {
			features = append(features, f)
		}
	}
	h, err := hosts.Add(ctx, s.Deps(), hosts.Draft{Name: sval.String(r, "name"), Type: api.HostNest, Features: features, By: "local"})
	var p *hosts.Problem
	if errors.As(err, &p) {
		return nil, &session.Error{Code: p.Code, Message: p.Message}
	}
	if err != nil {
		return nil, err
	}
	cred, err := s.hostLink(ctx, h.ID)
	if err != nil {
		_ = s.o.Platform.Hosts().Remove(ctx, h.ID)
		return nil, err
	}
	s.log.Info("this server is a nest of its own", "host", h.Name, "node", hosts.NodeID(h.ID))
	return t.Struct("Nest", map[string]any{"id": value.UUID(h.ID), "hub": hub.URL, "pin": hub.Pin, "credential": cred})
}
