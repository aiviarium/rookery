package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/exthost"
	"github.com/aiviarium/rookery/rookery/pluginruntime"
	"github.com/aiviarium/rookery/rookery/rk"

	"github.com/aiviarium/rookery/rookery/cmd/internal/wiring"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/state"
)

// servePlugins adds the plugin manager's pieces to `rookery serve`: the
// plugins' records and the plugin manager. Their server halves run in the
// extension host only with server.json plugins.serverRuntime and Bun
// installed.
func servePlugins(ctx context.Context, st *state.Store, c *config.Server, o *serve.Options) error {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	dir := config.ServeDir(c.DataDir)
	modules := hubserver.ModulesDir(config.HubDir(c.DataDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("rookery serve's directory: %w", err)
	}
	// The facets of node rookery, on the hub link and the local socket.
	nodes := &wiring.Nodes{}
	*o = nodes.Capture(wiring.ServeOptions(*o))
	o.StateDir = dir

	pstore := st.Plugins()

	// The plugins' records, read without the runtime too.
	o.PluginRecords = wiring.PluginRecords(pstore)

	// Without the server-side runtime there is no extension host and no
	// need for Bun to run it. The sandbox still evaluates definitions with
	// Bun, and says so when Bun is missing.
	serverRuntime := c.ServerRuntime()
	bun, err := exthost.FindBun()
	if serverRuntime && err != nil {
		log.Warn("the server-side plugin runtime is off: "+err.Error(), "err", err)
		serverRuntime = false
	}
	rt, err := pluginruntime.New(ctx, pluginruntime.Options{
		ServerRuntime: serverRuntime,
		State:         st,
		// Rookery's own facets on the extension host's pipe, for plugins'
		// host halves, with the caller their tokens name, and a read-only
		// rookery.hosts.
		Facets: func(caller func(context.Context, *session.ServerCall) rk.Actor) ([]*node.Facet, error) {
			return wiring.PipeFacets(st, log, caller, nodes)
		},
		Store:      pstore,
		Bun:        bun,
		StateDir:   dir,
		ModulesDir: modules,
		// Plugin facets are published at the hub only, whose link names
		// the caller.
		Caller: func(_ context.Context, call *session.ServerCall) rk.Actor {
			pr, _ := call.Principal()
			return rk.Actor{Principal: pr}
		},
		Log: log,
	})
	if err != nil {
		log.Warn("plugins are off: the plugin runtime: "+err.Error(), "err", err)
		return nil
	}
	o.Hub.Dynamic = rt
	o.PluginRuntime = wiring.PluginRuntime(rt.Plugins, rt.Sandbox, pstore)
	o.Background = append(o.Background, rt.Run)
	return nil
}
