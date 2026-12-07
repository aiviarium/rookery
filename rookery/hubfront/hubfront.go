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
)

// Deadlines: the ClientHello must come, and the hub must answer.
const (
	helloTimeout = 10 * time.Second
	dialTimeout  = 10 * time.Second
)

// maxRecord is the largest TLS record's payload.
const maxRecord = 1 << 14

// Split wraps l: a TLS connection whose server name is name goes to the
// hub's listener at target (host:port) and is not returned by Accept;
// every other connection is, with the bytes read from it put back.
func Split(l net.Listener, name, target string, log *slog.Logger) net.Listener {
	if log == nil {
		log = slog.Default()
	}
	s := &splitter{Listener: l, name: name, target: target, log: log,
		ready: make(chan net.Conn), done: make(chan struct{})}
	go s.run()
	return s
}

// Serve listens on addrs, for the hub's connections only: it hands those
// to target and closes the rest. It returns when ctx ends, or at once when
// an address cannot be bound.
func Serve(ctx context.Context, addrs []string, name, target string, log *slog.Logger) error {
	var lns []net.Listener
	for _, a := range addrs {
		l, err := net.Listen("tcp", a)
		if err != nil {
			for _, l := range lns {
				_ = l.Close()
			}
			return fmt.Errorf("the hub's address %s: %w", a, err)
		}
		lns = append(lns, l)
	}
	serveOn(ctx, lns, name, target, log)
	return nil
}

// serveOn is Serve on listeners that are bound.
func serveOn(ctx context.Context, lns []net.Listener, name, target string, log *slog.Logger) {
	var wg sync.WaitGroup
	for _, l := range lns {
		l = Split(l, name, target, log)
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
	log          *slog.Logger
	ready        chan net.Conn
	done         chan struct{}
	once         sync.Once
	mu           sync.Mutex
	err          error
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

func (s *splitter) stop() { s.once.Do(func() { close(s.done) }) }

func (s *splitter) sort(c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(helloTimeout))
	name, hello := serverName(c)
	_ = c.SetReadDeadline(time.Time{})
	if name != "" && strings.EqualFold(name, s.name) {
		s.forward(c, hello)
		return
	}
	select {
	case s.ready <- &replay{Conn: c, r: io.MultiReader(bytes.NewReader(hello), c)}:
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

// Close stops accepting.
func (s *splitter) Close() error {
	err := s.Listener.Close()
	s.stop()
	return err
}

// forward joins a client to the hub's listener, after the bytes already
// read from it.
func (s *splitter) forward(c net.Conn, hello []byte) {
	defer c.Close()
	h, err := net.DialTimeout("tcp", s.target, dialTimeout)
	if err != nil {
		s.log.Warn("the hub's listener does not answer", "target", s.target, "err", err)
		return
	}
	defer h.Close()
	if _, err := h.Write(hello); err != nil {
		return
	}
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

// replay is a connection that reads what was taken from it first.
type replay struct {
	net.Conn
	r io.Reader
}

func (c *replay) Read(p []byte) (int, error) { return c.r.Read(p) }

// serverName reads the first TLS record of c and answers the server name
// of the ClientHello in it, and every byte it read. The name is "" when c
// does not start with a ClientHello that names one.
func serverName(c net.Conn) (string, []byte) {
	hdr := make([]byte, 5)
	if _, err := io.ReadFull(c, hdr); err != nil {
		return "", hdr[:0]
	}
	const handshake = 0x16
	n := int(hdr[3])<<8 | int(hdr[4])
	if hdr[0] != handshake || n == 0 || n > maxRecord {
		return "", hdr
	}
	rec := make([]byte, 5+n)
	copy(rec, hdr)
	if got, err := io.ReadFull(c, rec[5:]); err != nil {
		return "", rec[:5+got]
	}
	return helloName(rec), rec
}

// helloName has the TLS library read a ClientHello: it stops at the config
// it asks for, with the name in hand.
func helloName(record []byte) string {
	var name string
	errStop := errors.New("stop")
	conn := &hello{r: bytes.NewReader(record)}
	cfg := &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		name = h.ServerName
		return nil, errStop
	}}
	_ = tls.Server(conn, cfg).Handshake()
	return name
}

// hello is a connection that holds a ClientHello and takes what the TLS
// server answers.
type hello struct {
	net.Conn
	r io.Reader
}

func (h *hello) Read(p []byte) (int, error)       { return h.r.Read(p) }
func (h *hello) Write(p []byte) (int, error)      { return len(p), nil }
func (h *hello) Close() error                     { return nil }
func (h *hello) SetDeadline(time.Time) error      { return nil }
func (h *hello) SetReadDeadline(time.Time) error  { return nil }
func (h *hello) SetWriteDeadline(time.Time) error { return nil }
func (h *hello) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (h *hello) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
