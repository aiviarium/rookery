package serve

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// MoveEvery is how often a server that keeps a mesh looks at how its
// hosts are moving to the edge.
const MoveEvery = 15 * time.Second

// leaveMesh moves the hosts of a server that keeps an earlier release's
// mesh to the edge: it tells each connected host the edge's hub URL, with
// its mesh address as the fallback, records which hosts have moved and why
// the others haven't, and asks the upgrade unit to remove the mesh once
// every host has moved.
func (s *Server) leaveMesh(ctx context.Context) {
	every := s.o.MoveEvery
	if every == 0 {
		every = MoveEvery
	}
	for {
		s.moveHosts(ctx)
		if !waitRehome(ctx, every) {
			return
		}
	}
}

// MeshMove answers how the hosts are moving off the mesh: nil without a
// mesh.
func (s *Server) MeshMove() *facet.MeshMove {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.move
}

func (s *Server) setMove(m *facet.MeshMove) {
	s.mu.Lock()
	s.move = m
	s.mu.Unlock()
}

func (s *Server) moveHosts(ctx context.Context) {
	a := s.Mesh()
	if a == nil {
		s.setMove(nil)
		return
	}
	hosts, err := allHosts(ctx, s.o.State)
	if err != nil {
		s.log.Warn("cannot list the hosts to move them to the edge", "err", err)
		return
	}
	m := &facet.MeshMove{Moved: []string{}, Waiting: []facet.HostWaiting{}}
	if s.o.EdgeURL == "" {
		m.Blocked = "this server has no edge address, so its hosts can't move off the mesh: set one with `rookery server edge ADDRESS`"
		for _, x := range hosts {
			m.Waiting = append(m.Waiting, facet.HostWaiting{Host: x.Name, Reason: facet.WaitingLinking})
		}
		s.setMove(m)
		return
	}
	var fallback []any
	if hub, err := a.Config().Hub(); err == nil && hub.URL != "" {
		// The host keeps base URLs: the mesh's hub without its path.
		if u, err := url.Parse(hub.URL); err == nil && u.Host != "" {
			fallback = []any{"https://" + u.Host}
		}
	}
	ctrl := s.controller()
	for _, x := range hosts {
		addHost(m, x, s.moveHost(ctx, ctrl, x, fallback))
	}
	s.setMove(m)
	if len(m.Waiting) == 0 {
		s.askRemoveMesh()
	}
}

// moveHost tells a connected host the edge's hub URL, unless it has
// linked there already, and answers whether it has moved or why not.
func (s *Server) moveHost(ctx context.Context, ctrl *hubctl.Controller, x rk.Host, fallback []any) string {
	id := authority.HostNode(x.ID)
	if ctrl == nil {
		return facet.WaitingOffline
	}
	if st, _, ok := ctrl.Node(id); !ok || st != "connected" {
		return facet.WaitingOffline
	}
	handle := ctrl.NodeHandle()
	if handle == nil {
		return facet.WaitingOffline
	}
	f := handle.Session().PeerFacet(id)
	if f == nil {
		return facet.WaitingOffline
	}
	t := sval.New(f)
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := handle.Call(cctx, id, "Host.status", nil)
	if err != nil {
		s.log.Warn("cannot read a host's status to move it to the edge", "host", x.Name, "err", err)
		return facet.WaitingOffline
	}
	st, err := t.Fields("HostStatus", out)
	if err != nil {
		return facet.WaitingOffline
	}
	link, ok := st["link"]
	if !ok || link == nil {
		// Its daemon is older than links over the edge: hosts.Agents
		// updates it.
		return facet.WaitingBehind
	}
	lf, err := t.Fields("HostLink", link)
	if err != nil {
		return facet.WaitingBehind
	}
	if sameHub(sval.String(lf, "hub"), s.o.EdgeURL) {
		return ""
	}
	in := t.MustStruct("SetHub", map[string]any{"primary": s.o.EdgeURL, "fallbacks": fallback})
	if _, err := handle.Call(cctx, id, "Host.setHub", in); err != nil {
		s.log.Warn("cannot tell a host the edge's hub URL", "host", x.Name, "err", err)
		return facet.WaitingLinking
	}
	s.log.Info("told a host to link over the edge", "host", x.Name, "hub", s.o.EdgeURL)
	return facet.WaitingLinking
}

// addHost records a host as moved, or as waiting for why.
func addHost(m *facet.MeshMove, x rk.Host, why string) {
	if why == "" {
		m.Moved = append(m.Moved, x.Name)
		return
	}
	m.Waiting = append(m.Waiting, facet.HostWaiting{Host: x.Name, Reason: why})
}

// askRemoveMesh asks the upgrade unit, once, to remove the mesh, now that
// every host has moved.
func (s *Server) askRemoveMesh() {
	ch := s.o.Upgrade
	if ch == nil || !ch.Installed() {
		return
	}
	s.mu.Lock()
	asked := s.meshRemovalAsked
	s.meshRemovalAsked = true
	s.mu.Unlock()
	if asked {
		return
	}
	if st, err := ch.State(); err == nil && st != nil && !st.Ended() && time.Since(st.At) < 30*time.Minute {
		s.mu.Lock()
		s.meshRemovalAsked = false // an upgrade is under way: next pass
		s.mu.Unlock()
		return
	}
	if err := ch.Ask(upgrade.Request{ID: upgrade.NewID(), Action: upgrade.ActionRemoveMesh, By: "node:rookery"}); err != nil {
		s.log.Warn("cannot ask the upgrade unit to remove the mesh", "err", err, "fix", "systemctl status "+install.UpgradeUnit)
		return
	}
	s.log.Info("every host has moved to the edge: asked the upgrade unit to remove the mesh")
}

// sameHub reports whether two hub URLs name the same host and port.
func sameHub(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(ua.Hostname(), ub.Hostname()) && port(ua) == port(ub)
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return "443"
}
