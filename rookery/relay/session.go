// Package relay is Rookery's first-party relay: a small program on a
// machine with a public address that forwards a NAT'd server's edge ports
// to it over a link the server dials, carrying bytes only. TLS and QUIC
// run end to end between each client and the server; the relay holds no
// key or certificate of the edge.
package relay

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

// ALPN names the link's protocol on QUIC and on TLS.
const ALPN = "rookery-relay/1"

// Transports of a link.
const (
	TransportQUIC = "quic"
	TransportTLS  = "tls"
)

// session is a link: streams both ways and datagrams.
type session interface {
	OpenStream(ctx context.Context) (io.ReadWriteCloser, error)
	AcceptStream(ctx context.Context) (io.ReadWriteCloser, error)
	SendDatagram(p []byte) error
	ReceiveDatagram(ctx context.Context) ([]byte, error)
	Transport() string
	Done() <-chan struct{}
	Close() error
}

func quicConfig() *quic.Config {
	return &quic.Config{EnableDatagrams: true, KeepAlivePeriod: 10 * time.Second, MaxIdleTimeout: 30 * time.Second,
		MaxIncomingStreams: 4096}
}

// quicSession is a link over QUIC: a stream per connection, and QUIC
// datagrams.
type quicSession struct{ c *quic.Conn }

func (s quicSession) OpenStream(ctx context.Context) (io.ReadWriteCloser, error) {
	return s.c.OpenStreamSync(ctx)
}

func (s quicSession) AcceptStream(ctx context.Context) (io.ReadWriteCloser, error) {
	return s.c.AcceptStream(ctx)
}
func (s quicSession) SendDatagram(p []byte) error { return s.c.SendDatagram(p) }
func (s quicSession) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	return s.c.ReceiveDatagram(ctx)
}
func (s quicSession) Transport() string     { return TransportQUIC }
func (s quicSession) Done() <-chan struct{} { return s.c.Context().Done() }
func (s quicSession) Close() error          { return s.c.CloseWithError(0, "") }

// Frame types of a link over TLS on TCP, which multiplexes the streams
// and datagrams QUIC would carry on one connection.
const (
	frameOpen  = 1
	frameData  = 2
	frameClose = 3
	frameDgram = 4
	// maxFrame is the most payload one frame carries.
	maxFrame = 16 << 10
)

// muxSession is a link over TLS on TCP.
type muxSession struct {
	c       net.Conn
	wmu     sync.Mutex
	mu      sync.Mutex
	streams map[uint32]*muxStream
	next    uint32
	accept  chan *muxStream
	dgrams  chan []byte
	done    chan struct{}
	once    sync.Once
}

func newMux(c net.Conn, dialer bool) *muxSession {
	m := &muxSession{c: c, streams: map[uint32]*muxStream{}, accept: make(chan *muxStream, 64), dgrams: make(chan []byte, 256), done: make(chan struct{})}
	// The dialer's streams are odd, the listener's even.
	m.next = 2
	if dialer {
		m.next = 1
	}
	go m.read()
	return m
}

func (m *muxSession) write(t byte, id uint32, p []byte) error {
	var h [7]byte
	h[0] = t
	binary.BigEndian.PutUint32(h[1:5], id)
	binary.BigEndian.PutUint16(h[5:7], uint16(len(p)))
	m.wmu.Lock()
	defer m.wmu.Unlock()
	_ = m.c.SetWriteDeadline(time.Now().Add(30 * time.Second))
	if _, err := m.c.Write(append(h[:], p...)); err != nil {
		m.Close()
		return err
	}
	return nil
}

func (m *muxSession) read() {
	defer m.Close()
	var h [7]byte
	for {
		if _, err := io.ReadFull(m.c, h[:]); err != nil {
			return
		}
		id := binary.BigEndian.Uint32(h[1:5])
		p := make([]byte, binary.BigEndian.Uint16(h[5:7]))
		if _, err := io.ReadFull(m.c, p); err != nil {
			return
		}
		switch h[0] {
		case frameOpen:
			s := m.stream(id)
			select {
			case m.accept <- s:
			case <-m.done:
				return
			}
		case frameData:
			m.mu.Lock()
			s := m.streams[id]
			m.mu.Unlock()
			if s != nil {
				select {
				case s.in <- p:
				case <-s.closed:
				case <-m.done:
					return
				}
			}
		case frameClose:
			m.mu.Lock()
			s := m.streams[id]
			delete(m.streams, id)
			m.mu.Unlock()
			if s != nil {
				s.eof()
			}
		case frameDgram:
			select {
			case m.dgrams <- p:
			default: // a datagram may be lost
			}
		}
	}
}

func (m *muxSession) stream(id uint32) *muxStream {
	s := &muxStream{m: m, id: id, in: make(chan []byte, 64), closed: make(chan struct{}), ended: make(chan struct{})}
	m.mu.Lock()
	m.streams[id] = s
	m.mu.Unlock()
	return s
}

func (m *muxSession) OpenStream(ctx context.Context) (io.ReadWriteCloser, error) {
	m.mu.Lock()
	id := m.next
	m.next += 2
	m.mu.Unlock()
	s := m.stream(id)
	if err := m.write(frameOpen, id, nil); err != nil {
		return nil, err
	}
	return s, nil
}

func (m *muxSession) AcceptStream(ctx context.Context) (io.ReadWriteCloser, error) {
	select {
	case s := <-m.accept:
		return s, nil
	case <-m.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *muxSession) SendDatagram(p []byte) error {
	if len(p) > maxFrame {
		return errors.New("the datagram is too large")
	}
	return m.write(frameDgram, 0, p)
}

func (m *muxSession) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	select {
	case p := <-m.dgrams:
		return p, nil
	case <-m.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *muxSession) Transport() string     { return TransportTLS }
func (m *muxSession) Done() <-chan struct{} { return m.done }
func (m *muxSession) Close() error {
	m.once.Do(func() {
		close(m.done)
		_ = m.c.Close()
	})
	return nil
}

// muxStream is one stream of a muxSession.
type muxStream struct {
	m      *muxSession
	id     uint32
	in     chan []byte
	buf    []byte
	closed chan struct{}
	ended  chan struct{}
	cOnce  sync.Once
	eOnce  sync.Once
}

func (s *muxStream) eof() { s.eOnce.Do(func() { close(s.ended) }) }

func (s *muxStream) Read(p []byte) (int, error) {
	for len(s.buf) == 0 {
		select {
		case b := <-s.in:
			s.buf = b
		case <-s.ended:
			select {
			case b := <-s.in:
				s.buf = b
				continue
			default:
			}
			return 0, io.EOF
		case <-s.closed:
			return 0, net.ErrClosed
		case <-s.m.done:
			return 0, io.ErrUnexpectedEOF
		}
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	return n, nil
}

func (s *muxStream) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		select {
		case <-s.closed:
			return n, net.ErrClosed
		default:
		}
		c := min(len(p), maxFrame)
		if err := s.m.write(frameData, s.id, p[:c]); err != nil {
			return n, err
		}
		n += c
		p = p[c:]
	}
	return n, nil
}

func (s *muxStream) Close() error {
	s.cOnce.Do(func() {
		close(s.closed)
		s.m.mu.Lock()
		delete(s.m.streams, s.id)
		s.m.mu.Unlock()
		_ = s.m.write(frameClose, s.id, nil)
	})
	return nil
}

// dialSession dials a relay's link port: QUIC first, then TLS on TCP
// when QUIC fails within quicTimeout. tc checks the relay's pin.
func dialSession(ctx context.Context, addr string, tc *tls.Config, quicTimeout time.Duration) (session, error) {
	qerr := errors.New("QUIC is off")
	if !noQUIC {
		qctx, cancel := context.WithTimeout(ctx, quicTimeout)
		c, err := quic.DialAddr(qctx, addr, tc, quicConfig())
		cancel()
		if err == nil {
			return quicSession{c}, nil
		}
		qerr = err
	}
	d := tls.Dialer{Config: tc, NetDialer: &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}}
	tcp, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, errors.Join(qerr, err)
	}
	return newMux(tcp, true), nil
}

// noQUIC dials TLS on TCP only (tests of the fallback).
var noQUIC bool
