// Package install is `rookery server install`: it checks
// the machine first and lists every problem with its fix, asks only what
// has no default, and then runs idempotent steps, one line each, so a
// second run changes nothing and a failed run can be run again.
//
// The hub and Zitadel listen on loopback, on the control host's overlay
// address and on the client edge: by default the server's own address
// (--address, where the lighthouse is reached too), named
// hub.ADDRESS.sslip.io and id.ADDRESS.sslip.io unless --domain or
// --hub-name and --identity-name name them, with certificates from Let's
// Encrypt. An edge on an address Let's Encrypt cannot reach (another
// tunnel, --edge-address) gets Rookery's CA's certificates. --private
// keeps both on the mesh only, as hub.mesh.internal and id.mesh.internal
// (spec: rookery.mesh).
package install

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/relay"
)

// Images Rookery runs in Docker.
const (
	PostgresImage = "postgres:17-alpine"
	ZitadelImage  = "ghcr.io/zitadel/zitadel:v4.20.1"
	// LoginImage's image runs /app/entrypoint.sh: a bump must check that
	// the file is still there, because the service runs it after reading
	// the cookie secret from the state volume.
	LoginImage = "ghcr.io/zitadel/zitadel-login:v4.20.1"
	ProxyImage = "caddy:2.11.8-alpine"
)

// Docker names.
const (
	Network         = "rookery"
	PostgresName    = "rookery-postgres"
	ZitadelName     = "rookery-zitadel"
	LoginName       = "rookery-login"
	ProxyName       = "rookery-proxy"
	PostgresVolume  = "rookery-pg"
	BootstrapVolume = "rookery-zitadel-bootstrap"
	// IdentityDatabase is Zitadel's database in PostgresName.
	IdentityDatabase = "zitadel"
	BinaryPath       = "/usr/local/bin/rookery"
	UnitDir          = "/etc/systemd/system"
	HubUnit          = "rookery-hub.service"
	ServeUnit        = "rookery-serve.service"
	BootstrapAccount = "user:rookery-bootstrap"
)

// Answers are what the install needs to know: the flags of `rookery
// server install`. Everything has a default but the admin's email
// address, which is asked for (or comes from --admin-email).
type Answers struct {
	// Address is the server's address clients use; the default is the
	// address of the interface with the default route.
	Address    string
	AdminEmail string
	HubPort    int
	// IdentityPort is Zitadel's HTTPS port.
	IdentityPort int
	// PostgresPort is Postgres's port on loopback.
	PostgresPort int
	// OIDCIssuer and OIDCClient use an identity provider that exists
	// already, instead of installing Zitadel.
	OIDCIssuer   string
	OIDCClient   string
	OIDCAudience string
	// Images is a file of `docker save` output to load, for machines
	// that cannot pull.
	Images string
	// Bun is Bun's release archive (bun-linux-ARCH.zip) or a bun binary,
	// for machines that cannot download it.
	Bun string
	// Sparrow is the sparrow program of the release this Rookery is built
	// with (sparrow-linux-ARCH), for machines that cannot download it.
	Sparrow string
	// Overlay is the mesh's network (default 10.42.0.0/16), on a server
	// that keeps one.
	Overlay string
	// Mesh keeps the Nebula mesh an earlier release set up, until every
	// host has moved to the edge. Run sets it when server.json has a mesh;
	// a new install has none.
	Mesh bool
	// Where the offline CA comes from, the first time: Single keeps its
	// key on this server (one machine, nothing to lose but this one);
	// OfflineCAOut writes it to OfflineCAOut.key (and .crt) for the owner
	// to take away; OfflineCA is its certificate, made elsewhere, with
	// ControlCert the control host's certificate it signed (an install
	// from another machine).
	Single       bool
	OfflineCAOut string
	OfflineCA    string
	ControlCert  string
	// NoFirewallConfirm leaves the firewall to revert unless `rookery
	// server firewall confirm` comes from a new connection.
	NoFirewallConfirm bool
	// NoInvite makes no mesh invite at the end, on a server that keeps a
	// mesh.
	NoInvite bool
	// Private puts the edge on EdgeAddress, an address that is not
	// globally routable, such as a LAN, WireGuard or Tailscale one, and
	// nothing of Rookery's on a public address. A server that kept a mesh
	// from an earlier release may be private without an edge address:
	// its hub is then on the mesh only, until it is given one.
	Private bool
	// EdgeAddress is the address the edge listens on (default Address).
	// Let's Encrypt certifies its names when it is a public address;
	// otherwise Rookery's CA does.
	EdgeAddress string
	// Domain names the hub hub.DOMAIN and the identity provider
	// id.DOMAIN; HubName and IdentityName name them one by one. Without
	// either, they are names on sslip.io for EdgeAddress.
	Domain       string
	HubName      string
	IdentityName string
	// Relay is the overlay address of a relay host: a host with a public
	// address that forwards 80, 443 and the hub's port to the control
	// host over the mesh, so the server's own address is in no DNS. The
	// edge is then on the control host's overlay address, the edge's
	// names point at the relay, and Let's Encrypt reaches the proxy
	// through it.
	Relay string
	// RelayLink is a first-party relay's link, read from standard input
	// for --relay and never kept: a server without a mesh pairs with the
	// relay, whose public address becomes Relay and the edge address.
	RelayLink string
	// Nest makes the server a nest host of its own, NestName (default:
	// its host name) with NestFeatures (default DefaultNestFeatures), whose
	// rookeryd uses the server's Nebula. A server that is one stays one.
	Nest         bool
	NestName     string
	NestFeatures []string
	// Docker says the install runs as a Compose project: its setup runs
	// inside the server's own container, and its services share the mesh
	// container's network namespace.
	Docker bool
}

// Saved is what server.json keeps of the answers (config.Install). given
// are the answers as the person gave them; resolved is the same after
// Defaults and the question for the admin's email address.
func Saved(given, resolved Answers) *config.Install {
	return &config.Install{Address: resolved.Address, AdminEmail: resolved.AdminEmail, HubPort: given.HubPort, IdentityPort: given.IdentityPort,
		PostgresPort: given.PostgresPort, OIDCIssuer: given.OIDCIssuer, OIDCClient: given.OIDCClient, OIDCAudience: given.OIDCAudience,
		Overlay: resolved.Overlay, Private: given.Private, EdgeAddress: given.EdgeAddress, Domain: given.Domain, HubName: given.HubName,
		IdentityName: given.IdentityName, Relay: given.Relay, Nest: given.Nest, NestName: given.NestName, NestFeatures: given.NestFeatures,
		Docker: given.Docker}
}

// FromSaved is the answers server.json kept: what an install again starts
// from, over which the flags it is given are set.
func FromSaved(c *config.Install) Answers {
	if c == nil {
		return Answers{}
	}
	return Answers{Address: c.Address, AdminEmail: c.AdminEmail, HubPort: c.HubPort, IdentityPort: c.IdentityPort, PostgresPort: c.PostgresPort,
		OIDCIssuer: c.OIDCIssuer, OIDCClient: c.OIDCClient, OIDCAudience: c.OIDCAudience, Overlay: c.Overlay, Private: c.Private,
		EdgeAddress: c.EdgeAddress, Domain: c.Domain, HubName: c.HubName, IdentityName: c.IdentityName, Relay: c.Relay, Nest: c.Nest,
		NestName: c.NestName, NestFeatures: append([]string(nil), c.NestFeatures...), Docker: c.Docker}
}

// Zitadel reports whether the install sets Zitadel up.
func (a *Answers) Zitadel() bool { return a.OIDCIssuer == "" }

// Defaults fills in what has a default.
func (a *Answers) Defaults() {
	if a.Docker {
		// A Compose project's services share the mesh container's
		// network namespace: it keeps its mesh.
		a.Mesh = true
	}
	if a.Address == "" {
		a.Address = DefaultAddress()
	}
	if a.HubPort == 0 {
		a.HubPort = 7443
	}
	if a.IdentityPort == 0 {
		a.IdentityPort = 443
	}
	if a.Overlay == "" {
		a.Overlay = DefaultOverlay
	}
	if a.PostgresPort == 0 {
		a.PostgresPort = 5433
	}
	a.HubName, a.IdentityName = strings.ToLower(a.HubName), strings.ToLower(a.IdentityName)
	if !a.Private || a.EdgeAddress != "" {
		if a.EdgeAddress == "" {
			a.EdgeAddress = a.Address
			if a.Relay != "" && a.Mesh {
				a.EdgeAddress = a.ControlAddress().String()
			} else if a.Relay != "" {
				a.EdgeAddress = a.Relay
			}
		}
		if a.HubName == "" {
			a.HubName = edgeName("hub", a.Domain, a.EdgeAddress)
		}
		if a.IdentityName == "" {
			a.IdentityName = edgeName("id", a.Domain, a.EdgeAddress)
		}
	}
}

// edgeName is label.domain, or label.ADDRESS.sslip.io without a domain:
// sslip.io answers such a name with the address in it, so an install
// needs no DNS of its own.
func edgeName(label, domain, address string) string {
	if domain != "" {
		return label + "." + strings.TrimSuffix(strings.ToLower(domain), ".")
	}
	return label + "." + SslipName(address)
}

// SslipName is the sslip.io name of an address: 54-37-87-209.sslip.io,
// and for IPv6 its eight groups with dashes.
func SslipName(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return address + ".sslip.io"
	}
	if ip.Is4() || ip.Is4In6() {
		return strings.ReplaceAll(ip.Unmap().String(), ".", "-") + ".sslip.io"
	}
	return strings.ReplaceAll(ip.StringExpanded(), ":", "-") + ".sslip.io"
}

// Edge TLS: certificates from Let's Encrypt, or from Rookery's CA.
const (
	EdgeACME = "acme"
	EdgeCA   = "ca"
)

// EdgeTLS is how the edge's names are certified: by Let's Encrypt when
// the edge is on a public address, which its HTTP-01 challenge reaches,
// else by Rookery's CA (a private network, Tailscale's 100.64.0.0/10).
// It is "" without an edge.
func (a *Answers) EdgeTLS() string {
	if a.Private {
		if a.EdgeAddress == "" {
			return ""
		}
		return EdgeCA
	}
	if a.Docker {
		// Docker mode publishes the edge on an address of the machine,
		// which Let's Encrypt cannot reach: Rookery's CA signs it.
		return EdgeCA
	}
	if a.Relay != "" {
		return EdgeACME
	}
	ip, err := netip.ParseAddr(a.EdgeAddress)
	if err != nil {
		return EdgeCA
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
		return EdgeCA
	}
	return EdgeACME
}

// network is where the services listen and how they are named.
type network struct {
	// Address is the control host's overlay address, "" without a mesh.
	Address string
	// Listen are the addresses services bind besides the edge's:
	// 127.0.0.1, and Address on a server that keeps a mesh.
	Listen []string
	// HubName and IdentityName name the hub and the identity provider in
	// the URLs people use and in certificates: the edge's names, or
	// hub.mesh.internal and id.mesh.internal without an edge.
	HubName, IdentityName string
	HubPort, IdentityPort int
	// Public is the server's own address, where the lighthouse is
	// reached from outside the mesh.
	Public string
	// Edge is the client edge's address, "" without one; EdgeTLS is
	// EdgeACME or EdgeCA. Relay is a relay host's overlay address, or a
	// first-party relay's public address on a server without a mesh.
	Edge, EdgeTLS, Relay string
	// Bind is where the edge's listeners are: Edge, or RelayBind when a
	// first-party relay carries the edge.
	Bind string
}

// Relayed says a first-party relay carries the edge: the listeners are
// on RelayBind, and nothing is open from outside but SSH.
func (n network) Relayed() bool { return n.Relay != "" && n.Address == "" }

// Network is where the services listen and how they are named: loopback,
// the overlay address on a server that keeps a mesh, and the edge.
func (a *Answers) Network() network {
	n := network{Listen: []string{"127.0.0.1"}, HubName: nebcfg.HubName, IdentityName: nebcfg.IdentityName,
		HubPort: a.HubPort, IdentityPort: a.IdentityPort, Public: a.Address}
	if a.Mesh {
		n.Address = a.ControlAddress().String()
		n.Listen = append(n.Listen, n.Address)
	}
	if !a.Private || a.EdgeAddress != "" {
		n.HubName, n.IdentityName, n.Edge, n.EdgeTLS, n.Relay = a.HubName, a.IdentityName, a.EdgeAddress, a.EdgeTLS(), a.Relay
		n.Bind = n.Edge
		if n.Relayed() {
			n.Bind = RelayBind
		}
	}
	return n
}

// EdgeOnMesh says the edge is the control host's overlay address, where
// the mesh's listeners are already: a relay host forwards to it.
func (n network) EdgeOnMesh() bool { return n.Edge != "" && n.Edge == n.Address }

// ProxyListen are the addresses the proxy publishes its HTTPS port on:
// the mesh's and the edge's.
func (n network) ProxyListen() []string {
	if n.Edge == "" || n.EdgeOnMesh() {
		return n.Listen
	}
	return append(append([]string(nil), n.Listen...), n.Bind)
}

// EdgeListen is the hub's listen address on the edge, "" without one or
// when the edge is on the mesh's listener.
func (n network) EdgeListen() string {
	if n.Edge == "" || n.EdgeOnMesh() {
		return ""
	}
	return net.JoinHostPort(n.Bind, strconv.Itoa(n.HubPort))
}

// HubListen returns host:port for every listen address of the hub.
func (n network) HubListen() []string {
	var out []string
	for _, a := range n.Listen {
		out = append(out, net.JoinHostPort(a, strconv.Itoa(n.HubPort)))
	}
	return out
}

// HubWeb is the hub's base URL, for /sparrow/connect.
func (n network) HubWeb() string {
	return "https://" + net.JoinHostPort(n.HubName, strconv.Itoa(n.HubPort))
}

// Issuer is the identity provider's issuer URL.
func (n network) Issuer() string {
	if n.IdentityPort == 443 {
		return "https://" + n.IdentityName
	}
	return "https://" + net.JoinHostPort(n.IdentityName, strconv.Itoa(n.IdentityPort))
}

// Issuer is the identity provider's issuer.
func (a *Answers) Issuer() string {
	if !a.Zitadel() {
		return strings.TrimRight(a.OIDCIssuer, "/")
	}
	return a.Network().Issuer()
}

// validName reports whether s is a DNS name of at least two labels.
func validName(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range l {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// validHostName is a host's name in Rookery: 1 to 63 letters, digits
// and -, not starting with -.
func validHostName(s string) bool {
	if s == "" || len(s) > 63 || s[0] == '-' {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-'
		if !ok {
			return false
		}
	}
	return true
}

// DefaultAddress is the local address of the route to the internet, else
// the first address that is not loopback, else 127.0.0.1. It sends no
// packet.
func DefaultAddress() string {
	if c, err := net.Dial("udp", "192.0.2.1:9"); err == nil {
		defer c.Close()
		if ua, ok := c.LocalAddr().(*net.UDPAddr); ok && !ua.IP.IsLoopback() {
			return ua.IP.String()
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	return "127.0.0.1"
}

// Options configure an install.
type Options struct {
	Answers Answers
	// Plan only prints what would be done.
	Plan bool
	// Yes takes the defaults and asks nothing.
	Yes bool
	// In and Out are the terminal; Interactive says whether questions may
	// be asked on In.
	In          io.Reader
	Out         io.Writer
	Interactive bool
	// NewSecretKey makes the key that seals secrets in the database.
	NewSecretKey func() string
	// Version is this binary's.
	Version string
	// Executable is the binary to install (default: this one).
	Executable string
	// System runs commands (default Exec).
	System System
	// Socket is rookery serve's local socket (default config.SocketPath);
	// NestLayout, for tests, is the self-nest's files instead of the
	// system's, with its rookeryd run by the test.
	Socket     string
	NestLayout *hostd.Layout
	// InsideDocker runs only the steps of one setup stage inside the
	// server's own container (`server install --inside-docker`).
	InsideDocker bool
	// DockerStage is the stage: files, config or finish.
	DockerStage string
}

// Installer is one run.
type Installer struct {
	o   Options
	a   Answers
	sys System
	out io.Writer

	// saved is what server.json keeps of the answers.
	saved *config.Install

	binaryChanged bool
	certChanged   bool
	unitsChanged  bool
	meshChanged   bool
	pin           string
	zitadel       *zitadelResult
	invite        string
	inviteUntil   time.Time
}

type zitadelResult struct {
	OrgID, ProjectID, CLIClientID, HubClientID, AdminLoginName string
}

// Problem is something to fix before the install can run.
type Problem struct {
	What string `json:"what"`
	Fix  string `json:"fix"`
}

// ProblemsError lists every problem.
type ProblemsError []Problem

func (p ProblemsError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d problem(s) to fix first:", len(p))
	for _, x := range p {
		fmt.Fprintf(&b, "\n  - %s\n    fix: %s", x.What, x.Fix)
	}
	return b.String()
}

// Run installs, or prints the plan.
func Run(ctx context.Context, o Options) error {
	if o.System == nil {
		o.System = Exec{}
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.InsideDocker {
		// The setup runs in the project's container, whose network
		// namespace is the server's host, and the project has no second
		// machine for the offline CA: it lives in the state volume, as a
		// single-machine install's does.
		o.Answers.Docker, o.Answers.Single = true, true
	}
	if c, err := config.ReadServer(config.ServerFile); err == nil && c.Mesh != nil {
		o.Answers.Mesh = true
	}
	if o.Answers.RelayLink != "" && o.Answers.Mesh {
		return ProblemsError{{"this server keeps its mesh until every host has moved off it, and a relay is for a server without one", "pair it with a relay once `rookery server remove-mesh` has run"}}
	}
	if o.Answers.RelayLink != "" {
		l, err := relay.ParseLink(o.Answers.RelayLink)
		if err != nil {
			return ProblemsError{{err.Error(), "run `rookery relay token` on the relay's machine and give the link it prints on standard input"}}
		}
		o.Answers.Relay = l.Address
	}
	i := &Installer{o: o, a: o.Answers, sys: o.System, out: o.Out}
	i.a.Defaults()
	if err := i.ask(); err != nil {
		return err
	}
	i.saved = Saved(o.Answers, i.a)
	steps := i.steps()
	if o.Plan {
		i.printPlan(steps)
		return nil
	}
	if probs := i.Preflight(ctx); len(probs) > 0 {
		return ProblemsError(probs)
	}
	start := time.Now()
	fmt.Fprintf(i.out, "Installing Rookery %s on %s.\n", o.Version, i.a.Address)
	for n, s := range steps {
		t := time.Now()
		fmt.Fprintf(i.out, "[%2d/%d] %-22s ", n+1, len(steps), s.name)
		detail, err := s.do(ctx)
		if err != nil {
			fmt.Fprintln(i.out, "FAILED")
			return fmt.Errorf("%s: %w\nThe steps are safe to run again: fix the cause and rerun `rookery server install` with the same answers", s.name, err)
		}
		fmt.Fprintf(i.out, "%s (%s)\n", detail, round(time.Since(t)))
	}
	if o.InsideDocker && o.DockerStage != DockerStageFinish {
		fmt.Fprintf(i.out, "\nStage %s done.\n", o.DockerStage)
		return nil
	}
	i.printResult(time.Since(start))
	return nil
}

// desktopLink is the Sparrow desktop app's link to the edge, "" without
// an edge.
func (i *Installer) desktopLink() string {
	n := i.a.Network()
	if n.Edge == "" {
		return ""
	}
	return DesktopLink(n.HubWeb(), n.HubName, i.pin)
}

// DesktopLink is the link that adds the hub to the Sparrow desktop app,
// which reads the hub's sign-in from GET /sparrow/auth. The pin is the
// hub certificate's public-key pin, which the app trusts instead of
// asking for the certificate's fingerprint.
func DesktopLink(hub, name, pin string) string {
	q := url.Values{"url": {hub}, "name": {name}, "auth": {"oidc"}}
	if pin != "" {
		q.Set("pin", pin)
	}
	return "sparrow://connect?" + q.Encode()
}

func round(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%d ms", d.Milliseconds())
	}
	return d.Round(100 * time.Millisecond).String()
}

// ask asks for what has no default, unless --yes.
func (i *Installer) ask() error {
	var probs ProblemsError
	if !i.a.Zitadel() {
		if i.a.OIDCClient == "" {
			probs = append(probs, Problem{"--oidc-issuer needs --oidc-client", "add --oidc-client ID, the client ID of Rookery's CLI app at the provider"})
		}
	}
	if i.a.Zitadel() && i.a.AdminEmail == "" {
		switch {
		case i.o.Yes || !i.o.Interactive:
			probs = append(probs, Problem{"the admin's email address is not given", "add --admin-email ADDRESS"})
		default:
			fmt.Fprint(i.out, "Email address of Rookery's first admin: ")
			var line string
			if _, err := fmt.Fscanln(i.o.In, &line); err != nil || !strings.Contains(line, "@") {
				return ProblemsError{{"no email address was given", "run again and type one, or pass --admin-email"}}
			}
			i.a.AdminEmail = strings.TrimSpace(line)
		}
	}
	if i.a.AdminEmail != "" && !strings.Contains(i.a.AdminEmail, "@") {
		probs = append(probs, Problem{fmt.Sprintf("%q is not an email address", i.a.AdminEmail), "pass --admin-email NAME@DOMAIN"})
	}
	if i.a.Private {
		switch {
		case i.a.Relay != "":
			probs = append(probs, Problem{"--relay carries a public edge, and --private has none", "leave out --relay, or --private"})
		case i.a.EdgeAddress == "" && !i.a.Mesh:
			probs = append(probs, Problem{"--private needs the edge's address on your private network", "add --edge-address with this server's LAN, WireGuard or Tailscale address"})
		case i.a.EdgeAddress != "" && GloballyRoutable(i.a.EdgeAddress):
			probs = append(probs, Problem{fmt.Sprintf("the edge address %s is globally routable, and --private keeps Rookery off public addresses", i.a.EdgeAddress),
				"pass --edge-address with a private, carrier-grade NAT or unique local address, or leave out --private"})
		}
		if i.a.EdgeAddress == "" && (i.a.Domain != "" || i.a.HubName != "" || i.a.IdentityName != "") {
			probs = append(probs, Problem{"--private without --edge-address has no edge to name", "add --edge-address, or leave out --domain, --hub-name and --identity-name"})
		}
	}
	if !i.a.Private || i.a.EdgeAddress != "" {
		if i.a.EdgeAddress != i.a.Address && net.ParseIP(i.a.EdgeAddress) == nil {
			probs = append(probs, Problem{fmt.Sprintf("the edge address %q is not an IP address", i.a.EdgeAddress), "pass --edge-address with an address of this server that people reach, or --private"})
		}
		for _, nm := range []string{i.a.HubName, i.a.IdentityName} {
			if !validName(nm) {
				probs = append(probs, Problem{fmt.Sprintf("%q is not a DNS name", nm), "pass --domain DOMAIN, or --hub-name and --identity-name, with names such as hub.example.com"})
			}
		}
		if i.a.HubName == i.a.IdentityName {
			probs = append(probs, Problem{"the hub and the identity provider have the same name " + i.a.HubName, "give them two names: --hub-name and --identity-name"})
		}
		if i.a.Relay != "" && !i.a.Mesh {
			if i.a.RelayLink == "" {
				if _, err := os.Stat(config.RelayFile); err != nil {
					probs = append(probs, Problem{"this server is not paired with its relay at " + i.a.Relay, "pass --relay and give the relay link `rookery relay token` prints on the relay, on standard input"})
				}
			}
			if i.o.Answers.EdgeAddress != "" && i.o.Answers.EdgeAddress != i.a.Relay {
				probs = append(probs, Problem{"with a relay, the relay's address is the edge address", "leave out --edge-address with --relay"})
			}
		}
		if i.a.Relay != "" && i.a.Mesh {
			if ip, err := netip.ParseAddr(i.a.Relay); err != nil || !i.a.overlay().Contains(ip) || ip == i.a.ControlAddress() {
				probs = append(probs, Problem{fmt.Sprintf("the relay %q is not a host's address on the mesh %s", i.a.Relay, i.a.Overlay), "pass --relay with the relay host's mesh address (rookery host list)"})
			}
			if i.a.EdgeAddress != i.a.ControlAddress().String() {
				probs = append(probs, Problem{"a relay forwards to the control host's overlay address, not " + i.a.EdgeAddress, "leave out --edge-address with --relay"})
			}
			if i.a.Domain == "" && (i.o.Answers.HubName == "" || i.o.Answers.IdentityName == "") {
				probs = append(probs, Problem{"with a relay, the edge's names point at the relay, so they cannot come from sslip.io", "pass --domain DOMAIN, or --hub-name and --identity-name"})
			}
		}
		if strings.HasSuffix(i.a.HubName, "."+nebcfg.Domain) || strings.HasSuffix(i.a.IdentityName, "."+nebcfg.Domain) {
			probs = append(probs, Problem{nebcfg.Domain + " is the mesh's own domain", "name the edge with a domain of yours, or pass --private"})
		}
	}
	if (i.a.NestName != "" || len(i.a.NestFeatures) > 0) && !i.a.Nest {
		probs = append(probs, Problem{"--nest-name and --nest-feature are for --nest", "add --nest"})
	}
	if i.a.Nest && !validHostName(i.a.nestName()) {
		probs = append(probs, Problem{fmt.Sprintf("%q is not a host name for this server's nest", i.a.nestName()), "pass --nest-name NAME: letters, digits and -, at most 63"})
	}
	if net.ParseIP(i.a.Address) == nil {
		probs = append(probs, Problem{fmt.Sprintf("the address %q is not an IP address", i.a.Address), "pass --address with this server's IP address"})
	}
	if !i.a.Mesh {
		return probs.orNil()
	}
	if p, err := netip.ParsePrefix(i.a.Overlay); err != nil || !p.Addr().Is4() || p.Bits() > 22 {
		probs = append(probs, Problem{fmt.Sprintf("the overlay %q is not an IPv4 network of at least a /22", i.a.Overlay), "pass --overlay such as " + DefaultOverlay})
	}
	if _, err := os.Stat(meshOfflineCert); err != nil && !i.a.Single && i.a.OfflineCAOut == "" && i.a.OfflineCA == "" {
		probs = append(probs, Problem{"there is no offline CA for the mesh yet",
			"install from your own machine with `rookery server install root@ADDRESS` (the offline CA stays there), or pass --offline-ca-out PATH and move PATH.key off this server, or --single for a server whose CA may live on it"})
	}
	if i.a.OfflineCA != "" && i.a.ControlCert == "" {
		probs = append(probs, Problem{"--offline-ca needs --control-cert", "sign the control host's certificate with the offline CA; `rookery server install root@ADDRESS` does it"})
	}
	return probs.orNil()
}

// orNil is p, or a nil error without problems.
func (p ProblemsError) orNil() error {
	if len(p) == 0 {
		return nil
	}
	return p
}

// GloballyRoutable reports whether an address is reachable from the
// internet: not private, carrier-grade NAT, unique local, link-local or
// loopback. A name that is not an address counts as routable.
func GloballyRoutable(address string) bool {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return true
	}
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}

func (i *Installer) printPlan(steps []step) {
	n := i.a.Network()
	fmt.Fprintf(i.out, "Rookery %s would be installed with:\n\n", i.o.Version)
	if i.a.Mesh {
		fmt.Fprintf(i.out, "  address          %s (the lighthouse, UDP %d)\n", i.a.Address, nebcfg.Port)
		fmt.Fprintf(i.out, "  mesh             %s, this server at %s, kept until every host has moved to the edge\n", i.a.Overlay, n.Address)
	} else {
		fmt.Fprintf(i.out, "  address          %s\n", i.a.Address)
	}
	listen := n.HubListen()
	if n.Edge != "" {
		listen = append(listen, n.EdgeListen())
	}
	fmt.Fprintf(i.out, "  hub              %s (listening on %s)\n", n.HubWeb(), strings.Join(listen, ", "))
	switch {
	case n.Relayed():
		fmt.Fprintf(i.out, "  edge             %s, the relay's public address, which carries it to this server's link; nothing open here but SSH; certificates from Let's Encrypt (DNS must give %s for %s and %s)\n", n.Edge, n.Edge, n.HubName, n.IdentityName)
	case n.Relay != "":
		fmt.Fprintf(i.out, "  edge             %s on the mesh, through the relay at %s; certificates from Let's Encrypt (DNS must give the relay's public address for %s and %s)\n", n.Edge, n.Relay, n.HubName, n.IdentityName)
	case n.EdgeTLS == EdgeACME:
		fmt.Fprintf(i.out, "  edge             %s, certificates from Let's Encrypt (DNS must give %s for %s and %s)\n", n.Edge, n.Edge, n.HubName, n.IdentityName)
	case n.EdgeTLS == EdgeCA && i.a.Private:
		fmt.Fprintf(i.out, "  edge             %s, private: nothing on a public address; certificates from Rookery's CA (%s), which clients must trust\n", n.Edge, config.CAFile)
	case n.EdgeTLS == EdgeCA:
		fmt.Fprintf(i.out, "  edge             %s, certificates from Rookery's CA (%s), which clients must trust\n", n.Edge, config.CAFile)
	default:
		fmt.Fprintf(i.out, "  edge             none (--private): the hub and the sign-in pages are on the mesh only\n")
	}
	if i.a.Zitadel() {
		fmt.Fprintf(i.out, "  identity         Zitadel at %s, first admin %s\n", i.a.Issuer(), i.a.AdminEmail)
	} else {
		fmt.Fprintf(i.out, "  identity         %s, client %s (no Zitadel)\n", i.a.Issuer(), i.a.OIDCClient)
	}
	if i.a.Zitadel() {
		fmt.Fprintf(i.out, "  postgres         127.0.0.1:%d, for Zitadel only\n", i.a.PostgresPort)
	}
	if i.a.Nest {
		fmt.Fprintf(i.out, "  nest             this server as the host %s, with %s\n", i.a.nestName(), strings.Join(i.a.nestFeatures(), ", "))
	}
	fmt.Fprintf(i.out, "  data             %s, config %s\n\n", config.DataDir, config.EtcDir)
	fmt.Fprintln(i.out, "Steps (each is skipped when already done):")
	for n, s := range steps {
		fmt.Fprintf(i.out, "  %2d. %-22s %s\n", n+1, s.name, s.plan)
	}
}

func (i *Installer) printResult(took time.Duration) {
	n := i.a.Network()
	fmt.Fprintf(i.out, "\nRookery is installed (%s).\n\n", round(took))
	if i.a.Mesh {
		fmt.Fprintf(i.out, "  mesh       %s, lighthouse %s:%d, until every host has moved to the edge\n", i.a.Overlay, i.a.Address, nebcfg.Port)
	}
	fmt.Fprintf(i.out, "  hub        %s\n", n.HubWeb())
	fmt.Fprintf(i.out, "  pin        %s\n", i.pin)
	fmt.Fprintf(i.out, "  identity   %s\n", i.a.Issuer())
	switch {
	case i.o.InsideDocker:
		fmt.Fprintf(i.out, "  admin      %s; the password is admin-password in the project folder\n", i.a.AdminEmail)
	case i.zitadel != nil:
		fmt.Fprintf(i.out, "  admin      %s; the password is in %s (readable by root only)\n", i.zitadel.AdminLoginName, secretPath(adminPasswordFile))
	}
	if i.a.OfflineCAOut != "" {
		fmt.Fprintf(i.out, "  offline CA %s.key: move it off this server; it signs the hub's certificate when it renews\n", i.a.OfflineCAOut)
	}
	if link := i.desktopLink(); link != "" {
		fmt.Fprintf(i.out, "  desktop    %s\n", link)
	}
	if !i.o.InsideDocker {
		fmt.Fprintf(i.out, "  status     rookery server status\n\n")
		fmt.Fprintln(i.out, "On this server: rookery login --device, then rookery host list.")
	}
	if n.Edge != "" {
		fmt.Fprintf(i.out, "Elsewhere: rookery login --hub %s --pin %s", n.HubWeb(), i.pin)
		if n.EdgeTLS == EdgeCA {
			if i.o.InsideDocker {
				fmt.Fprint(i.out, " --ca ca.pem (in the project folder)")
			} else {
				fmt.Fprintf(i.out, " --ca ca.pem (a copy of %s)", config.CAFile)
			}
		}
		fmt.Fprintln(i.out, "; the Sparrow desktop app opens the desktop link.")
	}
	if i.invite != "" {
		fmt.Fprintf(i.out, "\nTo put your own machine on the mesh (for tunnels) and sign in (the invite works once, until %s):\n", i.inviteUntil.Local().Format("2006-01-02 15:04"))
		fmt.Fprintf(i.out, "  rookery mesh join %s\n", i.invite)
	} else if !i.a.NoInvite && i.a.Mesh && n.Edge == "" {
		fmt.Fprintln(i.out, "\nTo put a machine on the mesh: rookery mesh invite --local, then rookery mesh join TOKEN there.")
	}
}
