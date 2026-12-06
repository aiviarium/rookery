//go:build linux

package hostd

import (
	"context"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

// offerUses offers the service, on its own node, a facet for each facet of
// the hub that implements an interface its definition declares, under the
// hub facet's own name. The service calls it as the host's node, through
// the hub link.
func (s *service) offerUses(ctx context.Context, n *node.Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.node != n {
		return
	}
	want := s.usesWant()
	for name := range s.offered {
		if _, ok := want[name]; ok {
			continue
		}
		if err := n.Remove(ctx, name); err != nil {
			s.d.log.Warn("a hub facet cannot be withdrawn from a service", "feature", s.a.id(), "facet", name, "err", err)
			continue
		}
		delete(s.offered, name)
		s.d.log.Info("a service may no longer call a hub facet", "feature", s.a.id(), "facet", name)
	}
	for name, f := range want {
		def := f.Clone()
		def.ID = 0
		key, err := def.CanonicalBytes()
		if err != nil {
			s.d.log.Warn("a hub facet does not encode", "facet", name, "err", err)
			continue
		}
		if s.offered[name] == string(key) {
			continue
		}
		nf, err := s.hubRelayFacet(def)
		if err != nil {
			s.d.log.Warn("a hub facet cannot be relayed", "facet", name, "err", err)
			continue
		}
		if _, err := n.Add(ctx, nf); err != nil {
			s.d.log.Warn("a hub facet cannot be offered to a service", "feature", s.a.id(), "facet", name, "err", err)
			continue
		}
		s.offered[name] = string(key)
		s.d.log.Info("a service may call a hub facet", "feature", s.a.id(), "facet", name)
	}
}

// offerUsesAll offers every running service the hub facets it may call
// again, after the hub's schema changed or the link came back.
func (d *Daemon) offerUsesAll(ctx context.Context) {
	d.svcs.mu.Lock()
	list := make([]*service, 0, len(d.svcs.running))
	for _, s := range d.svcs.running {
		list = append(list, s)
	}
	d.svcs.mu.Unlock()
	for _, s := range list {
		s.mu.Lock()
		n := s.node
		s.mu.Unlock()
		if n != nil {
			s.offerUses(ctx, n)
		}
	}
}

// usesWant is the hub facets that implement an interface the service
// declares, by the hub facet's name.
func (s *service) usesWant() map[string]*schema.Facet {
	uses := s.a.f.Service.Uses
	if len(uses) == 0 {
		return nil
	}
	s.d.mu.Lock()
	hub := s.d.hub
	s.d.mu.Unlock()
	if hub == nil {
		return nil
	}
	ss := hub.Session()
	if ss == nil {
		return nil
	}
	ps := ss.PeerSchema()
	if ps == nil {
		return nil
	}
	sc := ps.Schema()
	return usesWantFrom(sc, uses, s.d.Node())
}

// usesWantFrom picks the hub facets that implement a declared use. An
// interface a service may call from Rookery itself is offered only from this
// host, never a facet of another host that implements the same interface.
func usesWantFrom(sc *schema.Schema, uses []string, own string) map[string]*schema.Facet {
	named := hubInterfaces(sc)
	want := map[string]*schema.Facet{}
	for i := range sc.Facets {
		f := &sc.Facets[i]
		e, ok := named[string(f.Implements)]
		if !ok {
			continue
		}
		for _, u := range uses {
			if !usesMatch(u, e[0], e[1]) {
				continue
			}
			if plugindef.ServiceUsable(e[0]) && f.Name != own+"."+strings.TrimPrefix(e[0], "rookery.") {
				continue
			}
			want[f.Name] = f
			break
		}
	}
	return want
}

// hubInterfaces reads the hub's sparrow.interfaces annotation: an
// interface hash mapped to its name and version.
func hubInterfaces(sc *schema.Schema) map[string][2]string {
	out := map[string][2]string{}
	if sc == nil {
		return out
	}
	raw, ok := sc.Annotations[compat.InterfacesAnnotation]
	if !ok || raw.IsNull() {
		return out
	}
	tree, err := cbor.Decode(raw, cbor.Options{})
	if err != nil {
		return out
	}
	m, ok := tree.(cbor.Map)
	if !ok {
		return out
	}
	for _, p := range m {
		h, ok := p.Key.([]byte)
		if !ok {
			continue
		}
		pair, ok := p.Value.([]any)
		if !ok || len(pair) != 2 {
			continue
		}
		name, ok1 := pair[0].(string)
		version, ok2 := pair[1].(string)
		if ok1 && ok2 {
			out[string(h)] = [2]string{name, version}
		}
	}
	return out
}

// usesMatch reports whether a hub facet's interface is the one a use names:
// the same name, and the same major version when the use gives one.
func usesMatch(use, name, version string) bool {
	want, major, hasMajor := strings.Cut(use, "@")
	if want != name {
		return false
	}
	if !hasMajor {
		return true
	}
	if i := strings.IndexByte(version, '.'); i >= 0 {
		version = version[:i]
	}
	return major == version
}

// hubRelayFacet is def with every method passed on to the hub.
func (s *service) hubRelayFacet(def *schema.Facet) (*node.Facet, error) {
	b := node.NewFacet(def.Name, def.Version)
	svc := b.Service("relay")
	for i := range def.Services {
		for j := range def.Services[i].Methods {
			mt := &def.Services[i].Methods[j]
			h := &hubRelay{s: s, facet: def.Name}
			svc.RawMethod(def.Services[i].Name+"."+mt.Name, node.Unit, node.Unit, h, node.MethodID(mt.ID))
		}
	}
	nf, err := b.Build()
	if err != nil {
		return nil, err
	}
	nf.Def = *def
	return nf, nil
}

// hubRelay passes a call from a service on to the hub, as the host's node
// (sparrow.hub.forwarding), with the call's context, deadline and credit.
type hubRelay struct {
	s     *service
	facet string
}

func (r *hubRelay) ServeCall(ctx context.Context, c *session.ServerCall) {
	fail := func(err error) {
		if !c.Notification() {
			_ = c.Fail(err)
		}
	}
	r.s.d.mu.Lock()
	hub := r.s.d.hub
	r.s.d.mu.Unlock()
	if hub == nil {
		fail(session.Errorf(status.Unavailable, "the host is not connected to the hub"))
		return
	}
	ss := hub.Session()
	if ss == nil {
		fail(session.Errorf(status.Unavailable, "the host is not connected to the hub"))
		return
	}
	pf := ss.PeerFacet(r.facet)
	if pf == nil {
		fail(session.Errorf(status.Unavailable, "the hub does not offer %s now", r.facet))
		return
	}
	md := wire.Metadata{}
	if cc, ok := c.CallContext(); ok {
		md.SetContext(cc)
	}
	req := session.ForwardRequest(c, pf.ID, md)
	if c.Notification() {
		_ = ss.NotifyRaw(req)
		return
	}
	if deadline, ok := c.Deadline(); ok {
		md.SetDeadline(uint64(max(time.Until(deadline).Milliseconds(), 1)))
	}
	md.SetCredit(c.CallerCredit())
	req.Metadata = md
	out, err := ss.OpenRaw(context.WithoutCancel(ctx), req, &session.CallOptions{ManualCredit: true})
	if err != nil {
		code := session.Code(err)
		if code != status.MessageTooLarge && code != status.ResourceExhausted {
			code = status.Unavailable
		}
		fail(session.Errorf(code, "cannot reach the hub: %v", err))
		return
	}
	_ = session.Relay(ctx, c, out)
}
