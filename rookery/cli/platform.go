package cli

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/aiviarium/sparrow/go/names"
	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/platform/parts"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/store"
)

// wirePlatform has rookery serve publish the platform's facets beside its
// own: the parts beyond the facilities open on the same store, with blobs
// in rookery serve's directory or the S3 store server.json names, and
// their background work runs with the server's.
func wirePlatform(ctx context.Context, c *config.Server, st *store.Store, issuerID string, log *slog.Logger, o *serve.Options) error {
	dir := c.ServeDir()
	if b := c.Blobs; b != nil && b.Kind == "s3" && (b.S3.Insecure || strings.HasPrefix(b.S3.Endpoint, "http://")) {
		log.Warn("the S3 byte store does not use TLS", "endpoint", b.S3.Endpoint)
	}
	bytes, err := c.OpenBlobs(ctx, dir)
	if err != nil {
		return fmt.Errorf("the blob store: %w", err)
	}
	po := parts.Options{DataDir: dir, Bytes: bytes}
	if c.Settings != nil {
		po.SettingsDefaults, po.SettingsFixed = c.Settings.Defaults, c.Settings.Fixed
	}
	p, err := st.Parts(ctx, po)
	if err != nil {
		return err
	}
	// The issuer's admin role administers the platform's facets as it does
	// Rookery's own.
	var admins []string
	if issuerID != "" {
		admins = []string{names.IssuerGroup(issuerID, hubctl.RoleAdmin)}
	}
	o.Platform = func(d facet.Deps) ([]*node.Facet, error) {
		return facets.Build(p.Deps(facets.Deps{Platform: st.Platform(), Caller: d.Caller, AdminGroups: admins, IssuerID: issuerID,
			Log: log.With("part", "platform")}))
	}
	// Hosts and machines are linked into its spaces.
	o.Spaces = p.Data
	o.Background = append(o.Background, p.Background()...)
	return nil
}
