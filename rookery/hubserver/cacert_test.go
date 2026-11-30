package hubserver

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCACert(t *testing.T) {
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"hub.mesh.internal"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "hub.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	if c, ok := caCert(file, key, log); !ok || c.Leaf.DNSNames[0] != "hub.mesh.internal" {
		t.Fatalf("the CA's certificate for the hub's key is not used: %v", ok)
	}
	if _, ok := caCert(file, other, log); ok {
		t.Fatal("a certificate for another key is used")
	}
	if _, ok := caCert("", key, log); ok {
		t.Fatal("no file gives a certificate")
	}
}

// The edge's certificate is read again when the proxy renews it, at most
// once a minute, and only one for the hub's key replaces the one in use.
func TestEdgeCertificateReload(t *testing.T) {
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	file := filepath.Join(t.TempDir(), "hub.crt")
	write := func(serial int64, k *ecdsa.PrivateKey, mod time.Time) {
		der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{"hub.example.test"},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}, ca, &k.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	e := &edgeCertificate{file: file, key: key, log: slog.New(slog.DiscardHandler), now: func() time.Time { return now }}
	if e.load(); e.get() != nil {
		t.Fatal("a certificate before there is a file")
	}
	write(2, key, now)
	if e.get() != nil {
		t.Fatal("the file was read again within a minute")
	}
	now = now.Add(edgeCertCheck)
	if c := e.get(); c == nil || c.Leaf.SerialNumber.Int64() != 2 {
		t.Fatal("the new file was not read")
	}
	write(3, other, now.Add(time.Second))
	now = now.Add(edgeCertCheck)
	if c := e.get(); c == nil || c.Leaf.SerialNumber.Int64() != 2 {
		t.Fatal("a certificate for another key replaced the hub's")
	}
	write(4, key, now.Add(2*time.Second))
	now = now.Add(edgeCertCheck)
	if c := e.get(); c == nil || c.Leaf.SerialNumber.Int64() != 4 {
		t.Fatal("the renewed certificate was not read")
	}
}
