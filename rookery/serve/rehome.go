package serve

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/hosts"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// rehomeHosts tells every host this server's own address after a restore
// with --keep-address, so that the fallback to the server's old address
// is dropped once a host is home. The file the restore wrote holds the
// address; it goes when every host has answered.
func (s *Server) rehomeHosts(ctx context.Context) {
	if s.o.RehomeFile == "" {
		return
	}
	every := s.o.RehomeEvery
	if every == 0 {
		every = 2 * time.Second
	}
	done := map[string]bool{}
	for {
		b, err := os.ReadFile(s.o.RehomeFile)
		if errors.Is(err, os.ErrNotExist) {
			if !waitRehome(ctx, every) {
				return
			}
			continue
		}
		if err != nil {
			s.log.Warn("cannot read the hosts' new hub address", "file", s.o.RehomeFile, "err", err)
			if !waitRehome(ctx, every) {
				return
			}
			continue
		}
		url := strings.TrimSpace(string(b))
		ctrl := s.controller()
		if ctrl == nil || url == "" {
			if !waitRehome(ctx, every) {
				return
			}
			continue
		}
		handle := ctrl.NodeHandle()
		if handle == nil {
			if !waitRehome(ctx, every) {
				return
			}
			continue
		}
		list, err := allHosts(ctx, s.o.State)
		if err != nil {
			s.log.Warn("cannot list the hosts to tell them the new hub address", "err", err)
			if !waitRehome(ctx, every) {
				return
			}
			continue
		}
		sess := handle.Session()
		everyone := true
		for _, x := range list {
			id := hosts.NodeID(x.ID)
			if done[id] {
				continue
			}
			st, _, ok := ctrl.Node(id)
			if !ok || st != "connected" {
				everyone = false
				continue
			}
			f := sess.PeerFacet(id)
			if f == nil {
				everyone = false
				continue
			}
			t := sval.New(f)
			in := t.MustStruct("SetHub", map[string]any{"primary": url, "fallbacks": []any{}})
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			_, err := handle.Call(cctx, id, "Host.setHub", in)
			cancel()
			if err != nil {
				everyone = false
				s.log.Warn("cannot tell a host the new hub address", "host", x.Name, "err", err)
				continue
			}
			done[id] = true
			s.log.Info("a host reaches this server at its new address", "host", x.Name)
		}
		if everyone {
			if err := os.Remove(s.o.RehomeFile); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.log.Warn("cannot remove the hosts' new hub address marker", "file", s.o.RehomeFile, "err", err)
			}
			return
		}
		if !waitRehome(ctx, every) {
			return
		}
	}
}

func waitRehome(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
