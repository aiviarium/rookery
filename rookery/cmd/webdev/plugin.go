package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/platform/exthost"
	"github.com/aiviarium/rookery/platform/plugins"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
	"github.com/aiviarium/rookery/rookery/provision"
)

// loadDevPlugins evaluates each local plugin folder in the extension-host
// sandbox, validates it, stores its dev source and snapshot, and installs it
// into recs/rt so its features appear in the catalogue. It returns any
// interface documents the loaded plugins declare.
func loadDevPlugins(ctx context.Context, p api.Platform, recs facet.PluginRecords, rt *platformfake.PluginRuntime, stateDir string, dirs []string) ([][]byte, error) {
	if len(dirs) == 0 {
		return nil, nil
	}
	bun, err := exthost.FindBun()
	if err != nil {
		return nil, fmt.Errorf("-plugin: %w", err)
	}
	sb := plugins.Sandbox{Bun: bun, Dir: filepath.Join(stateDir, "sandbox"), Unjailed: plugins.UnjailedFromEnv()}
	store := pluginsfacet.Store{P: p}
	seen := map[string]string{}
	var loaded []*plugindef.Manifest
	var ifaces [][]byte
	for _, rawDir := range dirs {
		if strings.TrimSpace(rawDir) == "" {
			return nil, fmt.Errorf("-plugin: folder path cannot be empty")
		}
		absDir, err := filepath.Abs(rawDir)
		if err != nil {
			return nil, fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		st, err := os.Stat(absDir)
		if err != nil {
			return nil, fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		if !st.IsDir() {
			return nil, fmt.Errorf("-plugin %s: not a directory", rawDir)
		}
		m, d, err := sb.Read(ctx, absDir)
		if err != nil {
			return nil, fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		if prev, dup := seen[m.ID]; dup {
			return nil, fmt.Errorf("-plugin %s: plugin %s was already loaded from %s", rawDir, m.ID, prev)
		}
		seen[m.ID] = absDir
		files, err := plugindef.ReadFiles(os.DirFS(absDir), ".")
		if err != nil {
			return nil, fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		sn := pluginsfacet.Snapshot{m.ID: files}
		if _, err := provision.NewPlugin(m, d, sn.FS(m.ID)); err != nil {
			return nil, fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		src := pluginsfacet.Source{
			ID:        pluginsfacet.NewID(),
			Kind:      pluginsfacet.KindDev,
			Location:  absDir,
			Commit:    pluginsfacet.DevCommit,
			Plugins:   []string{m.ID},
			CreatedAt: time.Now().UTC(),
		}
		if err := store.PutSnapshot(ctx, src.ID, pluginsfacet.DevCommit, sn); err != nil {
			return nil, fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		if err := store.PutSource(ctx, src); err != nil {
			return nil, fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		rt.Define(m.ID, m.Version, d)
		err = rt.Install(ctx, facet.PluginInstall{
			Dir:        absDir,
			Source:     hex.EncodeToString(src.ID[:]),
			Commit:     pluginsfacet.DevCommit,
			Manifest:   m,
			Definition: d,
		})
		if err != nil {
			return nil, fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		for _, doc := range d.Interfaces {
			ifaces = append(ifaces, doc.Document)
		}
		loaded = append(loaded, m)
	}
	avail, err := pluginsfacet.Available(p, recs)(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range loaded {
		for dep, rng := range m.Requires.Plugins {
			pl := avail[dep]
			if pl == nil {
				return nil, fmt.Errorf("plugin %s requires %s %s, which is not installed", m.ID, dep, rng)
			}
			if ok, err := plugindef.InRange(pl.Version, rng); err != nil || !ok {
				return nil, fmt.Errorf("plugin %s requires %s %s, and %s is installed", m.ID, dep, rng, pl.Version)
			}
		}
	}
	return ifaces, nil
}

// collectInterfaceDocs combines interface documents from -service (-interface)
// and -plugin definitions, keeping each document once.
func collectInterfaceDocs(service *devService, pluginIfaces [][]byte) [][]byte {
	var out [][]byte
	seen := map[string]bool{}
	add := func(b []byte) {
		if len(b) == 0 || seen[string(b)] {
			return
		}
		seen[string(b)] = true
		out = append(out, b)
	}
	if service != nil {
		for _, b := range service.interfaces {
			add(b)
		}
	}
	for _, b := range pluginIfaces {
		add(b)
	}
	return out
}
