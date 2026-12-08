package pluginmanager

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/web"

	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Options configure a Manager.
type Options struct {
	Store Store
	// AssetsDir is where client halves and their manifests go for the
	// hub (the hub's assets directory); "" serves none.
	AssetsDir string
	// Jobs fails a plugin's waiting jobs when it is uninstalled; nil
	// fails none. rk.Jobs has it.
	Jobs JobQueue
	Log  *slog.Logger
}

// JobQueue fails the jobs of a kind prefix. It is the part of rk.Jobs the
// manager needs, so a test needn't a whole job store.
type JobQueue interface {
	FailQueued(ctx context.Context, kindPrefix string, why rk.Failure) (int, error)
}

// FacetPrefix starts the name of every plugin facet.
const FacetPrefix = "rookery.p."

// Manager keeps the installed plugins.
type Manager struct {
	o   Options
	log *slog.Logger

	mu      sync.Mutex
	active  map[string]*plugindef.Manifest // by plugin id
	modules map[string]*Module             // client halves, by plugin id
	facets  map[string]*published          // the facets carrying them, by plugin id
	changed chan struct{}
}

type published struct {
	hash  []byte
	facet *node.Facet
}

// New makes a manager; Run starts it.
func New(o Options) *Manager {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Manager{
		o:       o,
		log:     o.Log,
		active:  map[string]*plugindef.Manifest{},
		modules: map[string]*Module{},
		facets:  map[string]*published{},
		changed: make(chan struct{}),
	}
}

// Changed is closed when the facets change.
func (m *Manager) Changed() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changed
}

func (m *Manager) signal() {
	m.mu.Lock()
	close(m.changed)
	m.changed = make(chan struct{})
	m.mu.Unlock()
}

// Install is a plugin to install, as reviewed: its folder, where it came
// from, and its manifest and definition.
type Install struct {
	Dir, Source, Commit string
	Manifest            *plugindef.Manifest
	Definition          *plugindef.Definition
}

// InstallDir evaluates the plugin in dir and installs it.
func (m *Manager) InstallDir(ctx context.Context, dir, source, commit string) (Record, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return Record{}, err
	}
	ev, err := plugindef.ReadDir(ctx, dir)
	if err != nil {
		return Record{}, err
	}
	return m.Install(ctx, Install{Dir: dir, Source: source, Commit: commit, Manifest: ev.Manifest, Definition: ev.Definition})
}

// Install installs a plugin or updates it: its client half, and its
// record with the definition it was accepted with.
func (m *Manager) Install(ctx context.Context, in Install) (Record, error) {
	man, dir := in.Manifest, in.Dir
	if err := man.CheckRookery(); err != nil {
		return Record{}, err
	}
	var mod *Module
	if man.Entry.Client != "" {
		var err error
		mod, err = m.buildClient(man, dir)
		if err != nil {
			return Record{}, fmt.Errorf("plugin %s: the client half: %w", man.ID, err)
		}
	}
	old, oldErr := m.o.Store.Get(ctx, man.ID)
	rec := Record{ID: man.ID, Dir: dir, Source: in.Source, Commit: in.Commit, Version: man.Version, Manifest: man.Raw,
		Definition: in.Definition.Encoded, Enabled: true}
	if oldErr == nil {
		rec.Enabled = old.Enabled
	}
	if err := m.o.Store.Put(ctx, rec); err != nil {
		return Record{}, err
	}
	m.mu.Lock()
	if mod != nil {
		m.modules[man.ID] = mod
	} else {
		delete(m.modules, man.ID)
	}
	m.mu.Unlock()
	m.start(ctx, rec, man)
	return m.o.Store.Get(ctx, man.ID)
}

// Uninstall removes a plugin.
func (m *Manager) Uninstall(ctx context.Context, id string) error {
	if _, err := m.o.Store.Get(ctx, id); err != nil {
		return err
	}
	// Its waiting jobs have no runtime to run them any more, so they fail
	// with it (rookery.plugins.lifecycle.uninstall).
	if m.o.Jobs != nil {
		n, err := m.o.Jobs.FailQueued(ctx, id+".", rk.Failure{Code: uint64(status.FailedPrecondition),
			Message: "plugin " + id + " was uninstalled", Reason: "plugin.uninstalled"})
		if err != nil {
			return fmt.Errorf("plugin %s: its waiting jobs: %w", id, err)
		}
		if n > 0 {
			m.log.Info("failed the waiting jobs of an uninstalled plugin", "plugin", id, "jobs", n)
		}
	}
	if err := m.o.Store.Delete(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.active, id)
	delete(m.modules, id)
	m.mu.Unlock()
	m.refresh()
	return nil
}

// SetEnabled turns a plugin on or off.
func (m *Manager) SetEnabled(ctx context.Context, id string, on bool) (Record, error) {
	rec, err := m.o.Store.Get(ctx, id)
	if err != nil {
		return Record{}, err
	}
	rec.Enabled = on
	if on {
		rec.Problem = ""
	}
	if err := m.o.Store.Put(ctx, rec); err != nil {
		return Record{}, err
	}
	man, err := plugindef.ParseManifest(rec.Manifest)
	if err != nil {
		man = nil
	}
	m.start(ctx, rec, man)
	return m.o.Store.Get(ctx, id)
}

// start counts an enabled plugin as running and publishes its client half.
// A record of an earlier format that has a server half gets its Problem
// instead: Rookery runs no plugin code on the server.
func (m *Manager) start(ctx context.Context, rec Record, man *plugindef.Manifest) {
	m.mu.Lock()
	delete(m.active, rec.ID)
	m.mu.Unlock()
	switch {
	case man == nil || !rec.Enabled:
	case man.Entry.Server != "":
		if msg := plugindef.ServerHalfMessage(rec.ID); rec.Problem != msg {
			m.log.Warn("a plugin's server half no longer runs", "plugin", rec.ID)
			_ = m.o.Store.SetProblem(ctx, rec.ID, msg)
		}
	default:
		m.mu.Lock()
		m.active[rec.ID] = man
		m.mu.Unlock()
		if rec.Problem != "" {
			_ = m.o.Store.SetProblem(ctx, rec.ID, "")
		}
	}
	m.refresh()
}

// Active is the ids of the plugins running now.
func (m *Manager) Active() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.active))
	for id := range m.active {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// FacetsOf is the facets node rookery publishes for a running plugin.
func (m *Manager) FacetsOf(id string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.facets[id]; p != nil {
		return []string{p.facet.Def.Name}
	}
	return nil
}

// Run reads the installed plugins, publishes their client halves and
// counts them as running, until ctx ends. Run it on the leader.
func (m *Manager) Run(ctx context.Context) error {
	recs, err := m.o.Store.List(ctx)
	if err != nil {
		return err
	}
	for _, r := range recs {
		man, err := plugindef.ParseManifest(r.Manifest)
		if err != nil {
			m.log.Warn("an installed plugin's manifest no longer reads", "plugin", r.ID, "err", err)
			continue
		}
		if man.Entry.Client != "" {
			if mod, err := m.buildClient(man, r.Dir); err == nil {
				m.mu.Lock()
				m.modules[man.ID] = mod
				m.mu.Unlock()
			} else {
				m.log.Warn("cannot read a plugin's client half", "plugin", r.ID, "err", err)
			}
		}
		m.start(ctx, r, man)
	}
	<-ctx.Done()
	return nil
}

// Facets are the plugin facets node rookery publishes at the hub: for
// each running plugin with a client half, rookery.p.<plugin>, which
// names it in its asset manifest and has no methods.
func (m *Manager) Facets() []*node.Facet {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.facets))
	for id := range m.facets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*node.Facet, 0, len(ids))
	for _, id := range ids {
		out = append(out, m.facets[id].facet)
	}
	return out
}

// refresh rebuilds the published facets. A plugin whose client half did
// not change keeps its *node.Facet, so the hub sees no change.
func (m *Manager) refresh() {
	m.mu.Lock()
	next := map[string]*published{}
	changed := false
	for id, man := range m.active {
		mod := m.modules[id]
		if mod == nil {
			continue
		}
		if old := m.facets[id]; old != nil && bytes.Equal(old.hash, mod.ManifestHash) {
			next[id] = old
			continue
		}
		f, err := moduleFacet(id, man.Version, mod)
		if err != nil {
			m.log.Warn("cannot publish a plugin's client half", "plugin", id, "err", err)
			continue
		}
		next[id] = &published{hash: mod.ManifestHash, facet: f}
		changed = true
	}
	if len(next) != len(m.facets) {
		changed = true
	}
	m.facets = next
	m.mu.Unlock()
	if changed {
		m.signal()
	}
}

// moduleFacet is rookery.p.<plugin>, whose sparrow.assets annotation names
// the manifest holding the client half.
func moduleFacet(plugin, version string, mod *Module) (*node.Facet, error) {
	f, err := node.NewFacet(FacetPrefix+plugin, version).Build()
	if err != nil {
		return nil, err
	}
	f.Def.Annotations[web.AnnAssets] = cbor.AppendBytes(nil, mod.ManifestHash)
	return f, nil
}

// buildClient reads a plugin's client half, an ES module file, as it is,
// and writes it where the hub serves it.
func (m *Manager) buildClient(man *plugindef.Manifest, dir string) (*Module, error) {
	if m.o.AssetsDir == "" {
		return nil, nil
	}
	entry := filepath.Join(dir, man.Entry.Client)
	switch filepath.Ext(entry) {
	case ".js", ".mjs":
	default:
		return nil, errors.New(filepath.Base(entry) + " isn't a .js or .mjs file")
	}
	file, err := os.ReadFile(entry)
	if err != nil {
		return nil, err
	}
	mod, err := NewModule(man.ID, man.Version, file)
	if err != nil {
		return nil, err
	}
	if err := WriteModule(m.o.AssetsDir, mod); err != nil {
		return nil, fmt.Errorf("write the module: %w", err)
	}
	return mod, nil
}

// ModuleOf is a plugin's client half, or nil.
func (m *Manager) ModuleOf(id string) *Module {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.modules[id]
}
