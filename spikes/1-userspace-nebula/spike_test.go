package spike

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/aiviarium/sparrow/go/node"
)

func newMesh(t *testing.T, n int) *Mesh {
	t.Helper()
	var log io.Writer
	if os.Getenv("SPIKE_LOG") != "" {
		log = os.Stderr
	}
	ms, err := NewMesh(n, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ms.Close)
	return ms
}

func tctx(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

// TestTCP: member 1 listens, member 2 dials, 64 MiB cross both ways.
func TestTCP(t *testing.T) {
	ms := newMesh(t, 2)
	a, b := ms.Members[0], ms.Members[1]
	ln, err := a.Listen("tcp", ":7000")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = io.Copy(c, c)
	}()
	start := time.Now()
	c, err := b.DialContext(tctx(t, 20*time.Second), "tcp", a.Addr.String()+":7000")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first TCP dial (handshake through the lighthouse) %v", time.Since(start).Round(time.Millisecond))
	defer c.Close()
	const size = 64 << 20
	buf := bytes.Repeat([]byte{1, 2, 3, 4}, 16<<10)
	start = time.Now()
	go func() {
		for sent := 0; sent < size; sent += len(buf) {
			if _, err := c.Write(buf); err != nil {
				return
			}
		}
	}()
	n, err := io.CopyN(io.Discard, c, size)
	if err != nil || n != size {
		t.Fatalf("echo: %d bytes, %v", n, err)
	}
	el := time.Since(start)
	t.Logf("TCP echo: 64 MiB each way in %v, %.0f MiB/s each way", el.Round(time.Millisecond), float64(size)/(1<<20)/el.Seconds())
	lat := pingPong(t, c, 200)
	t.Logf("TCP round trip, 64-byte message: p50 %v p99 %v", lat[len(lat)/2], lat[len(lat)*99/100])
}

func pingPong(t *testing.T, c net.Conn, n int) []time.Duration {
	msg := make([]byte, 64)
	out := make([]time.Duration, 0, n)
	for range n {
		s := time.Now()
		if _, err := c.Write(msg); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(c, msg); err != nil {
			t.Fatal(err)
		}
		out = append(out, time.Since(s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// TestUDP: an unconnected socket on member 1 (ListenUDP, added to the
// service package), a dialed one on member 2, datagrams both ways, and the
// largest datagram that crosses.
func TestUDP(t *testing.T) {
	ms := newMesh(t, 2)
	a, b := ms.Members[0], ms.Members[1]
	srv, err := a.ListenUDP(7001)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go func() {
		buf := make([]byte, 65536)
		for {
			n, from, err := srv.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = srv.WriteTo(buf[:n], from)
		}
	}()
	c, err := b.DialContext(tctx(t, 20*time.Second), "udp", a.Addr.String()+":7001")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	buf := make([]byte, 65536)
	// The first datagrams may be lost while the tunnel comes up.
	got := false
	for i := 0; i < 50 && !got; i++ {
		_, _ = c.Write([]byte("hello"))
		_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if n, err := c.Read(buf); err == nil && string(buf[:n]) == "hello" {
			got = true
		}
	}
	if !got {
		t.Fatal("no UDP echo")
	}
	largest := 0
	for _, size := range []int{1200, 1252, 1253, 1272, 1300, 1400} {
		_, werr := c.Write(make([]byte, size))
		_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		n, rerr := c.Read(buf)
		t.Logf("UDP datagram of %d bytes: write %v, echo %d bytes %v", size, werr, n, rerr)
		if werr == nil && rerr == nil && n == size {
			largest = size
		}
	}
	t.Logf("largest UDP payload that crossed: %d (link MTU %d)", largest, 1280)
	if largest < 1200 {
		t.Fatalf("QUIC needs 1200-byte datagrams, got %d", largest)
	}
}

// TestQUICDefaultPacketSize: quic-go's default InitialPacketSize (1280) on
// the netstack's 1280-byte link.
func TestQUICDefaultPacketSize(t *testing.T) {
	ms := newMesh(t, 2)
	a, b := ms.Members[0], ms.Members[1]
	pc, err := a.ListenUDP(7002)
	if err != nil {
		t.Fatal(err)
	}
	h, err := StartHub(pc, mustListen(t, a, 7003), a.Addr.String(), 7002, 7003)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, size := range []uint16{0, 1252} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		upc, err := b.DialContext(ctx, "udp", a.Addr.String()+":7002")
		if err != nil {
			t.Fatal(err)
		}
		tc := &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h3"}}
		qc := &quic.Config{InitialPacketSize: size}
		_, err = quic.DialEarly(ctx, upc.(net.PacketConn), upc.RemoteAddr(), tc, qc)
		cancel()
		_ = upc.Close()
		t.Logf("quic dial with InitialPacketSize %d (0 = quic-go default): %v", size, err)
		if size == 1252 && err != nil {
			t.Fatal(err)
		}
	}
}

func mustListen(t *testing.T, mb *Member, port int) net.Listener {
	ln, err := mb.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// UserSpaceDialer reaches the hub through a member's user-space stack.
func UserSpaceDialer(mb *Member) Dialer {
	return Dialer{
		DialUDP: func(ctx context.Context, addr string) (net.PacketConn, net.Addr, error) {
			c, err := mb.DialContext(ctx, "udp", addr)
			if err != nil {
				return nil, nil, err
			}
			return c.(net.PacketConn), c.RemoteAddr(), nil
		},
		DialTCP: func(ctx context.Context, addr string) (net.Conn, error) { return mb.DialContext(ctx, "tcp", addr) },
	}
}

// TestSparrow: the hub listens on member 1's overlay address (QUIC on its
// UDP, WebSocket on its TCP); node "bench" dials in from member 2 and a
// client from the lighthouse's stack, both in user space. Unary latency
// and a 64 MiB download, over each binding.
func TestSparrow(t *testing.T) {
	ms := newMesh(t, 2)
	a, b := ms.Members[0], ms.Members[1]
	pc, err := a.ListenUDP(4433)
	if err != nil {
		t.Fatal(err)
	}
	h, err := StartHub(pc, mustListen(t, a, 4434), a.Addr.String(), 4433, 4434)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx := tctx(t, 5*time.Minute)
	if err := h.RegisterNode(ctx, UserSpaceDialer(b)); err != nil {
		t.Fatal(err)
	}
	for _, binding := range []string{"webtransport", "websocket"} {
		t.Run(binding, func(t *testing.T) {
			n, err := BenchNode()
			if err != nil {
				t.Fatal(err)
			}
			defer n.Close()
			url, o := UserSpaceDialer(b).Options(h, binding)
			start := time.Now()
			if err := n.Dial(ctx, url, o); err != nil {
				t.Fatal(err)
			}
			t.Logf("node dial-in %v", time.Since(start).Round(time.Millisecond))
			cli := node.New(node.Options{Auth: Bearer(AliceToken)})
			defer cli.Close()
			url, o = UserSpaceDialer(ms.Lighthouse).Options(h, binding)
			if err := cli.Dial(ctx, url, o); err != nil {
				t.Fatal(err)
			}
			r := Measure(ctx, t, cli, 300, 64<<20)
			t.Logf("%s over user-space Nebula: %s", binding, r)
		})
	}
}

// Result is what Measure found.
type Result struct {
	P50, P99 time.Duration
	MiBps    float64
}

func (r Result) String() string {
	return fmt.Sprintf("unary echo p50 %v p99 %v; download %.0f MiB/s", r.P50, r.P99, r.MiBps)
}

// Measure times n unary echo calls and one download of size bytes.
func Measure(ctx context.Context, t testing.TB, cli *node.Node, n int, size int64) Result {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := cli.Call(ctx, "bench", "echo", []byte("x")); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("bench never answered: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	lat := make([]time.Duration, 0, n)
	msg := make([]byte, 64)
	for range n {
		s := time.Now()
		if _, err := cli.Call(ctx, "bench", "echo", msg); err != nil {
			t.Fatal(err)
		}
		lat = append(lat, time.Since(s))
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	start := time.Now()
	cc, err := cli.Open(ctx, "bench", "download", uint64(size), nil)
	if err != nil {
		t.Fatal(err)
	}
	hs := sha256.New()
	got, err := io.Copy(hs, cc.Reader(0))
	if err != nil || got != size {
		t.Fatalf("download: %d bytes, %v", got, err)
	}
	if err := cc.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	return Result{P50: lat[n/2], P99: lat[n*99/100], MiBps: float64(size) / (1 << 20) / time.Since(start).Seconds()}
}
