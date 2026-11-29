package main

import (
	"context"
	"crypto/rand"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
)

// fakePlugins is rookery.plugins in memory, as interfaces/plugins.go
// defines it, until phase 4 serves the real one: sources, installed
// plugins and webhooks that change as the console asks, with each change
// that is a job in the real facet enqueued as a platform job.
type fakePlugins struct {
	p api.Platform
	t *sval.Types

	mu      sync.Mutex
	sources []*fakeSource
	plugins []*fakePlugin
	secrets map[string]bool // plugin/name of webhooks with a secret
}

type fakeSource struct {
	id                  value.UUID
	kind, location, ref string
	commit, latest      string
	plugins             []string
}

type fakePlugin struct {
	id, label, version, state string
	source                    value.UUID
	provisioners              []string
	installed                 time.Time
}

func uuid() value.UUID {
	var u value.UUID
	_, _ = rand.Read(u[:])
	u[6] = u[6]&0x0f | 0x70
	u[8] = u[8]&0x3f | 0x80
	return u
}

func newFakePlugins(p api.Platform) *fakePlugins {
	builtin := &fakeSource{id: uuid(), kind: "builtin", location: "builtin", commit: "webdev", plugins: []string{"incus", "docker"}}
	git := &fakeSource{id: uuid(), kind: "git", location: "https://git.example.invalid/rookery-plugins.git", ref: "main",
		commit: "3f9c2d1a7b6e5f4c3d2e1f0a9b8c7d6e5f4a3b2c", latest: "8a7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d2e1f0a9b", plugins: []string{"caddy"}}
	now := time.Now()
	return &fakePlugins{p: p, t: sval.New(conform.Facet(interfaces.Plugins, "rookery.plugins")),
		sources: []*fakeSource{builtin, git},
		plugins: []*fakePlugin{{id: "incus", label: "Incus", version: "1.0.0", state: "active", source: builtin.id,
			provisioners: []string{"incus"}, installed: now}},
		secrets: map[string]bool{}}
}

func (f *fakePlugins) facet() (*node.Facet, error) {
	h := func(fn func(ctx context.Context, in any) (any, error)) session.Handler {
		return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
			in, err := call.Input()
			if err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			return fn(ctx, in)
		})
	}
	return conform.Bind(interfaces.Plugins, "rookery.plugins", map[string]session.Handler{
		"Sources.list":          h(f.listSources),
		"Sources.add":           h(f.addSource),
		"Sources.remove":        h(f.removeSource),
		"Sources.check":         h(func(ctx context.Context, _ any) (any, error) { return f.job(ctx, "plugins.check", "") }),
		"Sources.accept":        h(f.accept),
		"Plugins.list":          h(f.listPlugins),
		"Plugins.get":           h(f.get),
		"Plugins.install":       h(f.install),
		"Plugins.uninstall":     h(f.uninstall),
		"Plugins.setEnabled":    h(f.setEnabled),
		"Plugins.contributions": h(func(context.Context, any) (any, error) { return []any{}, nil }),
		"Webhooks.list":         h(f.webhooks),
		"Webhooks.setSecret":    h(f.setSecret),
	})
}

func (f *fakePlugins) job(ctx context.Context, kind, subject string) (any, error) {
	j, err := f.p.Jobs().Enqueue(ctx, api.NewJob{Kind: kind, Subject: subject})
	if err != nil {
		return nil, err
	}
	m := map[string]any{"id": value.UUID(j.ID), "kind": j.Kind}
	if subject != "" {
		m["subject"] = subject
	}
	return f.t.Struct("JobRef", m)
}

func (f *fakePlugins) source(s *fakeSource) value.Struct {
	ps := make([]any, len(s.plugins))
	for i, p := range s.plugins {
		ps[i] = p
	}
	m := map[string]any{"id": s.id, "kind": f.t.Enum("SourceKind." + s.kind), "location": s.location, "commit": s.commit, "plugins": ps}
	if s.ref != "" {
		m["ref"] = s.ref
	}
	if s.latest != "" && s.latest != s.commit {
		m["latest"] = s.latest
	}
	return f.t.MustStruct("PluginSource", m)
}

func (f *fakePlugins) listSources(context.Context, any) (any, error) {
	out := []any{}
	for _, s := range f.sources {
		out = append(out, f.source(s))
	}
	return out, nil
}

func (f *fakePlugins) findSource(v any) *fakeSource {
	id, _ := v.(value.UUID)
	for _, s := range f.sources {
		if s.id == id {
			return s
		}
	}
	return nil
}

func (f *fakePlugins) addSource(ctx context.Context, in any) (any, error) {
	m, err := f.t.Fields("AddSource", in)
	if err != nil {
		return nil, err
	}
	loc := sval.String(m, "location")
	if loc == "" {
		return nil, f.t.Invalid([]string{"location"}, "a source needs a location")
	}
	s := &fakeSource{id: uuid(), kind: f.t.EnumName(m["kind"]), location: loc, ref: sval.String(m, "ref"), commit: "0000000000000000000000000000000000000000"}
	f.sources = append(f.sources, s)
	j, err := f.job(ctx, "plugins.source", "")
	if err != nil {
		return nil, err
	}
	return f.t.Struct("SourceAdded", map[string]any{"source": s.id, "job": j})
}

func (f *fakePlugins) removeSource(_ context.Context, in any) (any, error) {
	s := f.findSource(in)
	if s == nil {
		return nil, nil
	}
	for _, p := range f.plugins {
		if p.source == s.id {
			return nil, f.t.Invalid(nil, "uninstall its plugins first")
		}
	}
	out := f.sources[:0]
	for _, x := range f.sources {
		if x != s {
			out = append(out, x)
		}
	}
	f.sources = out
	return nil, nil
}

func (f *fakePlugins) accept(ctx context.Context, in any) (any, error) {
	m, err := f.t.Fields("AcceptUpdate", in)
	if err != nil {
		return nil, err
	}
	s := f.findSource(m["source"])
	if s == nil {
		return nil, f.t.NotFound("source", "")
	}
	s.commit, s.latest = sval.String(m, "commit"), ""
	return f.job(ctx, "plugins.update", "")
}

func (f *fakePlugins) plugin(p *fakePlugin) value.Struct {
	provs := make([]any, len(p.provisioners))
	for i, x := range p.provisioners {
		provs[i] = x
	}
	return f.t.MustStruct("PluginInfo", map[string]any{"id": p.id, "label": p.label, "version": p.version, "source": p.source,
		"commit": "webdev", "state": f.t.Enum("PluginState." + p.state), "features": []any{}, "provisioners": provs,
		"facets": []any{}, "installedAt": p.installed, "updatedAt": p.installed})
}

func (f *fakePlugins) listPlugins(context.Context, any) (any, error) {
	out := []any{}
	for _, p := range f.plugins {
		out = append(out, f.plugin(p))
	}
	return out, nil
}

func (f *fakePlugins) find(id any) *fakePlugin {
	for _, p := range f.plugins {
		if p.id == id {
			return p
		}
	}
	return nil
}

func (f *fakePlugins) get(_ context.Context, in any) (any, error) {
	if p := f.find(in); p != nil {
		return f.plugin(p), nil
	}
	s, _ := in.(string)
	return nil, f.t.NotFound("plugin", s)
}

func (f *fakePlugins) install(ctx context.Context, in any) (any, error) {
	m, err := f.t.Fields("InstallPlugins", in)
	if err != nil {
		return nil, err
	}
	s := f.findSource(m["source"])
	if s == nil {
		return nil, f.t.NotFound("source", "")
	}
	for _, x := range sval.List(m, "plugins") {
		id, _ := x.(string)
		if f.find(id) == nil && id != "" {
			f.plugins = append(f.plugins, &fakePlugin{id: id, label: id, version: "1.0.0", state: "active", source: s.id, installed: time.Now()})
		}
	}
	return f.job(ctx, "plugins.install", "")
}

func (f *fakePlugins) uninstall(ctx context.Context, in any) (any, error) {
	out := f.plugins[:0]
	for _, p := range f.plugins {
		if p.id != in {
			out = append(out, p)
		}
	}
	f.plugins = out
	return f.job(ctx, "plugins.uninstall", "")
}

func (f *fakePlugins) setEnabled(_ context.Context, in any) (any, error) {
	m, err := f.t.Fields("SetEnabled", in)
	if err != nil {
		return nil, err
	}
	p := f.find(m["plugin"])
	if p == nil {
		return nil, f.t.NotFound("plugin", sval.String(m, "plugin"))
	}
	if on, _ := m["enabled"].(bool); on {
		p.state = "active"
	} else {
		p.state = "disabled"
	}
	return f.plugin(p), nil
}

func (f *fakePlugins) webhooks(context.Context, any) (any, error) {
	out := []any{}
	for _, p := range f.plugins {
		if p.id != "incus" {
			continue
		}
		set := f.secrets[p.id+"/events"]
		out = append(out, f.t.MustStruct("Webhook", map[string]any{"plugin": p.id, "name": "events", "path": "/hooks/" + p.id + "/events",
			"ready": set, "hasSecret": set, "deliveries": []any{}}))
	}
	return out, nil
}

func (f *fakePlugins) setSecret(_ context.Context, in any) (any, error) {
	m, err := f.t.Fields("WebhookSecret", in)
	if err != nil {
		return nil, err
	}
	f.secrets[sval.String(m, "plugin")+"/"+sval.String(m, "name")] = true
	return nil, nil
}
