package services

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"slices"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
)

// DockerFeature is the feature a host needs for services.
const DockerFeature = "docker/engine"

// HostTimeout bounds a call to a host that does not stream.
const HostTimeout = 30 * time.Second

// hostConn is a host's rookeryd as the hub reaches it, with its facet's
// types.
type hostConn struct {
	n    *node.Node
	host api.Host
	node string
	t    *sval.Types
}

// dial finds a host's rookeryd at the hub and checks it can run services.
func dial(ctx context.Context, d facet.Deps, h api.Host) (*hostConn, error) {
	n, err := d.HubNode()
	if err != nil {
		return nil, err
	}
	id := hosts.NodeID(h.ID)
	var pf *schema.Facet
	if s := n.Session(); s != nil {
		pf = s.PeerFacet(id)
	}
	if pf == nil {
		return nil, api.Fail(14, "services.host_offline", h.Name+"'s rookeryd is not connected")
	}
	if !hasMethod(pf, "Docker", "deploy") {
		return nil, api.Fail(9, "services.rookeryd_old", h.Name+"'s rookeryd predates services: update it with rookery host update "+h.Name)
	}
	return &hostConn{n: n, host: h, node: id, t: sval.New(pf)}, nil
}

func hasMethod(f *schema.Facet, service, method string) bool {
	for _, s := range f.Services {
		if s.Name == service {
			for _, m := range s.Methods {
				if m.Name == method {
					return true
				}
			}
		}
	}
	return false
}

// meshAddress is the host's address on the mesh, from its own certificate,
// or "" when it can't say.
func (h *hostConn) meshAddress(ctx context.Context) string {
	out, err := h.call(ctx, "Mesh.status", nil)
	if err != nil {
		return ""
	}
	f, err := h.t.Fields("MeshStatus", out)
	if err != nil {
		return ""
	}
	a := sval.String(f, "address")
	if p, err := netip.ParsePrefix(a); err == nil {
		return p.Addr().String()
	}
	if ad, err := netip.ParseAddr(a); err == nil {
		return ad.String()
	}
	return ""
}

// call calls a method of the host that answers once.
func (h *hostConn) call(ctx context.Context, method string, in any) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, HostTimeout)
	defer cancel()
	out, err := h.n.Call(ctx, h.node, method, in)
	return out, h.wire(err)
}

// stream calls a method of the host that streams LogItems, handing each
// to f as level and text with its fields.
func (h *hostConn) stream(ctx context.Context, method string, in any, f func(level, text string, fields map[string]any) error) error {
	cc, err := h.n.Open(ctx, h.node, method, in, bulk.CallOptions())
	if err != nil {
		return h.wire(err)
	}
	for {
		v, err := cc.Recv(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if werr := cc.Wait(ctx); werr != nil {
				return h.wire(werr)
			}
			return h.wire(err)
		}
		li, err := h.t.Fields("LogItem", v)
		if err != nil {
			return err
		}
		fields, _ := sval.ValuesIn(h.t, li["fields"])
		if err := f(h.t.EnumName(li["level"]), sval.String(li, "text"), fields); err != nil {
			return err
		}
	}
	return h.wire(cc.Wait(ctx))
}

// wire says what went wrong talking to a host, keeping its code.
func (h *hostConn) wire(err error) error {
	if err == nil {
		return nil
	}
	var se *session.Error
	if errors.As(err, &se) {
		switch se.Code {
		case status.Unavailable:
			return api.Fail(14, "services.host_offline", h.host.Name+"'s rookeryd is not connected: "+se.Message)
		case status.FailedPrecondition:
			return api.Fail(9, "services.host", h.host.Name+": "+se.Message)
		}
		return api.Fail(uint64(se.Code), "services.host", h.host.Name+": "+se.Message)
	}
	return err
}

// features are the features the host's last good apply applied.
func (h *hostConn) features(ctx context.Context) ([]string, error) {
	out, err := h.call(ctx, "Host.status", nil)
	if err != nil {
		return nil, err
	}
	st, err := h.t.Fields("HostStatus", out)
	if err != nil {
		return nil, err
	}
	var fs []string
	for _, x := range sval.List(st, "features") {
		if s, ok := x.(string); ok {
			fs = append(fs, s)
		}
	}
	return fs, nil
}

// ready checks the host has docker/engine applied.
func (h *hostConn) ready(ctx context.Context) error {
	fs, err := h.features(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(fs, DockerFeature) {
		return api.Fail(9, "services.no_docker", h.host.Name+" does not have docker/engine applied: add it to its profile and apply it")
	}
	return nil
}
