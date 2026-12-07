package relay

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/pires/go-proxyproto"
)

// ClientOptions configure the server's link to its relay.
type ClientOptions struct {
	Paired Paired
	// Bind is the local address the edge's listeners are on, where
	// forwarded connections and datagrams go; HubPort is the hub's port.
	Bind    string
	HubPort int
	// Ports are the TCP ports forwarded (default 80, 443 and HubPort):
	// a stream for another is refused.
	Ports []int
	// Version is the server's.
	Version string
	// Build answers the server's build for a system: its path and
	// version; ok is false when the server holds none.
	Build func(goos, arch string) (path, version string, ok bool)
	// StatusFile is where the link's status is written for rookery serve
	// ("" writes none).
	StatusFile string
	// BackoffMin and BackoffMax space the dials (default 500 ms, 30 s);
	// QUICTimeout bounds QUIC before TLS on TCP (default 5 s).
	BackoffMin, BackoffMax, QUICTimeout time.Duration
	Log                                 *slog.Logger
}

// Status is how the server's link to its relay runs, as rookery serve
// reads it.
type Status struct {
	Address   string    `json:"address"`
	Up        bool      `json:"up"`
	Since     time.Time `json:"since,omitzero"`
	Transport string    `json:"transport,omitempty"`
	Version   string    `json:"version,omitempty"`
	Error     string    `json:"error,omitempty"`
}

// ReadStatus reads the link's status file.
func ReadStatus(path string) (*Status, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Status
	return &s, json.Unmarshal(b, &s)
}

// Client keeps the server's link to its relay up.
type Client struct {
	o  ClientOptions
	mu sync.Mutex
	st Status
}

// NewClient makes a link to the paired relay.
func NewClient(o ClientOptions) *Client {
	if o.BackoffMin == 0 {
		o.BackoffMin = 500 * time.Millisecond
	}
	if o.BackoffMax == 0 {
		o.BackoffMax = 30 * time.Second
	}
	if o.QUICTimeout == 0 {
		o.QUICTimeout = 5 * time.Second
	}
	if o.HubPort == 0 {
		o.HubPort = 7443
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if len(o.Ports) == 0 {
		o.Ports = []int{80, 443, o.HubPort}
	}
	return &Client{o: o, st: Status{Address: o.Paired.Address}}
}

// Status is the link's status now.
func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st
}

func (c *Client) set(f func(*Status)) {
	c.mu.Lock()
	f(&c.st)
	st := c.st
	c.mu.Unlock()
	if c.o.StatusFile == "" {
		return
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := config.WriteFile(c.o.StatusFile, append(b, '\n'), 0o644); err != nil {
		c.o.Log.Warn("cannot write the relay link's status", "file", c.o.StatusFile, "err", err)
	}
}

// Run dials the relay and keeps the link up, dialing again after a failed
// attempt or a lost link, from BackoffMin doubling to BackoffMax with
// jitter, until ctx ends.
func (c *Client) Run(ctx context.Context) error {
	wait := c.o.BackoffMin
	for {
		start := time.Now()
		err := c.once(ctx)
		if ctx.Err() != nil {
			c.set(func(s *Status) { s.Up = false })
			return nil
		}
		msg := "the link was lost"
		if err != nil {
			msg = err.Error()
		}
		c.set(func(s *Status) { s.Up, s.Error = false, msg })
		c.o.Log.Warn("the link to the relay is down", "relay", c.o.Paired.Addr(), "err", msg)
		if time.Since(start) > time.Minute {
			wait = c.o.BackoffMin // it was up a while: start over
		}
		d := time.Duration(float64(wait) * (0.75 + rand.Float64()/2))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(d):
		}
		wait = min(wait*2, c.o.BackoffMax)
	}
}

// once runs one link until it ends.
func (c *Client) once(ctx context.Context) error {
	pin, err := tlspin.Parse(c.o.Paired.Pin)
	if err != nil {
		return err
	}
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	s, err := dialSession(dctx, c.o.Paired.Addr(), tlspin.Config(pin, ALPN), c.o.QUICTimeout)
	cancel()
	if err != nil {
		return err
	}
	defer s.Close()
	go func() {
		select {
		case <-ctx.Done():
			_ = s.Close()
		case <-s.Done():
		}
	}()
	octx, cancel := context.WithTimeout(ctx, 15*time.Second)
	ctl, err := s.OpenStream(octx)
	cancel()
	if err != nil {
		return err
	}
	if err := writeJSON(ctl, hello{Credential: c.o.Paired.Credential}); err != nil {
		return err
	}
	var w welcome
	if err := readJSON(ctl, &w); err != nil {
		return err
	}
	if w.Error != "" {
		return errors.New("the relay refused the link: " + w.Error)
	}
	c.set(func(st *Status) {
		st.Up, st.Since, st.Transport, st.Version, st.Error = true, time.Now().UTC().Truncate(time.Millisecond), s.Transport(), w.Version, ""
	})
	c.o.Log.Info("linked to the relay", "relay", c.o.Paired.Addr(), "transport", s.Transport(), "version", w.Version)
	var of *offered
	if c.o.Build != nil {
		if path, version, ok := c.o.Build(w.OS, w.Arch); ok {
			if sum := fileSHA256(path); sum != "" && sum != w.SHA256 {
				if fi, err := os.Stat(path); err == nil {
					of = &offered{offer: offer{Version: version, SHA256: sum, Size: fi.Size()}, path: path}
					if err := writeJSON(ctl, of.offer); err != nil {
						return err
					}
					c.o.Log.Info("offered the relay the server's build", "version", version)
				}
			}
		}
	}
	u := &udpForward{c: c, s: s, conns: map[netip.AddrPort]*udpConn{}}
	go u.run()
	defer u.close()
	for {
		st, err := s.AcceptStream(ctx)
		if err != nil {
			return err
		}
		go c.stream(st, of)
	}
}

// stream serves one stream the relay opened: a forwarded connection, or
// the fetch of the build offered.
func (c *Client) stream(st io.ReadWriteCloser, of *offered) {
	defer st.Close()
	var h header
	if err := readJSON(st, &h); err != nil {
		return
	}
	switch h.Kind {
	case kindTCP:
		if !slices.Contains(c.o.Ports, h.Port) {
			return
		}
		dst, err := net.DialTimeout("tcp", net.JoinHostPort(c.o.Bind, strconv.Itoa(h.Port)), 10*time.Second)
		if err != nil {
			c.o.Log.Warn("cannot reach the edge for a relayed connection", "port", h.Port, "client", h.Client, "err", err)
			return
		}
		if h.Port == c.o.HubPort {
			// The hub's listener takes PROXY headers from here, so that it
			// logs and rate-limits the client by its own address
			// (rookery.network.relay.relayed_proxy_header).
			src, err := netip.ParseAddrPort(h.Client)
			if err != nil {
				c.o.Log.Warn("a relayed connection has no client address", "client", h.Client, "err", err)
				dst.Close()
				return
			}
			hdr := proxyproto.HeaderProxyFromAddrs(2, net.TCPAddrFromAddrPort(src), dst.RemoteAddr())
			if _, err := hdr.WriteTo(dst); err != nil {
				c.o.Log.Warn("cannot write the PROXY header for a relayed connection", "client", h.Client, "err", err)
				dst.Close()
				return
			}
		}
		c.o.Log.Debug("a relayed connection", "port", h.Port, "client", h.Client)
		pipe(dst, st)
	case kindBuild:
		if of == nil {
			return
		}
		f, err := os.Open(of.path)
		if err != nil {
			return
		}
		defer f.Close()
		_, _ = io.Copy(st, io.LimitReader(f, of.Size))
	}
}

// offered is the build offered on a link, and where it is.
type offered struct {
	offer
	path string
}

// udpForward carries the hub port's datagrams: one local socket per
// client address, so the hub sees each client apart.
type udpForward struct {
	c     *Client
	s     session
	mu    sync.Mutex
	conns map[netip.AddrPort]*udpConn
}

type udpConn struct {
	c    *net.UDPConn
	last time.Time
}

func (u *udpForward) run() {
	go u.sweep()
	for {
		p, err := u.s.ReceiveDatagram(context.Background())
		if err != nil {
			return
		}
		ap, payload, err := decodeDatagram(p)
		if err != nil {
			continue
		}
		uc, err := u.conn(ap)
		if err != nil {
			continue
		}
		_, _ = uc.c.Write(payload)
	}
}

func (u *udpForward) conn(ap netip.AddrPort) (*udpConn, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if uc, ok := u.conns[ap]; ok {
		uc.last = time.Now()
		return uc, nil
	}
	raddr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(u.c.o.Bind, strconv.Itoa(u.c.o.HubPort)))
	if err != nil {
		return nil, err
	}
	c, err := net.DialUDP("udp", nil, raddr)
	if err != nil {
		return nil, err
	}
	// The hub sees this socket's address, not the client's, so the pair is
	// logged for tracing a relayed WebTransport session
	// (rookery.network.relay.relayed_datagrams).
	u.c.o.Log.Info("a relayed QUIC client", "client", ap.String(), "local", c.LocalAddr().String())
	uc := &udpConn{c: c, last: time.Now()}
	u.conns[ap] = uc
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, err := c.Read(buf)
			if err != nil {
				return
			}
			_ = u.s.SendDatagram(encodeDatagram(ap, buf[:n]))
		}
	}()
	return uc, nil
}

// sweep closes the sockets of clients idle for two minutes.
func (u *udpForward) sweep() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-u.s.Done():
			return
		case <-t.C:
		}
		u.mu.Lock()
		for ap, uc := range u.conns {
			if time.Since(uc.last) > 2*time.Minute {
				_ = uc.c.Close()
				delete(u.conns, ap)
			}
		}
		u.mu.Unlock()
	}
}

func (u *udpForward) close() {
	u.mu.Lock()
	defer u.mu.Unlock()
	for ap, uc := range u.conns {
		_ = uc.c.Close()
		delete(u.conns, ap)
	}
}
