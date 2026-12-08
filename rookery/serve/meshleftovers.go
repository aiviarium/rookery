package serve

import (
	"context"
	"time"

	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// MeshAskEvery is how often a server whose server.json still names an
// earlier release's mesh asks again for its removal, while an upgrade is
// under way.
const MeshAskEvery = 15 * time.Second

// meshLeftovers runs on a server whose server.json still names the mesh
// an earlier release ran: it says that hosts which had not moved off it
// need rehoming by hand, and asks the upgrade unit once to take the mesh
// away (rookery.network.mesh_leftovers.server_leftovers, late_host).
func (s *Server) meshLeftovers(ctx context.Context) {
	if !s.o.MeshLeftovers {
		return
	}
	s.log.Warn("server.json still names the mesh of an earlier release, which this release does not run: a host that had not moved off it has lost its link",
		"fix", "run `rookery host rehome --hub "+s.edgeOrHub()+"` as root on each such host")
	every := s.o.MoveEvery
	if every == 0 {
		every = MeshAskEvery
	}
	for !s.askRemoveMesh() {
		if !waitRehome(ctx, every) {
			return
		}
	}
}

func (s *Server) edgeOrHub() string {
	if s.o.EdgeURL != "" {
		return s.o.EdgeURL
	}
	if s.o.HubURL != "" {
		return s.o.HubURL
	}
	return "URL"
}

// askRemoveMesh asks the upgrade unit to remove the mesh. It reports
// whether it is done asking: asked, or there is no unit to ask; false
// while an upgrade is under way.
func (s *Server) askRemoveMesh() bool {
	ch := s.o.Upgrade
	if ch == nil || !ch.Installed() {
		return true
	}
	if st, err := ch.State(); err == nil && st != nil && !st.Ended() && time.Since(st.At) < 30*time.Minute {
		return false
	}
	if err := ch.Ask(upgrade.Request{ID: upgrade.NewID(), Action: upgrade.ActionRemoveMesh, By: "node:rookery"}); err != nil {
		s.log.Warn("cannot ask the upgrade unit to remove the mesh", "err", err, "fix", "systemctl status "+install.UpgradeUnit)
		return true
	}
	s.log.Info("asked the upgrade unit to remove the mesh of an earlier release")
	return true
}
