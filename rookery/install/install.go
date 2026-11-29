// Package install is `rookery server install` (plan section 15): it checks
// the machine first and lists every problem with its fix, asks only what
// has no default, and then runs idempotent steps, one line each, so a
// second run changes nothing and a failed run can be run again.
//
// The hub and Zitadel listen on loopback and on the control host's overlay
// address, and are named hub.mesh.internal and id.mesh.internal (plan
// section 6). From outside, only SSH and Nebula's UDP port are open; the
// server's own address (--address) is where the lighthouse is reached.
package install

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// Images Rookery runs in Docker.
const (
	PostgresImage = "postgres:17-alpine"
	ZitadelImage  = "ghcr.io/zitadel/zitadel:v4.20.1"
	LoginImage    = "ghcr.io/zitadel/zitadel-login:v4.20.1"
	ProxyImage    = "caddy:2.11.8-alpine"
)

// Docker names.
const (
	Network          = "rookery"
	PostgresName     = "rookery-postgres"
	ZitadelName      = "rookery-zitadel"
	LoginName        = "rookery-login"
	ProxyName        = "rookery-proxy"
	PostgresVolume   = "rookery-pg"
	BootstrapVolume  = "rookery-zitadel-bootstrap"
	BinaryPath       = "/usr/local/bin/rookery"
	UnitDir          = "/etc/systemd/system"
	HubUnit          = "rookery-hub.service"
	ServeUnit        = "rookery-serve.service"
	BootstrapAccount = "user:rookery-bootstrap"
)

// Answers are what the install needs to know. Everything has a default
// but the admin's email address, which is asked for (or comes from
// --admin-email or --answers).
type Answers struct {
	// Address is the server's address clients use; the default is the
	// address of the interface with the default route.
	Address    string `json:"address,omitempty"`
	AdminEmail string `json:"adminEmail,omitempty"`
	HubPort    int    `json:"hubPort,omitempty"`
	// IdentityPort is Zitadel's HTTPS port.
	IdentityPort int `json:"identityPort,omitempty"`
	// PostgresPort is Postgres's port on loopback.
	PostgresPort int `json:"postgresPort,omitempty"`
	// OIDCIssuer and OIDCClient use an identity provider that exists
	// already, instead of installing Zitadel.
	OIDCIssuer   string `json:"oidcIssuer,omitempty"`
	OIDCClient   string `json:"oidcClient,omitempty"`
	OIDCAudience string `json:"oidcAudience,omitempty"`
	// Images is a file of `docker save` output to load, for machines
	// that cannot pull.
	Images string `json:"images,omitempty"`
	// Bun is Bun's release archive (bun-linux-ARCH.zip) or a bun binary,
	// for machines that cannot download it.
	Bun string `json:"bun,omitempty"`
	// Overlay is the mesh's network (default 10.42.0.0/16).
	Overlay string `json:"overlay,omitempty"`
	// Where the offline CA comes from, the first time: Single keeps its
	// key on this server (one machine, nothing to lose but this one);
	// OfflineCAOut writes it to OfflineCAOut.key (and .crt) for the owner
	// to take away; OfflineCA is its certificate, made elsewhere, with
	// ControlCert the control host's certificate it signed (an install
	// from another machine).
	Single       bool   `json:"single,omitempty"`
	OfflineCAOut string `json:"offlineCaOut,omitempty"`
	OfflineCA    string `json:"offlineCa,omitempty"`
	ControlCert  string `json:"controlCert,omitempty"`
	// NoFirewallConfirm leaves the firewall to revert unless `rookery
	// server firewall confirm` comes from a new connection.
	NoFirewallConfirm bool `json:"noFirewallConfirm,omitempty"`
	// NoInvite makes no invite at the end.
	NoInvite bool `json:"noInvite,omitempty"`
}

// ReadAnswers reads an answers file (JSON).
func ReadAnswers(path string) (*Answers, error) {
	var a Answers
	if err := config.Read(path, &a); err != nil {
		return nil, fmt.Errorf("the answers file: %w", err)
	}
	return &a, nil
}

// Merge fills in a's empty fields from b.
func (a *Answers) Merge(b *Answers) {
	if b == nil {
		return
	}
	set := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	seti := func(dst *int, v int) {
		if *dst == 0 {
			*dst = v
		}
	}
	set(&a.Address, b.Address)
	set(&a.AdminEmail, b.AdminEmail)
	seti(&a.HubPort, b.HubPort)
	seti(&a.IdentityPort, b.IdentityPort)
	seti(&a.PostgresPort, b.PostgresPort)
	set(&a.OIDCIssuer, b.OIDCIssuer)
	set(&a.OIDCClient, b.OIDCClient)
	set(&a.OIDCAudience, b.OIDCAudience)
	set(&a.Images, b.Images)
	set(&a.Bun, b.Bun)
	set(&a.Overlay, b.Overlay)
	set(&a.OfflineCAOut, b.OfflineCAOut)
	set(&a.OfflineCA, b.OfflineCA)
	set(&a.ControlCert, b.ControlCert)
	a.Single = a.Single || b.Single
	a.NoFirewallConfirm = a.NoFirewallConfirm || b.NoFirewallConfirm
	a.NoInvite = a.NoInvite || b.NoInvite
}

// Zitadel reports whether the install sets Zitadel up.
func (a *Answers) Zitadel() bool { return a.OIDCIssuer == "" }

// Defaults fills in what has a default.
func (a *Answers) Defaults() {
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
}

// Network is where the services listen and how they are named: loopback
// and the overlay address, by the mesh's names.
func (a *Answers) Network() config.Network {
	ctl := a.ControlAddress().String()
	return config.Network{Address: ctl, Listen: []string{"127.0.0.1", ctl}, HubName: nebcfg.HubName, IdentityName: nebcfg.IdentityName,
		HubPort: a.HubPort, IdentityPort: a.IdentityPort, Public: a.Address}
}

// Issuer is the identity provider's issuer.
func (a *Answers) Issuer() string {
	if !a.Zitadel() {
		return strings.TrimRight(a.OIDCIssuer, "/")
	}
	return a.Network().Issuer()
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
}

// Installer is one run.
type Installer struct {
	o   Options
	a   Answers
	sys System
	out io.Writer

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
	ProjectID, CLIClientID, HubClientID, AdminLoginName string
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
	i := &Installer{o: o, a: o.Answers, sys: o.System, out: o.Out}
	i.a.Defaults()
	if err := i.ask(); err != nil {
		return err
	}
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
	i.printResult(time.Since(start))
	return nil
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
			probs = append(probs, Problem{"the admin's email address is not given", "add --admin-email ADDRESS (or adminEmail in --answers FILE)"})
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
	if net.ParseIP(i.a.Address) == nil {
		probs = append(probs, Problem{fmt.Sprintf("the address %q is not an IP address", i.a.Address), "pass --address with this server's public IP address, where the mesh's lighthouse is reached"})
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
	if len(probs) > 0 {
		return probs
	}
	return nil
}

// AnswersJSON is the answers as an answers file would hold them.
func (i *Installer) AnswersJSON() string {
	b, _ := json.MarshalIndent(i.a, "", "  ")
	return string(b)
}

func (i *Installer) printPlan(steps []step) {
	n := i.a.Network()
	fmt.Fprintf(i.out, "Rookery %s would be installed with:\n\n", i.o.Version)
	fmt.Fprintf(i.out, "  address          %s (the lighthouse, UDP %d)\n", i.a.Address, nebcfg.Port)
	fmt.Fprintf(i.out, "  mesh             %s, this server at %s\n", i.a.Overlay, n.Address)
	fmt.Fprintf(i.out, "  hub              %s (listening on %s)\n", n.HubWeb(), strings.Join(n.HubListen(), ", "))
	if i.a.Zitadel() {
		fmt.Fprintf(i.out, "  identity         Zitadel at %s, first admin %s\n", i.a.Issuer(), i.a.AdminEmail)
	} else {
		fmt.Fprintf(i.out, "  identity         %s, client %s (no Zitadel)\n", i.a.Issuer(), i.a.OIDCClient)
	}
	fmt.Fprintf(i.out, "  postgres         127.0.0.1:%d\n", i.a.PostgresPort)
	fmt.Fprintf(i.out, "  data             %s, config %s\n\n", config.DataDir, config.EtcDir)
	fmt.Fprintln(i.out, "Steps (each is skipped when already done):")
	for n, s := range steps {
		fmt.Fprintf(i.out, "  %2d. %-22s %s\n", n+1, s.name, s.plan)
	}
	fmt.Fprintln(i.out, "\nAs an answers file (--answers FILE):")
	fmt.Fprintln(i.out, i.AnswersJSON())
}

func (i *Installer) printResult(took time.Duration) {
	n := i.a.Network()
	fmt.Fprintf(i.out, "\nRookery is installed (%s).\n\n", round(took))
	fmt.Fprintf(i.out, "  mesh       %s, lighthouse %s:%d\n", i.a.Overlay, i.a.Address, nebcfg.Port)
	fmt.Fprintf(i.out, "  hub        %s\n", n.HubWeb())
	fmt.Fprintf(i.out, "  pin        %s\n", i.pin)
	fmt.Fprintf(i.out, "  identity   %s\n", i.a.Issuer())
	if i.zitadel != nil {
		fmt.Fprintf(i.out, "  admin      %s; the password is in %s (readable by root only)\n", i.zitadel.AdminLoginName, secretPath(adminPasswordFile))
	}
	if i.a.OfflineCAOut != "" {
		fmt.Fprintf(i.out, "  offline CA %s.key: move it off this server; it signs the hub's certificate when it renews\n", i.a.OfflineCAOut)
	}
	fmt.Fprintf(i.out, "  status     rookery server status\n\n")
	fmt.Fprintln(i.out, "On this server: rookery login --device, then rookery host list.")
	if i.invite != "" {
		fmt.Fprintf(i.out, "\nTo put your own machine on the mesh and sign in (the invite works once, until %s):\n", i.inviteUntil.Local().Format("2006-01-02 15:04"))
		fmt.Fprintf(i.out, "  rookery mesh join %s\n", i.invite)
	} else if !i.a.NoInvite {
		fmt.Fprintln(i.out, "\nTo put a machine on the mesh: rookery mesh invite --local, then rookery mesh join TOKEN there.")
	}
}
