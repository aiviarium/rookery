// Package pluginfake holds plugin records and a plugin runtime in memory,
// for tests and the development hub: no extension host, no Bun.
package pluginfake

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/rk"
)

// PluginRecords are plugin records in memory, as pluginmanager's
// MemoryStore keeps them.
type PluginRecords struct {
	mu   sync.Mutex
	recs map[string]facet.PluginRecord
}

// NewPluginRecords holds no records.
func NewPluginRecords() *PluginRecords {
	return &PluginRecords{recs: map[string]facet.PluginRecord{}}
}

func (p *PluginRecords) List(context.Context) ([]facet.PluginRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]facet.PluginRecord, 0, len(p.recs))
	for _, r := range p.recs {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (p *PluginRecords) Get(_ context.Context, id string) (facet.PluginRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.recs[id]
	if !ok {
		return r, rk.ErrNotFound
	}
	return r, nil
}

func (p *PluginRecords) Put(_ context.Context, r facet.PluginRecord) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now().UTC()
	if old, ok := p.recs[r.ID]; ok {
		r.InstalledAt = old.InstalledAt
	} else if r.InstalledAt.IsZero() {
		r.InstalledAt = now
	}
	r.UpdatedAt = now
	p.recs[r.ID] = r
	return nil
}

func (p *PluginRecords) Delete(_ context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.recs[id]; !ok {
		return rk.ErrNotFound
	}
	delete(p.recs, id)
	return nil
}

// PluginRuntime is a plugin runtime that holds what it was given. It
// "evaluates" a plugin by its manifest and the definition Define gave
// for its id and version, and migrates by Migrates.
type PluginRuntime struct {
	mu         sync.Mutex
	recs       facet.PluginRecords
	plugins    map[string]*facet.RuntimePlugin
	commits    map[string]string
	defs       map[string]*plugindef.Definition
	generation uint64
	Migrates   func(feature, from string, config map[string]any) map[string]any
	noServer   bool
}

// SetServerRuntime says whether plugins' server halves can run, as the
// server-side runtime's flag does. A new runtime has it on; off, it refuses
// plugins with a server half.
func (r *PluginRuntime) SetServerRuntime(on bool) {
	r.mu.Lock()
	r.noServer = !on
	r.mu.Unlock()
}

// ServerRuntime reports whether plugins' server halves can run.
func (r *PluginRuntime) ServerRuntime() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.noServer
}

// NewPluginRuntime keeps its records in recs.
func NewPluginRuntime(recs facet.PluginRecords) *PluginRuntime {
	return &PluginRuntime{recs: recs, plugins: map[string]*facet.RuntimePlugin{}, commits: map[string]string{}, defs: map[string]*plugindef.Definition{}}
}

// Define is what the plugin id evaluates to at a version.
func (r *PluginRuntime) Define(id, version string, d *plugindef.Definition) {
	if _, err := d.Encode(); err != nil {
		panic(err)
	}
	r.mu.Lock()
	r.defs[id+"@"+version] = d
	r.generation++
	r.mu.Unlock()
}

// ReviewGeneration rises with each definition, so a cache of reviews can
// see that a plugin changed without its files changing.
func (r *PluginRuntime) ReviewGeneration() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}

func (r *PluginRuntime) Evaluate(_ context.Context, dir string) (*plugindef.Manifest, *plugindef.Definition, error) {
	m, err := plugindef.ReadManifest(dir)
	if err != nil {
		return nil, nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.defs[m.ID+"@"+m.Version]
	if d == nil {
		return nil, nil, fmt.Errorf("%w: plugin.ts of %s %s does not evaluate", rk.ErrInvalid, m.ID, m.Version)
	}
	return m, d, m.CheckDefinition(d)
}

func (r *PluginRuntime) Migrate(_ context.Context, _ string, _ *plugindef.Manifest, feature, from string, config map[string]any) (map[string]any, error) {
	if r.Migrates == nil {
		return config, nil
	}
	return r.Migrates(feature, from, config), nil
}

func (r *PluginRuntime) Install(ctx context.Context, in facet.PluginInstall) error {
	id := in.Manifest.ID
	if in.Manifest.Entry.Server != "" && !r.ServerRuntime() {
		return rk.Fail(9, facet.ServerRuntimeOffReason, facet.ServerRuntimeOffMessage(id))
	}
	rec := facet.PluginRecord{ID: id, Source: in.Source, Commit: in.Commit, Version: in.Manifest.Version, Manifest: in.Manifest.Raw,
		Definition: in.Definition.Encoded, Dir: in.Dir, Enabled: true}
	if old, err := r.recs.Get(ctx, id); err == nil {
		rec.Enabled = old.Enabled
	}
	if err := r.recs.Put(ctx, rec); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.plugins[id] == nil {
		r.plugins[id] = &facet.RuntimePlugin{Enabled: true}
	}
	r.plugins[id].Active = r.plugins[id].Enabled
	if in.Manifest.Entry.Server != "" {
		r.plugins[id].Facets = []string{"rookery.p." + id + ".notes"}
	}
	r.commits[id] = in.Commit
	return nil
}

func (r *PluginRuntime) Uninstall(ctx context.Context, id string) error {
	r.mu.Lock()
	delete(r.plugins, id)
	r.mu.Unlock()
	return r.recs.Delete(ctx, id)
}

func (r *PluginRuntime) SetEnabled(ctx context.Context, id string, on bool) error {
	rec, err := r.recs.Get(ctx, id)
	if err != nil {
		return err
	}
	rec.Enabled = on
	if err := r.recs.Put(ctx, rec); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.plugins[id].Enabled, r.plugins[id].Active = on, on
	return nil
}

func (r *PluginRuntime) State(_ context.Context, id string) (facet.RuntimePlugin, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.plugins[id]
	if !ok {
		return facet.RuntimePlugin{}, false, nil
	}
	return *p, true, nil
}

// Commit is the commit a plugin was last installed at.
func (r *PluginRuntime) Commit(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.commits[id]
}
