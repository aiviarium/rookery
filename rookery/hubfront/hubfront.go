// Package hubfront serves the hub's WebSocket endpoint on the edge's TCP
// port 443 under the hub's name, beside the sign-in
// (rookery.network.edge.edge_ports): a host on a network that lets only
// port 443 out still reaches the hub.
//
// It does not terminate TLS. A connection whose ClientHello asks for the
// hub's name is handed on, bytes and all, to the hub's own listener on the
// edge, so the hub's certificate and key, and with them the pin every host
// holds, are the ones the host sees on this port too. Every other
// connection goes on to the sign-in.
package hubfront

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/proxyheader"
)

// Deadlines: the ClientHello must come, and the hub must answer.
const (
	helloTimeout = 10 * time.Second
	dialTimeout  = 10 * time.Second
)

// errPeeked stops the TLS server once the ClientHello's name is in hand.
var errPeeked = errors.New("the ClientHello is read")

// errNoWrite is what the TLS server gets when it answers a peeked
// connection: nothing is sent, because the side the connection goes to does
// the handshake.
var errNoWrite = errors.New("nothing is written while peeking")

// Split wraps l: a TLS connection whose server name is name goes to the
// hub's listener at target (host:port) and is not returned by Accept;
// every other connection is, with the bytes read from it put back. With
// header, a connection handed to the hub starts with a PROXY header naming
// its client, for a hub listener that takes them
// (proxyheader.TakesHeader).
func Split(l net.Listener, name, target string, header bool, log *slog.Logger) net.Listener {
	if log == nil {
		log = slog.Default()
	}
	s := &splitter{Listener: l, name: name, target: target, header: header, log: log,
		ready: make(chan net.Conn), done: make(chan struct{}), conns: map[net.Conn]struct{}{}}
	go s.run()
	return s
}

// Serve listens on addrs, for the hub's connections only: it hands those
// to target and closes the rest. It returns when ctx ends, or at once when
// an address cannot be bound.
func Serve(ctx context.Context, addrs []string, name, target string, header bool, log *slog.Logger) error {
	var lns []net.Listener
	for _, a := range addrs {
		l, err := net.Listen("tcp", a)
		if err != nil {
			for _, l := range lns {
				_ = l.Close()
			}
			return fmt.Errorf("the hub's address %s: %w", a, err)
		}
		// A relayed client's address comes in a PROXY header
		// (rookery.network.relay.relayed_web_source).
		lns = append(lns, proxyheader.Listen(l))
	}
	serveOn(ctx, lns, name, target, header, log)
	return nil
}

// serveOn is Serve on listeners that are bound.
func serveOn(ctx context.Context, lns []net.Listener, name, target string, header bool, log *slog.Logger) {
	var wg sync.WaitGroup
	for _, l := range lns {
		l = Split(l, name, target, header, log)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				_ = c.Close()
			}
		}()
		go func() {
			<-ctx.Done()
			_ = l.Close()
		}()
	}
	wg.Wait()
}

type splitter struct {
	net.Listener
	name, target string
	header       bool
	log          *slog.Logger
	ready        chan net.Conn
	done         chan struct{}
	once         sync.Once
	mu           sync.Mutex
	err          error
	// conns are the forwarded connections, closed when the splitter is.
	conns map[net.Conn]struct{}
}

// run accepts, and sorts every connection in a goroutine of its own, so
// that a client slow to send its hello holds nobody up.
func (s *splitter) run() {
	for {
		c, err := s.Listener.Accept()
		if err != nil {
			s.mu.Lock()
			s.err = err
			s.mu.Unlock()
			s.stop()
			return
		}
		go s.sort(c)
	}
}

// stop closes the splitter: the connections waiting to be sorted or
// forwarded end with it.
func (s *splitter) stop() {
	s.once.Do(func() {
		close(s.done)
		s.mu.Lock()
		defer s.mu.Unlock()
		for c := range s.conns {
			_ = c.Close()
		}
		s.conns = nil
	})
}

func (s *splitter) sort(c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(helloTimeout))
	name, recorded := peekName(c)
	_ = c.SetReadDeadline(time.Time{})
	conn := &replay{Conn: c, r: io.MultiReader(bytes.NewReader(recorded), c)}
	if name != "" && strings.EqualFold(name, s.name) {
		s.forward(conn)
		return
	}
	select {
	case s.ready <- conn:
	case <-s.done:
		_ = c.Close()
	}
}

// Accept answers the connections that are not the hub's.
func (s *splitter) Accept() (net.Conn, error) {
	select {
	case c := <-s.ready:
		return c, nil
	case <-s.done:
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.err != nil {
			return nil, s.err
		}
		return nil, net.ErrClosed
	}
}

// Close stops accepting, and ends the connections already forwarded.
func (s *splitter) Close() error {
	err := s.Listener.Close()
	s.stop()
	return err
}

// forward joins a client to the hub's listener.
func (s *splitter) forward(c net.Conn) {
	defer c.Close()
	h, err := net.DialTimeout("tcp", s.target, dialTimeout)
	if err != nil {
		s.log.Warn("the hub's listener does not answer", "target", s.target, "err", err)
		return
	}
	defer h.Close()
	// The hub's loopback listener on a relayed edge takes PROXY headers:
	// it learns the client's address from this one
	// (rookery.network.relay.relayed_web_to_hub).
	if s.header {
		if err := proxyheader.Write(h, c.RemoteAddr()); err != nil {
			s.log.Warn("cannot write the PROXY header to the hub", "target", s.target, "client", c.RemoteAddr().String(), "err", err)
			return
		}
	}
	if !s.track(c, h) {
		return
	}
	defer s.untrack(c, h)
	var wg sync.WaitGroup
	wg.Add(2)
	pipe := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		// The other direction may go on: only this one's end is told.
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	go pipe(h, c)
	go pipe(c, h)
	wg.Wait()
}

// track keeps the forwarded connections, to close them when the splitter
// is, and says whether the splitter still runs.
func (s *splitter) track(conns ...net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return false
	default:
	}
	for _, c := range conns {
		s.conns[c] = struct{}{}
	}
	return true
}

func (s *splitter) untrack(conns ...net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range conns {
		delete(s.conns, c)
	}
}

// replay is a connection that reads what was taken from it first.
type replay struct {
	net.Conn
	r io.Reader
}

func (c *replay) Read(p []byte) (int, error) { return c.r.Read(p) }

// peekName has the TLS server read c's ClientHello and answers the server
// name it asks for, and every byte read, which the side c goes to reads
// again. The name is "" when c does not start with a ClientHello that names
// one. Reading through the TLS server handles a hello that spans records,
// and one that comes a few bytes at a time.
func peekName(c net.Conn) (string, []byte) {
	r := &recorder{Conn: c}
	var name string
	cfg := &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		name = h.ServerName
		return nil, errPeeked
	}}
	ctx, cancel := context.WithTimeout(context.Background(), helloTimeout)
	defer cancel()
	_ = tls.Server(r, cfg).HandshakeContext(ctx)
	return name, r.buf.Bytes()
}

// recorder keeps every byte read from the connection, and drops what the
// TLS server answers: the connection is only peeked at.
type recorder struct {
	net.Conn
	buf bytes.Buffer
}

func (r *recorder) Read(p []byte) (int, error) {
	n, err := r.Conn.Read(p)
	r.buf.Write(p[:n])
	return n, err
}

func (r *recorder) Write(p []byte) (int, error) { return 0, errNoWrite }
