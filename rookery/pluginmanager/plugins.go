package pluginmanager

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"sync"

	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Options configure a Manager.
type Options struct {
	Store Store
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

// Manager keeps the installed plugins.
type Manager struct {
	o   Options
	log *slog.Logger

	mu     sync.Mutex
	active map[string]*plugindef.Manifest // by plugin id
}

// New makes a manager; Run starts it.
func New(o Options) *Manager {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Manager{o: o, log: o.Log, active: map[string]*plugindef.Manifest{}}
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

// Install installs a plugin or updates it: its record, with the
// definition it was accepted with.
func (m *Manager) Install(ctx context.Context, in Install) (Record, error) {
	man, dir := in.Manifest, in.Dir
	if err := man.CheckRookery(); err != nil {
		return Record{}, err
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
	m.mu.Unlock()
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

// start counts an enabled plugin as running.
func (m *Manager) start(ctx context.Context, rec Record, man *plugindef.Manifest) {
	m.mu.Lock()
	delete(m.active, rec.ID)
	if man != nil && rec.Enabled {
		m.active[rec.ID] = man
	}
	m.mu.Unlock()
	if man != nil && rec.Enabled && rec.Problem != "" {
		_ = m.o.Store.SetProblem(ctx, rec.ID, "")
	}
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

// Run counts the installed plugins as running, until ctx ends. Run it on
// the leader.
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
		m.start(ctx, r, man)
	}
	<-ctx.Done()
	return nil
}
