package hubfront

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/proxyheader"
	"github.com/pires/go-proxyproto"
)

// cert is a self-signed certificate for name, made for the test.
func cert(t *testing.T, name string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// serve answers every request with who, over TLS with c, on a listener.
func serve(t *testing.T, l net.Listener, c tls.Certificate, who string) {
	t.Helper()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, who) }),
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{c}}, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.ServeTLS(l, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
}

func get(t *testing.T, addr, serverName string) (who, certName string) {
	t.Helper()
	tr := &http.Transport{TLSClientConfig: &tls.Config{ServerName: serverName, InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			c, err := x509.ParseCertificate(raw[0])
			if err == nil {
				certName = c.Subject.CommonName
			}
			return err
		}}, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+addr+"/", nil)
	res, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatalf("the request for %q: %v", serverName, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b), certName
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

// The hub's name goes to the hub's own listener, which presents its own
// certificate; any other name, and a client that names none, reaches the
// sign-in.
func TestHubsNameGoesToTheHub(t *testing.T) {
	hub := listen(t)
	serve(t, hub, cert(t, "hub.example.test"), "the hub")
	front := Split(listen(t), "hub.example.test", hub.Addr().String(), false, slog.Default())
	serve(t, front, cert(t, "id.example.test"), "the sign-in")
	addr := front.Addr().String()

	if who, c := get(t, addr, "hub.example.test"); who != "the hub" || c != "hub.example.test" {
		t.Fatalf("the hub's name reached %q with the certificate of %q", who, c)
	}
	if who, c := get(t, addr, "HUB.Example.Test"); who != "the hub" || c != "hub.example.test" {
		t.Fatalf("the hub's name in capitals reached %q with the certificate of %q", who, c)
	}
	if who, c := get(t, addr, "id.example.test"); who != "the sign-in" || c != "id.example.test" {
		t.Fatalf("the sign-in's name reached %q with the certificate of %q", who, c)
	}
	// An address has no server name.
	if who, _ := get(t, addr, ""); who != "the sign-in" {
		t.Fatalf("a client without a name reached %q", who)
	}
}

// What is not TLS reaches the sign-in untouched, to be refused there, and
// a client that says nothing holds nobody up.
func TestOthersAreLeftAlone(t *testing.T) {
	hub := listen(t)
	front := Split(listen(t), "hub.example.test", hub.Addr().String(), false, slog.Default())
	got := make(chan string, 1)
	go func() {
		c, err := front.Accept()
		if err != nil {
			got <- err.Error()
			return
		}
		defer c.Close()
		b := make([]byte, 5)
		_, _ = io.ReadFull(c, b)
		got <- string(b)
	}()
	silent, err := net.Dial("tcp", front.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	c, err := net.Dial("tcp", front.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-got:
		if s != "GET /" {
			t.Fatalf("the sign-in read %q", s)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a silent client held the sign-in up")
	}
}

// Without a sign-in, the hub's connections are carried and the rest
// closed; it stops with its context.
func TestOnlyTheHubIsCarried(t *testing.T) {
	hub := listen(t)
	serve(t, hub, cert(t, "hub.example.test"), "the hub")
	l := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		serveOn(ctx, []net.Listener{l}, "hub.example.test", hub.Addr().String(), false, slog.Default())
		close(done)
	}()
	addr := l.Addr().String()
	if who, _ := get(t, addr, "hub.example.test"); who != "the hub" {
		t.Fatalf("the hub's name reached %q", who)
	}
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", addr, &tls.Config{ServerName: "id.example.test", InsecureSkipVerify: true})
	if err == nil {
		_ = c.Close()
		t.Fatal("another name was served")
	}
	cancel()
	<-done
}

// A taken address is an error at once.
func TestServeNamesATakenAddress(t *testing.T) {
	l := listen(t)
	err := Serve(context.Background(), []string{l.Addr().String()}, "hub.example.test", "127.0.0.1:1", false, slog.Default())
	if err == nil || !strings.Contains(err.Error(), l.Addr().String()) {
		t.Fatalf("err %v", err)
	}
}

// fragmenting is a connection that splits the first TLS handshake record it
// writes into two records, as a client may: a handshake message spans
// records.
type fragmenting struct {
	net.Conn
	fragmented bool
}

func (f *fragmenting) Write(p []byte) (int, error) {
	if !f.fragmented && len(p) > 10 && p[0] == 22 && 5+(int(p[3])<<8|int(p[4])) == len(p) {
		f.fragmented = true
		hs := p[5:]
		at := len(hs) / 2
		record := func(q []byte) []byte {
			r := make([]byte, 5+len(q))
			r[0] = p[0]
			copy(r[1:3], p[1:3])
			r[3] = byte(len(q) >> 8)
			r[4] = byte(len(q))
			copy(r[5:], q)
			return r
		}
		if _, err := f.Conn.Write(append(record(hs[:at]), record(hs[at:])...)); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return f.Conn.Write(p)
}

// The hub's name reaches the hub when the ClientHello spans two records.
func TestHubsNameAcrossRecords(t *testing.T) {
	hub := listen(t)
	serve(t, hub, cert(t, "hub.example.test"), "the hub")
	front := Split(listen(t), "hub.example.test", hub.Addr().String(), false, slog.Default())
	serve(t, front, cert(t, "id.example.test"), "the sign-in")

	raw, err := net.Dial("tcp", front.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	f := &fragmenting{Conn: raw}
	c := tls.Client(f, &tls.Config{ServerName: "hub.example.test", InsecureSkipVerify: true})
	defer c.Close()
	if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: hub.example.test\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	if !f.fragmented {
		t.Fatal("the ClientHello was not split")
	}
	if !strings.HasSuffix(string(b), "the hub") {
		t.Fatalf("the split hello reached %q", b)
	}
}

// Bytes a non-TLS client sent before it paused are put back.
func TestShortReadIsPutBack(t *testing.T) {
	front := Split(listen(t), "hub.example.test", "127.0.0.1:1", false, slog.Default())
	c, err := net.Dial("tcp", front.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("GET")); err != nil {
		t.Fatal(err)
	}
	if err := c.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	conn, err := front.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	b := make([]byte, 3)
	if _, err := io.ReadFull(conn, b); err != nil || string(b) != "GET" {
		t.Fatalf("the sign-in read %q, %v", b, err)
	}
}

// Close ends the connections that were forwarded.
func TestCloseEndsForwarded(t *testing.T) {
	hub := listen(t)
	l := listen(t)
	front := Split(l, "hub.example.test", hub.Addr().String(), false, slog.Default())
	raw, err := net.Dial("tcp", front.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	cc, sc := net.Pipe()
	defer sc.Close()
	go func() {
		_ = tls.Client(cc, &tls.Config{ServerName: "hub.example.test", InsecureSkipVerify: true}).Handshake()
		_ = cc.Close()
	}()
	hdr := make([]byte, 5)
	if _, err := io.ReadFull(sc, hdr); err != nil {
		t.Fatal(err)
	}
	hello := make([]byte, 5+(int(hdr[3])<<8|int(hdr[4])))
	copy(hello, hdr)
	if _, err := io.ReadFull(sc, hello[5:]); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Write(hello); err != nil {
		t.Fatal(err)
	}
	h, err := hub.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := front.Close(); err != nil {
		t.Fatal(err)
	}
	_ = h.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 4096)
	for {
		if _, err := h.Read(buf); err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			t.Fatalf("the forwarded connection did not end: %v", err)
		}
	}
}

// whoAsks answers every request with the address the hub saw, on a
// listener that takes PROXY headers, as the hub's loopback edge listener
// does on a relayed server.
func whoAsks(t *testing.T, l net.Listener, c tls.Certificate) {
	t.Helper()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.RemoteAddr) }),
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{c}}, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.ServeTLS(&proxyproto.Listener{Listener: l}, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
}

// getFrom is get over a connection that starts with a PROXY header naming
// client, as a relay's link end sends it.
func getFrom(t *testing.T, addr, serverName string, client *net.TCPAddr) string {
	t.Helper()
	tr := &http.Transport{TLSClientConfig: &tls.Config{ServerName: serverName, InsecureSkipVerify: true}, DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, a string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, network, a)
			if err != nil {
				return nil, err
			}
			if client != nil {
				if err := proxyheader.Write(c, client); err != nil {
					_ = c.Close()
					return nil, err
				}
			}
			return c, nil
		}}
	defer tr.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+addr+"/", nil)
	res, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatalf("the request for %q: %v", serverName, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

// A connection relayed to 443 reaches the hub with the client's address:
// the front takes the link end's PROXY header and writes its own to the
// hub's loopback listener (rookery.network.relay.relayed_web_to_hub).
func TestRelayedClientReachesTheHub(t *testing.T) {
	hub := listen(t)
	whoAsks(t, hub, cert(t, "hub.example"))
	front := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go serveOn(ctx, []net.Listener{proxyheader.Listen(front)}, "hub.example", hub.Addr().String(), true, slog.New(slog.DiscardHandler))

	client := &net.TCPAddr{IP: net.ParseIP("203.0.113.7"), Port: 40000}
	if got := getFrom(t, front.Addr().String(), "hub.example", client); got != client.String() {
		t.Errorf("the hub saw %q, want %s", got, client)
	}
	// A direct connection is seen as itself.
	if got := getFrom(t, front.Addr().String(), "hub.example", nil); !strings.HasPrefix(got, "127.0.0.1:") {
		t.Errorf("the hub saw %q for a direct connection", got)
	}
}
