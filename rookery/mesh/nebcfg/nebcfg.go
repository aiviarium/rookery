// Package nebcfg is a machine's place on the Nebula mesh as a file, the
// profile (mesh.json), and how it becomes Nebula's own configuration. The
// same profile runs `rookery mesh daemon` with a TUN device, and Nebula in
// user space inside the CLI (package meshnet).
//
// A profile names its CA bundle, certificate, key and blocklist as files
// beside it, so each can have its own owner: on the control host the
// blocklist is the rookery account's, which `rookery serve` writes, and
// the rest is root's. Firewall rules name groups; the CA that may sign each
// group is read from the CA certificates themselves, and every rule
// matches both the group and that CA's name, so a group from the wrong CA
// matches nothing.
package nebcfg

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/slackhq/nebula/cert"
	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

// The mesh's stable names. The lighthouse's DNS serves one
// name per host, so Rookery hands these out itself.
const (
	Domain       = "mesh.internal"
	HubName      = "hub." + Domain
	IdentityName = "id." + Domain
)

// Groups, by role, never by person.
const (
	GroupHost       = "host"
	GroupNest       = "nest"
	GroupMachine    = "machine"
	GroupUser       = "user"
	GroupInvite     = "invite"
	GroupHub        = "hub"
	GroupRookery    = "rookery"
	GroupLighthouse = "lighthouse"
	GroupOps        = "ops"
)

// OnlineGroups are what the online CA, held by Rookery, signs. The invite
// group is a joining machine's first certificate, which reaches only the
// hub.
var OnlineGroups = []string{GroupHost, GroupNest, GroupMachine, GroupUser, GroupInvite}

// OfflineGroups are what the offline CA, held by the owner, signs.
var OfflineGroups = []string{GroupHub, GroupRookery, GroupLighthouse, GroupOps}

// MinMTU is the least tun.mtu Rookery accepts.
const (
	MinMTU     = 1280
	DefaultMTU = 1300
	// Port is the lighthouse's UDP port.
	Port = 4242
)

// Lighthouse is a lighthouse: its overlay address and where it is reached
// from outside.
type Lighthouse struct {
	Overlay string   `json:"overlay"`
	Public  []string `json:"public"`
}

// Rule is one firewall rule. An empty Groups is any host; CIDR, if set,
// is the one host (or range) by overlay address, which its certificate
// binds.
type Rule struct {
	Port   string   `json:"port"`  // a port, a range a-b, or any
	Proto  string   `json:"proto"` // tcp, udp, icmp or any
	Groups []string `json:"groups,omitempty"`
	CIDR   string   `json:"cidr,omitempty"`
}

// Firewall is a machine's Nebula firewall.
type Firewall struct {
	Inbound  []Rule `json:"inbound"`
	Outbound []Rule `json:"outbound"`
}

// Profile is mesh.json.
type Profile struct {
	// Role is control, host, user or invite, for people reading it.
	Role string `json:"role"`
	// CA, Cert, Key and Blocklist are files, relative to the profile's
	// directory unless absolute. The blocklist holds one fingerprint per
	// line and may be missing.
	CA        string `json:"ca"`
	Cert      string `json:"cert"`
	Key       string `json:"key"`
	Blocklist string `json:"blocklist,omitempty"`
	// Lighthouses are the lighthouses, unless this machine is one.
	Lighthouses []Lighthouse `json:"lighthouses,omitempty"`
	// Lighthouse makes this machine a lighthouse and a relay.
	Lighthouse bool `json:"lighthouse,omitempty"`
	// DNS, for a lighthouse, serves the lighthouse's DNS at host:port.
	DNS string `json:"dns,omitempty"`
	// Listen is Nebula's UDP address; the default is any address, port
	// 4242 for a lighthouse and any port otherwise.
	Listen string `json:"listen,omitempty"`
	// Names are the mesh's stable names and their overlay addresses.
	Names map[string]string `json:"names,omitempty"`
	// MTU is tun.mtu (default 1300, at least 1280).
	MTU int `json:"mtu,omitempty"`
	// Device names the TUN device (default nebula1).
	Device   string   `json:"device,omitempty"`
	Firewall Firewall `json:"firewall"`
	// Log is Nebula's log level (default info).
	Log string `json:"log,omitempty"`
	// Timers, for tests, shortens Nebula's timers (seconds).
	Timers int `json:"timers,omitempty"`
	// HostsFile, for the daemon, is where it keeps Names for the system's
	// resolver, such as /etc/hosts; "" leaves the system alone.
	HostsFile string `json:"hostsFile,omitempty"`
}

// RoleControl is the control host's role: the server, its lighthouse
// and relay.
const RoleControl = "control"

// FileName is the profile's file name in its directory.
const FileName = "mesh.json"

// Load reads a profile.
func Load(path string) (*Profile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p Profile
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &p, p.Check()
}

// Check refuses a profile Nebula would not run well with.
func (p *Profile) Check() error {
	if p.CA == "" || p.Cert == "" || p.Key == "" {
		return errors.New("a mesh profile names its ca, cert and key files")
	}
	if p.MTU != 0 && p.MTU < MinMTU {
		return fmt.Errorf("tun.mtu %d is below %d; WebTransport's first packets would not fit", p.MTU, MinMTU)
	}
	if !p.Lighthouse && len(p.Lighthouses) == 0 {
		return errors.New("a mesh profile names at least one lighthouse")
	}
	for name, a := range p.Names {
		if _, err := netip.ParseAddr(a); err != nil {
			return fmt.Errorf("the name %s: %q is not an address", name, a)
		}
	}
	return nil
}

func (p *Profile) path(dir, f string) string {
	if f == "" || filepath.IsAbs(f) {
		return f
	}
	return filepath.Join(dir, f)
}

// Files are the profile's files, as read.
type Files struct {
	CA, Cert, Key []byte
	Blocklist     []string
}

// Read reads the profile's files from dir.
func (p *Profile) Read(dir string) (*Files, error) {
	var f Files
	var err error
	if f.CA, err = os.ReadFile(p.path(dir, p.CA)); err != nil {
		return nil, fmt.Errorf("the CA bundle: %w", err)
	}
	if f.Cert, err = os.ReadFile(p.path(dir, p.Cert)); err != nil {
		return nil, fmt.Errorf("the certificate: %w", err)
	}
	if f.Key, err = os.ReadFile(p.path(dir, p.Key)); err != nil {
		return nil, fmt.Errorf("the key: %w", err)
	}
	if p.Blocklist != "" {
		bl, err := ReadBlocklist(p.path(dir, p.Blocklist))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		f.Blocklist = bl
	}
	return &f, nil
}

// BlocklistPath is the blocklist file's path, or "".
func (p *Profile) BlocklistPath(dir string) string { return p.path(dir, p.Blocklist) }

// Paths are the files a running Nebula is reloaded for when they change.
func (p *Profile) Paths(dir string) []string {
	out := []string{p.path(dir, p.CA), p.path(dir, p.Cert), p.path(dir, p.Key)}
	if p.Blocklist != "" {
		out = append(out, p.path(dir, p.Blocklist))
	}
	return out
}

// ReadBlocklist reads a blocklist file: one hex fingerprint per line,
// blank lines and # comments ignored. Anything else is refused, so the
// file can only ever block certificates.
func ReadBlocklist(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseBlocklist(b)
}

// ParseBlocklist reads a blocklist's bytes.
func ParseBlocklist(b []byte) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for n := 1; sc.Scan(); n++ {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if raw, err := hex.DecodeString(l); err != nil || len(raw) != 32 {
			return nil, fmt.Errorf("blocklist line %d is not a certificate fingerprint", n)
		}
		out = append(out, strings.ToLower(l))
	}
	return out, sc.Err()
}

// FormatBlocklist is a blocklist file's bytes.
func FormatBlocklist(fps []string) []byte {
	s := slices.Clone(fps)
	sort.Strings(s)
	var b bytes.Buffer
	b.WriteString("# Revoked Nebula certificates, written by Rookery. One fingerprint per line.\n")
	for _, fp := range slices.Compact(s) {
		b.WriteString(fp + "\n")
	}
	return b.Bytes()
}

type m = map[string]any

// Render is Nebula's configuration, as YAML, for this profile and its
// files.
func (p *Profile) Render(f *Files) (string, error) {
	cas, err := pki.ParseBundle(f.CA)
	if err != nil {
		return "", err
	}
	if len(cas) == 0 {
		return "", errors.New("the CA bundle holds no CA")
	}
	mtu := p.MTU
	if mtu == 0 {
		mtu = DefaultMTU
	}
	dev := p.Device
	if dev == "" {
		dev = "nebula1"
	}
	listenHost, listenPort := "0.0.0.0", "0"
	if p.Lighthouse {
		listenPort = fmt.Sprint(Port)
	}
	if p.Listen != "" {
		h, port, err := net.SplitHostPort(p.Listen)
		if err != nil {
			return "", fmt.Errorf("listen %q: %w", p.Listen, err)
		}
		listenHost, listenPort = h, port
	}
	var portNum int
	if _, err := fmt.Sscan(listenPort, &portNum); err != nil {
		return "", fmt.Errorf("listen port %q: %w", listenPort, err)
	}
	blocklist := f.Blocklist
	if blocklist == nil {
		blocklist = []string{}
	}
	in, err := rules(p.Firewall.Inbound, cas)
	if err != nil {
		return "", err
	}
	out, err := rules(p.Firewall.Outbound, cas)
	if err != nil {
		return "", err
	}
	level := p.Log
	if level == "" {
		level = "info"
	}
	c := m{
		"pki": m{"ca": string(f.CA), "cert": string(f.Cert), "key": string(f.Key), "blocklist": blocklist,
			"disconnect_invalid": true},
		"listen":   m{"host": listenHost, "port": portNum},
		"punchy":   m{"punch": true, "respond": true},
		"tun":      m{"disabled": false, "dev": dev, "mtu": mtu, "drop_local_broadcast": true, "drop_multicast": true},
		"logging":  m{"level": level, "format": "text"},
		"firewall": m{"outbound_action": "drop", "inbound_action": "drop", "outbound": out, "inbound": in},
	}
	lh := m{"am_lighthouse": p.Lighthouse, "interval": 60}
	relay := m{"am_relay": p.Lighthouse, "use_relays": true}
	if p.Lighthouse {
		if p.DNS != "" {
			h, port, err := net.SplitHostPort(p.DNS)
			if err != nil {
				return "", fmt.Errorf("dns %q: %w", p.DNS, err)
			}
			var pn int
			_, _ = fmt.Sscan(port, &pn)
			lh["serve_dns"] = true
			lh["dns"] = m{"host": h, "port": pn}
		}
	} else {
		var hosts []string
		static := m{}
		for _, l := range p.Lighthouses {
			hosts = append(hosts, l.Overlay)
			static[l.Overlay] = l.Public
		}
		lh["hosts"] = hosts
		c["static_host_map"] = static
		relay["relays"] = hosts
	}
	c["lighthouse"] = lh
	c["relay"] = relay
	if p.Timers > 0 {
		c["timers"] = m{"connection_alive_interval": p.Timers, "pending_deletion_interval": p.Timers}
		c["handshakes"] = m{"try_interval": "100ms"}
		lh["interval"] = p.Timers
	}
	b, err := yaml.Marshal(c)
	return string(b), err
}

// rules turns rules into Nebula's, one per group and CA that may sign it.
func rules(rs []Rule, cas []cert.Certificate) ([]m, error) {
	out := []m{}
	for _, r := range rs {
		proto := r.Proto
		if proto == "" {
			proto = "any"
		}
		port := r.Port
		if port == "" {
			port = "any"
		}
		if r.CIDR != "" {
			if _, err := netip.ParsePrefix(r.CIDR); err != nil {
				return nil, fmt.Errorf("firewall cidr %q: %w", r.CIDR, err)
			}
			out = append(out, m{"port": port, "proto": proto, "cidr": r.CIDR})
			continue
		}
		if len(r.Groups) == 0 {
			out = append(out, m{"port": port, "proto": proto, "host": "any"})
			continue
		}
		for _, g := range r.Groups {
			signers := 0
			for _, ca := range cas {
				if len(ca.Groups()) > 0 && !slices.Contains(ca.Groups(), g) {
					continue
				}
				out = append(out, m{"port": port, "proto": proto, "group": g, "ca_name": ca.Name()})
				signers++
			}
			if signers == 0 {
				return nil, fmt.Errorf("no trusted CA may sign group %s", g)
			}
		}
	}
	return out, nil
}

// EdgeRelayOut lets a machine reach the control host's port 80, so a relay
// host can carry Let's Encrypt's HTTP-01 challenge to the client edge on
// the overlay address. The control host lets only its relays in there
// (RelayRules).
var EdgeRelayOut = Rule{Port: "80", Proto: "tcp", Groups: []string{GroupHub}}

// RelayRules are the control host's inbound rules for a relay host at its
// overlay address: the proxy's ports, which the relay forwards from its
// public address. The hub's port is open to every host already.
func RelayRules(addr string) []Rule {
	cidr := addr + "/32"
	if ip, err := netip.ParseAddr(addr); err == nil && ip.Is6() {
		cidr = addr + "/128"
	}
	return []Rule{{Port: "80", Proto: "tcp", CIDR: cidr}, {Port: "443", Proto: "tcp", CIDR: cidr}}
}

// Policy is the firewall Rookery writes for a role: most
// groups reach only the hub, since all traffic between the parts goes
// through it.
func Policy(role string, hubPort int) Firewall {
	hp := fmt.Sprint(hubPort)
	icmp := Rule{Port: "any", Proto: "icmp"}
	switch role {
	case RoleControl:
		return Firewall{
			Inbound: []Rule{
				{Port: hp, Proto: "any", Groups: []string{GroupHost, GroupNest, GroupMachine, GroupRookery, GroupUser, GroupOps, GroupInvite}},
				{Port: "443", Proto: "tcp", Groups: []string{GroupUser, GroupOps}},
				{Port: "22", Proto: "tcp", Groups: []string{GroupOps}},
				{Port: "53", Proto: "udp"},
				icmp,
			},
			Outbound: []Rule{{Port: "any", Proto: "any"}},
		}
	case "ops":
		return Firewall{Inbound: []Rule{icmp}, Outbound: []Rule{{Port: "any", Proto: "any"}}}
	}
	out := []Rule{
		{Port: hp, Proto: "any", Groups: []string{GroupHub}},
		{Port: "443", Proto: "tcp", Groups: []string{GroupHub}},
		EdgeRelayOut,
		{Port: "53", Proto: "udp", Groups: []string{GroupLighthouse}},
		icmp,
	}
	in := []Rule{icmp}
	if role == "host" {
		in = append(in, Rule{Port: "22", Proto: "tcp", Groups: []string{GroupOps}})
	}
	return Firewall{Inbound: in, Outbound: out}
}
