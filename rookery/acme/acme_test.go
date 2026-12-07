package acme

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCA is the part of an ACME server this package needs: it checks a
// challenge by asking the challenge listener for the token and, once every
// authorization is valid, signs the CSR it gets.
type fakeCA struct {
	t         *testing.T
	srv       *httptest.Server
	challenge string // the base URL of the HTTP-01 listener

	mu       sync.Mutex
	accounts int
	orders   []*fakeOrder
	root     *x509.Certificate
	rootKey  *ecdsa.PrivateKey
}

type fakeOrder struct {
	name   string
	token  string
	valid  bool // the authorization
	issued []byte
}

func newFakeCA(t *testing.T, challenge string) *fakeCA {
	t.Helper()
	f := &fakeCA{t: t, challenge: challenge}
	var err error
	if f.rootKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test root"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour * 365),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &f.rootKey.PublicKey, f.rootKey)
	if err != nil {
		t.Fatal(err)
	}
	if f.root, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCA) url(path string) string { return f.srv.URL + path }

// payload is the decoded payload of a JWS request, empty for POST-as-GET.
func payload(r *http.Request) map[string]any {
	var jws struct{ Payload string }
	_ = json.NewDecoder(r.Body).Decode(&jws)
	out := map[string]any{}
	if b, err := base64.RawURLEncoding.DecodeString(jws.Payload); err == nil && len(b) > 0 {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func (f *fakeCA) reply(w http.ResponseWriter, status int, body any, header map[string]string) {
	w.Header().Set("Replay-Nonce", "nonce")
	for k, v := range header {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func (f *fakeCA) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch p := r.URL.Path; {
	case p == "/dir":
		f.reply(w, 200, map[string]string{
			"newNonce": f.url("/nonce"), "newAccount": f.url("/acct"), "newOrder": f.url("/order"),
		}, nil)
	case p == "/nonce":
		f.reply(w, 200, nil, nil)
	case p == "/acct":
		status := http.StatusCreated
		if f.accounts > 0 {
			status = http.StatusOK
		}
		f.accounts++
		f.reply(w, status, map[string]string{"status": "valid"}, map[string]string{"Location": f.url("/acct/1")})
	case p == "/order":
		ids, _ := payload(r)["identifiers"].([]any)
		name := ids[0].(map[string]any)["value"].(string)
		f.orders = append(f.orders, &fakeOrder{name: name, token: fmt.Sprintf("token%d", len(f.orders))})
		n := len(f.orders)
		f.reply(w, 201, f.orderBody(n), map[string]string{"Location": f.url(fmt.Sprintf("/order/%d", n))})
	case strings.HasPrefix(p, "/order/"):
		n := f.index(p)
		_ = payload(r)
		f.reply(w, 200, f.orderBody(n), nil)
	case strings.HasPrefix(p, "/authz/"):
		n := f.index(p)
		_ = payload(r)
		o := f.orders[n-1]
		status := "pending"
		if o.valid {
			status = "valid"
		}
		f.reply(w, 200, map[string]any{
			"identifier": map[string]string{"type": "dns", "value": o.name},
			"status":     status,
			"challenges": []map[string]string{{
				"type": "http-01", "url": f.url(fmt.Sprintf("/chal/%d", n)), "token": o.token, "status": "pending",
			}},
		}, nil)
	case strings.HasPrefix(p, "/chal/"):
		n := f.index(p)
		_ = payload(r)
		o := f.orders[n-1]
		res, err := http.Get(f.challenge + "/.well-known/acme-challenge/" + o.token)
		if err == nil {
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			o.valid = res.StatusCode == 200 && strings.HasPrefix(string(b), o.token+".")
		}
		f.reply(w, 200, map[string]string{"type": "http-01", "url": f.url(p), "token": o.token, "status": "processing"}, nil)
	case strings.HasPrefix(p, "/finalize/"):
		n := f.index(p)
		o := f.orders[n-1]
		csrDER, _ := base64.RawURLEncoding.DecodeString(payload(r)["csr"].(string))
		csr, err := x509.ParseCertificateRequest(csrDER)
		if err != nil || !o.valid {
			f.reply(w, 403, map[string]string{"type": "urn:ietf:params:acme:error:unauthorized"}, nil)
			return
		}
		der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
			SerialNumber: big.NewInt(int64(100 + n)), DNSNames: csr.DNSNames,
			NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(90 * 24 * time.Hour),
		}, f.root, csr.PublicKey, f.rootKey)
		if err != nil {
			f.t.Error(err)
		}
		o.issued = der
		f.reply(w, 200, f.orderBody(n), nil)
	case strings.HasPrefix(p, "/cert/"):
		n := f.index(p)
		_ = payload(r)
		w.Header().Set("Replay-Nonce", "nonce")
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		_ = pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: f.orders[n-1].issued})
		_ = pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: f.root.Raw})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeCA) index(path string) int {
	var n int
	_, _ = fmt.Sscanf(path[strings.LastIndex(path, "/")+1:], "%d", &n)
	return n
}

func (f *fakeCA) orderBody(n int) map[string]any {
	o := f.orders[n-1]
	status := "pending"
	switch {
	case o.issued != nil:
		status = "valid"
	case o.valid:
		status = "ready"
	}
	body := map[string]any{
		"status":         status,
		"identifiers":    []map[string]string{{"type": "dns", "value": o.name}},
		"authorizations": []string{f.url(fmt.Sprintf("/authz/%d", n))},
		"finalize":       f.url(fmt.Sprintf("/finalize/%d", n)),
	}
	if o.issued != nil {
		body["certificate"] = f.url(fmt.Sprintf("/cert/%d", n))
	}
	return body
}

func writeKey(t *testing.T, path string) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePEM(path, "EC PRIVATE KEY", der, 0o600); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestRenewCertifiesTheKeysItIsGiven(t *testing.T) {
	dir := t.TempDir()
	hubKey := writeKey(t, filepath.Join(dir, "hub.key"))
	m := newManager(Config{
		Dir: dir, Email: "ops@example.test", Now: time.Now,
		Names: []Name{
			{Name: "hub.example.test", KeyFile: filepath.Join(dir, "hub.key"), CertFile: filepath.Join(dir, "hub.pem")},
			{Name: "id.example.test", KeyFile: filepath.Join(dir, "id.key"), CertFile: filepath.Join(dir, "id.pem"), MakeKey: true},
		},
	})
	chal := httptest.NewServer(http.HandlerFunc(m.challenge))
	defer chal.Close()
	ca := newFakeCA(t, chal.URL)
	m.c.Directory = ca.url("/dir")

	if wait := m.renew(context.Background()); wait != m.c.Every {
		t.Fatalf("wait = %v, want the regular interval %v", wait, m.c.Every)
	}

	// The hub's certificate is for the hub's own key, so its pin stays.
	leaf := readLeaf(filepath.Join(dir, "hub.pem"))
	if leaf == nil || leaf.VerifyHostname("hub.example.test") != nil {
		t.Fatalf("the hub's certificate = %v, want one for hub.example.test", leaf)
	}
	if !hubKey.PublicKey.Equal(leaf.PublicKey) {
		t.Error("the hub's certificate is for another key than the hub's own")
	}
	if id := readLeaf(filepath.Join(dir, "id.pem")); id == nil || id.VerifyHostname("id.example.test") != nil {
		t.Errorf("the identity's certificate = %v, want one for id.example.test", id)
	}
	if _, err := os.Stat(filepath.Join(dir, "id.key")); err != nil {
		t.Errorf("the identity's key was not made: %v", err)
	}
	if ca.accounts != 2 {
		// One registration per order: the second finds the account.
		t.Errorf("registrations = %d, want 2 (one per order, the second finding the account)", ca.accounts)
	}

	// A valid certificate is left alone.
	n := len(ca.orders)
	m.renew(context.Background())
	if len(ca.orders) != n {
		t.Errorf("orders = %d, want %d: valid certificates are not renewed", len(ca.orders), n)
	}
}

func TestRenewKeepsTheNameWhenTheCAFails(t *testing.T) {
	dir := t.TempDir()
	writeKey(t, filepath.Join(dir, "hub.key"))
	m := newManager(Config{
		Dir: dir, Directory: "http://127.0.0.1:1/dir", Retry: time.Minute,
		Names: []Name{{Name: "hub.example.test", KeyFile: filepath.Join(dir, "hub.key"), CertFile: filepath.Join(dir, "hub.pem")}},
	})
	if wait := m.renew(context.Background()); wait != time.Minute {
		t.Errorf("wait = %v, want the retry interval", wait)
	}
	if _, err := os.Stat(filepath.Join(dir, "hub.pem")); err == nil {
		t.Error("a certificate was written without one being issued")
	}
}

func TestNeedsRenewalNearTheEndOrForAnotherKey(t *testing.T) {
	dir := t.TempDir()
	key := writeKey(t, filepath.Join(dir, "k.key"))
	n := Name{Name: "hub.example.test", KeyFile: filepath.Join(dir, "k.key"), CertFile: filepath.Join(dir, "c.pem")}
	issue := func(pub *ecdsa.PublicKey, name string, notAfter time.Time) {
		signer, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
			SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotAfter: notAfter,
			NotBefore: time.Now().Add(-time.Hour),
		}, &x509.Certificate{SerialNumber: big.NewInt(2)}, pub, signer)
		if err != nil {
			t.Fatal(err)
		}
		if err := writePEM(n.CertFile, "CERTIFICATE", der, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	for _, c := range []struct {
		name    string
		pub     *ecdsa.PublicKey
		dns     string
		end     time.Duration
		renewal bool
	}{
		{"fresh", &key.PublicKey, "hub.example.test", 60 * 24 * time.Hour, false},
		{"near its end", &key.PublicKey, "hub.example.test", 10 * 24 * time.Hour, true},
		{"another name", &key.PublicKey, "other.example.test", 60 * 24 * time.Hour, true},
		{"another key", &mustKey(t).PublicKey, "hub.example.test", 60 * 24 * time.Hour, true},
	} {
		issue(c.pub, c.dns, now.Add(c.end))
		if got := needs(n, now, DefaultRenewBefore); got != c.renewal {
			t.Errorf("%s: needs = %v, want %v", c.name, got, c.renewal)
		}
	}
	if !needs(Name{Name: "x.example.test", KeyFile: n.KeyFile, CertFile: filepath.Join(dir, "none.pem")}, now, DefaultRenewBefore) {
		t.Error("a missing certificate must be fetched")
	}
}

func mustKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestRenewRetriesAMissingKeyAtOnce(t *testing.T) {
	dir := t.TempDir()
	m := newManager(Config{
		Dir: dir, Directory: "http://127.0.0.1:1/dir",
		Names: []Name{{Name: "hub.example.test", KeyFile: filepath.Join(dir, "hub.key"), CertFile: filepath.Join(dir, "hub.pem")}},
	})
	if wait := m.renew(context.Background()); wait != keyRetry {
		t.Errorf("wait = %v, want %v for a key that is not there yet", wait, keyRetry)
	}
}
