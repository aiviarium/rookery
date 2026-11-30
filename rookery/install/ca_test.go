package install

import (
	"crypto/x509"
	"os/exec"
	"testing"
)

// The leaf must pass Go's and OpenSSL's checks against the constrained CA.
func TestCAAndLeaf(t *testing.T) {
	for _, name := range []string{"id.mesh.internal", "idp.example.com"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			caFile, keyFile := dir+"/ca.pem", dir+"/ca.key"
			caKey, ca, err := newCAAt([]string{name, "hub.example.com"}, caFile, keyFile)
			if err != nil {
				t.Fatal(err)
			}
			leafFile, leafKey := dir+"/leaf.pem", dir+"/leaf.key"
			if err := newLeafAt(name, caKey, ca, leafFile, leafKey); err != nil {
				t.Fatal(err)
			}
			if !leafOKAt(name, ca, leafFile, leafKey) {
				t.Fatal("the leaf does not verify")
			}
			if leafOKAt("other.example.com", ca, leafFile, leafKey) {
				t.Fatal("the leaf verifies for another name")
			}
			if !caPermits(ca, []string{"hub.mesh.internal", "hub.example.com", name}) || caPermits(ca, []string{"other.example.com"}) {
				t.Fatalf("the CA's constraints are %v", ca.PermittedDNSDomains)
			}
			b, _ := readPEM(leafFile)
			c, _ := x509.ParseCertificate(b)
			if c.Subject.CommonName != "" {
				t.Fatal("the leaf has a common name")
			}
			openssl, err := exec.LookPath("openssl")
			if err != nil {
				t.Skip("no openssl")
			}
			flag := "-verify_hostname"
			if c.IPAddresses != nil {
				flag = "-verify_ip"
			}
			if out, err := exec.Command(openssl, "verify", "-CAfile", caFile, flag, name, leafFile).CombinedOutput(); err != nil {
				t.Fatalf("openssl: %v: %s", err, out)
			}
		})
	}
}
