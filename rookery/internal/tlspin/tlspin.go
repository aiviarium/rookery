// Package tlspin checks a server by the SHA-256 of its certificate's
// SubjectPublicKeyInfo, the pin the hub writes to endpoints.json (and
// Sparrow's Dial.pin). The certificate is self-signed and remade at each
// start; its key, and so the pin, stays.
package tlspin

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Of returns a certificate's pin.
func Of(c *x509.Certificate) []byte {
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return sum[:]
}

// Parse reads a pin written as 64 hex digits.
func Parse(s string) ([]byte, error) {
	b, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != sha256.Size {
		return nil, fmt.Errorf("a pin is %d hex digits", 2*sha256.Size)
	}
	return b, nil
}

// Config returns a client TLS configuration that accepts exactly the
// server whose certificate has this pin, whatever its names or dates.
func Config(pin []byte, nextProtos ...string) *tls.Config {
	return &tls.Config{
		InsecureSkipVerify: true, // replaced by the pin check below
		NextProtos:         nextProtos,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the server presented no certificate")
			}
			got := Of(cs.PeerCertificates[0])
			if subtle.ConstantTimeCompare(got, pin) != 1 {
				return fmt.Errorf("the server's certificate pin is %x, not the %x expected; is this the right hub?", got, pin)
			}
			return nil
		},
	}
}
