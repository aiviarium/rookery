package cli

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/migrateidentity"
	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

func issuerConfig(t *testing.T) *config.Server {
	t.Helper()
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "seal.key")
	if err := os.WriteFile(keyFile, []byte(seal.Generate()), 0o600); err != nil {
		t.Fatal(err)
	}
	return &config.Server{DataDir: dir, SecretKeyFile: keyFile,
		Hub: config.Hub{OIDC: &config.OIDC{Issuer: "https://id.example.test", ClientID: "rookery-client", Audience: "rookery-client"},
			Edge: &config.HubEdge{Name: "hub.example.test", CertFile: filepath.Join(dir, "acme", "hub.pem")}},
		Issuer: &config.Issuer{Listen: []string{"127.0.0.1:8443"}, CertFile: filepath.Join(dir, "acme", "identity.pem"), KeyFile: filepath.Join(dir, "acme", "identity.key"),
			Admin:         &config.IssuerAdmin{Email: "ada@example.test", Name: "ada"},
			AdminLinkFile: filepath.Join(dir, "serve", "first-admin-link.json")}}
}

// The issuer server.json names is what rookery serve manages accounts
// through, and what it runs: the sign-in, its pages, and the first
// administrator's invite.
func TestWireIssuer(t *testing.T) {
	c := issuerConfig(t)
	var o serve.Options
	if err := wireIssuer(context.Background(), c, storetest.New(t), slog.New(slog.DiscardHandler), &o); err != nil {
		t.Fatal(err)
	}
	if o.Identity == nil || len(o.Background) != 3 {
		t.Fatalf("identity %v, %d background parts", o.Identity, len(o.Background))
	}

	// Without a first administrator to keep the invite of, two parts run.
	c = issuerConfig(t)
	c.Issuer.Admin = nil
	o = serve.Options{}
	if err := wireIssuer(context.Background(), c, storetest.New(t), slog.New(slog.DiscardHandler), &o); err != nil {
		t.Fatal(err)
	}
	if len(o.Background) != 2 {
		t.Fatalf("%d background parts", len(o.Background))
	}

	// A sealing key that is not there stops the server before it serves.
	c = issuerConfig(t)
	c.SecretKeyFile = filepath.Join(t.TempDir(), "none")
	if err := wireIssuer(context.Background(), c, storetest.New(t), slog.New(slog.DiscardHandler), &serve.Options{}); err == nil {
		t.Fatal("an issuer without its sealing key")
	}
}

// Let's Encrypt certifies the hub's name for the hub's own key, and the
// issuer's host with a key of its own.
func TestWireACME(t *testing.T) {
	c := issuerConfig(t)
	c.ACME = &config.ACME{Email: "ada@example.test", Listen: "192.0.2.1:80", Dir: filepath.Join(c.DataDir, "acme")}
	var o serve.Options
	if err := wireACME(c, slog.New(slog.DiscardHandler), &o); err != nil {
		t.Fatal(err)
	}
	if len(o.Background) != 1 {
		t.Fatalf("%d background parts", len(o.Background))
	}
	c.Hub.OIDC.Issuer = "://not a url"
	if err := wireACME(c, slog.New(slog.DiscardHandler), &serve.Options{}); err == nil {
		t.Fatal("an issuer URL without a host")
	}
}

// The move is wired for a server that keeps the stack, and told when that
// server is a Compose project, which it refuses.
func TestWireMoveKnowsDockerProjects(t *testing.T) {
	for _, docker := range []bool{false, true} {
		c := issuerConfig(t)
		c.Issuer = nil
		c.Ignored = []string{"zitadel"}
		c.Zitadel = &config.LegacyZitadel{OrgID: "org-1", ProjectID: "project-1", KeyFile: filepath.Join(c.DataDir, "key.json")}
		c.Install = &config.Install{Docker: docker}
		var o serve.Options
		if err := wireMove(c, storetest.New(t), slog.New(slog.DiscardHandler), &o); err != nil {
			t.Fatal(err)
		}
		m, ok := o.IdentityMove.(*migrateidentity.Mover)
		if !ok || m.Docker != docker || m.InvitesFile != migrateInvites(c) {
			t.Fatalf("docker %v: the mover is %+v", docker, o.IdentityMove)
		}
	}
}
