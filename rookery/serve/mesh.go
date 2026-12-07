package serve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/rk"
)

// MeshOptions turn on the mesh's certificate authority.
type MeshOptions struct {
	Config authority.Config
	// BlocklistFile is the control host's blocklist, which its mesh
	// daemon reloads when it changes; "" writes none.
	BlocklistFile string
	// Poll is how often the distributor looks for hosts that came online;
	// 2 s by default.
	Poll time.Duration
	// ConfirmWithin is how long a host keeps a pushed configuration
	// without Mesh.confirm; 60 s by default.
	ConfirmWithin time.Duration
}

// Mesh is the mesh's authority, or nil.
func (s *Server) Mesh() *authority.Authority {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mesh
}

func (s *Server) loadMesh(ctx context.Context) error {
	if s.o.Mesh == nil {
		// A server without a mesh keeps no mesh CA key: one that removed
		// its mesh drops the online CA's key it kept.
		if gone, err := s.o.State.Secrets().Delete(ctx, rk.SecretKey{Namespace: authority.Namespace, Name: authority.SecretCAKey}); err != nil {
			s.log.Warn("cannot remove the mesh's online CA key", "err", err)
		} else if gone {
			s.log.Info("removed the online CA key of the mesh this server no longer has")
		}
		return nil
	}
	cfg := s.o.Mesh.Config
	if cfg.Log == nil {
		cfg.Log = s.log
	}
	if cfg.HostLink == nil {
		cfg.HostLink = s.hostLink
	}
	a, err := authority.Load(ctx, s.o.State, cfg)
	if err != nil {
		return err
	}
	if err := a.Sweep(ctx); err != nil {
		s.log.Warn("cannot sweep the invites' certificates", "err", err)
	}
	s.mu.Lock()
	s.mesh = a
	s.mu.Unlock()
	return nil
}

// hostLink makes a host's hub link and has the controller put it in the
// hub's document.
func (s *Server) hostLink(ctx context.Context, id [16]byte) ([]byte, error) {
	l, err := ensureLink(ctx, s.o.State, authority.HostNode(id))
	if err != nil {
		return nil, err
	}
	if c := s.controller(); c != nil {
		c.Kick()
	}
	return l.Credential, nil
}

// distribute sends the blocklist everywhere it is needed while this server
// runs: the control host's file, and every connected host's Nebula.
func (s *Server) distribute(ctx context.Context) {
	a := s.Mesh()
	if a == nil {
		return
	}
	mo := s.o.Mesh
	poll, within := mo.Poll, mo.ConfirmWithin
	if poll == 0 {
		poll = 2 * time.Second
	}
	if within == 0 {
		within = 60 * time.Second
	}
	sub := a.Subscribe(ctx)
	t := time.NewTicker(poll)
	defer t.Stop()
	var fileHash string
	ps := &pushes{done: map[string]string{}, busy: map[string]bool{}, retry: map[string]time.Time{}}
	for {
		hc, err := a.HostConfig(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.log.Warn("cannot compute the hosts' mesh configuration", "err", err)
		} else {
			h := configHash(hc)
			if mo.BlocklistFile != "" && h != fileHash {
				if err := writeBlocklist(mo.BlocklistFile, hc.Blocklist); err != nil {
					s.log.Error("cannot write the control host's blocklist", "file", mo.BlocklistFile, "err", err)
				} else {
					fileHash = h
				}
			}
			s.pushHosts(ctx, hc, h, within, ps)
		}
		select {
		case <-ctx.Done():
			return
		case <-sub:
		case <-t.C:
		}
	}
}

func configHash(hc *authority.HostConfig) string {
	h := sha256.New()
	for _, f := range hc.Blocklist {
		h.Write([]byte(f + "\n"))
	}
	for _, c := range hc.CAs {
		h.Write(c)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func writeBlocklist(path string, fps []string) error {
	old, err := os.ReadFile(path)
	if err == nil && string(old) == string(nebcfg.FormatBlocklist(fps)) {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return config.WriteFile(path, nebcfg.FormatBlocklist(fps), 0o644)
}

// pushes is what the distributor pushed to the hosts.
type pushes struct {
	mu    sync.Mutex
	done  map[string]string    // host node → hash of what it confirmed
	busy  map[string]bool      // a push waits for the host to reach the hub
	retry map[string]time.Time // after a revert: not before then
}

// pushHosts configures every connected host whose configuration is not
// current, each in its own goroutine since a push waits for the host to
// reach the hub over its new configuration.
func (s *Server) pushHosts(ctx context.Context, hc *authority.HostConfig, h string, within time.Duration, ps *pushes) {
	ctrl := s.controller()
	if ctrl == nil {
		return
	}
	n := ctrl.NodeHandle()
	if n == nil {
		return
	}
	hosts, err := allHosts(ctx, s.o.State)
	if err != nil {
		s.log.Warn("cannot list the hosts", "err", err)
		return
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	for _, x := range hosts {
		id := authority.HostNode(x.ID)
		if ps.busy[id] {
			continue // a push waits for its confirm
		}
		st, _, ok := ctrl.Node(id)
		if !ok || st != "connected" {
			delete(ps.done, id)
			continue
		}
		if ps.done[id] == h || time.Now().Before(ps.retry[id]) {
			continue
		}
		ps.busy[id] = true
		go func(name string) {
			err := pushHost(ctx, n, id, hc, within)
			ps.mu.Lock()
			defer ps.mu.Unlock()
			delete(ps.busy, id)
			switch {
			case err == nil:
				ps.done[id] = h
				delete(ps.retry, id)
				s.log.Info("pushed the mesh configuration", "host", name, "revision", hc.Revision, "blocklist", len(hc.Blocklist))
			case errors.Is(err, errNotReached):
				ps.retry[id] = time.Now().Add(5 * within)
				s.log.Warn("a host did not reach the hub over its new mesh configuration; it reverts to the one before", "host", name, "revision", hc.Revision, "err", err)
			default:
				ps.retry[id] = time.Now().Add(within)
				s.log.Warn("cannot push the mesh configuration to a host", "host", name, "err", err)
			}
		}(x.Name)
	}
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

// errNotReached is a host that had not reached the hub over its new
// configuration before its revert window ended.
var errNotReached = errors.New("the host did not reach the hub over the new configuration in time")

// pushHost calls Mesh.configure on a host, then Mesh.confirm. rookeryd
// dials the hub afresh through Nebula after a change and takes the
// confirm only once that worked, so a confirm that succeeds proves the
// host still reaches the hub. Until the window ends it is retried; after
// that rookeryd reverts on its own.
func pushHost(ctx context.Context, n *node.Node, id string, hc *authority.HostConfig, within time.Duration) error {
	sess := n.Session()
	if sess == nil {
		return errors.New("no hub session")
	}
	f := sess.PeerFacet(id)
	if f == nil {
		return fmt.Errorf("the hub lists no facet %s", id)
	}
	t := sval.New(f)
	in, err := hostConfigValue(t, hc, within)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	_, err = n.Call(cctx, id, "Mesh.configure", in)
	cancel()
	if err != nil {
		return fmt.Errorf("configure: %w", err)
	}
	if within <= 0 {
		return nil
	}
	// Leave a margin so a confirm in flight does not race the revert.
	end := time.Now().Add(within - within/10)
	poll := min(within/20, time.Second)
	var last error
	for {
		wait := time.Until(end)
		if wait <= 0 {
			return fmt.Errorf("%w: %v", errNotReached, last)
		}
		cctx, cancel := context.WithTimeout(ctx, wait)
		_, err := n.Call(cctx, id, "Mesh.confirm", hc.Revision)
		cancel()
		switch {
		case err == nil:
			return nil
		case ctx.Err() != nil:
			return ctx.Err()
		case session.Code(err) == status.NotFound:
			// Nothing waits any more: reverted, or a newer push came.
			return fmt.Errorf("%w: %v", errNotReached, err)
		}
		last = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

func hostConfigValue(t *sval.Types, hc *authority.HostConfig, within time.Duration) (value.Struct, error) {
	cas, bl, lhs, fw := []any{}, []any{}, []any{}, []any{}
	for _, c := range hc.CAs {
		cas = append(cas, c)
	}
	for _, f := range hc.Blocklist {
		b, err := hex.DecodeString(f)
		if err != nil {
			return nil, err
		}
		bl = append(bl, b)
	}
	for _, l := range hc.Lighthouses {
		pub := []any{}
		for _, p := range l.Public {
			pub = append(pub, p)
		}
		v, err := t.Struct("Lighthouse", map[string]any{"overlay": l.Overlay, "public": pub})
		if err != nil {
			return nil, err
		}
		lhs = append(lhs, v)
	}
	for _, r := range hc.Firewall {
		if r.Proto == "icmp" {
			continue // Nebula always lets the host answer ICMP Rookery sends
		}
		groups := []any{}
		for _, g := range r.Groups {
			groups = append(groups, g)
		}
		fr := map[string]any{"port": r.Port, "groups": groups}
		if r.Proto == "tcp" || r.Proto == "udp" {
			fr["protocol"] = t.Enum("Protocol." + r.Proto)
		}
		v, err := t.Struct("FirewallRule", fr)
		if err != nil {
			return nil, err
		}
		fw = append(fw, v)
	}
	names := map[string]any{}
	for k, v := range hc.Names {
		names[k] = v
	}
	return t.Struct("MeshConfig", map[string]any{"revision": hc.Revision, "caCertificates": cas, "blocklist": bl,
		"lighthouses": lhs, "firewall": fw, "mtu": uint64(hc.MTU), "confirmWithinMs": uint64(within.Milliseconds()), "names": names})
}

func ensureLink(ctx context.Context, p rk.State, nodeID string) (rk.HubLink, error) {
	if !strings.HasPrefix(nodeID, "host.") {
		return rk.HubLink{}, fmt.Errorf("%s is not a host's node", nodeID)
	}
	return hubctl.EnsureLink(ctx, p, nodeID)
}
