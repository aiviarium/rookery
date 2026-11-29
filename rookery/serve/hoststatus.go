package serve

import (
	"context"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
)

// DefaultHostStatusEvery is how often the leader records when each host's
// node was last connected at the hub, so a host's lastSeenAt outlives a
// restart of Rookery and of the hub.
const DefaultHostStatusEvery = time.Minute

// recordHostStatus records the hosts' last-seen times at once and then
// every interval, while leading. Only the leader runs it.
func (s *Server) recordHostStatus(ctx context.Context, c *hubctl.Controller) {
	every := s.o.HostStatusEvery
	if every <= 0 {
		every = DefaultHostStatusEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := s.hostStatus(ctx, c); err != nil && ctx.Err() == nil {
			s.log.Warn("cannot record the hosts' last-seen times", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) hostStatus(ctx context.Context, c *hubctl.Controller) error {
	now := time.Now().UTC()
	seen := map[[16]byte]time.Time{}
	q := api.HostQuery{Limit: 1000}
	for {
		page, err := s.o.Platform.Hosts().List(ctx, q)
		if err != nil {
			return err
		}
		for _, h := range page.Hosts {
			state, last, ok := c.Node(hosts.NodeID(h.ID))
			switch {
			case !ok:
			case state == "connected":
				seen[h.ID] = now
			case !last.IsZero():
				seen[h.ID] = last.UTC()
			}
		}
		if page.Next == "" {
			break
		}
		q.After = page.Next
	}
	_, err := s.o.Platform.Hosts().Seen(ctx, seen)
	return err
}
