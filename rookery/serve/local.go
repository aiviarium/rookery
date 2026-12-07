package serve

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/rk"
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
	hubURL, pin, err := s.nestHub()
	if err != nil {
		return nil, &session.Error{Code: status.FailedPrecondition, Message: "the hub's address is not known yet: " + err.Error()}
	}
	var features []string
	for _, v := range sval.List(r, "features") {
		if f, _ := v.(string); f != "" {
			features = append(features, f)
		}
	}
	h, err := hosts.Add(ctx, s.Deps(), hosts.Draft{Name: sval.String(r, "name"), Type: rk.HostNest, Features: features, By: "local"})
	var p *hosts.Problem
	if errors.As(err, &p) {
		return nil, &session.Error{Code: p.Code, Message: p.Message}
	}
	if err != nil {
		return nil, err
	}
	cred, err := s.hostLink(ctx, h.ID)
	if err != nil {
		_ = s.o.State.Hosts().Remove(ctx, h.ID)
		return nil, err
	}
	s.log.Info("this server is a nest of its own", "host", h.Name, "node", hosts.NodeID(h.ID))
	return t.Struct("Nest", map[string]any{"id": value.UUID(h.ID), "hub": hubURL, "pin": pin, "credential": cred})
}

// nestHub is where this server's own nest reaches the hub: on the mesh
// while the server keeps one, else on loopback.
func (s *Server) nestHub() (string, []byte, error) {
	if a := s.Mesh(); a != nil {
		hub, err := a.Config().Hub()
		if err != nil {
			return "", nil, err
		}
		return hub.URL, hub.Pin, nil
	}
	if s.o.LocalHub == nil || s.o.HubPin == nil {
		return "", nil, errors.New("this server has neither a mesh nor a local hub address")
	}
	u, err := s.o.LocalHub()
	if err != nil {
		return "", nil, err
	}
	p, err := s.o.HubPin()
	if err != nil {
		return "", nil, err
	}
	pin, err := hex.DecodeString(p)
	if err != nil {
		return "", nil, fmt.Errorf("the hub's pin: %w", err)
	}
	return u, pin, nil
}
