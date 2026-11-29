package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/exthost"
	"github.com/aiviarium/rookery/platform/facets"
	"github.com/aiviarium/rookery/platform/plugins"
	"github.com/aiviarium/rookery/platform/runtime"
	"github.com/aiviarium/rookery/platform/seal"
	"github.com/aiviarium/rookery/platform/store"

	"github.com/aiviarium/rookery/rookery/cmd/internal/webmod"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/serve"
)

// serveParts adds the platform's parts of phase 5b to `rookery serve`:
// data, raw SQL, entities, schedules, webhooks, settings, secrets,
// connections, blobs and documents behind their facets, their background
// work on the leader, and the extension host with the plugins. Without
// bun installed, everything but the plugins and live documents runs.
func serveParts(ctx context.Context, p api.Platform, c *config.Server, hub *hubserver.Config, o *serve.Options) error {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	st, ok := p.(*store.Store)
	if !ok {
		return fmt.Errorf("the platform's parts need the Postgres store")
	}
	key, err := seal.LoadKey(c.SecretKeyFile)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.DataDir, 0o750); err != nil {
		return err
	}
	parts, err := runtime.OpenParts(ctx, runtime.PartsOptions{Pool: st.Pool(), Platform: p, Key: key, Signals: st,
		DataDir: c.DataDir, HooksAddr: c.Hooks, Log: log})
	if err != nil {
		return err
	}
	// The facets of node rookery, on the hub link and the local socket.
	o.PlatformFacets = func(d facet.Deps) ([]*node.Facet, error) {
		return facets.Build(parts.Deps(facets.Deps{Platform: d.Platform, Log: d.Log,
			Caller: func(ctx context.Context, call *session.ServerCall) api.Actor {
				c := d.Caller(ctx, call)
				return api.Actor{Principal: c.Principal, Local: c.Local}
			}}))
	}
	o.Leader = append(o.Leader, parts.Leader()...)

	// Rookery's own web module (the console's), signed with the web root
	// key, which the plugins' client halves share.
	signer, err := plugins.NewSigner(ctx, &plugins.PGStore{Pool: st.Pool()}, key)
	if err != nil {
		return err
	}
	o.Web = &webmod.Publisher{Signer: signer, Dir: hub.Modules()}

	bun, err := exthost.FindBun()
	if err != nil {
		log.Warn("plugins and live documents are off", "err", err)
		return nil
	}
	rt, err := runtime.New(ctx, runtime.Options{
		Platform: p,
		// The same facets on the extension host's pipe, for plugins'
		// host halves, with the caller their tokens name.
		PlatformFacets: func(caller exthost.Caller) ([]*node.Facet, error) {
			return facets.Build(parts.Deps(facets.Deps{Platform: p, Log: log, Caller: caller}))
		},
		ServeFacets: func() ([]*node.Facet, error) {
			f, err := parts.Documents.TableFacet()
			if err != nil {
				return nil, err
			}
			return []*node.Facet{f}, nil
		},
		Store:      &plugins.PGStore{Pool: st.Pool()},
		SealKey:    key,
		Parts:      parts.Install(),
		Bun:        bun,
		StateDir:   c.DataDir,
		ModulesDir: hub.Modules(),
		WebKeys:    hub.OIDC != nil,
		// Plugin facets are published at the hub only, whose link names
		// the caller.
		Caller: func(_ context.Context, call *session.ServerCall) api.Actor {
			pr, _ := call.Principal()
			return api.Actor{Principal: pr}
		},
		Log: log,
	})
	if err != nil {
		return err
	}
	parts.Documents.SetLink(rt.Link())
	o.Hub.Dynamic = rt
	o.Leader = append(o.Leader, rt.Run)
	return nil
}
