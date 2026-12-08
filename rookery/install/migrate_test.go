package install

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/issuer"
)

// legacy is server.json of a server that kept an earlier release's identity
// stack, with the answers its install saved.
func legacy(in config.Install) *config.Server {
	c := &config.Server{DataDir: config.DataDir, Ignored: []string{"zitadel", "database"}}
	c.Zitadel = &config.LegacyZitadel{OrgID: "1", ProjectID: "2", KeyFile: "/etc/rookery/secrets/zitadel-users-key.json"}
	c.Install = &in
	c.Hub.OIDC = &config.OIDC{Issuer: "https://id.10-0-0-5.sslip.io", ClientID: "oldclient", Audience: "project", CAFile: "/etc/rookery/ca.pem",
		IntrospectionURL: "https://id.10-0-0-5.sslip.io/oauth/v2/introspect", IntrospectionClientID: "intro", IntrospectionClientSecretFile: "/etc/rookery/secrets/intro"}
	c.Hub.Edge = &config.HubEdge{CertFile: "/etc/rookery/secrets/hub-cert.pem"}
	c.Mesh = &config.ServerMesh{Network: "10.42.0.0/16", HubPort: 7443}
	return c
}

// The embedded issuer takes the stack's place at its name and port, with
// the one client it registers, and the first administrator's invite is
// kept as a fresh install keeps it. What the stack had is gone from
// server.json, and nothing else changes.
func TestEmbedIssuer(t *testing.T) {
	cur := legacy(config.Install{Address: "10.0.0.5", AdminEmail: "ada@example.test", Overlay: "10.42.0.0/16"})
	got, err := EmbedIssuer(cur)
	if err != nil {
		t.Fatal(err)
	}
	if got.Issuer == nil || len(got.Issuer.Listen) == 0 || got.Issuer.CertFile != secretPath(identityCertFile) || got.Issuer.AdminLinkFile != adminLinkFile() {
		t.Fatalf("the issuer: %+v", got.Issuer)
	}
	if got.Issuer.Admin == nil || got.Issuer.Admin.Email != "ada@example.test" {
		t.Fatalf("the administrator: %+v", got.Issuer.Admin)
	}
	if !strings.HasSuffix(got.Issuer.Listen[0], ":443") {
		t.Fatalf("it listens at %v", got.Issuer.Listen)
	}
	o := got.Hub.OIDC
	if o.Issuer != cur.Hub.OIDC.Issuer || o.ID != cur.Hub.OIDC.ID || o.ClientID != issuer.ClientID || o.Audience != issuer.ClientID ||
		o.IntrospectionURL != "" || o.IntrospectionClientID != "" || o.IntrospectionClientSecretFile != "" || o.CAFile != cur.Hub.OIDC.CAFile {
		t.Fatalf("the hub's issuer: %+v", o)
	}
	if got.Zitadel != nil || got.LegacyIdentity() || !slices.Equal(got.Ignored, []string{"database"}) {
		t.Fatalf("the stack is still named: %+v %v", got.Zitadel, got.Ignored)
	}
	if got.ACME != nil || got.Hub.Edge.CertFile != cur.Hub.Edge.CertFile {
		t.Fatalf("the edge: %+v %+v", got.Hub.Edge, got.ACME)
	}
	// Without the proxy, which carried the hub's name on port 443, rookery
	// serve carries it on the sign-in's own listeners.
	if f := got.HubFront; f == nil || f.Name != "hub.10-0-0-5.sslip.io" || f.Target != "10.0.0.5:7443" || len(f.Listen) != 0 {
		t.Fatalf("the hub's name: %+v", got.HubFront)
	}
	// The server.json it came from is as it was.
	if cur.Issuer != nil || cur.Zitadel == nil || cur.Hub.OIDC.ClientID != "oldclient" || !cur.LegacyIdentity() {
		t.Fatalf("the current server.json changed: %+v", cur)
	}
}

// A server whose names Let's Encrypt certifies gets them from rookery serve
// once the proxy that did stops, under the hub's own key.
func TestEmbedIssuerWithLetsEncrypt(t *testing.T) {
	cur := legacy(config.Install{Address: "203.0.113.10", AdminEmail: "ada@example.test", Overlay: "10.42.0.0/16"})
	cur.Hub.OIDC.Issuer = "https://id.203-0-113-10.sslip.io"
	got, err := EmbedIssuer(cur)
	if err != nil {
		t.Fatal(err)
	}
	if got.ACME == nil || got.ACME.Email != "ada@example.test" || !strings.HasSuffix(got.ACME.Listen, ":80") || got.Hub.Edge.CertFile != acmeFile("hub.pem") ||
		got.Issuer.CertFile != acmeFile("identity.pem") || got.Hub.OIDC.CAFile != "" {
		t.Fatalf("acme %+v, edge %+v, issuer %+v, ca %q", got.ACME, got.Hub.Edge, got.Issuer, got.Hub.OIDC.CAFile)
	}
	if cur.Hub.Edge.CertFile != "/etc/rookery/secrets/hub-cert.pem" {
		t.Fatal("the current edge changed")
	}
}

// What cannot be moved is refused, with a reason, before anything is
// changed.
func TestEmbedIssuerRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(*config.Server)
		want string
	}{
		"no issuer":        {func(c *config.Server) { c.Hub.OIDC = nil }, "names no issuer"},
		"no install":       {func(c *config.Server) { c.Install = nil }, "keeps no answers"},
		"another provider": {func(c *config.Server) { c.Install.OIDCIssuer = "https://idp.example.test" }, "someone else runs"},
		"a Docker project": {func(c *config.Server) { c.Install.Docker = true }, "Docker project"},
		"no edge for ACME": {func(c *config.Server) { c.Install.Address = "203.0.113.10"; c.Hub.Edge = nil }, "no edge"},
	} {
		t.Run(name, func(t *testing.T) {
			cur := legacy(config.Install{Address: "10.0.0.5", AdminEmail: "ada@example.test", Overlay: "10.42.0.0/16"})
			c.edit(cur)
			if _, err := EmbedIssuer(cur); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error: %v; want one naming %q", err, c.want)
			}
		})
	}
}

// docker is a Docker whose `docker ps` lists what it is given.
func docker(ps string) System {
	return &fakeSystem{out: func(name string, args []string) []byte { return []byte(ps) }}
}

// The stack is the four containers, found by name whatever else Docker
// runs, and told running from stopped.
func TestLegacyStackPresent(t *testing.T) {
	sys := docker("rookery-proxy running\nrookery-zitadel exited\nrookery-postgres running\nother running\nrookery-login running\n")
	present, running, err := LegacyStackPresent(context.Background(), sys)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(present, []string{"rookery-proxy", "rookery-login", "rookery-zitadel", "rookery-postgres"}) ||
		!slices.Equal(running, []string{"rookery-proxy", "rookery-login", "rookery-postgres"}) {
		t.Fatalf("present %v, running %v", present, running)
	}
	none, _, err := LegacyStackPresent(context.Background(), docker("other running\n"))
	if err != nil || len(none) != 0 {
		t.Fatalf("a machine with no stack: %v, %v", none, err)
	}
}
