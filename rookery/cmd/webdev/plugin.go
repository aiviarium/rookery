package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"github.com/aiviarium/rookery/rookery/rk"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/exthost"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/pluginfake"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/pluginsfacet"
	"github.com/aiviarium/rookery/rookery/provision"
)

// loadDevPlugins evaluates each local plugin folder in the extension-host
// sandbox, validates it, stores its dev source and snapshot, and installs it
// into recs/rt so its features appear in the catalogue. The interface
// documents a plugin declares go to a host with its applied features.
func loadDevPlugins(ctx context.Context, p rk.State, recs facet.PluginRecords, rt *pluginfake.PluginRuntime, stateDir string, dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	bun, err := exthost.FindBun()
	if err != nil {
		return fmt.Errorf("-plugin: %w", err)
	}
	sb := pluginmanager.Sandbox{Bun: bun, Dir: filepath.Join(stateDir, "sandbox")}
	store := pluginsfacet.Store{P: p}
	seen := map[string]string{}
	var loaded []*plugindef.Manifest
	for _, rawDir := range dirs {
		if strings.TrimSpace(rawDir) == "" {
			return fmt.Errorf("-plugin: folder path cannot be empty")
		}
		absDir, err := filepath.Abs(rawDir)
		if err != nil {
			return fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		st, err := os.Stat(absDir)
		if err != nil {
			return fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		if !st.IsDir() {
			return fmt.Errorf("-plugin %s: not a directory", rawDir)
		}
		m, d, err := sb.Read(ctx, absDir)
		if err != nil {
			return fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		if why := d.PlatformPartsProblem(); why != "" {
			return fmt.Errorf("-plugin %s: %s", rawDir, why)
		}
		if prev, dup := seen[m.ID]; dup {
			return fmt.Errorf("-plugin %s: plugin %s was already loaded from %s", rawDir, m.ID, prev)
		}
		seen[m.ID] = absDir
		files, err := plugindef.ReadFiles(os.DirFS(absDir), ".")
		if err != nil {
			return fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		sn := pluginsfacet.Snapshot{m.ID: files}
		if _, err := provision.NewPlugin(m, d, sn.FS(m.ID)); err != nil {
			return fmt.Errorf("-plugin %s: %w", rawDir, err)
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
			return fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		if err := store.PutSource(ctx, src); err != nil {
			return fmt.Errorf("-plugin %s: %w", rawDir, err)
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
			return fmt.Errorf("-plugin %s: %w", rawDir, err)
		}
		loaded = append(loaded, m)
	}
	avail, err := pluginsfacet.Available(p, recs)(ctx)
	if err != nil {
		return err
	}
	for _, m := range loaded {
		for dep, rng := range m.Requires.Plugins {
			pl := avail[dep]
			if pl == nil {
				return fmt.Errorf("plugin %s requires %s %s, which is not installed", m.ID, dep, rng)
			}
			if ok, err := plugindef.InRange(pl.Version, rng); err != nil || !ok {
				return fmt.Errorf("plugin %s requires %s %s, and %s is installed", m.ID, dep, rng, pl.Version)
			}
		}
	}
	return nil
}
