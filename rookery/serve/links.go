package serve

import (
	"context"

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/rk"
)

// hostLink makes a host's hub link and has the controller put it in the
// hub's document.
func (s *Server) hostLink(ctx context.Context, id [16]byte) ([]byte, error) {
	l, err := hubctl.EnsureLink(ctx, s.o.State, hosts.NodeID(id))
	if err != nil {
		return nil, err
	}
	if c := s.controller(); c != nil {
		c.Kick()
	}
	return l.Credential, nil
}

func allHosts(ctx context.Context, p rk.State) ([]rk.Host, error) {
	var out []rk.Host
	q := rk.HostQuery{Limit: 500}
	for {
		page, err := p.Hosts().List(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Hosts...)
		if page.Next == "" {
			return out, nil
		}
		q.After = page.Next
	}
}
