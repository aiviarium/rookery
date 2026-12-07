package install

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/issuer"
)

// LegacyStackContainers are the containers of the identity stack that
// releases before the built-in issuer installed, from the one people reach
// (the proxy) to the one it all rests on (Postgres). Rookery no longer
// makes or manages them: the migration to the built-in issuer stops them,
// and later removes them with their volumes.
var LegacyStackContainers = []string{"rookery-proxy", "rookery-login", "rookery-zitadel", "rookery-postgres"}

// LegacyStackVolumes are the stack's volumes.
var LegacyStackVolumes = []string{"rookery-pg", "rookery-zitadel-bootstrap"}

// EmbedIssuer is the server.json of a server that kept an earlier
// release's identity stack, changed to serve the built-in issuer in its
// place: at the name and port the stack's issuer had, under the same
// issuer ID, with the one client the built-in issuer registers. Nothing
// else of it changes. The first administrator's invite is kept as an
// install keeps it, while no administrator is active: the people of the
// stack are accounts that nobody has signed in to yet.
func EmbedIssuer(cur *config.Server) (*config.Server, error) {
	switch {
	case cur.Hub.OIDC == nil:
		return nil, errors.New("server.json names no issuer for the hub")
	case cur.Install == nil:
		return nil, errors.New("server.json keeps no answers of the install, which say where the sign-in listens: run `rookery server install` of the earlier release's version again, or write them")
	}
	a := FromSaved(cur.Install)
	a.Mesh = cur.Mesh != nil
	a.Defaults()
	switch {
	case !a.Embedded():
		return nil, errors.New("this server trusts an identity provider that someone else runs: there is no stack of Rookery's to move")
	case a.Docker:
		return nil, errors.New("this server runs as a Docker project: its identity stack is a Compose service, which this migration does not move")
	}
	n := a.Network()
	c := *cur
	c.Zitadel = nil
	c.Ignored = slices.DeleteFunc(slices.Clone(cur.Ignored), func(s string) bool { return s == "zitadel" })
	c.Issuer = embeddedIssuer(n, false, &config.IssuerAdmin{Email: a.AdminEmail, Name: adminName(a.AdminEmail)}, a.NoPasswords)
	// The proxy, which carried the hub's name on port 443 beside the
	// sign-in, stops: rookery serve carries it.
	c.HubFront = hubFrontOf(&a)
	o := *cur.Hub.OIDC
	o.ClientID, o.Audience = issuer.ClientID, issuer.ClientID
	o.IntrospectionURL, o.IntrospectionClientID, o.IntrospectionClientSecretFile = "", "", ""
	c.Hub.OIDC = &o
	if n.EdgeTLS == EdgeACME {
		// The proxy, which got the certificates, stops: rookery serve gets
		// them, with the hub's own key so that its pin stays.
		if c.Hub.Edge == nil {
			return nil, errors.New("server.json has no edge, which Let's Encrypt certifies")
		}
		e := *c.Hub.Edge
		e.CertFile = acmeFile("hub.pem")
		c.Hub.Edge = &e
		c.ACME = &config.ACME{Email: a.AdminEmail, Listen: net.JoinHostPort(n.Edge, "80"), Dir: acmeDir()}
		c.Hub.OIDC.CAFile = ""
	}
	return &c, nil
}

// CertifyIdentity makes sure the built-in issuer has its certificate: with
// Rookery's CA, the one the proxy served, now given to the rookery
// account; from Let's Encrypt it is rookery serve's to get.
func CertifyIdentity(c *config.Server) error {
	a := FromSaved(c.Install)
	a.Mesh = c.Mesh != nil
	a.Defaults()
	hub, id := caNamesOf(&a)
	if id == "" {
		return nil
	}
	if _, err := ensureCA(append(hub, id), id); err != nil {
		return err
	}
	i := &Installer{}
	uid, gid, err := i.ids()
	if err != nil {
		return err
	}
	for _, f := range []string{identityCertFile, identityKeyFile} {
		if err := os.Chown(secretPath(f), uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// LegacyStackPresent lists the stack's containers that exist, stopped or
// running, and those of them that run.
func LegacyStackPresent(ctx context.Context, sys System) (present, running []string, err error) {
	out, err := sys.Run(ctx, nil, "docker", "ps", "-a", "--format", "{{.Names}} {{.State}}")
	if err != nil {
		return nil, nil, fmt.Errorf("listing the identity stack's containers: %w", err)
	}
	state := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if name, st, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			state[name] = st
		}
	}
	for _, name := range LegacyStackContainers {
		if st, ok := state[name]; ok {
			present = append(present, name)
			if st == "running" {
				running = append(running, name)
			}
		}
	}
	return present, running, nil
}

// IssuerAnswers checks that the issuer the hub trusts answers its
// discovery document, with the CA that signs it.
func IssuerAnswers(ctx context.Context, o *config.OIDC) error {
	hc, err := issuerClient(o.CAFile)
	if err != nil {
		return err
	}
	return get(ctx, hc, o.Issuer+"/.well-known/openid-configuration")
}
