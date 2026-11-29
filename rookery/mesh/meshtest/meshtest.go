// Package meshtest runs a Nebula mesh in one test process, in user space
// (plan section 4: the mesh's logic is tested in one process, without
// TUN): the two CAs, a control host that is the lighthouse, and members
// signed by either CA, all on 127.0.0.1.
package meshtest

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/mesh/meshnet"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

// The test mesh's addresses.
var (
	Network     = netip.MustParsePrefix("10.42.0.0/16")
	ControlAddr = netip.MustParseAddr("10.42.0.1")
)

// HubPort is the hub's port in the firewall the test mesh writes.
const HubPort = 7443

// Mesh is a lighthouse and the CAs.
type Mesh struct {
	T                testing.TB
	Online, Offline  *pki.CA
	Control          *meshnet.Net
	ControlProfile   *nebcfg.Profile
	ControlFiles     *nebcfg.Files
	LighthouseListen string
}

// New starts the control host: the lighthouse and relay at 10.42.0.1, with
// a certificate for hub, rookery and lighthouse from the offline CA.
func New(t testing.TB) *Mesh {
	t.Helper()
	online, err := pki.NewCA("rookery-online", nebcfg.OnlineGroups, []netip.Prefix{Network}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	offline, err := pki.NewCA("rookery-offline", nebcfg.OfflineGroups, []netip.Prefix{Network}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return With(t, online, offline)
}

// With starts the control host with given CAs; offline must hold its key.
func With(t testing.TB, online, offline *pki.CA) *Mesh {
	t.Helper()
	m := &Mesh{T: t, Online: online, Offline: offline}
	port := freeUDPPort(t)
	m.LighthouseListen = fmt.Sprintf("127.0.0.1:%d", port)
	_, files := m.Identity(offline, "hub.mesh.internal", ControlAddr, []string{nebcfg.GroupHub, nebcfg.GroupRookery, nebcfg.GroupLighthouse})
	p := &nebcfg.Profile{Role: "control", CA: "ca.crt", Cert: "host.crt", Key: "host.key", Lighthouse: true, Listen: m.LighthouseListen,
		Names: m.Names(), Firewall: nebcfg.Policy("control", HubPort), Timers: 1, Log: logLevel()}
	m.ControlProfile, m.ControlFiles = p, files
	n, err := meshnet.Start(p, "", meshnet.Options{Files: files})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close() })
	m.Control = n
	return m
}

func logLevel() string {
	if os.Getenv("ROOKERY_TEST_LOG") != "" {
		return "info"
	}
	return "error"
}

// Names are the mesh's stable names, all on the control host.
func (m *Mesh) Names() map[string]string {
	return map[string]string{nebcfg.HubName: ControlAddr.String(), nebcfg.IdentityName: ControlAddr.String()}
}

// CABundle is both CAs.
func (m *Mesh) CABundle() []byte { return pki.Bundle(m.Online.Cert, m.Offline.Cert) }

// Lighthouses lists the control host.
func (m *Mesh) Lighthouses() []nebcfg.Lighthouse {
	return []nebcfg.Lighthouse{{Overlay: ControlAddr.String(), Public: []string{m.LighthouseListen}}}
}

// Identity makes a key pair and a certificate from ca, and the files a
// member runs with.
func (m *Mesh) Identity(ca *pki.CA, name string, addr netip.Addr, groups []string) (pki.KeyPair, *nebcfg.Files) {
	m.T.Helper()
	kp, err := pki.NewKeyPair()
	if err != nil {
		m.T.Fatal(err)
	}
	c, err := ca.Sign(pki.Request{Name: name, Network: netip.PrefixFrom(addr, Network.Bits()), Groups: groups, PublicKey: kp.Public, Life: time.Hour})
	if err != nil {
		m.T.Fatal(err)
	}
	return kp, &nebcfg.Files{CA: m.CABundle(), Cert: pki.MustPEM(c), Key: kp.PrivatePEM()}
}

// Profile is a member's profile for a role.
func (m *Mesh) Profile(role string) *nebcfg.Profile {
	return &nebcfg.Profile{Role: role, CA: "ca.crt", Cert: "host.crt", Key: "host.key", Lighthouses: m.Lighthouses(),
		Listen: "127.0.0.1:0", Names: m.Names(), Firewall: nebcfg.Policy(role, HubPort), Timers: 1, Log: logLevel()}
}

// Start starts a member with files.
func (m *Mesh) Start(p *nebcfg.Profile, files *nebcfg.Files) *meshnet.Net {
	m.T.Helper()
	n, err := meshnet.Start(p, "", meshnet.Options{Files: files})
	if err != nil {
		m.T.Fatal(err)
	}
	m.T.Cleanup(func() { _ = n.Close() })
	return n
}

// Member signs a certificate and starts a member with it.
func (m *Mesh) Member(role string, ca *pki.CA, name string, addr netip.Addr, groups ...string) *meshnet.Net {
	m.T.Helper()
	_, files := m.Identity(ca, name, addr, groups)
	return m.Start(m.Profile(role), files)
}

func freeUDPPort(t testing.TB) int {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	return pc.LocalAddr().(*net.UDPAddr).Port
}
