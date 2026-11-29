// Command gen makes the CAs, host certificates and Nebula configurations of
// spike 2, and checks the CA rules of nebula/cert as a library. Usage:
//
//	gen OUTDIR
//
// It prints one line per library check and writes OUTDIR/<host>/ (config.yml,
// host.crt, host.key, cas.pem) for every container, plus OUTDIR/fingerprints.
package main

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/slackhq/nebula/cert"
	"go.yaml.in/yaml/v3"
)

type ca struct {
	c   cert.Certificate
	key []byte
	pem []byte
}

func newCA(name string, nets []string, groups []string) *ca {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(err)
	now := time.Now().Add(-time.Minute).Truncate(time.Second)
	t := &cert.TBSCertificate{Version: cert.Version2, Curve: cert.Curve_CURVE25519, Name: name, IsCA: true,
		NotBefore: now, NotAfter: now.Add(365 * 24 * time.Hour), PublicKey: pub, Networks: prefixes(nets), Groups: groups}
	c, err := t.Sign(nil, cert.Curve_CURVE25519, priv)
	must(err)
	p, err := c.MarshalPEM()
	must(err)
	return &ca{c: c, key: priv, pem: p}
}

func prefixes(ss []string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range ss {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

// leaf is an unsigned host certificate and its private key.
func leaf(name, network string, groups []string, life time.Duration) (*cert.TBSCertificate, []byte) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	must(err)
	now := time.Now().Add(-time.Minute).Truncate(time.Second)
	return &cert.TBSCertificate{Version: cert.Version2, Curve: cert.Curve_CURVE25519, Name: name,
		Networks: prefixes([]string{network}), Groups: groups, NotBefore: now, NotAfter: now.Add(life),
		PublicKey: k.PublicKey().Bytes()}, k.Bytes()
}

// unconstrained presents a CA without its group and network limits, so
// that SignWith's own check passes. The issuer fingerprint and the key are
// the real CA's: this is the certificate someone who stole the online CA's
// key could make. Peers must refuse it.
type unconstrained struct{ cert.Certificate }

func (unconstrained) Groups() []string               { return nil }
func (unconstrained) Networks() []netip.Prefix       { return nil }
func (unconstrained) UnsafeNetworks() []netip.Prefix { return nil }

func check(name string, ok bool, detail string) {
	v := "PASS"
	if !ok {
		v = "FAIL"
		failed = true
	}
	fmt.Printf("%s  library: %s (%s)\n", v, name, detail)
}

var failed bool

func main() {
	out := os.Args[1]
	// Both CAs are limited to the overlay, 10.42.0.0/16, not to the plan's
	// infrastructure and workload ranges: a CA limited to a /24 can only
	// sign certificates of /24 or narrower, and a host routes only its own
	// certificate's network (see the README and the "narrow" host).
	online := newCA("rookery-online", []string{"10.42.0.0/16"}, []string{"host", "node", "machine", "user"})
	offline := newCA("rookery-offline", []string{"10.42.0.0/16"}, []string{"hub", "rookery", "lighthouse", "ops"})
	narrow := newCA("rookery-narrow", []string{"10.42.1.0/24"}, []string{"host"})

	// --- Library checks -------------------------------------------------
	t, _ := leaf("x", "10.42.1.50/16", []string{"hub"}, time.Hour)
	_, err := t.Sign(online.c, cert.Curve_CURVE25519, online.key)
	check("the online CA refuses to sign a group outside its list", err != nil, fmt.Sprint(err))
	t, _ = leaf("x", "10.43.0.50/16", []string{"host"}, time.Hour)
	_, err = t.Sign(online.c, cert.Curve_CURVE25519, online.key)
	check("the online CA refuses to sign an address outside its networks", err != nil, fmt.Sprint(err))
	t, _ = leaf("x", "10.42.1.50/16", []string{"host"}, time.Hour)
	_, err = t.Sign(narrow.c, cert.Curve_CURVE25519, narrow.key)
	check("a CA limited to 10.42.1.0/24 refuses 10.42.1.50/16: the prefix length must be at least the CA's", err != nil, fmt.Sprint(err))
	t, _ = leaf("x", "10.42.1.50/24", []string{"host"}, time.Hour)
	_, err = t.Sign(narrow.c, cert.Curve_CURVE25519, narrow.key)
	check("the same CA signs 10.42.1.50/24", err == nil, fmt.Sprint(err))
	t, _ = leaf("x", "10.42.1.50/16", []string{"host"}, 2*365*24*time.Hour)
	_, err = t.Sign(online.c, cert.Curve_CURVE25519, online.key)
	check("the online CA refuses a certificate that outlives it", err != nil, fmt.Sprint(err))
	t, _ = leaf("x", "10.42.1.50/16", []string{"host"}, time.Hour)
	_, err = t.Sign(online.c, cert.Curve_CURVE25519, online.key)
	check("the online CA signs inside its limits", err == nil, fmt.Sprint(err))

	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().Truncate(time.Second)
	inter := &cert.TBSCertificate{Version: cert.Version2, Curve: cert.Curve_CURVE25519, Name: "intermediate", IsCA: true,
		NotBefore: now, NotAfter: now.Add(time.Hour), PublicKey: pub, Networks: prefixes([]string{"10.42.1.0/24"})}
	_, err = inter.Sign(online.c, cert.Curve_CURVE25519, online.key)
	check("no intermediate CAs: a CA cannot sign another CA", err != nil, fmt.Sprint(err))

	pool := cert.NewCAPool()
	must(pool.AddCA(online.c))
	must(pool.AddCA(offline.c))
	// A certificate signed by a host certificate's key, as if the host were
	// a CA: the issuer is not in the pool.
	hostT, hostKey := leaf("h", "10.42.1.60/16", []string{"host"}, time.Hour)
	hostC, err := hostT.Sign(online.c, cert.Curve_CURVE25519, online.key)
	must(err)
	_ = hostKey
	sub, _ := leaf("sub", "10.42.1.61/16", []string{"host"}, time.Hour)
	subC, err := sub.Sign(hostC, cert.Curve_CURVE25519, online.key) // the signature is irrelevant: the issuer is a leaf
	if err == nil {
		_, err = pool.VerifyCertificate(time.Now(), subC)
	}
	check("a certificate issued by a host certificate is not trusted", err != nil, fmt.Sprint(err))

	forgedT, _ := leaf("forged", "10.42.1.70/16", []string{"hub"}, time.Hour)
	forged, err := forgedT.Sign(unconstrained{online.c}, cert.Curve_CURVE25519, online.key)
	must(err)
	_, err = pool.VerifyCertificate(time.Now(), forged)
	check("a peer refuses a correctly signed certificate outside its CA's groups", err != nil, fmt.Sprint(err))

	// --- The containers --------------------------------------------------
	type host struct {
		name, addr string
		groups     []string
		by         *ca
		forge      bool
		lighthouse bool
		ip         string // underlay address on the Docker network
	}
	hosts := []host{
		{name: "lighthouse.mesh.internal", addr: "10.42.0.1/16", groups: []string{"lighthouse"}, by: offline, lighthouse: true, ip: "192.168.242.10"},
		{name: "hub.mesh.internal", addr: "10.42.0.2/16", groups: []string{"hub"}, by: offline, ip: "192.168.242.11"},
		{name: "ops.mesh.internal", addr: "10.42.0.3/16", groups: []string{"ops"}, by: offline, ip: "192.168.242.12"},
		{name: "a.mesh.internal", addr: "10.42.1.1/16", groups: []string{"host"}, by: online, ip: "192.168.242.21"},
		{name: "b.mesh.internal", addr: "10.42.1.2/16", groups: []string{"host"}, by: online, ip: "192.168.242.22"},
		// Signed with the online key, outside the online CA's limits.
		{name: "forged-group.mesh.internal", addr: "10.42.1.3/16", groups: []string{"hub"}, by: online, forge: true, ip: "192.168.242.31"},
		{name: "forged-net.mesh.internal", addr: "10.43.0.9/16", groups: []string{"host"}, by: online, forge: true, ip: "192.168.242.32"},
		// A legitimate online certificate in the infrastructure range: the
		// online CA cannot be kept out of it (see above).
		{name: "impostor.mesh.internal", addr: "10.42.0.9/16", groups: []string{"host"}, by: online, ip: "192.168.242.33"},
		// From the CA limited to 10.42.1.0/24: it can reach that /24 only.
		{name: "narrow.mesh.internal", addr: "10.42.1.4/24", groups: []string{"host"}, by: narrow, ip: "192.168.242.34"},
	}
	cas := append(append(append([]byte{}, online.pem...), offline.pem...), narrow.pem...)
	// Every host knows every underlay address, so a forged certificate is
	// shown to a directly, not only to the lighthouse.
	static := map[string]any{}
	for _, h := range hosts {
		static[strings.Split(h.addr, "/")[0]] = []string{h.ip + ":4242"}
	}
	var fps []string
	for _, h := range hosts {
		short := strings.TrimSuffix(h.name, ".mesh.internal")
		dir := filepath.Join(out, short)
		must(os.MkdirAll(dir, 0o755))
		t, key := leaf(h.name, h.addr, h.groups, 7*24*time.Hour)
		var signer cert.Certificate = h.by.c
		if h.forge {
			signer = unconstrained{h.by.c}
		}
		c, err := t.Sign(signer, cert.Curve_CURVE25519, h.by.key)
		must(err)
		p, err := c.MarshalPEM()
		must(err)
		fp, _ := c.Fingerprint()
		fps = append(fps, short+" "+fp)
		must(os.WriteFile(filepath.Join(dir, "host.crt"), p, 0o644))
		must(os.WriteFile(filepath.Join(dir, "host.key"), cert.MarshalPrivateKeyToPEM(cert.Curve_CURVE25519, key), 0o600))
		must(os.WriteFile(filepath.Join(dir, "cas.pem"), cas, 0o644))
		cfg := map[string]any{
			"pki": map[string]any{"ca": "/etc/nebula/cas.pem", "cert": "/etc/nebula/host.crt", "key": "/etc/nebula/host.key",
				"blocklist": []string{}, "disconnect_invalid": true},
			"static_host_map": static,
			"listen":          map[string]any{"host": "0.0.0.0", "port": 4242},
			"tun":             map[string]any{"dev": "nebula1", "mtu": 1300},
			"logging":         map[string]any{"level": "info"},
			"timers":          map[string]any{"connection_alive_interval": 2, "pending_deletion_interval": 4},
			"firewall": map[string]any{
				// Port 7003 is the stand-in for the hub's port: hosts send to it
				// only if the peer is in group hub from the offline CA, so an
				// online-signed certificate on a hub address gets nothing.
				"outbound": []any{
					map[string]any{"port": 7003, "proto": "tcp", "group": "hub", "ca_name": "rookery-offline"},
					map[string]any{"port": "1-7002", "proto": "any", "host": "any"},
					map[string]any{"port": "7004-65535", "proto": "any", "host": "any"},
					map[string]any{"port": "any", "proto": "icmp", "host": "any"},
				},
				"inbound": []any{
					map[string]any{"port": "any", "proto": "icmp", "host": "any"},
					map[string]any{"port": 7000, "proto": "tcp", "host": "any"},
					map[string]any{"port": 7001, "proto": "tcp", "group": "hub"},
					map[string]any{"port": 7002, "proto": "tcp", "group": "ops", "ca_name": "rookery-offline"},
					map[string]any{"port": 7003, "proto": "tcp", "host": "any"},
					map[string]any{"port": 53, "proto": "udp", "host": "any"},
				},
			},
		}
		if h.lighthouse {
			cfg["lighthouse"] = map[string]any{"am_lighthouse": true, "serve_dns": true,
				"dns": map[string]any{"host": "10.42.0.1", "port": 53}}
		} else {
			cfg["lighthouse"] = map[string]any{"hosts": []string{"10.42.0.1"}, "interval": 5}
		}
		b, err := yaml.Marshal(cfg)
		must(err)
		must(os.WriteFile(filepath.Join(dir, "config.yml"), b, 0o644))
	}
	must(os.WriteFile(filepath.Join(out, "fingerprints"), []byte(strings.Join(fps, "\n")+"\n"), 0o644))
	for _, c := range []*ca{online, offline, narrow} {
		n := c.c.Name()
		must(os.WriteFile(filepath.Join(out, n+".crt"), c.pem, 0o644))
		must(os.WriteFile(filepath.Join(out, n+".key"), cert.MarshalSigningPrivateKeyToPEM(cert.Curve_CURVE25519, c.key), 0o600))
	}
	if failed {
		os.Exit(1)
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}
