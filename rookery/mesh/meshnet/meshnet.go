// Package meshnet runs Nebula in user space inside a process (plan section
// 6, spike 1): the CLI reaches the hub and the identity provider over the
// mesh with no TUN device, no root and no daemon. It resolves the mesh's
// stable names (hub.mesh.internal, id.mesh.internal) itself, from the
// profile, and dials TCP and QUIC through gVisor's netstack.
package meshnet

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/slackhq/nebula"
	"github.com/slackhq/nebula/config"
	"github.com/slackhq/nebula/overlay"

	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/mesh/usnet"
)

// StartTimeout bounds starting Nebula.
const StartTimeout = 30 * time.Second

// Net is one Nebula instance in user space.
type Net struct {
	profile *nebcfg.Profile
	dir     string
	cfg     *config.C
	ctl     *nebula.Control
	svc     *usnet.Service
	addr    netip.Addr
	names   map[string]netip.Addr

	mu    sync.Mutex
	files *nebcfg.Files

	// WrapPacketConn, if set, wraps every UDP socket QUIC dials over
	// (tests watch the packets with it).
	WrapPacketConn func(net.PacketConn) net.PacketConn
}

// Options configure Start.
type Options struct {
	// Files replace reading the profile's files from its directory.
	Files *nebcfg.Files
	Log   *slog.Logger
}

// Start starts Nebula for a profile whose files are in dir.
func Start(p *nebcfg.Profile, dir string, o Options) (*Net, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	files := o.Files
	if files == nil {
		var err error
		if files, err = p.Read(dir); err != nil {
			return nil, err
		}
	}
	crt, err := pki.ParseCertificate(files.Cert)
	if err != nil {
		return nil, err
	}
	if len(crt.Networks()) == 0 {
		return nil, errors.New("the certificate names no overlay address")
	}
	yml, err := p.Render(files)
	if err != nil {
		return nil, err
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	cfg := config.NewC(log)
	if err := cfg.LoadString(yml); err != nil {
		return nil, fmt.Errorf("nebula's configuration: %w", err)
	}
	ctl, err := nebula.Main(cfg, false, "rookery", log, overlay.NewUserDeviceFromConfig)
	if err != nil {
		return nil, fmt.Errorf("start nebula: %w", err)
	}
	mtu := p.MTU
	if mtu == 0 {
		mtu = nebcfg.DefaultMTU
	}
	svc, err := usnet.NewWithMTU(ctl, uint32(mtu))
	if err != nil {
		ctl.Stop()
		return nil, fmt.Errorf("start nebula's netstack: %w", err)
	}
	n := &Net{profile: p, dir: dir, cfg: cfg, ctl: ctl, svc: svc, addr: crt.Networks()[0].Addr(), names: map[string]netip.Addr{}, files: files}
	for name, a := range p.Names {
		n.names[strings.ToLower(name)] = netip.MustParseAddr(a)
	}
	return n, nil
}

// Address is this machine's overlay address.
func (n *Net) Address() netip.Addr { return n.addr }

// Control is Nebula's control, for tests and status.
func (n *Net) Control() *nebula.Control { return n.ctl }

// Close stops Nebula.
func (n *Net) Close() error {
	err := n.svc.Close()
	_ = n.svc.Wait()
	return err
}

// Reload applies a new blocklist, or new files, as SIGHUP does for the
// daemon. A nil files keeps the current ones.
func (n *Net) Reload(files *nebcfg.Files, blocklist []string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	f := *n.files
	if files != nil {
		f = *files
	}
	if blocklist != nil {
		f.Blocklist = blocklist
	}
	yml, err := n.profile.Render(&f)
	if err != nil {
		return err
	}
	r := n.cfg.ReloadConfigString(yml)
	if r.Err != nil {
		return r.Err
	}
	if r.Failed {
		return errors.New("nebula refused part of the new configuration; see its log")
	}
	n.files = &f
	return nil
}

// Resolve gives the overlay address of a mesh name or an address.
func (n *Net) Resolve(host string) (netip.Addr, error) {
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		return a, nil
	}
	if a, ok := n.names[strings.ToLower(strings.TrimSuffix(host, "."))]; ok {
		return a, nil
	}
	return netip.Addr{}, fmt.Errorf("%s is not a name on the mesh (known: %s)", host, strings.Join(n.Names(), ", "))
}

// Names are the names it resolves.
func (n *Net) Names() []string {
	var out []string
	for k := range n.names {
		out = append(out, k)
	}
	return out
}

// Covers reports whether host is on the mesh: a mesh name, or an address
// in the certificate's network.
func (n *Net) Covers(host string) bool {
	a, err := n.Resolve(host)
	if err != nil {
		return false
	}
	crt, err := pki.ParseCertificate(n.files.Cert)
	if err != nil {
		return false
	}
	for _, p := range crt.Networks() {
		if p.Masked().Contains(a) {
			return true
		}
	}
	return false
}

func (n *Net) resolveAddr(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	a, err := n.Resolve(host)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(a.String(), port), nil
}

// DialContext dials TCP over the mesh.
func (n *Net) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	ra, err := n.resolveAddr(addr)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(network, "tcp") {
		network = "tcp4"
		if a, _ := netip.ParseAddrPort(ra); a.Addr().Is6() {
			network = "tcp6"
		}
	}
	return n.svc.DialContext(ctx, network, ra)
}

// Listen listens on TCP on the overlay, at :port.
func (n *Net) Listen(port int) (net.Listener, error) {
	return n.svc.Listen("tcp", fmt.Sprintf(":%d", port))
}

// ListenUDP is an unconnected UDP socket on the overlay.
func (n *Net) ListenUDP(port int) (net.PacketConn, error) {
	return n.svc.ListenUDP(uint16(port))
}

// DialQUIC opens a QUIC connection over the mesh, for WebTransport's
// DialAddr. Its UDP socket closes with the connection.
func (n *Net) DialQUIC(ctx context.Context, addr string, tc *tls.Config, qc *quic.Config) (*quic.Conn, error) {
	ra, err := n.resolveAddr(addr)
	if err != nil {
		return nil, err
	}
	ua, err := net.ResolveUDPAddr("udp", ra)
	if err != nil {
		return nil, err
	}
	// A socket connected to the peer: gVisor picks its source address from
	// the route then, which an unbound socket does not get.
	uc, err := n.svc.DialContext(ctx, "udp4", ra)
	if err != nil {
		return nil, err
	}
	pc, ok := uc.(net.PacketConn)
	if !ok {
		_ = uc.Close()
		return nil, errors.New("meshnet: the netstack's UDP socket is not a PacketConn")
	}
	if n.WrapPacketConn != nil {
		pc = n.WrapPacketConn(pc)
	}
	c, err := quic.DialEarly(ctx, pc, ua, tc, qc)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	go func() { <-c.Context().Done(); _ = pc.Close() }()
	return c, nil
}

// Transport is an HTTP transport over the mesh with tc for TLS.
func (n *Net) Transport(tc *tls.Config) *http.Transport {
	return &http.Transport{DialContext: n.DialContext, TLSClientConfig: tc, TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2: true, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second}
}

// WaitReachable dials addr until it answers or the deadline passes: the
// first dial waits for Nebula's handshake with the lighthouse and the peer.
func (n *Net) WaitReachable(ctx context.Context, addr string, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var last error
	for {
		dctx, dc := context.WithTimeout(ctx, 3*time.Second)
		c, err := n.DialContext(dctx, "tcp", addr)
		dc()
		if err == nil {
			c.Close()
			return nil
		}
		last = err
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s did not answer over the mesh within %v (%v); is UDP to the lighthouse (%s) open?", addr, limit, last, n.lighthouses())
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (n *Net) lighthouses() string {
	var out []string
	for _, l := range n.profile.Lighthouses {
		out = append(out, strings.Join(l.Public, ","))
	}
	return strings.Join(out, "; ")
}
