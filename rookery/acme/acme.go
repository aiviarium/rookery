// Package acme fetches and renews the certificates of the edge's names from
// Let's Encrypt, over HTTP-01, for rookery serve. A name's certificate is
// made for a key that already exists, such as the hub's own, so the pin
// that hosts were enrolled with never changes.
package acme

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	xacme "golang.org/x/crypto/acme"

	"github.com/aiviarium/rookery/rookery/proxyheader"
)

// LetsEncrypt is Let's Encrypt's production directory.
const LetsEncrypt = "https://acme-v02.api.letsencrypt.org/directory"

// The defaults of Config.
const (
	DefaultRenewBefore = 30 * 24 * time.Hour
	DefaultEvery       = 12 * time.Hour
	DefaultRetry       = 10 * time.Minute
	accountKeyFile     = "account.key"
	// keyRetry is how long a name waits for a key that is not there yet.
	keyRetry = 15 * time.Second
)

// keyError is a name's key that cannot be read or made, which asks
// nothing of Let's Encrypt.
type keyError struct{ err error }

func (e keyError) Error() string { return e.err.Error() }
func (e keyError) Unwrap() error { return e.err }

// Name is a name to certify.
type Name struct {
	// Name is the DNS name.
	Name string
	// KeyFile holds the key the certificate is for, as PEM.
	KeyFile string
	// MakeKey makes the key, a new ECDSA P-256 one, when KeyFile is
	// missing. Without it a missing key is an error: the hub's own key is
	// not Rookery's to replace.
	MakeKey bool
	// CertFile is where the certificate chain is written, as PEM.
	CertFile string
}

// Config configures Run.
type Config struct {
	// Dir keeps the account's key.
	Dir   string
	Email string
	// Directory is the ACME directory's URL (default LetsEncrypt).
	Directory string
	// Listen is the address of the HTTP-01 challenge's listener, such as
	// 203.0.113.7:80.
	Listen string
	Names  []Name
	// HTTP reaches the directory (default http.DefaultClient).
	HTTP *http.Client
	Log  *slog.Logger
	Now  func() time.Time
	// RenewBefore is how long before it ends a certificate is made again,
	// Every how often they are looked at and Retry how long after a
	// failure the next try comes.
	RenewBefore, Every, Retry time.Duration
}

// Run answers HTTP-01 challenges on Listen and keeps every name's
// certificate valid until ctx ends. A name that fails is tried again
// later and logged, so a DNS record that comes late is no reason to stop.
func Run(ctx context.Context, c Config) error {
	m := newManager(c)
	ln, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return fmt.Errorf("the address for Let's Encrypt's challenges, %s: %w", c.Listen, err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(m.challenge), ReadHeaderTimeout: 10 * time.Second}
	// A relayed client's address comes in a PROXY header
	// (rookery.network.relay.relayed_web_source).
	go func() { _ = srv.Serve(proxyheader.Listen(ln)) }()
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	for {
		wait := m.renew(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

func newManager(c Config) *manager {
	if c.Directory == "" {
		c.Directory = LetsEncrypt
	}
	if c.HTTP == nil {
		c.HTTP = http.DefaultClient
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.RenewBefore == 0 {
		c.RenewBefore = DefaultRenewBefore
	}
	if c.Every == 0 {
		c.Every = DefaultEvery
	}
	if c.Retry == 0 {
		c.Retry = DefaultRetry
	}
	return &manager{c: c}
}

// renew certifies every name that needs it and says how long to wait for
// the next look.
func (m *manager) renew(ctx context.Context) time.Duration {
	wait := m.c.Every
	for _, n := range m.c.Names {
		if !needs(n, m.c.Now(), m.c.RenewBefore) {
			continue
		}
		if err := m.obtain(ctx, n); err != nil {
			if ctx.Err() != nil {
				return 0
			}
			var ke keyError
			if errors.As(err, &ke) {
				// A key that is not there yet is no call to Let's Encrypt:
				// the hub makes its own at its first start.
				m.c.Log.Info("waiting for the key of "+n.Name, "err", err)
				wait = min(wait, keyRetry)
				continue
			}
			m.c.Log.Warn("Let's Encrypt did not certify "+n.Name+"; trying again later: check that DNS gives its name this server's edge address and that port 80 reaches it", "name", n.Name, "err", err)
			wait = min(wait, m.c.Retry)
			continue
		}
		m.c.Log.Info("certified by Let's Encrypt", "name", n.Name)
	}
	return wait
}

type manager struct {
	c      Config
	tokens sync.Map // token -> key authorization
}

// challenge answers /.well-known/acme-challenge/TOKEN.
func (m *manager) challenge(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.URL.Path, "/.well-known/acme-challenge/")
	if v, found := m.tokens.Load(token); ok && found {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = fmt.Fprint(w, v)
		return
	}
	http.NotFound(w, r)
}

// needs says whether a name's certificate is missing, near its end, for
// another name or for another key.
func needs(n Name, now time.Time, renewBefore time.Duration) bool {
	leaf := readLeaf(n.CertFile)
	if leaf == nil || leaf.NotAfter.Sub(now) < renewBefore || leaf.VerifyHostname(n.Name) != nil {
		return true
	}
	key, err := readKey(n.KeyFile)
	if err != nil {
		return true
	}
	pub, ok := key.Public().(interface{ Equal(crypto.PublicKey) bool })
	return !ok || !pub.Equal(leaf.PublicKey)
}

func readLeaf(path string) *x509.Certificate {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	blk, _ := pem.Decode(b)
	if blk == nil || blk.Type != "CERTIFICATE" {
		return nil
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return nil
	}
	return c
}

func readKey(path string) (crypto.Signer, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, fmt.Errorf("%s holds no PEM", path)
	}
	for _, parse := range []func([]byte) (any, error){
		func(d []byte) (any, error) { return x509.ParsePKCS8PrivateKey(d) },
		func(d []byte) (any, error) { return x509.ParseECPrivateKey(d) },
		func(d []byte) (any, error) { return x509.ParsePKCS1PrivateKey(d) },
	} {
		if k, err := parse(blk.Bytes); err == nil {
			if s, ok := k.(crypto.Signer); ok {
				return s, nil
			}
		}
	}
	return nil, fmt.Errorf("%s holds no private key I can read", path)
}

func writePEM(path, typ string, der []byte, mode os.FileMode) error {
	return writeFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), mode)
}

// writeFile writes a file whole or not at all.
func writeFile(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// accountKey is the key of the ACME account, made on first use.
func (m *manager) accountKey() (crypto.Signer, error) {
	path := filepath.Join(m.c.Dir, accountKeyFile)
	if k, err := readKey(path); err == nil {
		return k, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, err
	}
	return k, writePEM(path, "EC PRIVATE KEY", der, 0o600)
}

// key is the key of a name, which Name.MakeKey makes when it is missing.
func (n Name) key() (crypto.Signer, error) {
	k, err := readKey(n.KeyFile)
	if err == nil || !errors.Is(err, os.ErrNotExist) || !n.MakeKey {
		return k, err
	}
	ek, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(ek)
	if err != nil {
		return nil, err
	}
	return ek, writePEM(n.KeyFile, "EC PRIVATE KEY", der, 0o600)
}

// obtain makes the certificate of a name: it answers the challenge of an
// order for it and finishes the order with a request for the name's key.
func (m *manager) obtain(ctx context.Context, n Name) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	key, err := n.key()
	if err != nil {
		return keyError{fmt.Errorf("the key of %s: %w", n.Name, err)}
	}
	acctKey, err := m.accountKey()
	if err != nil {
		return fmt.Errorf("the ACME account's key: %w", err)
	}
	cl := &xacme.Client{Key: acctKey, DirectoryURL: m.c.Directory, HTTPClient: m.c.HTTP, UserAgent: "rookery"}
	acct := &xacme.Account{}
	if m.c.Email != "" {
		acct.Contact = []string{"mailto:" + m.c.Email}
	}
	if _, err := cl.Register(ctx, acct, xacme.AcceptTOS); err != nil && !errors.Is(err, xacme.ErrAccountAlreadyExists) {
		return fmt.Errorf("registering the ACME account: %w", err)
	}
	order, err := cl.AuthorizeOrder(ctx, xacme.DomainIDs(n.Name))
	if err != nil {
		return fmt.Errorf("ordering a certificate: %w", err)
	}
	for _, u := range order.AuthzURLs {
		if err := m.authorize(ctx, cl, u); err != nil {
			return err
		}
	}
	if order, err = cl.WaitOrder(ctx, order.URI); err != nil {
		return fmt.Errorf("waiting for the order: %w", err)
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{n.Name}}, key)
	if err != nil {
		return err
	}
	der, _, err := cl.CreateOrderCert(ctx, order.FinalizeURL, csr, true)
	if err != nil {
		return fmt.Errorf("finishing the order: %w", err)
	}
	var chain []byte
	for _, d := range der {
		chain = append(chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d})...)
	}
	return writeFile(n.CertFile, chain, 0o644)
}

// authorize answers the HTTP-01 challenge of one authorization.
func (m *manager) authorize(ctx context.Context, cl *xacme.Client, url string) error {
	z, err := cl.GetAuthorization(ctx, url)
	if err != nil {
		return fmt.Errorf("reading the authorization: %w", err)
	}
	if z.Status == xacme.StatusValid {
		return nil
	}
	var chal *xacme.Challenge
	for _, c := range z.Challenges {
		if c.Type == "http-01" {
			chal = c
		}
	}
	if chal == nil {
		return errors.New("the CA offers no HTTP-01 challenge for it")
	}
	resp, err := cl.HTTP01ChallengeResponse(chal.Token)
	if err != nil {
		return err
	}
	m.tokens.Store(chal.Token, resp)
	defer m.tokens.Delete(chal.Token)
	if _, err := cl.Accept(ctx, chal); err != nil {
		return fmt.Errorf("accepting the challenge: %w", err)
	}
	if _, err := cl.WaitAuthorization(ctx, z.URI); err != nil {
		return fmt.Errorf("the CA could not reach the challenge: %w", err)
	}
	return nil
}
