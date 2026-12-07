package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/proxyheader"
	"github.com/pires/go-proxyproto"
)

// ports finds n port numbers free on both 127.0.0.1 (the relay) and
// 127.0.0.2 (the NAT'd server's edge), with the edge's listeners on them:
// a TCP and UDP echo on each. Every TCP listener takes PROXY headers, as
// the hub's and rookery serve's on a relayed edge do.
func edgePorts(t *testing.T, n int) []int {
	t.Helper()
	var out []int
	for tries := 0; len(out) < n && tries < 100; tries++ {
		ln, err := net.Listen("tcp", "127.0.0.2:0")
		if err != nil {
			t.Skipf("no 127.0.0.2 here: %v", err)
		}
		p := ln.Addr().(*net.TCPAddr).Port
		probe, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err != nil {
			ln.Close()
			continue
		}
		probe.Close()
		pc, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.2", strconv.Itoa(p)))
		if err != nil {
			ln.Close()
			continue
		}
		t.Cleanup(func() { ln.Close(); pc.Close() })
		lnc := proxyheader.Listen(ln)
		go func() {
			for {
				c, err := lnc.Accept()
				if err != nil {
					return
				}
				go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
			}
		}()
		go func() {
			buf := make([]byte, 2048)
			for {
				n, from, err := pc.ReadFrom(buf)
				if err != nil {
					return
				}
				_, _ = pc.WriteTo(append([]byte("echo "), buf[:n]...), from)
			}
		}()
		out = append(out, p)
	}
	return out
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 15 s: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func echoTCP(addr, msg string) (string, error) {
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, msg+"\n"); err != nil {
		return "", err
	}
	return bufio.NewReader(c).ReadString('\n')
}

// A NAT'd server pairs with a relay, links to it, and clients reach the
// edge's TCP and UDP ports through it; a token works once, a new pairing
// replaces the server, and the relay refuses clients while no server is
// linked.
func TestRelayCarriesTheEdge(t *testing.T) {
	for _, tls := range []bool{false, true} {
		name := "quic"
		if tls {
			name = "tls"
		}
		t.Run(name, func(t *testing.T) {
			noQUIC = tls
			t.Cleanup(func() { noQUIC = false })
			testRelay(t)
		})
	}
}

func testRelay(t *testing.T) {
	ps := edgePorts(t, 2)
	web, hub := ps[0], ps[1]
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := New(Options{Dir: t.TempDir(), Address: "127.0.0.1", Host: "127.0.0.1", LinkPort: freePort(t), HubPort: hub, TCPPorts: []int{web, hub}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.Run(ctx) }()
	relayWeb := net.JoinHostPort("127.0.0.1", strconv.Itoa(web))
	eventually(t, "the relay listens", func() bool {
		c, err := net.Dial("tcp", relayWeb)
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	// No server yet: refused at once.
	if _, err := echoTCP(relayWeb, "hi"); err == nil {
		t.Fatal("a connection was carried without a server")
	}

	link, err := r.NewLink()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseLink(link.String())
	if err != nil || parsed != link {
		t.Fatalf("link %v %v", parsed, err)
	}
	paired, err := Pair(ctx, parsed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Pair(ctx, parsed); err == nil || !strings.Contains(err.Error(), "used already") {
		t.Fatalf("a token twice: %v", err)
	}
	statusFile := filepath.Join(t.TempDir(), "relay-status.json")
	c := NewClient(ClientOptions{Paired: paired, Bind: "127.0.0.2", HubPort: hub, Ports: []int{web, hub}, StatusFile: statusFile, BackoffMin: 20 * time.Millisecond, BackoffMax: 100 * time.Millisecond})
	cctx, ccancel := context.WithCancel(ctx)
	cdone := make(chan struct{})
	go func() { defer close(cdone); _ = c.Run(cctx) }()
	eventually(t, "the link is up", func() bool { return c.Status().Up })
	want := TransportQUIC
	if noQUIC {
		want = TransportTLS
	}
	// The status file is written after the in-memory status changes: wait
	// for it, as relay_status's answer is what serve reads.
	eventually(t, "the link's status is written", func() bool {
		st, err := ReadStatus(statusFile)
		return err == nil && st.Up && st.Transport == want && st.Version == "test" && st.Address == "127.0.0.1"
	})
	for _, p := range []int{web, hub} {
		got, err := echoTCP(net.JoinHostPort("127.0.0.1", strconv.Itoa(p)), "hello "+strconv.Itoa(p))
		if err != nil || got != "hello "+strconv.Itoa(p)+"\n" {
			t.Fatalf("TCP %d through the relay: %q %v", p, got, err)
		}
	}
	u, err := net.Dial("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(hub)))
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	buf := make([]byte, 64)
	eventually(t, "a datagram through the relay", func() bool {
		_, _ = u.Write([]byte("ping"))
		_ = u.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, err := u.Read(buf)
		return err == nil && string(buf[:n]) == "echo ping"
	})

	// A new pairing replaces the server: the first one's credential is
	// refused when it links again.
	link2, _ := r.NewLink()
	if _, err := Pair(ctx, link2); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the replaced server's link is refused", func() bool {
		st := c.Status()
		return !st.Up && strings.Contains(st.Error, "not the paired server's")
	})
	ccancel()
	<-cdone
	if _, err := echoTCP(relayWeb, "hi"); err == nil {
		t.Fatal("a connection was carried after the server's link ended")
	}
}

// The server offers its build when the relay runs another; the relay
// fetches it over the link, checks it, replaces its program and restarts.
func TestRelayUpdatesToTheServersBuild(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "rookery")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho rookery 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	build := filepath.Join(dir, "rookery-linux-test")
	newer := []byte("#!/bin/sh\necho rookery 2\n")
	if err := os.WriteFile(build, newer, 0o755); err != nil {
		t.Fatal(err)
	}
	ps := edgePorts(t, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	restarted := make(chan struct{}, 1)
	r, err := New(Options{Dir: filepath.Join(dir, "state"), Address: "127.0.0.1", Host: "127.0.0.1", LinkPort: freePort(t), HubPort: ps[0], TCPPorts: ps,
		Version: "1", Program: prog, Restart: func() { restarted <- struct{}{} }})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.Run(ctx) }()
	var link Link
	eventually(t, "a link", func() bool { link, err = r.NewLink(); return err == nil })
	var paired Paired
	eventually(t, "pairing", func() bool { paired, err = Pair(ctx, link); return err == nil })
	c := NewClient(ClientOptions{Paired: paired, Bind: "127.0.0.2", HubPort: ps[0], Version: "2",
		Build: func(goos, arch string) (string, string, bool) { return build, "2", true }})
	go func() { _ = c.Run(ctx) }()
	select {
	case <-restarted:
	case <-time.After(15 * time.Second):
		t.Fatal("the relay did not update")
	}
	if b, _ := os.ReadFile(prog); string(b) != string(newer) {
		t.Fatalf("the program is %q", b)
	}
}

// logBuffer is a log sink the link end writes while the test reads it.
type logBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// edgePortsFree finds n distinct ports free on both 127.0.0.1 (the relay)
// and 127.0.0.2 (the NAT'd server's edge).
func edgePortsFree(t *testing.T, n int) []int {
	t.Helper()
	var lns []net.Listener
	for len(lns) < n {
		ln, err := net.Listen("tcp", "127.0.0.2:0")
		if err != nil {
			t.Skipf("no 127.0.0.2 here: %v", err)
		}
		p := ln.Addr().(*net.TCPAddr).Port
		probe, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err != nil {
			ln.Close()
			continue
		}
		probe.Close()
		lns = append(lns, ln)
	}
	out := make([]int, len(lns))
	for i, ln := range lns {
		out[i] = ln.Addr().(*net.TCPAddr).Port
		ln.Close()
	}
	return out
}

// The link end writes a PROXY header for a forwarded connection to the hub
// port only, and logs a forwarded datagram's client beside its local
// socket (rookery.network.relay.relayed_proxy_header, relayed_datagrams).
func TestRelaySendsTheClientAddress(t *testing.T) {
	ports := edgePortsFree(t, 2)
	hubPort, webPort := ports[0], ports[1]
	hubLn, err := net.Listen("tcp", net.JoinHostPort("127.0.0.2", strconv.Itoa(hubPort)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hubLn.Close() })
	hubLn = &proxyproto.Listener{Listener: hubLn, ConnPolicy: func(proxyproto.ConnPolicyOptions) (proxyproto.Policy, error) {
		return proxyproto.USE, nil
	}}
	peers := make(chan string, 4)
	go func() {
		for {
			c, err := hubLn.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				peers <- c.RemoteAddr().String()
				_, _ = io.Copy(c, c)
			}()
		}
	}()
	webLn, err := net.Listen("tcp", net.JoinHostPort("127.0.0.2", strconv.Itoa(webPort)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { webLn.Close() })
	webLn = proxyheader.Listen(webLn)
	webPeers := make(chan string, 4)
	go func() {
		for {
			c, err := webLn.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				webPeers <- c.RemoteAddr().String()
				_, _ = io.WriteString(c, line)
			}()
		}
	}()
	hubUDP, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.2", strconv.Itoa(hubPort)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hubUDP.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := hubUDP.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = hubUDP.WriteTo(buf[:n], from)
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := New(Options{Dir: t.TempDir(), Address: "127.0.0.1", Host: "127.0.0.1", LinkPort: freePort(t), HubPort: hubPort, TCPPorts: []int{webPort, hubPort}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.Run(ctx) }()
	eventually(t, "the relay listens", func() bool {
		c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(hubPort)))
		if err == nil {
			c.Close()
		}
		return err == nil
	})
	var link Link
	eventually(t, "a link", func() bool { link, err = r.NewLink(); return err == nil })
	paired, err := Pair(ctx, link)
	if err != nil {
		t.Fatal(err)
	}
	var logs logBuffer
	c := NewClient(ClientOptions{Paired: paired, Bind: "127.0.0.2", HubPort: hubPort, Ports: []int{webPort, hubPort},
		BackoffMin: 20 * time.Millisecond, BackoffMax: 100 * time.Millisecond,
		Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))})
	go func() { _ = c.Run(ctx) }()
	eventually(t, "the link is up", func() bool { return c.Status().Up })

	// The hub port's listener takes the header: it sees the client.
	client, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(hubPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	local := client.LocalAddr().String()
	if _, err := io.WriteString(client, "hello hub\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case peer := <-peers:
		if peer != local {
			t.Fatalf("the edge sees %s, want the client %s", peer, local)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the connection did not reach the edge")
	}

	// A web port's listener, as rookery serve's on 80 and 443, takes the
	// header too: it sees the client, and the payload is unchanged
	// (rookery.network.relay.relayed_web_source).
	web, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(webPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer web.Close()
	if _, err := io.WriteString(web, "hello web\n"); err != nil {
		t.Fatal(err)
	}
	_ = web.SetReadDeadline(time.Now().Add(15 * time.Second))
	if got, err := bufio.NewReader(web).ReadString('\n'); err != nil || got != "hello web\n" {
		t.Fatalf("TCP %d through the relay: %q %v", webPort, got, err)
	}
	select {
	case peer := <-webPeers:
		if peer != web.LocalAddr().String() {
			t.Fatalf("the web port sees %s, want the client %s", peer, web.LocalAddr())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the web connection did not reach the edge")
	}

	// A datagram: the link end logs its client and the socket it uses.
	u, err := net.Dial("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(hubPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	buf := make([]byte, 64)
	eventually(t, "a datagram through the relay", func() bool {
		_, _ = u.Write([]byte("ping"))
		_ = u.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		n, err := u.Read(buf)
		return err == nil && string(buf[:n]) == "ping"
	})
	eventually(t, "the datagram's addresses are logged", func() bool {
		s := logs.String()
		return strings.Contains(s, "client=") && strings.Contains(s, "local=")
	})
}

// rawStream is one relay stream's side: the bytes to read, and where
// writes go.
type rawStream struct {
	io.Reader
	io.Writer
}

func (rawStream) Close() error { return nil }

// A relayed stream whose client address doesn't parse is dropped: the hub
// gets no connection it could not name the source of
// (rookery.network.relay.relayed_proxy_header).
func TestRelayedStreamWithoutClientAddressIsDropped(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skipf("no 127.0.0.2 here: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	port := ln.Addr().(*net.TCPAddr).Port
	accepted := make(chan net.Conn, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- c
		}
	}()
	var logs logBuffer
	c := NewClient(ClientOptions{Bind: "127.0.0.2", HubPort: port, Ports: []int{port},
		Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))})
	h, err := json.Marshal(header{Kind: kindTCP, Port: port, Client: "not-an-address"})
	if err != nil {
		t.Fatal(err)
	}
	c.stream(rawStream{Reader: strings.NewReader(string(h) + "\nleft over"), Writer: io.Discard}, nil)
	conn := <-accepted
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	buf := make([]byte, 16)
	n, err := conn.Read(buf)
	if n != 0 || err != io.EOF {
		t.Fatalf("the stream reached the hub: %q, %v", buf[:n], err)
	}
	if !strings.Contains(logs.String(), "no client address") {
		t.Fatalf("the drop is not logged: %s", logs.String())
	}
}
