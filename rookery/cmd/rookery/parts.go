package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/exthost"
	"github.com/aiviarium/rookery/platform/hooks"
	"github.com/aiviarium/rookery/platform/plugins"
	"github.com/aiviarium/rookery/platform/runtime"
	"github.com/aiviarium/rookery/platform/seal"
	"github.com/aiviarium/rookery/platform/store"

	"github.com/aiviarium/rookery/rookery/cmd/internal/webmod"
	"github.com/aiviarium/rookery/rookery/cmd/internal/wiring"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/serve"
)

// serveParts adds node rookery's facets to `rookery serve`, with the
// platform's parts: data, raw SQL, entities, schedules, webhooks,
// settings, secrets, connections, blobs and documents behind their
// facets, their background work on the leader, and the extension host
// with the plugins. Without bun installed, everything but the plugins and
// live documents runs.
func serveParts(ctx context.Context, p api.Platform, c *config.Server, o *serve.Options) error {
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
	state := config.ServeDir(c.DataDir)
	modules := hubserver.ModulesDir(config.HubDir(c.DataDir))
	if err := os.MkdirAll(state, 0o700); err != nil {
		return fmt.Errorf("rookery serve's directory: %w", err)
	}
	po := runtime.PartsOptions{Pool: st.Pool(), Platform: p, Key: key, Signals: st, DataDir: state, HooksAddr: c.Hooks, Log: log}
	if c.Settings != nil {
		po.SettingsDefaults, po.SettingsFixed = c.Settings.Defaults, c.Settings.Fixed
	}
	parts, err := runtime.OpenParts(ctx, po)
	if err != nil {
		return err
	}
	// The facets of node rookery, on the hub link and the local socket.
	nodes := &wiring.Nodes{}
	*o = nodes.Capture(wiring.ServeOptions(*o, parts))
	o.Leader = append(o.Leader, parts.Leader()...)
	o.Webhooks, o.StateDir = webhooks{parts.Hooks}, state

	// Rookery's own web module (the console's), signed with the web root
	// key, which the plugins' client halves share.
	signer, err := plugins.NewSigner(ctx, &plugins.PGStore{Pool: st.Pool()}, key)
	if err != nil {
		return err
	}
	o.Web = &webmod.Publisher{Signer: signer, Dir: modules}
	if err := os.WriteFile(filepath.Join(state, config.WebRootFile), []byte(hex.EncodeToString(signer.RootPublic())+"\n"), 0o644); err != nil {
		return fmt.Errorf("the web root's public key: %w", err)
	}

	// The plugins' records, read without the runtime too.
	pstore := &plugins.PGStore{Pool: st.Pool()}
	o.PluginRecords = wiring.PluginRecords(pstore)

	bun, err := exthost.FindBun()
	if err != nil {
		log.Warn("plugins and live documents are off: "+err.Error(), "err", err)
		return nil
	}
	rt, err := runtime.New(ctx, runtime.Options{
		Platform: p,
		// The same facets on the extension host's pipe, for plugins'
		// host halves, with the caller their tokens name, and a read-only
		// rookery.hosts.
		PlatformFacets: func(caller func(context.Context, *session.ServerCall) api.Actor) ([]*node.Facet, error) {
			return wiring.PipeFacets(p, parts, log, caller, nodes)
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
		Alter:      parts.Alter,
		Bun:        bun,
		StateDir:   state,
		ModulesDir: modules,
		WebKeys:    c.Hub.OIDC != nil,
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
	o.PluginRuntime = wiring.PluginRuntime(rt.Plugins, rt.Sandbox, pstore)
	o.Leader = append(o.Leader, rt.Run)
	return nil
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
