package hubfront

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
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
	front := Split(listen(t), "hub.example.test", hub.Addr().String(), slog.Default())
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
	front := Split(listen(t), "hub.example.test", hub.Addr().String(), slog.Default())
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
		serveOn(ctx, []net.Listener{l}, "hub.example.test", hub.Addr().String(), slog.Default())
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
	err := Serve(context.Background(), []string{l.Addr().String()}, "hub.example.test", "127.0.0.1:1", slog.Default())
	if err == nil || !strings.Contains(err.Error(), l.Addr().String()) {
		t.Fatalf("err %v", err)
	}
}
