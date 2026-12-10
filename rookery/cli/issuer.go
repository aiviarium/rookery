package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"path/filepath"

	"github.com/aiviarium/rookery/rookery/acme"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubfront"
	"github.com/aiviarium/rookery/rookery/issuer"
	"github.com/aiviarium/rookery/rookery/migrateidentity"
	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/proxyheader"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/store"
	"github.com/aiviarium/rookery/rookery/zitadelread"
)

// wireIssuer makes rookery serve run the built-in issuer that server.json
// names: it serves the sign-in, keeps the first administrator's invite and,
// with acme, fetches the certificates of the issuer's name and the hub's.
// The issuer is also how rookery.accounts manages accounts.
func wireIssuer(ctx context.Context, c *config.Server, st *store.Store, log *slog.Logger, o *serve.Options) error {
	ic, oc := c.Issuer, c.Hub.OIDC
	key, err := seal.LoadKey(c.SecretKeyFile)
	if err != nil {
		return fmt.Errorf("the sign-in's sealing key: %w", err)
	}
	id, err := oc.IssuerID()
	if err != nil {
		return err
	}
	var front func(net.Listener) net.Listener
	if h := c.HubFront; h != nil {
		front = func(l net.Listener) net.Listener {
			return hubfront.Split(l, h.Name, h.Target, proxyheader.TakesHeader(h.Target), log.With("part", "hubfront"))
		}
	}
	adminEmail := ""
	if ic.Admin != nil {
		adminEmail = ic.Admin.Email
	}
	iss, err := issuer.New(ctx, issuer.Options{Storage: st.Signin(), Key: key, Audit: st.Audit(), Issuer: oc.Issuer, IssuerID: id,
		Redirects: ic.Redirects, HSTS: c.ACME != nil, NoPasswords: ic.NoPasswords, AdminEmail: adminEmail, Front: front, Log: log})
	if err != nil {
		return fmt.Errorf("the sign-in: %w", err)
	}
	o.Identity = iss
	o.Background = append(o.Background,
		iss.Run,
		func(ctx context.Context) error { return iss.Serve(ctx, ic.Listen, ic.CertFile, ic.KeyFile) })
	if ic.Admin != nil && ic.AdminLinkFile != "" {
		o.Background = append(o.Background, func(ctx context.Context) error {
			return iss.KeepFirstAdmin(ctx, ic.AdminLinkFile)
		})
	}
	return nil
}

// wireMove lets an administrator move the people of an earlier release's
// identity stack into the built-in issuer: it reads them from the Zitadel
// that server.json names, with the key file the earlier install left, and
// imports them into an issuer on the state that serves nothing yet, so the
// state is touched only when a move starts. The invites it makes are kept
// in a file of rookery serve's directory.
func wireMove(c *config.Server, st *store.Store, log *slog.Logger, o *serve.Options) error {
	zc, err := zitadelread.FromServer(c)
	if err != nil {
		return err
	}
	id, err := c.Hub.OIDC.IssuerID()
	if err != nil {
		return err
	}
	o.IdentityMove = &migrateidentity.Mover{
		Read: func(ctx context.Context) ([]zitadelread.Account, error) { return zitadelread.Read(ctx, zc) },
		Issuer: func(ctx context.Context) (migrateidentity.Importer, error) {
			key, err := seal.LoadKey(c.SecretKeyFile)
			if err != nil {
				return nil, fmt.Errorf("the sign-in's sealing key: %w", err)
			}
			return issuer.New(ctx, issuer.Options{Storage: st.Signin(), Key: key, Audit: st.Audit(), Issuer: c.Hub.OIDC.Issuer, IssuerID: id, Log: log})
		},
		InvitesFile: migrateInvites(c),
		Docker:      c.Install != nil && c.Install.Docker,
	}
	return nil
}

// migrateInvites is the file the move keeps its invites in, in rookery
// serve's directory.
func migrateInvites(c *config.Server) string {
	return filepath.Join(config.ServeDir(c.DataDir), "migrate-invites.json")
}

// wireACME has rookery serve fetch the certificates server.json asks for:
// the hub's name on the edge, for the hub's own key so that its pin stays,
// and the issuer's name.
func wireACME(c *config.Server, log *slog.Logger, o *serve.Options) error {
	a := c.ACME
	cfg := acme.Config{Dir: a.Dir, Email: a.Email, Listen: a.Listen, Log: log.With("part", "acme")}
	if e := c.Hub.Edge; e != nil && e.CertFile != "" {
		cfg.Names = append(cfg.Names, acme.Name{Name: e.Name, KeyFile: filepath.Join(config.HubDir(c.DataDir), config.HubKeyFile), CertFile: e.CertFile})
	}
	if ic := c.Issuer; ic != nil {
		u, err := url.Parse(c.Hub.OIDC.Issuer)
		if err != nil || u.Hostname() == "" {
			return fmt.Errorf("hub.oidc.issuer %q has no host to certify", c.Hub.OIDC.Issuer)
		}
		cfg.Names = append(cfg.Names, acme.Name{Name: u.Hostname(), KeyFile: ic.KeyFile, CertFile: ic.CertFile, MakeKey: true})
	}
	o.Background = append(o.Background, func(ctx context.Context) error { return acme.Run(ctx, cfg) })
	return nil
}

// wireHubFront has rookery serve listen on the addresses server.json names
// for the hub's connections alone: the edge's port 443 where no issuer is
// there to share it (rookery.network.edge.edge_ports).
func wireHubFront(c *config.Server, log *slog.Logger, o *serve.Options) {
	h := c.HubFront
	if h == nil || len(h.Listen) == 0 {
		return
	}
	o.Background = append(o.Background, func(ctx context.Context) error {
		return hubfront.Serve(ctx, h.Listen, h.Name, h.Target, proxyheader.TakesHeader(h.Target), log.With("part", "hubfront"))
	})
}
