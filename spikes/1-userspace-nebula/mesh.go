// Package spike runs Nebula members in one Go process, in user space (no
// TUN), with a CA made here, and Sparrow over the overlay.
package spike

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"time"

	"github.com/slackhq/nebula"
	"github.com/slackhq/nebula/cert"
	"github.com/slackhq/nebula/config"
	"github.com/slackhq/nebula/overlay"
	"go.yaml.in/yaml/v3"

	"rookery.spike/userspace-nebula/usnet"
)

// CA is a Nebula v2 certificate authority.
type CA struct {
	Cert cert.Certificate
	Key  []byte // ed25519 private key
	PEM  []byte
}

// NewCA makes a CA restricted to networks and groups (nil: unrestricted).
func NewCA(name string, networks []netip.Prefix, groups []string, life time.Duration) (*CA, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now().Add(-time.Minute).Truncate(time.Second)
	t := &cert.TBSCertificate{
		Version: cert.Version2, Curve: cert.Curve_CURVE25519, Name: name,
		NotBefore: now, NotAfter: now.Add(life), PublicKey: pub,
		Networks: networks, Groups: groups, IsCA: true,
	}
	c, err := t.Sign(nil, cert.Curve_CURVE25519, priv)
	if err != nil {
		return nil, err
	}
	p, err := c.MarshalPEM()
	if err != nil {
		return nil, err
	}
	return &CA{Cert: c, Key: priv, PEM: p}, nil
}

// Identity is a host certificate and its X25519 key.
type Identity struct {
	CertPEM, KeyPEM []byte
	Cert            cert.Certificate
}

// Sign issues a host certificate. The key pair is made here; in Rookery the
// host makes it and sends only the public key.
func (ca *CA) Sign(name string, addr netip.Prefix, groups []string, life time.Duration) (*Identity, error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	// Backdated: a peer whose clock is a little behind must not see a
	// certificate from the future.
	now := time.Now().Add(-time.Minute).Truncate(time.Second)
	t := &cert.TBSCertificate{
		Version: cert.Version2, Curve: cert.Curve_CURVE25519, Name: name,
		Networks: []netip.Prefix{addr}, Groups: groups,
		NotBefore: now, NotAfter: now.Add(life), PublicKey: k.PublicKey().Bytes(),
	}
	c, err := t.Sign(ca.Cert, cert.Curve_CURVE25519, ca.Key)
	if err != nil {
		return nil, err
	}
	p, err := c.MarshalPEM()
	if err != nil {
		return nil, err
	}
	return &Identity{CertPEM: p, KeyPEM: cert.MarshalPrivateKeyToPEM(cert.Curve_CURVE25519, k.Bytes()), Cert: c}, nil
}

type m = map[string]any

// MemberConfig describes one in-process Nebula member.
type MemberConfig struct {
	Name       string
	Addr       netip.Prefix // overlay address, e.g. 10.42.0.1/16
	Groups     []string
	Lighthouse bool
	// LighthouseAddr and LighthouseUDP point a member at the lighthouse.
	LighthouseAddr netip.Addr
	LighthouseUDP  string
	// ListenPort is the underlay UDP port (0: any).
	ListenPort int
	Log        io.Writer // nil: discard
}

// Member is a running Nebula instance with a user-space network stack.
type Member struct {
	*usnet.Service
	Control *nebula.Control
	Addr    netip.Addr
}

// Start starts a member signed by ca. The firewall allows everything from
// the mesh, as in nebula's own service tests; the spike is about the
// transport, not the rules.
func Start(ca *CA, mc MemberConfig) (*Member, error) {
	id, err := ca.Sign(mc.Name, mc.Addr, mc.Groups, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	anyRule := []m{{"proto": "any", "port": "any", "host": "any"}}
	c := m{
		"pki":        m{"ca": string(ca.PEM), "cert": string(id.CertPEM), "key": string(id.KeyPEM)},
		"listen":     m{"host": "127.0.0.1", "port": mc.ListenPort},
		"firewall":   m{"outbound": anyRule, "inbound": anyRule},
		"tun":        m{"mtu": 1300},
		"timers":     m{"pending_deletion_interval": 2, "connection_alive_interval": 2},
		"handshakes": m{"try_interval": "100ms"},
		"logging":    m{"level": "warning"},
	}
	if mc.Lighthouse {
		c["lighthouse"] = m{"am_lighthouse": true}
	} else {
		lh := mc.LighthouseAddr.String()
		c["lighthouse"] = m{"hosts": []string{lh}, "interval": 1}
		c["static_host_map"] = m{lh: []string{mc.LighthouseUDP}}
	}
	b, err := yaml.Marshal(c)
	if err != nil {
		return nil, err
	}
	var cfg config.C
	if err := cfg.LoadString(string(b)); err != nil {
		return nil, err
	}
	w := mc.Log
	if w == nil {
		w = io.Discard
	}
	l := slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctl, err := nebula.Main(&cfg, false, "rookery-spike", l, overlay.NewUserDeviceFromConfig)
	if err != nil {
		return nil, err
	}
	svc, err := usnet.New(ctl)
	if err != nil {
		return nil, err
	}
	return &Member{Service: svc, Control: ctl, Addr: mc.Addr.Addr()}, nil
}

// Mesh is a lighthouse and members on 127.0.0.1.
type Mesh struct {
	CA         *CA
	Lighthouse *Member
	Members    []*Member
}

// NewMesh starts a lighthouse at 10.42.0.1 and n members at 10.42.1.1...
func NewMesh(n int, log io.Writer) (*Mesh, error) {
	ca, err := NewCA("spike-ca", []netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")}, nil, 48*time.Hour)
	if err != nil {
		return nil, err
	}
	port, err := freeUDPPort()
	if err != nil {
		return nil, err
	}
	lhAddr := netip.MustParseAddr("10.42.0.1")
	lh, err := Start(ca, MemberConfig{Name: "lighthouse", Addr: netip.PrefixFrom(lhAddr, 16), Groups: []string{"lighthouse"},
		Lighthouse: true, ListenPort: port, Log: log})
	if err != nil {
		return nil, err
	}
	ms := &Mesh{CA: ca, Lighthouse: lh}
	for i := range n {
		a := netip.AddrFrom4([4]byte{10, 42, 1, byte(i + 1)})
		mb, err := Start(ca, MemberConfig{Name: fmt.Sprintf("member-%d", i+1), Addr: netip.PrefixFrom(a, 16), Groups: []string{"host"},
			LighthouseAddr: lhAddr, LighthouseUDP: fmt.Sprintf("127.0.0.1:%d", port), Log: log})
		if err != nil {
			ms.Close()
			return nil, err
		}
		ms.Members = append(ms.Members, mb)
	}
	return ms, nil
}

// Close stops every member.
func (ms *Mesh) Close() {
	for _, mb := range append([]*Member{ms.Lighthouse}, ms.Members...) {
		if mb != nil {
			_ = mb.Close()
			_ = mb.Wait()
		}
	}
}

func freeUDPPort() (int, error) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer pc.Close()
	return pc.LocalAddr().(*net.UDPAddr).Port, nil
}
