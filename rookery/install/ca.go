package install

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
)

// ensureCA keeps Rookery's CA and, when identity is set, the identity
// provider's certificate for it. The CA is constrained to mesh.internal
// and to the names it must certify beyond (the edge's, when Let's Encrypt
// cannot), so its key cannot mint a certificate a browser would take for
// anything else. A CA that does not cover names is made again; the leaf
// is made again when its name changes or it nears its end.
func ensureCA(names []string, identity string) (string, error) {
	var detail string
	caKey, ca, err := loadCA()
	switch {
	case errors.Is(err, os.ErrNotExist):
		if caKey, ca, err = newCA(names); err != nil {
			return "", err
		}
		detail = "made the CA"
	case err != nil:
		return "", err
	case !caPermits(ca, names):
		if caKey, ca, err = newCA(names); err != nil {
			return "", err
		}
		detail = "made the CA again for " + strings.Join(names, ", ") + " (machines that joined before trust the old one: give them the new " + config.CAFile + ")"
	}
	if identity == "" || leafOK(identity, ca) {
		if detail == "" {
			return "valid", nil
		}
		return detail, nil
	}
	if err := newLeaf(identity, caKey, ca); err != nil {
		return "", err
	}
	if detail != "" {
		return detail + " and the certificate for " + identity, nil
	}
	return "made the certificate for " + identity, nil
}

// caPermits reports whether the CA's name constraints let it certify
// every name.
func caPermits(ca *x509.Certificate, names []string) bool {
	for _, n := range names {
		ok := false
		for _, d := range ca.PermittedDNSDomains {
			if strings.HasPrefix(d, ".") {
				ok = ok || strings.HasSuffix(n, d)
			} else {
				ok = ok || n == d || strings.HasSuffix(n, "."+d)
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func readPEM(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, fmt.Errorf("%s holds no PEM block", path)
	}
	return blk.Bytes, nil
}

func loadCA() (*ecdsa.PrivateKey, *x509.Certificate, error) {
	kb, err := readPEM(secretPath(caKeyFile))
	if err != nil {
		return nil, nil, err
	}
	cb, err := readPEM(config.CAFile)
	if err != nil {
		return nil, nil, err
	}
	k, err := x509.ParseECPrivateKey(kb)
	if err != nil {
		return nil, nil, err
	}
	c, err := x509.ParseCertificate(cb)
	return k, c, err
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return n
}

func newCA(names []string) (*ecdsa.PrivateKey, *x509.Certificate, error) {
	return newCAAt(names, config.CAFile, secretPath(caKeyFile))
}

func newCAAt(names []string, certFile, keyFile string) (*ecdsa.PrivateKey, *x509.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	t := &x509.Certificate{
		SerialNumber:                serial(),
		Subject:                     pkix.Name{CommonName: "Rookery services CA"},
		NotBefore:                   now.Add(-time.Hour),
		NotAfter:                    now.AddDate(10, 0, 0),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{".mesh.internal", "mesh.internal"},
	}
	for _, n := range names {
		if !caPermits(t, []string{n}) {
			t.PermittedDNSDomains = append(t.PermittedDNSDomains, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	if err := config.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600); err != nil {
		return nil, nil, err
	}
	if err := config.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return nil, nil, err
	}
	c, err := x509.ParseCertificate(der)
	return key, c, err
}

func leafOK(name string, ca *x509.Certificate) bool {
	return leafOKAt(name, ca, secretPath(identityCertFile), secretPath(identityKeyFile))
}

func leafOKAt(name string, ca *x509.Certificate, certFile, keyFile string) bool {
	b, err := readPEM(certFile)
	if err != nil {
		return false
	}
	if _, err := os.Stat(keyFile); err != nil {
		return false
	}
	c, err := x509.ParseCertificate(b)
	if err != nil || time.Until(c.NotAfter) < 30*24*time.Hour || c.Subject.CommonName != "" {
		return false
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	_, err = c.Verify(x509.VerifyOptions{Roots: pool, DNSName: name})
	return err == nil
}

func newLeaf(name string, caKey *ecdsa.PrivateKey, ca *x509.Certificate) error {
	return newLeafAt(name, caKey, ca, secretPath(identityCertFile), secretPath(identityKeyFile))
}

func newLeafAt(name string, caKey *ecdsa.PrivateKey, ca *x509.Certificate, certFile, keyFile string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	now := time.Now()
	// No common name: OpenSSL checks a common name that looks like a host
	// name against the CA's DNS constraints, and an address is not under
	// mesh.internal. The names are in the SAN only.
	t := &x509.Certificate{
		SerialNumber: serial(),
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(1, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(name); ip != nil {
		t.IPAddresses = []net.IP{ip}
	} else {
		t.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, t, ca, &key.PublicKey, caKey)
	if err != nil {
		return err
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := config.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder}), 0o600); err != nil {
		return err
	}
	return config.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}

// hubCertFile is the hub's certificate from Rookery's CA, in the hub's
// directory, for its key there.
func hubCertFile() string { return filepath.Join(config.HubDir(config.DataDir), "hub.pem") }

// ensureHubCert keeps a certificate for the hub's key, signed by
// Rookery's CA, for names, so that a browser or the desktop app that
// trusts the CA reaches the hub. The key stays, and with it the pin.
// changed is true when the hub must restart to serve it.
func ensureHubCert(names []string, uid, gid int) (detail string, changed bool, err error) {
	caKey, ca, err := loadCA()
	if err != nil {
		return "", false, err
	}
	keyFile := filepath.Join(config.HubDir(config.DataDir), config.HubKeyFile)
	key, err := hubKey(keyFile, uid, gid)
	if err != nil {
		return "", false, err
	}
	if b, err := readPEM(hubCertFile()); err == nil {
		if c, err := x509.ParseCertificate(b); err == nil && time.Until(c.NotAfter) > 30*24*time.Hour {
			pool := x509.NewCertPool()
			pool.AddCert(ca)
			pk, ok := c.PublicKey.(*ecdsa.PublicKey)
			valid := ok && pk.Equal(&key.PublicKey) && len(c.DNSNames) == len(names)
			for _, n := range names {
				if _, err := c.Verify(x509.VerifyOptions{Roots: pool, DNSName: n}); err != nil {
					valid = false
				}
			}
			if valid {
				return "the hub's is valid", false, nil
			}
		}
	}
	now := time.Now()
	t := &x509.Certificate{
		SerialNumber: serial(),
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(1, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     names,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, ca, &key.PublicKey, caKey)
	if err != nil {
		return "", false, err
	}
	if err := config.WriteFile(hubCertFile(), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return "", false, err
	}
	return "made the hub's for " + strings.Join(names, ", "), true, nil
}

// hubKey reads the hub's key, or makes it as the hub would, owned by the
// hub's account.
func hubKey(path string, uid, gid int) (*ecdsa.PrivateKey, error) {
	if b, err := readPEM(path); err == nil {
		return x509.ParseECPrivateKey(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := config.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	return key, os.Chown(path, uid, gid)
}
