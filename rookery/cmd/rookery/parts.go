package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/exthost"
	"github.com/aiviarium/rookery/platform/facets"
	"github.com/aiviarium/rookery/platform/hooks"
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
	state := c.State()
	if err := os.MkdirAll(state, 0o700); err != nil {
		return fmt.Errorf("rookery serve's directory: %w", err)
	}
	parts, err := runtime.OpenParts(ctx, runtime.PartsOptions{Pool: st.Pool(), Platform: p, Key: key, Signals: st,
		DataDir: state, HooksAddr: c.Hooks, Log: log})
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
	o.Webhooks, o.StateDir = webhooks{parts.Hooks}, state

	// Rookery's own web module (the console's), signed with the web root
	// key, which the plugins' client halves share.
	signer, err := plugins.NewSigner(ctx, &plugins.PGStore{Pool: st.Pool()}, key)
	if err != nil {
		return err
	}
	o.Web = &webmod.Publisher{Signer: signer, Dir: hub.Modules()}

	bun, err := exthost.FindBun()
	if err != nil {
		log.Warn("plugins and live documents are off: "+err.Error(), "err", err)
		return nil
	}
	pstore := &plugins.PGStore{Pool: st.Pool()}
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
		Store:      pstore,
		SealKey:    key,
		Parts:      parts.Install(),
		Bun:        bun,
		StateDir:   state,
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
		log.Warn("plugins and live documents are off: the extension host: "+err.Error(), "err", err)
		return nil
	}
	parts.Documents.SetLink(rt.Link())
	o.Hub.Dynamic = rt
	o.PluginRuntime = pluginRuntime{m: rt.Plugins, st: pstore}
	o.Leader = append(o.Leader, rt.Run)
	return nil
}

// pluginRuntime is the plugin manager as rookery.plugins uses it.
type pluginRuntime struct {
	m  *plugins.Manager
	st plugins.Store
}

func (r pluginRuntime) Install(ctx context.Context, dir, source, commit string) error {
	_, err := r.m.InstallAt(ctx, dir, source, commit)
	return err
}

func (r pluginRuntime) Uninstall(ctx context.Context, id string) error {
	return r.m.Uninstall(ctx, id, false)
}

func (r pluginRuntime) SetEnabled(ctx context.Context, id string, on bool) error {
	_, err := r.m.SetEnabled(ctx, id, on)
	return err
}

func (r pluginRuntime) State(ctx context.Context, id string) (facet.RuntimePlugin, bool, error) {
	rec, err := r.st.Get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return facet.RuntimePlugin{}, false, nil
	}
	if err != nil {
		return facet.RuntimePlugin{}, false, err
	}
	active := slices.Contains(r.m.Active(), id)
	return facet.RuntimePlugin{Enabled: rec.Enabled, Active: active, Problem: rec.Problem, Facets: r.m.FacetsOf(id)}, true, nil
}

// webhooks are the platform's webhooks as rookery.plugins lists them.
type webhooks struct{ h *hooks.Hooks }

func (w webhooks) List(ctx context.Context) ([]facet.Webhook, error) {
	ws, err := w.h.List(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]facet.Webhook, 0, len(ws))
	for _, x := range ws {
		fw := facet.Webhook{Plugin: x.Plugin, Name: x.Name, Path: x.Path, Ready: x.Ready, HasSecret: x.HasSecret}
		for _, d := range x.Deliveries {
			fw.Deliveries = append(fw.Deliveries, facet.WebhookDelivery{At: d.At, Status: d.Status})
		}
		out = append(out, fw)
	}
	return out, nil
}

func (w webhooks) SetSecret(ctx context.Context, plugin, name string, secret []byte) error {
	return w.h.SetSecret(ctx, plugin, name, secret)
}
