// Package pki is Nebula's certificates as Rookery uses them (plan section
// 6): version 2 certificates on Curve25519, CAs restricted by groups and
// given the whole overlay network (spike 2: a network restriction also
// compares prefix lengths, so it cannot keep one CA out of a part of the
// range), key pairs made where they are used, and certificates backdated a
// minute so a peer whose clock is a little behind does not see one from the
// future (spike 3).
package pki

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"slices"
	"time"

	"github.com/slackhq/nebula/cert"
)

// Backdate is how far before the signing time a certificate starts.
const Backdate = time.Minute

// CA is a Nebula CA: its certificate, and its key when this side holds it.
type CA struct {
	Cert cert.Certificate
	// Key is the Ed25519 private key; nil for a CA whose key is elsewhere,
	// such as the offline CA on the server.
	Key ed25519.PrivateKey
}

// NewCA makes a CA restricted to groups, for the networks given (the whole
// overlay), valid for life.
func NewCA(name string, groups []string, networks []netip.Prefix, life time.Duration) (*CA, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now().Add(-Backdate).Truncate(time.Second)
	t := &cert.TBSCertificate{
		Version: cert.Version2, Curve: cert.Curve_CURVE25519, Name: name, IsCA: true,
		NotBefore: now, NotAfter: now.Add(life), PublicKey: pub,
		Networks: networks, Groups: slices.Clone(groups),
	}
	c, err := t.Sign(nil, cert.Curve_CURVE25519, priv)
	if err != nil {
		return nil, fmt.Errorf("pki: sign the CA %s: %w", name, err)
	}
	return &CA{Cert: c, Key: priv}, nil
}

// CertPEM is the CA's certificate as PEM.
func (ca *CA) CertPEM() []byte { return MustPEM(ca.Cert) }

// KeyPEM is the CA's key as PEM, or nil.
func (ca *CA) KeyPEM() []byte {
	if ca.Key == nil {
		return nil
	}
	return cert.MarshalSigningPrivateKeyToPEM(cert.Curve_CURVE25519, ca.Key)
}

// Fingerprint is the CA certificate's fingerprint.
func (ca *CA) Fingerprint() string { return Fingerprint(ca.Cert) }

// ParseCA reads a CA from its certificate and, if keyPEM is not empty, its
// key, and checks that they are a pair.
func ParseCA(certPEM, keyPEM []byte) (*CA, error) {
	c, _, err := cert.UnmarshalCertificateFromPEM(certPEM)
	if err != nil {
		return nil, fmt.Errorf("pki: the CA certificate: %w", err)
	}
	if !c.IsCA() {
		return nil, errors.New("pki: the certificate is not a CA")
	}
	ca := &CA{Cert: c}
	if len(bytes.TrimSpace(keyPEM)) == 0 {
		return ca, nil
	}
	k, _, curve, err := cert.UnmarshalSigningPrivateKeyFromPEM(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("pki: the CA key: %w", err)
	}
	if curve != cert.Curve_CURVE25519 {
		return nil, fmt.Errorf("pki: the CA key is %s, not Curve25519", curve)
	}
	if err := c.VerifyPrivateKey(curve, k); err != nil {
		return nil, fmt.Errorf("pki: the CA key does not belong to %s: %w", c.Name(), err)
	}
	ca.Key = ed25519.PrivateKey(k)
	return ca, nil
}

// LoadCA reads a CA from files; keyFile may be "".
func LoadCA(certFile, keyFile string) (*CA, error) {
	c, err := os.ReadFile(certFile)
	if err != nil {
		return nil, err
	}
	var k []byte
	if keyFile != "" {
		if k, err = os.ReadFile(keyFile); err != nil {
			return nil, err
		}
	}
	return ParseCA(c, k)
}

// Request is a certificate to sign.
type Request struct {
	// Name is the certificate's name, which the lighthouse's DNS serves.
	Name string
	// Network is the overlay address with the overlay's prefix length,
	// such as 10.42.1.7/16, so the host routes the whole overlay.
	Network netip.Prefix
	Groups  []string
	// PublicKey is the X25519 public key, raw or as PEM.
	PublicKey []byte
	Life      time.Duration
}

// Sign signs a certificate. It never outlives the CA: the end is cut to
// the CA's. The CA's restrictions are checked here as peers will check
// them.
func (ca *CA) Sign(r Request) (cert.Certificate, error) {
	if ca.Key == nil {
		return nil, fmt.Errorf("pki: this side does not hold the key of %s", ca.Cert.Name())
	}
	pub, err := ParsePublicKey(r.PublicKey)
	if err != nil {
		return nil, err
	}
	if !r.Network.IsValid() {
		return nil, errors.New("pki: a certificate needs an overlay address")
	}
	now := time.Now().Add(-Backdate).Truncate(time.Second)
	if now.Before(ca.Cert.NotBefore()) {
		now = ca.Cert.NotBefore()
	}
	end := now.Add(r.Life + Backdate)
	if end.After(ca.Cert.NotAfter()) {
		end = ca.Cert.NotAfter()
	}
	t := &cert.TBSCertificate{
		Version: cert.Version2, Curve: cert.Curve_CURVE25519, Name: r.Name,
		Networks: []netip.Prefix{r.Network}, Groups: slices.Clone(r.Groups),
		NotBefore: now, NotAfter: end, PublicKey: pub,
	}
	c, err := t.Sign(ca.Cert, cert.Curve_CURVE25519, ca.Key)
	if err != nil {
		return nil, fmt.Errorf("pki: sign %s with %s: %w", r.Name, ca.Cert.Name(), err)
	}
	return c, nil
}

// KeyPair is an X25519 key pair for a Nebula certificate. It is made where
// it is used; only the public key travels.
type KeyPair struct{ Public, Private []byte }

// NewKeyPair makes a key pair.
func NewKeyPair() (KeyPair, error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return KeyPair{}, err
	}
	return KeyPair{Public: k.PublicKey().Bytes(), Private: k.Bytes()}, nil
}

// PublicPEM is the public key as PEM.
func (k KeyPair) PublicPEM() []byte {
	return cert.MarshalPublicKeyToPEM(cert.Curve_CURVE25519, k.Public)
}

// PrivatePEM is the private key as PEM.
func (k KeyPair) PrivatePEM() []byte {
	return cert.MarshalPrivateKeyToPEM(cert.Curve_CURVE25519, k.Private)
}

// ParsePrivateKey reads a private key from PEM and derives its public key.
func ParsePrivateKey(b []byte) (KeyPair, error) {
	k, _, curve, err := cert.UnmarshalPrivateKeyFromPEM(b)
	if err != nil {
		return KeyPair{}, fmt.Errorf("pki: the private key: %w", err)
	}
	if curve != cert.Curve_CURVE25519 {
		return KeyPair{}, fmt.Errorf("pki: the private key is %s, not Curve25519", curve)
	}
	pk, err := ecdh.X25519().NewPrivateKey(k)
	if err != nil {
		return KeyPair{}, err
	}
	return KeyPair{Public: pk.PublicKey().Bytes(), Private: k}, nil
}

// ParsePublicKey reads an X25519 public key, raw (32 bytes) or as PEM.
func ParsePublicKey(b []byte) ([]byte, error) {
	if len(b) == 32 {
		return slices.Clone(b), nil
	}
	k, _, curve, err := cert.UnmarshalPublicKeyFromPEM(b)
	if err != nil {
		return nil, fmt.Errorf("pki: a public key is 32 bytes or PEM: %w", err)
	}
	if curve != cert.Curve_CURVE25519 {
		return nil, fmt.Errorf("pki: the public key is %s, not Curve25519", curve)
	}
	return k, nil
}

// Fingerprint is a certificate's fingerprint, in hex, as the blocklist
// takes it.
func Fingerprint(c cert.Certificate) string {
	fp, err := c.Fingerprint()
	if err != nil {
		panic(fmt.Sprintf("pki: fingerprint of %s: %v", c.Name(), err))
	}
	return fp
}

// MustPEM is a certificate as PEM.
func MustPEM(c cert.Certificate) []byte {
	b, err := c.MarshalPEM()
	if err != nil {
		panic(fmt.Sprintf("pki: PEM of %s: %v", c.Name(), err))
	}
	return b
}

// ParseCertificate reads one certificate from PEM.
func ParseCertificate(b []byte) (cert.Certificate, error) {
	c, _, err := cert.UnmarshalCertificateFromPEM(b)
	if err != nil {
		return nil, fmt.Errorf("pki: %w", err)
	}
	return c, nil
}

// ParseBundle reads every certificate of a PEM bundle, such as the CAs a
// machine trusts.
func ParseBundle(b []byte) ([]cert.Certificate, error) {
	var out []cert.Certificate
	rest := bytes.TrimSpace(b)
	for len(rest) > 0 {
		c, r, err := cert.UnmarshalCertificateFromPEM(rest)
		if err != nil {
			return nil, fmt.Errorf("pki: certificate %d of the bundle: %w", len(out)+1, err)
		}
		out = append(out, c)
		rest = bytes.TrimSpace(r)
	}
	return out, nil
}

// Bundle is certificates as one PEM bundle.
func Bundle(cs ...cert.Certificate) []byte {
	var b []byte
	for _, c := range cs {
		b = append(b, MustPEM(c)...)
	}
	return b
}

// Raw is a version 2 certificate's bytes without the PEM armour, for
// compact tokens; FromRaw reads them back.
func Raw(c cert.Certificate) []byte {
	b, err := c.Marshal()
	if err != nil {
		panic(fmt.Sprintf("pki: marshal %s: %v", c.Name(), err))
	}
	return b
}

// FromRaw reads a version 2 certificate from Raw's bytes.
func FromRaw(b []byte) (cert.Certificate, error) {
	return ParseCertificate(pem.EncodeToMemory(&pem.Block{Type: cert.CertificateV2Banner, Bytes: b}))
}

// Verify checks a certificate against CAs as a peer does: signature,
// time, the CA's groups and networks, and the blocklist.
func Verify(c cert.Certificate, cas []cert.Certificate, blocklist []string, now time.Time) error {
	pool := cert.NewCAPool()
	for _, ca := range cas {
		if err := pool.AddCA(ca); err != nil {
			return fmt.Errorf("pki: CA %s: %w", ca.Name(), err)
		}
	}
	for _, fp := range blocklist {
		pool.BlocklistFingerprint(fp)
	}
	_, err := pool.VerifyCertificate(now, c)
	return err
}

// unconstrained presents a CA without its group and network limits.
type unconstrained struct{ cert.Certificate }

func (unconstrained) Groups() []string               { return nil }
func (unconstrained) Networks() []netip.Prefix       { return nil }
func (unconstrained) UnsafeNetworks() []netip.Prefix { return nil }

// Forge signs a certificate past the CA's group restriction, with the CA's
// real key and fingerprint: what someone who stole the key could make.
// Peers refuse it. It exists for tests of that.
func (ca *CA) Forge(r Request) (cert.Certificate, error) {
	pub, err := ParsePublicKey(r.PublicKey)
	if err != nil {
		return nil, err
	}
	now := time.Now().Add(-Backdate).Truncate(time.Second)
	t := &cert.TBSCertificate{Version: cert.Version2, Curve: cert.Curve_CURVE25519, Name: r.Name,
		Networks: []netip.Prefix{r.Network}, Groups: r.Groups, NotBefore: now, NotAfter: now.Add(r.Life), PublicKey: pub}
	return t.Sign(unconstrained{ca.Cert}, cert.Curve_CURVE25519, ca.Key)
}
