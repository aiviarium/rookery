package wiring

import (
	"context"
	"errors"
	"slices"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/rk"
)

// PluginRecords are the plugin manager's records as rookery.plugins
// reads them.
func PluginRecords(st pluginmanager.Store) facet.PluginRecords { return records{st} }

type records struct{ st pluginmanager.Store }

func recordOut(r pluginmanager.Record) facet.PluginRecord {
	return facet.PluginRecord{ID: r.ID, Source: r.Source, Commit: r.Commit, Version: r.Version, Manifest: r.Manifest,
		Definition: r.Definition, Dir: r.Dir, Enabled: r.Enabled, Problem: r.Problem, InstalledAt: r.InstalledAt, UpdatedAt: r.UpdatedAt}
}

func (r records) List(ctx context.Context) ([]facet.PluginRecord, error) {
	rs, err := r.st.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]facet.PluginRecord, 0, len(rs))
	for _, x := range rs {
		out = append(out, recordOut(x))
	}
	return out, nil
}

func (r records) Get(ctx context.Context, id string) (facet.PluginRecord, error) {
	x, err := r.st.Get(ctx, id)
	return recordOut(x), err
}

func (r records) Put(ctx context.Context, x facet.PluginRecord) error {
	return r.st.Put(ctx, pluginmanager.Record{ID: x.ID, Source: x.Source, Commit: x.Commit, Version: x.Version, Manifest: x.Manifest,
		Definition: x.Definition, Dir: x.Dir, Enabled: x.Enabled, Problem: x.Problem, InstalledAt: x.InstalledAt, UpdatedAt: x.UpdatedAt})
}

func (r records) Delete(ctx context.Context, id string) error { return r.st.Delete(ctx, id) }

// PluginRuntime is the plugin manager and the sandbox as rookery.plugins
// uses them.
func PluginRuntime(m *pluginmanager.Manager, sb pluginmanager.Sandbox, st pluginmanager.Store) facet.PluginRuntime {
	return pluginRuntime{m: m, sb: sb, st: st}
}

type pluginRuntime struct {
	m  *pluginmanager.Manager
	sb pluginmanager.Sandbox
	st pluginmanager.Store
}

func (r pluginRuntime) Evaluate(ctx context.Context, dir string) (*plugindef.Manifest, *plugindef.Definition, error) {
	return r.sb.Read(ctx, dir)
}

func (r pluginRuntime) Migrate(ctx context.Context, dir string, m *plugindef.Manifest, feature, from string, config map[string]any) (map[string]any, error) {
	return r.sb.Migrate(ctx, dir, m, feature, from, config)
}

func (r pluginRuntime) Install(ctx context.Context, in facet.PluginInstall) error {
	_, err := r.m.Install(ctx, pluginmanager.Install{Dir: in.Dir, Source: in.Source, Commit: in.Commit, Manifest: in.Manifest, Definition: in.Definition})
	return err
}

func (r pluginRuntime) Uninstall(ctx context.Context, id string) error {
	return r.m.Uninstall(ctx, id)
}

func (r pluginRuntime) SetEnabled(ctx context.Context, id string, on bool) error {
	_, err := r.m.SetEnabled(ctx, id, on)
	return err
}

func (r pluginRuntime) ServerRuntime() bool { return r.m.ServerRuntime() }

func (r pluginRuntime) State(ctx context.Context, id string) (facet.RuntimePlugin, bool, error) {
	rec, err := r.st.Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return facet.RuntimePlugin{}, false, nil
	}
	if err != nil {
		return facet.RuntimePlugin{}, false, err
	}
	active := slices.Contains(r.m.Active(), id)
	return facet.RuntimePlugin{Enabled: rec.Enabled, Active: active, Problem: rec.Problem, Facets: r.m.FacetsOf(id), Restarts: r.m.Restarts(id)}, true, nil
}
