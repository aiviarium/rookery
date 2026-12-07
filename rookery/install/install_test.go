package install

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/relay"
)

// noSystem fails every command: the plan and the questions run none.
type noSystem struct{}

func (noSystem) Run(context.Context, io.Reader, string, ...string) ([]byte, error) {
	return nil, errors.New("no commands in this test")
}

func plan(t *testing.T, o Options) (string, error) {
	t.Helper()
	var out strings.Builder
	o.Out, o.Plan, o.System = &out, true, noSystem{}
	err := Run(context.Background(), o)
	return out.String(), err
}

func TestPlan(t *testing.T) {
	// An earlier release's private server, which keeps its mesh.
	out, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com", Single: true, Private: true, Mesh: true}, Yes: true, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"https://hub.mesh.internal:7443", "Zitadel at https://id.mesh.internal", "zitadel setup", "firewall", "first admin ada@example.com", "server config", "edge             none", "kept until every host has moved"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
	// A new server: no mesh, its edge's names in /etc/hosts, and only
	// SSH and the edge open.
	out, err = plan(t, Options{Answers: Answers{Address: "54.37.87.209", AdminEmail: "ada@example.com"}, Yes: true, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"names", "nftables: only SSH and the edge at 54.37.87.209"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
	for _, no := range []string{"Nebula", "4242", "mesh.internal", "invite"} {
		if strings.Contains(out, no) {
			t.Errorf("the plan has %q:\n%s", no, out)
		}
	}
}

func TestPlanWithAnotherProvider(t *testing.T) {
	out, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", OIDCIssuer: "https://id.example.com/", OIDCClient: "cli", Private: true, EdgeAddress: "10.0.0.5"}, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "zitadel") || !strings.Contains(out, "https://id.example.com, client cli (no Zitadel)") {
		t.Fatalf("plan:\n%s", out)
	}
}

func stepNames(i *Installer) []string {
	var n []string
	for _, s := range i.steps() {
		n = append(n, s.name)
	}
	return n
}

func TestStepsPostgresOnlyForZitadel(t *testing.T) {
	with := stepNames(&Installer{a: Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com", Single: true, Private: true, PostgresPort: 5432}})
	without := stepNames(&Installer{a: Answers{Address: "10.0.0.5", OIDCIssuer: "https://id.example.com", OIDCClient: "cli", Single: true, Private: true, PostgresPort: 5432}})
	has := func(l []string, n string) bool {
		for _, x := range l {
			if x == n {
				return true
			}
		}
		return false
	}
	for _, n := range []string{"postgres", "databases", "zitadel", "zitadel setup"} {
		if !has(with, n) {
			t.Errorf("with Zitadel, no %q step: %v", n, with)
		}
		if has(without, n) {
			t.Errorf("without Zitadel, a %q step: %v", n, without)
		}
	}
	t.Logf("with Zitadel: %v", with)
	t.Logf("without Zitadel: %v", without)
}

func TestQuestions(t *testing.T) {
	// --yes asks nothing and says what is missing.
	_, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", Single: true}, Yes: true})
	var p ProblemsError
	if !errors.As(err, &p) || !strings.Contains(err.Error(), "--admin-email") {
		t.Fatalf("err %v", err)
	}
	// Interactive: the one question without a default.
	out, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", Single: true}, Interactive: true, In: strings.NewReader("ada@example.com\n")})
	if err != nil || !strings.Contains(out, "first admin ada@example.com") {
		t.Fatalf("%v\n%s", err, out)
	}
	// Every problem at once.
	_, err = plan(t, Options{Answers: Answers{Address: "not-an-ip", AdminEmail: "nope", OIDCIssuer: "https://id.example.com"}, Yes: true})
	if !errors.As(err, &p) || len(p) != 3 {
		t.Fatalf("err %v", err)
	}
}

func TestNetwork(t *testing.T) {
	// An earlier release's private server keeps its mesh, and its hub
	// on it, until it is given an edge.
	a := Answers{Address: "10.0.0.5", Private: true, Mesh: true}
	a.Defaults()
	n := a.Network()
	if got := strings.Join(n.HubListen(), " "); got != "127.0.0.1:7443 10.42.0.1:7443" {
		t.Fatalf("listen %s", got)
	}
	if n.Issuer() != "https://id.mesh.internal" || n.HubWeb() != "https://hub.mesh.internal:7443" || n.Public != "10.0.0.5" {
		t.Fatalf("names %s %s %s", n.Issuer(), n.HubWeb(), n.Public)
	}
	// Without a mesh: loopback and the private edge, under Rookery's CA.
	a = Answers{Address: "10.0.0.5", Private: true, EdgeAddress: "10.0.0.5"}
	a.Defaults()
	n = a.Network()
	if got := strings.Join(n.HubListen(), " "); got != "127.0.0.1:7443" || n.EdgeListen() != "10.0.0.5:7443" || n.Address != "" {
		t.Fatalf("listen %s, edge %s, overlay %q", got, n.EdgeListen(), n.Address)
	}
	if n.HubWeb() != "https://hub.10-0-0-5.sslip.io:7443" || n.EdgeTLS != EdgeCA {
		t.Fatalf("names %s %s", n.HubWeb(), n.EdgeTLS)
	}
}

func TestMeshNeedsAnOfflineCA(t *testing.T) {
	_, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com", Mesh: true}, Yes: true})
	if err == nil || !strings.Contains(err.Error(), "offline CA") {
		t.Fatalf("err %v", err)
	}
	// A new server has no mesh, and needs no offline CA.
	if _, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com"}, Yes: true}); err != nil {
		t.Fatal(err)
	}
	_, err = plan(t, Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com", ControlCert: "c.crt", Mesh: true}, Yes: true})
	if err == nil || !strings.Contains(err.Error(), "--offline-ca") {
		t.Fatalf("err %v", err)
	}
}

func TestFirewallRules(t *testing.T) {
	r := FirewallRules("10.42.0.1", 22, "", 7443, nil)
	for _, want := range []string{"policy drop", "tcp dport 22 accept", "udp dport 4242 accept", `iifname "nebula1" accept`, "ct original ip daddr 10.42.0.1 drop", "delete table inet rookery_fw"} {
		if !strings.Contains(r, want) {
			t.Errorf("the rules lack %q:\n%s", want, r)
		}
	}
	if strings.Contains(r, "7443") {
		t.Errorf("a private server opens the hub:\n%s", r)
	}
	r = FirewallRules("10.42.0.1", 22, "54.37.87.209", 7443, nil)
	for _, want := range []string{"ip daddr 54.37.87.209 tcp dport 7443 accept", "ip daddr 54.37.87.209 udp dport 7443 accept"} {
		if !strings.Contains(r, want) {
			t.Errorf("the rules lack %q:\n%s", want, r)
		}
	}
	if r := FirewallRules("10.42.0.1", 22, "2001:db8::1", 7443, nil); !strings.Contains(r, "ip6 daddr 2001:db8::1 tcp dport 7443 accept") {
		t.Errorf("IPv6 edge:\n%s", r)
	}
}

func TestFirewallRulesNest(t *testing.T) {
	r := FirewallRules("10.42.0.1", 22, "54.37.87.209", 7443, []string{"incusbr*", "lab0"})
	for _, want := range []string{`iifname "incusbr*" udp dport { 53, 67, 547 } accept`, `iifname "incusbr*" tcp dport 53 accept`,
		`iifname "lab0" udp dport { 53, 67, 547 } accept`, "udp dport 4242 accept", "ct original ip daddr 10.42.0.1 drop"} {
		if !strings.Contains(r, want) {
			t.Errorf("the rules lack %q:\n%s", want, r)
		}
	}
	// The guests reach nothing else here: no rule lets a bridge in whole.
	if strings.Contains(r, `iifname "incusbr*" accept`) || strings.Contains(r, `iifname "lab0" accept`) {
		t.Errorf("a bridge is let in whole:\n%s", r)
	}
	if strings.Contains(FirewallRules("10.42.0.1", 22, "", 7443, nil), "incusbr") {
		t.Error("a server that is no nest opens the Incus bridges")
	}
}

func TestManagedBridges(t *testing.T) {
	csv := "incusbr0,bridge,YES,10.77.0.1/24,none,,3,CREATED\nlab0,bridge,YES,10.78.0.1/24,none,,0,CREATED\neth0,physical,NO,,,,0,\nlab0,bridge,YES,,,,0,\nbad name,bridge,YES,,,,0,\n"
	if got := managedBridges(csv); !slices.Equal(got, []string{"lab0"}) {
		t.Fatalf("managedBridges = %v", got)
	}
}

func TestNestAnswers(t *testing.T) {
	a := Answers{Nest: true, NestName: "ovh-dev-1"}
	if a.nestName() != "ovh-dev-1" || !slices.Equal(a.nestFeatures(), DefaultNestFeatures) {
		t.Fatalf("%s %v", a.nestName(), a.nestFeatures())
	}
	for _, tc := range []struct {
		a    Answers
		want string
	}{
		{Answers{Nest: true, NestName: "no.dots"}, "is not a host name"},
		{Answers{NestName: "x"}, "are for --nest"},
		{Answers{NestFeatures: []string{"incus/server"}}, "are for --nest"},
	} {
		tc.a.Address, tc.a.AdminEmail, tc.a.Single = "203.0.113.5", "a@example.com", true
		err := Run(context.Background(), Options{Answers: tc.a, Plan: true, Yes: true})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.a, err, tc.want)
		}
	}
	var out strings.Builder
	a = Answers{Address: "203.0.113.5", AdminEmail: "a@example.com", Single: true, Nest: true, NestName: "box1", NestFeatures: []string{"incus/server"}}
	if err := Run(context.Background(), Options{Answers: a, Plan: true, Yes: true, Out: &out}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"nest             this server as the host box1, with incus/server", "the nest box1 with incus/server", "DHCP and DNS for the nest's machines"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the plan lacks %q:\n%s", want, out.String())
		}
	}
}

func TestEdgeNames(t *testing.T) {
	for _, tc := range []struct {
		a                  Answers
		hub, identity, tls string
	}{
		{Answers{Address: "54.37.87.209"}, "hub.54-37-87-209.sslip.io", "id.54-37-87-209.sslip.io", EdgeACME},
		{Answers{Address: "54.37.87.209", Domain: "Cloud.Example.com."}, "hub.cloud.example.com", "id.cloud.example.com", EdgeACME},
		{Answers{Address: "54.37.87.209", Domain: "cloud.example.com", IdentityName: "idp.example.com"}, "hub.cloud.example.com", "idp.example.com", EdgeACME},
		{Answers{Address: "54.37.87.209", EdgeAddress: "100.101.102.103", HubName: "hub.example.com", IdentityName: "id.example.com"}, "hub.example.com", "id.example.com", EdgeCA},
		{Answers{Address: "10.77.44.10"}, "hub.10-77-44-10.sslip.io", "id.10-77-44-10.sslip.io", EdgeCA},
		{Answers{Address: "2001:db8::1"}, "hub.2001-0db8-0000-0000-0000-0000-0000-0001.sslip.io", "id.2001-0db8-0000-0000-0000-0000-0000-0001.sslip.io", EdgeACME},
	} {
		tc.a.Defaults()
		n := tc.a.Network()
		if n.HubName != tc.hub || n.IdentityName != tc.identity || n.EdgeTLS != tc.tls {
			t.Errorf("%+v: %s %s %s", tc.a, n.HubName, n.IdentityName, n.EdgeTLS)
		}
		if n.Issuer() != "https://"+tc.identity || n.HubWeb() != "https://"+tc.hub+":7443" {
			t.Errorf("URLs %s %s", n.Issuer(), n.HubWeb())
		}
	}
	a := Answers{Address: "54.37.87.209"}
	a.Defaults()
	n := a.Network()
	if n.EdgeListen() != "54.37.87.209:7443" || strings.Join(n.ProxyListen(), " ") != "127.0.0.1 54.37.87.209" {
		t.Fatalf("edge %s, proxy %v", n.EdgeListen(), n.ProxyListen())
	}
}

func TestEdgeProblems(t *testing.T) {
	for _, tc := range []struct {
		a    Answers
		want string
	}{
		{Answers{Private: true}, "--private needs the edge's address"},
		{Answers{Private: true, EdgeAddress: "54.37.87.209"}, "globally routable"},
		{Answers{Private: true, EdgeAddress: "10.8.0.1", Relay: "198.51.100.4"}, "--relay carries a public edge"},
		{Answers{Relay: "10.42.1.5"}, "not paired with its relay"},
		{Answers{Relay: "198.51.100.4", EdgeAddress: "198.51.100.5"}, "leave out --edge-address with --relay"},
	} {
		tc.a.Address, tc.a.AdminEmail = "10.0.0.5", "a@example.com"
		if _, err := plan(t, Options{Answers: tc.a, Yes: true}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: err %v", tc.a, err)
		}
	}
	for _, edge := range []string{"10.8.0.1", "100.101.102.103", "fd00::5"} {
		out, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "a@example.com", Private: true, EdgeAddress: edge, Domain: "example.com"}, Yes: true})
		if err != nil || !strings.Contains(out, "private: nothing on a public address") || strings.Contains(out, "UDP 4242") {
			t.Errorf("private edge %s: %v\n%s", edge, err, out)
		}
	}
	_, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "a@example.com", Single: true, HubName: "same.example.com", IdentityName: "same.example.com"}, Yes: true})
	if err == nil || !strings.Contains(err.Error(), "same name") {
		t.Fatalf("err %v", err)
	}
	_, err = plan(t, Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "a@example.com", Single: true, HubName: "bad_name"}, Yes: true})
	if err == nil || !strings.Contains(err.Error(), "not a DNS name") {
		t.Fatalf("err %v", err)
	}
	out, err := plan(t, Options{Answers: Answers{Address: "54.37.87.209", AdminEmail: "a@example.com", Single: true, Domain: "example.com"}, Yes: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"https://hub.example.com:7443", "Zitadel at https://id.example.com", "Let's Encrypt", "54.37.87.209:7443", "TCP 80, 443, TCP and UDP 7443"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
}

// The proxy's configuration: Let's Encrypt over HTTP-01 only (the identity
// name may be behind Cloudflare's proxy), the hub's name with its own key,
// or Rookery's CA's certificate.
func TestCaddyfile(t *testing.T) {
	a := Answers{Address: "54.37.87.209", HubName: "hub.example.com", IdentityName: "idp.example.com"}
	a.Defaults()
	c := caddyfile(a.Network(), true, "ada@example.com", "/certs", false)
	for _, want := range []string{"email ada@example.com", "idp.example.com {", "hub.example.com {", "reuse_private_keys", "disable_tlsalpn_challenge",
		"redir https://hub.example.com:7443{uri}", "reverse_proxy h2c://rookery-zitadel:8080", "persist_config off"} {
		if !strings.Contains(c, want) {
			t.Errorf("the Caddyfile lacks %q:\n%s", want, c)
		}
	}
	if strings.Count(c, "disable_tlsalpn_challenge") != 2 || strings.Count(c, "reuse_private_keys") != 1 {
		t.Errorf("Caddyfile:\n%s", c)
	}
	if c := caddyfile(a.Network(), false, "", "/certs", false); strings.Contains(c, "idp.example.com {") || strings.Contains(c, "email") {
		t.Errorf("without Zitadel:\n%s", c)
	}
	a = Answers{Address: "10.77.44.10"}
	a.Defaults()
	if c := caddyfile(a.Network(), true, "", "/certs", false); !strings.Contains(c, "tls /certs/identity.pem") || !strings.Contains(c, "default_sni id.10-77-44-10.sslip.io") {
		t.Errorf("Rookery's CA:\n%s", c)
	}
	// The hub's WebSocket on 443 under its name, to its edge listener.
	a = Answers{Address: "54.37.87.209", HubName: "hub.example.com", IdentityName: "idp.example.com"}
	a.Defaults()
	c = caddyfile(a.Network(), true, "", "/certs", true)
	for _, want := range []string{"hub.example.com {", "reuse_private_keys", "@ws path /sparrow/ws", "reverse_proxy https://54.37.87.209:7443", "tls_server_name hub.example.com", "redir https://hub.example.com:7443{uri}"} {
		if !strings.Contains(c, want) {
			t.Errorf("the Caddyfile lacks %q:\n%s", want, c)
		}
	}
	a = Answers{Address: "10.77.44.10"}
	a.Defaults()
	c = caddyfile(a.Network(), false, "", "/certs", true)
	for _, want := range []string{"default_sni hub.10-77-44-10.sslip.io", "https://hub.10-77-44-10.sslip.io:443 {", "tls /certs/hub.pem /certs/hub.key", "tls_trust_pool file /certs/ca.pem", "reverse_proxy https://10.77.44.10:7443"} {
		if !strings.Contains(c, want) {
			t.Errorf("the Caddyfile lacks %q:\n%s", want, c)
		}
	}
	if strings.Contains(c, "identity.pem") {
		t.Errorf("an identity site without Zitadel:\n%s", c)
	}
	if got := acmeFile("hub.example.com", "crt"); got != "/var/lib/rookery/proxy/caddy/certificates/acme-v02.api.letsencrypt.org-directory/hub.example.com/hub.example.com.crt" {
		t.Errorf("acme file %s", got)
	}
}

func TestDesktopLink(t *testing.T) {
	pin := strings.Repeat("ab", 32)
	got := DesktopLink("https://hub.example.com:7443", "hub.example.com", pin)
	want := "sparrow://connect?auth=oidc&name=hub.example.com&pin=" + pin + "&url=https%3A%2F%2Fhub.example.com%3A7443"
	if got != want {
		t.Fatal(got)
	}
}

// A relay: the edge on the control host's overlay address, Let's Encrypt
// through the relay, nothing more open on the server, and the relay let
// in to the proxy over Nebula.
func TestRelay(t *testing.T) {
	o := Options{Answers: Answers{Address: "54.37.87.209", AdminEmail: "a@example.com", Single: true, Relay: "10.42.1.5", Mesh: true,
		HubName: "hub.cloud.example.com", IdentityName: "idp.example.com"}, Yes: true}
	out, err := plan(t, o)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"through the relay at 10.42.1.5", "https://hub.cloud.example.com:7443", "Zitadel at https://idp.example.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
	i := &Installer{o: o, a: o.Answers}
	i.a.Defaults()
	n := i.a.Network()
	if !n.EdgeOnMesh() || n.EdgeTLS != EdgeACME || n.EdgeListen() != "" || strings.Join(n.ProxyListen(), " ") != "127.0.0.1 10.42.0.1" {
		t.Fatalf("network %+v", n)
	}
	p := i.controlProfile()
	var cidrs []string
	for _, r := range p.Firewall.Inbound {
		if r.CIDR != "" {
			cidrs = append(cidrs, r.Port+"/"+r.CIDR)
		}
	}
	if strings.Join(cidrs, " ") != "80/10.42.1.5/32 443/10.42.1.5/32" || p.Names["idp.example.com"] != "10.42.0.1" || p.Names["hub.cloud.example.com"] != "10.42.0.1" {
		t.Fatalf("control profile %+v %v", p.Firewall.Inbound, p.Names)
	}
	for _, bad := range []Answers{
		{Address: "54.37.87.209", AdminEmail: "a@example.com", Single: true, Relay: "10.42.1.5"},
		{Address: "54.37.87.209", AdminEmail: "a@example.com", Single: true, Relay: "192.0.2.1", Domain: "example.com"},
		{Address: "54.37.87.209", AdminEmail: "a@example.com", Single: true, Relay: "10.42.1.5", Domain: "example.com", EdgeAddress: "54.37.87.209"},
	} {
		if _, err := plan(t, Options{Answers: bad, Yes: true}); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
}

// An install keeps its flags in server.json, so that an upgrade or an
// install again needs none: the address and overlay as they were
// resolved, the rest as they were given, nothing that is for the first
// time only.
func TestSavedAnswers(t *testing.T) {
	given := Answers{Address: "192.0.2.10", AdminEmail: "ada@example.com", Domain: "example.net", Nest: true, NestFeatures: []string{"incus/server"},
		Images: "/tmp/images.tar", Bun: "/tmp/bun.zip", Sparrow: "/tmp/sparrow", Single: true, NoInvite: true, NoFirewallConfirm: true, OfflineCAOut: "/tmp/ca"}
	resolved := given
	resolved.Defaults()
	saved := Saved(given, resolved)
	if saved.Address != "192.0.2.10" || saved.Overlay != DefaultOverlay || saved.Domain != "example.net" || saved.HubName != "" || saved.HubPort != 0 {
		t.Fatalf("saved: %+v", saved)
	}
	b, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	for _, first := range []string{"images", "bun", "sparrow", "single", "offline", "firewall", "invite"} {
		if strings.Contains(strings.ToLower(string(b)), first) {
			t.Errorf("saved keeps %q, which is for the first install only: %s", first, b)
		}
	}
	back := FromSaved(saved)
	back.Defaults()
	if back.HubName != resolved.HubName || back.Address != resolved.Address || !slices.Equal(back.NestFeatures, given.NestFeatures) {
		t.Fatalf("from saved: %+v, want %+v", back, resolved)
	}
	// A plan from the saved answers alone says what the install did.
	again := FromSaved(saved)
	again.Single = true // the test machine has no offline CA yet; a server has
	out, err := plan(t, Options{Answers: again, Yes: true})
	if err != nil || !strings.Contains(out, "hub.example.net") {
		t.Fatalf("%v\n%s", err, out)
	}
	// server.json reads it back.
	path := filepath.Join(t.TempDir(), "server.json")
	c := config.Server{DataDir: "/d", Hub: config.Hub{Listen: []string{"127.0.0.1:1"}, Bootstrap: config.Bootstrap{Principal: "user:b", CredentialFile: "/c"}}, Install: saved}
	if err := config.Write(path, c, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := config.ReadServer(path)
	if err != nil || !reflect.DeepEqual(got.Install, saved) {
		t.Fatalf("%v: %+v", err, got.Install)
	}
}

// An install again writes server.json afresh, but not over what an admin
// set by hand and the install has no flag for.
func TestKeepEdits(t *testing.T) {
	cur := &config.Server{Log: "debug", Release: &config.ReleaseSource{URL: "https://mirror.example/rookery"},
		Hub: config.Hub{WebDir: "/srv/web"}}
	var c config.Server
	keepEdits(&c, cur)
	if c.Log != "debug" || c.Release.URL != "https://mirror.example/rookery" || c.Hub.WebDir != "/srv/web" {
		t.Fatalf("%+v", c)
	}
}

func TestHostdUnitProtectedFromOOM(t *testing.T) {
	if !strings.Contains(hostdUnit(), "\nOOMScoreAdjust=-900\n") {
		t.Fatal("rookeryd's unit lacks OOMScoreAdjust=-900")
	}
}

// A first-party relay: the relay's public address is the edge, the
// edge's listeners are on RelayBind, and nothing but SSH is open here.
func TestFirstPartyRelay(t *testing.T) {
	link := relay.Link{Address: "198.51.100.7", Port: relay.DefaultLinkPort, Pin: strings.Repeat("ab", 32), Token: "made-up-pairing-token"}.String()
	o := Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "a@example.com", RelayLink: link, Domain: "example.com"}, Yes: true}
	out, err := plan(t, o)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"pair with the relay at 198.51.100.7", RelayLinkUnit, "the edge comes through the relay at 198.51.100.7", "the relay's public address", "https://hub.example.com:7443"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "made-up-pairing-token") || strings.Contains(out, link) {
		t.Errorf("the plan shows the relay link:\n%s", out)
	}
	a := o.Answers
	a.Relay = "198.51.100.7"
	a.Defaults()
	n := a.Network()
	if !n.Relayed() || n.Edge != "198.51.100.7" || n.Bind != RelayBind || n.EdgeTLS != EdgeACME ||
		n.EdgeListen() != RelayBind+":7443" || strings.Join(n.ProxyListen(), " ") != "127.0.0.1 "+RelayBind {
		t.Fatalf("network %+v, edge %s, proxy %v", n, n.EdgeListen(), n.ProxyListen())
	}
	if site := hubSite(n, "https://hub.example.com:7443", ""); !strings.Contains(site, "reverse_proxy https://"+RelayBind+":7443") {
		t.Errorf("the proxy's hub site:\n%s", site)
	}
	if rules := FirewallRules("", 22, "", n.HubPort, nil); strings.Contains(rules, "7443") || strings.Contains(rules, "198.51.100.7") {
		t.Errorf("the firewall lets the edge in:\n%s", rules)
	}
	// The relayed edge's listener takes the link end's PROXY headers; an
	// edge reached directly takes none
	// (rookery.network.relay.relayed_proxy_header).
	direct := Answers{Address: "192.0.2.10", AdminEmail: "a@example.com", EdgeAddress: "192.0.2.10"}
	for _, tc := range []struct {
		name string
		a    Answers
		want bool
	}{{"relayed", a, true}, {"direct", direct, false}} {
		tc.a.Defaults()
		i := &Installer{o: Options{Answers: tc.a}, a: tc.a, zitadel: &zitadelResult{}}
		h, err := i.hubConfig()
		if err != nil {
			t.Fatal(err)
		}
		if h.Edge == nil || h.Edge.ProxyProtocol != tc.want {
			t.Fatalf("%s: edge %+v, want proxyProtocol %v", tc.name, h.Edge, tc.want)
		}
	}
	// A server that keeps its mesh moves off it before it takes a relay,
	// and the link is checked before anything runs.
	for _, bad := range []Answers{
		{Address: "10.0.0.5", AdminEmail: "a@example.com", Single: true, Mesh: true, RelayLink: link},
		{Address: "10.0.0.5", AdminEmail: "a@example.com", RelayLink: "rkrelay1.damaged"},
		{Address: "10.0.0.5", AdminEmail: "a@example.com", RelayLink: link, EdgeAddress: "198.51.100.8"},
	} {
		if _, err := plan(t, Options{Answers: bad, Yes: true}); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	if !strings.Contains(relayLinkUnit(7443), "relay link --hub-port 7443") || !strings.Contains(relayLinkUnit(7443), "User="+config.Account) {
		t.Errorf("the link unit:\n%s", relayLinkUnit(7443))
	}
}
