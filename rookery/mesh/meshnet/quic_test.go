package meshnet_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"math/big"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/aiviarium/rookery/rookery/internal/race"
	"github.com/aiviarium/rookery/rookery/mesh/meshtest"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// sizes records the size of every datagram written.
type sizes struct {
	net.PacketConn
	mu  sync.Mutex
	out []int
}

func (s *sizes) WriteTo(b []byte, a net.Addr) (int, error) {
	s.mu.Lock()
	s.out = append(s.out, len(b))
	s.mu.Unlock()
	return s.PacketConn.WriteTo(b, a)
}

func selfSigned(t *testing.T) tls.Certificate {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{nebcfg.HubName},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
}

// QUIC's first packets are 1252 bytes (Sparrow's WebTransport default):
// they fit the mesh's 1300-byte MTU, so the handshake completes over it.
// At quic-go's default of 1280 the server's packets are dropped and the
// handshake never completes.
func TestQUICInitialPacketsFit(t *testing.T) {
	race.SkipNebula(t)
	m := meshtest.New(t)
	pc, err := m.Control.ListenUDP(meshtest.HubPort)
	if err != nil {
		t.Fatal(err)
	}
	// Both sides at 1252, as Sparrow's WebTransport sets them: quic-go's
	// default of 1280 makes a 1308-byte IP packet, over the 1300 MTU.
	ln, err := quic.Listen(pc, &tls.Config{Certificates: []tls.Certificate{selfSigned(t)}, NextProtos: []string{"t"}},
		&quic.Config{InitialPacketSize: 1252})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); pc.Close() })
	go func() {
		for {
			c, err := ln.Accept(context.Background())
			if err != nil {
				return
			}
			go func() {
				s, err := c.AcceptStream(context.Background())
				if err == nil {
					b := make([]byte, 2)
					_, _ = s.Read(b)
					_, _ = s.Write(b)
					_ = s.Close()
				}
			}()
		}
	}()

	host := m.Member("host", m.Online, "web.mesh.internal", netip.MustParseAddr("10.42.1.1"), nebcfg.GroupHost)
	var rec *sizes
	host.WrapPacketConn = func(p net.PacketConn) net.PacketConn { rec = &sizes{PacketConn: p}; return rec }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// The first attempt may go out before Nebula's tunnel is up; QUIC
	// retransmits, so one dial with a deadline covers it.
	c, err := host.DialQUIC(ctx, nebcfg.HubName+":7443", &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"t"}},
		&quic.Config{InitialPacketSize: 1252, HandshakeIdleTimeout: 15 * time.Second})
	if err != nil {
		t.Fatalf("QUIC over the mesh: %v (datagrams %v)", err, rec.out)
	}
	defer func() { _ = c.CloseWithError(0, "") }()
	// The hybrid key share makes the ClientHello span two Initial packets;
	// the handshake still completes, post-quantum, over the mesh.
	if g := c.ConnectionState().TLS.CurveID; g != tls.X25519MLKEM768 {
		t.Fatalf("QUIC over the mesh negotiated %v, want X25519MLKEM768", g)
	}
	s, err := c.OpenStreamSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.Write([]byte("hi"))
	b := make([]byte, 2)
	if _, err := io.ReadFull(s, b); err != nil || string(b) != "hi" {
		t.Fatalf("echo over QUIC: %q %v", b, err)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.out) == 0 || rec.out[0] != 1252 {
		t.Fatalf("first datagrams %v; want 1252", rec.out)
	}
	for _, n := range rec.out {
		if n > 1252 {
			t.Fatalf("a datagram of %d bytes; QUIC should not grow past 1252 before path MTU discovery here: %v", n, rec.out)
		}
	}
}
