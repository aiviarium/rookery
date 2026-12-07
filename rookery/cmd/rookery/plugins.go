package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/aiviarium/rookery/rookery/cmd/internal/wiring"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/state"
)

// servePlugins adds the plugin manager's pieces to `rookery serve`: the
// plugins' records and the plugin manager, which publishes their client
// halves.
func servePlugins(_ context.Context, st *state.Store, c *config.Server, o *serve.Options) error {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	dir := config.ServeDir(c.DataDir)
	modules := config.ModulesDir(config.HubDir(c.DataDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("rookery serve's directory: %w", err)
	}
	// The facets of node rookery, on the hub link and the local socket.
	*o = wiring.ServeOptions(*o)
	o.StateDir = dir

	pstore := st.Plugins()

	// The plugins' records, as rookery.plugins reads them.
	o.PluginRecords = wiring.PluginRecords(pstore)

	m := pluginmanager.New(pluginmanager.Options{Store: pstore, ModulesDir: modules, Jobs: st.Jobs(), Log: log.With("part", "plugins")})
	o.Hub.Dynamic = m
	o.PluginManager = wiring.PluginManager(m, pstore)
	o.Background = append(o.Background, m.Run)
	return nil
}
