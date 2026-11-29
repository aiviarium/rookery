package pki

import (
	"github.com/slackhq/nebula/cert"

	"net/netip"
	"strings"
	"testing"
	"time"
)

var overlay = []netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")}

func TestCAsAreRestrictedByGroups(t *testing.T) {
	online, err := NewCA("rookery-online", []string{"host", "user"}, overlay, 365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	offline, err := NewCA("rookery-offline", []string{"hub", "ops"}, overlay, 10*365*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	kp, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	host, err := online.Sign(Request{Name: "web.mesh.internal", Network: netip.MustParsePrefix("10.42.1.5/16"), Groups: []string{"host"}, PublicKey: kp.PublicPEM(), Life: 7 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	cas := []cert.Certificate{online.Cert, offline.Cert}
	if err := Verify(host, cas, nil, time.Now()); err != nil {
		t.Fatalf("a host certificate: %v", err)
	}
	if !host.NotBefore().Before(time.Now().Add(-50 * time.Second)) {
		t.Errorf("not backdated: %v", host.NotBefore())
	}
	if _, err := online.Sign(Request{Name: "x", Network: netip.MustParsePrefix("10.42.0.9/16"), Groups: []string{"hub"}, PublicKey: kp.Public, Life: time.Hour}); err == nil {
		t.Fatal("the online CA signed a hub certificate")
	}
	forged, err := online.Forge(Request{Name: "x", Network: netip.MustParsePrefix("10.42.0.9/16"), Groups: []string{"hub"}, PublicKey: kp.Public, Life: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if forged.Issuer() != online.Fingerprint() {
		t.Fatal("the forged certificate does not name the real CA")
	}
	if err := Verify(forged, cas, nil, time.Now()); err == nil || !strings.Contains(err.Error(), "group not present") {
		t.Fatalf("peers take a forged hub certificate: %v", err)
	}
	if err := Verify(host, cas, []string{Fingerprint(host)}, time.Now()); err == nil {
		t.Fatal("a blocklisted certificate verifies")
	}
	// A certificate never outlives its CA.
	short, err := NewCA("short", []string{"host"}, overlay, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	c, err := short.Sign(Request{Name: "y", Network: netip.MustParsePrefix("10.42.1.6/16"), Groups: []string{"host"}, PublicKey: kp.Public, Life: 7 * 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !c.NotAfter().Equal(short.Cert.NotAfter()) {
		t.Fatalf("ends %v, the CA %v", c.NotAfter(), short.Cert.NotAfter())
	}
}

func TestRoundTrips(t *testing.T) {
	ca, err := NewCA("ca", []string{"host"}, overlay, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseCA(ca.CertPEM(), ca.KeyPEM())
	if err != nil || again.Fingerprint() != ca.Fingerprint() || again.Key == nil {
		t.Fatalf("ParseCA: %v", err)
	}
	other, _ := NewCA("other", []string{"host"}, overlay, time.Hour)
	if _, err := ParseCA(ca.CertPEM(), other.KeyPEM()); err == nil {
		t.Fatal("a CA with another's key")
	}
	kp, _ := NewKeyPair()
	back, err := ParsePrivateKey(kp.PrivatePEM())
	if err != nil || string(back.Public) != string(kp.Public) {
		t.Fatalf("ParsePrivateKey: %v", err)
	}
	c, _ := ca.Sign(Request{Name: "z", Network: netip.MustParsePrefix("10.42.1.7/16"), Groups: []string{"host"}, PublicKey: kp.Public, Life: time.Hour})
	raw, err := FromRaw(Raw(c))
	if err != nil || Fingerprint(raw) != Fingerprint(c) {
		t.Fatalf("FromRaw: %v", err)
	}
	b, err := ParseBundle(Bundle(ca.Cert, other.Cert))
	if err != nil || len(b) != 2 {
		t.Fatalf("ParseBundle: %v %d", err, len(b))
	}
}
