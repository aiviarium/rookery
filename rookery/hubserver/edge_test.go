package hubserver_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/webtransport"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
)

// The edge: its certificate (a CA's, for the hub's own key, so the pin
// stays) for its name, its URLs in endpoints.json, and no anonymous
// sessions there while the mesh's listener keeps them.
func TestEdge(t *testing.T) {
	dir := t.TempDir()
	hubDir := filepath.Join(dir, "hub")
	if err := os.MkdirAll(hubDir, 0o700); err != nil {
		t.Fatal(err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalECPrivateKey(key)
	if err := os.WriteFile(filepath.Join(hubDir, config.HubKeyFile), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caT := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign}
	caDER, _ := x509.CreateCertificate(rand.Reader, caT, caT, &caKey.PublicKey, caKey)
	ca, _ := x509.ParseCertificate(caDER)
	leaf, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"hub.example.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(dir, "edge.crt")
	chain := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})...)
	if err := os.WriteFile(certFile, chain, 0o644); err != nil {
		t.Fatal(err)
	}
	cred := filepath.Join(dir, "bootstrap")
	if err := os.WriteFile(cred, []byte("bootstrap-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Hub{Listen: []string{"127.0.0.1:0"}, Anonymous: true,
		Edge:      &config.HubEdge{Listen: []string{"127.0.0.1:0"}, Name: "hub.example.test", CertFile: certFile},
		Bootstrap: config.Bootstrap{Principal: "user:bootstrap", CredentialFile: cred}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ready := make(chan config.Endpoints, 1)
	done := make(chan error, 1)
	go func() {
		done <- hubserver.Run(ctx, hubDir, cfg, testenv.Logger(t), func(e config.Endpoints) { ready <- e })
	}()
	var eps config.Endpoints
	select {
	case eps = <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("hub not ready")
	}
	u, err := url.Parse(eps.Edge)
	if err != nil || u.Hostname() != "hub.example.test" || len(eps.Web) != 2 || eps.Web[1] != eps.Edge {
		t.Fatalf("endpoints %+v", eps)
	}
	edgeAddr := net.JoinHostPort("127.0.0.1", u.Port())
	pin, _ := tlspin.Parse(eps.Pin)

	// The edge's name gets the CA's certificate, verified as a browser
	// would; without the name, the hub's own. Both carry the pin.
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	c, err := tls.Dial("tcp", edgeAddr, &tls.Config{ServerName: "hub.example.test", RootCAs: pool})
	if err != nil {
		t.Fatalf("the edge's certificate does not verify: %v", err)
	}
	got := c.ConnectionState().PeerCertificates[0]
	assertHybrid(t, "the edge's TLS listener", c.ConnectionState().CurveID)
	c.Close()
	if hex.EncodeToString(tlspin.Of(got)) != eps.Pin {
		t.Fatal("the edge's certificate changes the pin")
	}
	c, err = tls.Dial("tcp", edgeAddr, tlspin.Config(pin))
	if err != nil {
		t.Fatal(err)
	}
	if c.ConnectionState().PeerCertificates[0].Equal(got) {
		t.Fatal("a client that does not name the edge gets the edge's certificate")
	}
	c.Close()
	// The hub's own TLS listener, which serves WebSocket on the mesh.
	mu, _ := url.Parse(eps.Web[0])
	c, err = tls.Dial("tcp", mu.Host, tlspin.Config(pin))
	if err != nil {
		t.Fatal(err)
	}
	assertHybrid(t, "the hub's TLS listener", c.ConnectionState().CurveID)
	c.Close()

	anon := func(base string) error {
		conn, err := hubclient.Dial(ctx, base, pin, nil)
		if err != nil {
			return err
		}
		// hubclient dials WebTransport first: its QUIC handshake is hybrid too.
		wt, ok := conn.(*webtransport.Conn)
		if !ok {
			t.Errorf("%s: dialed %T, not WebTransport", base, conn)
		} else {
			assertHybrid(t, base+" over QUIC", wt.Session().SessionState().ConnectionState.TLS.CurveID)
		}
		n := node.New(node.Options{})
		defer n.Close()
		return n.Connect(ctx, conn, false)
	}
	if err := anon(eps.Web[0]); err != nil {
		t.Fatalf("anonymous on the mesh's listener: %v", err)
	}
	if err := anon("https://" + edgeAddr); session.Code(err) != status.Unauthenticated {
		t.Fatalf("anonymous on the edge: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// assertHybrid fails unless a link negotiated the hybrid post-quantum key
// exchange that Go offers by default (mono#153).
func assertHybrid(t *testing.T, what string, g tls.CurveID) {
	t.Helper()
	if g != tls.X25519MLKEM768 {
		t.Errorf("%s negotiated %v, want X25519MLKEM768", what, g)
	}
}

// A relay host forwards clients to the overlay listener: sessions from its
// address are the edge's, and the edge's URLs have that listener's port.
func TestEdgeThroughRelay(t *testing.T) {
	dir := t.TempDir()
	hubDir := filepath.Join(dir, "hub")
	if err := os.MkdirAll(hubDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cred := filepath.Join(dir, "bootstrap")
	if err := os.WriteFile(cred, []byte("bootstrap-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(relays []string) (config.Endpoints, func()) {
		cfg := &config.Hub{Listen: []string{"127.0.0.1:0"}, Anonymous: true,
			Edge:      &config.HubEdge{Name: "hub.example.test", Relays: relays},
			Bootstrap: config.Bootstrap{Principal: "user:bootstrap", CredentialFile: cred}}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		ready := make(chan config.Endpoints, 1)
		done := make(chan error, 1)
		go func() {
			done <- hubserver.Run(ctx, hubDir, cfg, testenv.Logger(t), func(e config.Endpoints) { ready <- e })
		}()
		select {
		case eps := <-ready:
			return eps, func() { cancel(); <-done }
		case err := <-done:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal("hub not ready")
		}
		return config.Endpoints{}, cancel
	}
	anon := func(eps config.Endpoints) error {
		pin, _ := tlspin.Parse(eps.Pin)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conn, err := hubclient.Dial(ctx, eps.Web[0], pin, nil)
		if err != nil {
			return err
		}
		n := node.New(node.Options{})
		defer n.Close()
		return n.Connect(ctx, conn, false)
	}
	eps, stop := run([]string{"127.0.0.1"})
	u, _ := url.Parse(eps.Web[0])
	if eps.Edge != "https://hub.example.test:"+u.Port() {
		t.Fatalf("edge %s", eps.Edge)
	}
	if err := anon(eps); session.Code(err) != status.Unauthenticated {
		t.Fatalf("anonymous through the relay: %v", err)
	}
	stop()
	eps, stop = run([]string{"10.42.1.5"})
	defer stop()
	if err := anon(eps); err != nil {
		t.Fatalf("anonymous from another address: %v", err)
	}
}
