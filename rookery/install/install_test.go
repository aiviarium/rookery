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
	"time"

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
	for _, want := range []string{"https://hub.mesh.internal:7443", "the sign-in rookery serve serves at https://id.mesh.internal", "first administrator", "firewall", "first admin ada@example.com", "server config", "edge             none", "kept until every host has moved"} {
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
	for _, no := range []string{"Nebula", "4242", "mesh.internal", "invite for your own machine"} {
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
	if strings.Contains(out, "first administrator") || !strings.Contains(out, "https://id.example.com, client cli (another provider)") {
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

// No install runs a container: the sign-in is rookery serve's, and
// another provider leaves it out with its first administrator.
func TestStepsRunNoIdentityContainers(t *testing.T) {
	with := stepNames(&Installer{a: Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com", Single: true, Private: true}})
	without := stepNames(&Installer{a: Answers{Address: "10.0.0.5", OIDCIssuer: "https://id.example.com", OIDCClient: "cli", Single: true, Private: true}})
	has := func(l []string, n string) bool { return slices.Contains(l, n) }
	for _, n := range []string{"docker", "images", "docker network", "postgres", "databases", "login pages", "proxy", "identity"} {
		if has(with, n) || has(without, n) {
			t.Errorf("a %q step remains: %v, %v", n, with, without)
		}
	}
	if !has(with, "first administrator") || has(without, "first administrator") {
		t.Errorf("the first administrator's step is for the built-in issuer only: %v, %v", with, without)
	}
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
	r := FirewallRules("10.42.0.1", 22, "", 7443, nil, nil)
	for _, want := range []string{"policy drop", "tcp dport 22 accept", "udp dport 4242 accept", `iifname "nebula1" accept`, "ct original ip daddr 10.42.0.1 drop", "delete table inet rookery_fw"} {
		if !strings.Contains(r, want) {
			t.Errorf("the rules lack %q:\n%s", want, r)
		}
	}
	if strings.Contains(r, "7443") {
		t.Errorf("a private server opens the hub:\n%s", r)
	}
	r = FirewallRules("10.42.0.1", 22, "54.37.87.209", 7443, []int{443, 80}, nil)
	for _, want := range []string{"ip daddr 54.37.87.209 tcp dport 7443 accept", "ip daddr 54.37.87.209 udp dport 7443 accept",
		"ip daddr 54.37.87.209 tcp dport 443 accept", "ip daddr 54.37.87.209 tcp dport 80 accept"} {
		if !strings.Contains(r, want) {
			t.Errorf("the rules lack %q:\n%s", want, r)
		}
	}
	if r := FirewallRules("10.42.0.1", 22, "2001:db8::1", 7443, []int{443}, nil); !strings.Contains(r, "ip6 daddr 2001:db8::1 tcp dport 7443 accept") {
		t.Errorf("IPv6 edge:\n%s", r)
	}
}

func TestFirewallRulesNest(t *testing.T) {
	r := FirewallRules("10.42.0.1", 22, "54.37.87.209", 7443, nil, []string{"incusbr*", "lab0"})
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
	if strings.Contains(FirewallRules("10.42.0.1", 22, "", 7443, nil, nil), "incusbr") {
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
	if n.EdgeListen() != "54.37.87.209:7443" || strings.Join(n.IssuerListen(), " ") != "127.0.0.1:443 54.37.87.209:443" {
		t.Fatalf("edge %s, issuer %v", n.EdgeListen(), n.IssuerListen())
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
	for _, want := range []string{"https://hub.example.com:7443", "the sign-in rookery serve serves at https://id.example.com", "Let's Encrypt", "54.37.87.209:7443", "TCP 80, 443, TCP and UDP 7443"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
}

// The sign-in listens on loopback, on the mesh's address while a mesh is
// kept, and on the edge's, at the identity port.
func TestIssuerListensOnTheMeshAndTheEdge(t *testing.T) {
	a := Answers{Address: "54.37.87.209", HubName: "hub.example.com", IdentityName: "idp.example.com", IdentityPort: 8443, Mesh: true}
	a.Defaults()
	if got := strings.Join(a.Network().IssuerListen(), " "); got != "127.0.0.1:8443 10.42.0.1:8443 54.37.87.209:8443" {
		t.Errorf("listen %s", got)
	}
	a.Mesh = false
	if got := strings.Join(a.Network().IssuerListen(), " "); got != "127.0.0.1:8443 54.37.87.209:8443" {
		t.Errorf("listen without a mesh %s", got)
	}
	if got := a.Network().Issuer(); got != "https://idp.example.com:8443" {
		t.Errorf("issuer %s", got)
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
	for _, want := range []string{"through the relay at 10.42.1.5", "https://hub.cloud.example.com:7443", "the sign-in rookery serve serves at https://idp.example.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan lacks %q:\n%s", want, out)
		}
	}
	i := &Installer{o: o, a: o.Answers}
	i.a.Defaults()
	n := i.a.Network()
	if !n.EdgeOnMesh() || n.EdgeTLS != EdgeACME || n.EdgeListen() != "" || strings.Join(n.IssuerListen(), " ") != "127.0.0.1:443 10.42.0.1:443" {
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
		Bun: "/tmp/bun.zip", Sparrow: "/tmp/sparrow", Single: true, NoInvite: true, NoFirewallConfirm: true, OfflineCAOut: "/tmp/ca"}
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
	for _, first := range []string{"bun", "sparrow", "single", "offline", "firewall", "invite"} {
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

// rookery serve carries the hub's WebSocket endpoint on 443 under the hub's
// name: on the sign-in's own listeners where it is at 443, on listeners of
// its own where it is not, and never in a Compose project.
func TestHubFront(t *testing.T) {
	installer := func(a Answers) *Installer {
		a.Defaults()
		return &Installer{a: a}
	}
	base := Answers{Address: "54.37.87.209", HubName: "hub.example.com", IdentityName: "id.example.com"}
	if i := installer(base); i.hubFront() == nil || i.hubFront().Name != "hub.example.com" || i.hubFront().Target != "54.37.87.209:7443" ||
		len(i.hubFront().Listen) != 0 || !slices.Equal(i.edgeTCP(), []int{443}) {
		t.Errorf("with the sign-in at 443: %+v, ports %v", i.hubFront(), i.edgeTCP())
	}
	other := base
	other.IdentityPort = 8443
	if i := installer(other); i.hubFront() == nil || strings.Join(i.hubFront().Listen, " ") != "54.37.87.209:443" || !slices.Equal(i.edgeTCP(), []int{8443, 443}) {
		t.Errorf("with the sign-in at 8443: %+v, ports %v", i.hubFront(), i.edgeTCP())
	}
	external := base
	external.OIDCIssuer, external.OIDCClient = "https://id.example.org", "cli"
	if i := installer(external); i.hubFront() == nil || strings.Join(i.hubFront().Listen, " ") != "54.37.87.209:443" || !slices.Equal(i.edgeTCP(), []int{443}) {
		t.Errorf("with another provider: %+v, ports %v", i.hubFront(), i.edgeTCP())
	}
	docker := base
	docker.Docker = true
	if f := installer(docker).hubFront(); f != nil {
		t.Errorf("a Compose project's: %+v", f)
	}
	private := Answers{Address: "10.0.0.5", Private: true, Mesh: true}
	if f := installer(private).hubFront(); f != nil {
		t.Errorf("a private server without an edge: %+v", f)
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
		n.EdgeListen() != RelayBind+":7443" || strings.Join(n.IssuerListen(), " ") != "127.0.0.1:443 "+RelayBind+":443" {
		t.Fatalf("network %+v, edge %s, issuer %v", n, n.EdgeListen(), n.IssuerListen())
	}
	// The hub's name on 443 goes to the hub's listener on the relay's bind.
	if f := (&Installer{a: a}).hubFront(); f == nil || f.Name != "hub.example.com" || f.Target != RelayBind+":7443" || len(f.Listen) != 0 {
		t.Errorf("the hub's front: %+v", f)
	}
	if rules := FirewallRules("", 22, "", n.HubPort, nil, nil); strings.Contains(rules, "7443") || strings.Contains(rules, "198.51.100.7") {
		t.Errorf("the firewall lets the edge in:\n%s", rules)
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

// The install waits for the file in which serve keeps the first
// administrator's link, and takes an empty link as an administrator that
// is active already.
func TestWaitAdminLink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "first-admin-link.json")
	if _, err := waitAdminLink(context.Background(), path, 50*time.Millisecond, 10*time.Millisecond); err == nil || !strings.Contains(err.Error(), "the first administrator's invite") {
		t.Fatalf("without the file: %v", err)
	}
	until := time.Now().Add(24 * time.Hour).UTC()
	// The file may come while the install already waits for it.
	go func() {
		_ = config.Write(path, config.AdminLink{URL: "https://id.example.test/invite#made-up", Expires: until}, 0o600)
	}()
	l, err := waitAdminLink(context.Background(), path, 10*time.Second, 10*time.Millisecond)
	if err != nil || l.URL != "https://id.example.test/invite#made-up" || !l.Expires.Equal(until) {
		t.Fatalf("the link: %+v, %v", l, err)
	}
	if err := config.Write(path, config.AdminLink{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err = waitAdminLink(context.Background(), path, time.Second, 10*time.Millisecond); err != nil || l.URL != "" {
		t.Fatalf("the empty link: %+v, %v", l, err)
	}
}

// Passwords are on unless the operator turns them off with --no-passwords,
// which server.json keeps for the issuer and the saved answers keep for the
// next install; another provider decides that for itself.
func TestNoPasswords(t *testing.T) {
	n := Answers{Address: "10.0.0.5", Private: true}
	n.Defaults()
	if embeddedIssuer(n.Network(), false, nil, false).NoPasswords {
		t.Fatal("passwords are off by default")
	}
	if !embeddedIssuer(n.Network(), false, nil, true).NoPasswords {
		t.Fatal("--no-passwords did not reach the issuer")
	}
	given := Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com", NoPasswords: true}
	saved := Saved(given, given)
	if !saved.NoPasswords || !FromSaved(saved).NoPasswords {
		t.Fatalf("the saved answers lose it: %+v", saved)
	}
	if FromSaved(Saved(Answers{Address: "10.0.0.5"}, Answers{Address: "10.0.0.5"})).NoPasswords {
		t.Fatal("a server installed without the flag has passwords off")
	}

	out, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com", Single: true, Private: true, EdgeAddress: "10.0.0.5", NoPasswords: true}, Yes: true})
	if err != nil || !strings.Contains(out, "passkeys only") {
		t.Fatalf("the plan: %v\n%s", err, out)
	}
	if _, err := plan(t, Options{Answers: Answers{Address: "10.0.0.5", OIDCIssuer: "https://id.example.com/", OIDCClient: "cli", Single: true, Private: true, EdgeAddress: "10.0.0.5", NoPasswords: true}, Yes: true}); err == nil ||
		!strings.Contains(err.Error(), "--no-passwords") {
		t.Fatalf("--no-passwords with another provider: %v", err)
	}
	if !slices.Contains(dockerSetupArgs(Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com", NoPasswords: true}), "--no-passwords") {
		t.Fatal("a Docker project's setup stages are not told")
	}
}
