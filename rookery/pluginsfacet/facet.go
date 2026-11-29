package pluginsfacet

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Name is the facet's name.
const Name = "rookery.plugins"

// Job kinds.
const (
	// ReadKind reads sources: a new one at the newest commit on its ref,
	// the others for a newer commit, which it only records.
	ReadKind = "plugins.read"
	// AcceptKind moves a source to a newer commit and updates the
	// plugins installed from it.
	AcceptKind = "plugins.accept"
	// InstallKind installs plugins from a source at its commit.
	InstallKind = "plugins.install"
	// UninstallKind removes a plugin.
	UninstallKind = "plugins.uninstall"
)

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build, Jobs: Jobs}

// started stands for when the built-in plugins were installed.
var started = time.Now().UTC()

type pluginsFacet struct {
	d facet.Deps
	s Store
	t *sval.Types
}

func newFacet(d facet.Deps) *pluginsFacet {
	return &pluginsFacet{d: d, s: Store{P: d.Platform}, t: sval.New(conform.Facet(interfaces.Plugins, Name))}
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := newFacet(d)
	return conform.Bind(interfaces.Plugins, Name, map[string]session.Handler{
		"Sources.list":          session.HandlerFunc(f.listSources),
		"Sources.add":           session.HandlerFunc(f.addSource),
		"Sources.remove":        session.HandlerFunc(f.removeSource),
		"Sources.check":         session.HandlerFunc(f.check),
		"Sources.accept":        session.HandlerFunc(f.accept),
		"Plugins.list":          session.HandlerFunc(f.listPlugins),
		"Plugins.get":           session.HandlerFunc(f.getPlugin),
		"Plugins.install":       session.HandlerFunc(f.install),
		"Plugins.uninstall":     session.HandlerFunc(f.uninstall),
		"Plugins.setEnabled":    session.HandlerFunc(f.setEnabled),
		"Plugins.contributions": session.HandlerFunc(f.contributions),
		"Webhooks.list":         session.HandlerFunc(f.listWebhooks),
		"Webhooks.setSecret":    session.HandlerFunc(f.setSecret),
	})
}

// Jobs are the facet's job kinds. Each runs once: reading a source or
// installing a plugin that a stopped server left half done is retried
// by a person, who sees why.
func Jobs(d facet.Deps) []facet.Job {
	f := newFacet(d)
	once := api.HandlerOptions{Once: true}
	return []facet.Job{
		{Kind: ReadKind, Handler: api.JobHandlerFunc(f.readJob), Options: once},
		{Kind: AcceptKind, Handler: api.JobHandlerFunc(f.acceptJob), Options: once},
		{Kind: InstallKind, Handler: api.JobHandlerFunc(f.installJob), Options: once},
		{Kind: UninstallKind, Handler: api.JobHandlerFunc(f.uninstallJob), Options: once},
	}
}

func newID() [16]byte {
	var u [16]byte
	_, _ = rand.Read(u[:])
	ms := uint64(time.Now().UnixMilli())
	for i := 0; i < 6; i++ {
		u[i] = byte(ms >> (40 - 8*i))
	}
	u[6] = u[6]&0x0f | 0x70
	u[8] = u[8]&0x3f | 0x80
	return u
}

func (f *pluginsFacet) precondition(code status.Code, reason, msg, fix string) error {
	fields := map[string]any{"reason": reason, "message": msg}
	if fix != "" {
		fields["fix"] = fix
	}
	return f.t.Error(code, msg, "precondition", "Precondition", fields)
}

func (f *pluginsFacet) exists(what, existing string) error {
	return f.t.Error(status.AlreadyExists, what+" "+existing+" is there already", "conflict", "Conflict", map[string]any{"existing": existing})
}

func (f *pluginsFacet) enqueue(ctx context.Context, call *session.ServerCall, kind, subject string, params api.Values) (value.Struct, error) {
	j, err := f.d.Platform.Jobs().Enqueue(ctx, api.NewJob{Kind: kind, Subject: subject, Params: params, MaxAttempts: 1,
		CreatedBy: f.d.Caller(ctx, call).Principal})
	if err != nil {
		return value.Struct{}, err
	}
	fields := map[string]any{"id": value.UUID(j.ID), "kind": j.Kind}
	if j.Subject != "" {
		fields["subject"] = j.Subject
	}
	return f.t.MustStruct("JobRef", fields), nil
}

func sourceURI(id [16]byte) string { return "rookery.plugins.source://" + hexID(id) }

// ---- sources

func (f *pluginsFacet) sourceOut(src Source) value.Struct {
	plugins := make([]any, 0, len(src.Plugins))
	for _, p := range src.Plugins {
		plugins = append(plugins, p)
	}
	fields := map[string]any{"id": value.UUID(src.ID), "kind": f.t.Enum("SourceKind." + src.Kind), "location": src.Location,
		"commit": src.Commit, "plugins": plugins}
	if src.Ref != "" {
		fields["ref"] = src.Ref
	}
	if src.Latest != "" && src.Latest != src.Commit {
		fields["latest"] = src.Latest
	}
	if src.CheckedAt != nil {
		fields["checkedAt"] = *src.CheckedAt
	}
	if src.Problem != "" {
		fields["problem"] = f.failure(14, src.Problem)
	}
	return f.t.MustStruct("PluginSource", fields)
}

func (f *pluginsFacet) failure(code uint64, msg string) value.Struct {
	return f.t.MustStruct("Failure", map[string]any{"status": code, "message": msg})
}

func (f *pluginsFacet) listSources(ctx context.Context, _ *session.ServerCall) (any, error) {
	srcs, err := f.s.Sources(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(srcs))
	for _, src := range srcs {
		out = append(out, f.sourceOut(src))
	}
	return out, nil
}

func (f *pluginsFacet) sourceID(v any) ([16]byte, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return [16]byte{}, f.t.Invalid([]string{"source"}, "a source's id is a UUID")
	}
	return id, nil
}

// source finds a source, or a not_found error.
func (f *pluginsFacet) source(ctx context.Context, v any) (Source, error) {
	id, err := f.sourceID(v)
	if err != nil {
		return Source{}, err
	}
	src, err := f.s.Source(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return src, f.t.NotFound("plugin source", hexID(id))
	}
	return src, err
}

func (f *pluginsFacet) addSource(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	a, err := f.t.Fields("AddSource", in)
	if err != nil {
		return nil, err
	}
	kind := f.t.EnumName(a["kind"])
	loc := strings.TrimSpace(sval.String(a, "location"))
	ref := strings.TrimSpace(sval.String(a, "ref"))
	switch {
	case kind != KindFolder && kind != KindGit:
		return nil, f.t.Invalid([]string{"kind"}, "a source added is a folder or a git repository; the built-in one is always there")
	case loc == "":
		return nil, f.t.Invalid([]string{"location"}, "name the folder or the repository's URL")
	case strings.HasPrefix(loc, "-") || strings.HasPrefix(ref, "-") || strings.ContainsAny(loc+ref, "\x00\n"):
		return nil, f.t.Invalid([]string{"location"}, "a location or ref does not start with - or hold a line break")
	case kind == KindFolder && !filepath.IsAbs(loc):
		return nil, f.t.Invalid([]string{"location"}, "a folder is an absolute path on the server's machine")
	case kind == KindFolder && ref != "":
		return nil, f.t.Invalid([]string{"ref"}, "a folder has no ref")
	}
	if kind == KindFolder {
		loc = filepath.Clean(loc)
	}
	srcs, err := f.s.Sources(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range srcs {
		if s.Kind == kind && s.Location == loc && s.Ref == ref {
			return nil, f.exists("the source", hexID(s.ID))
		}
	}
	src := Source{ID: newID(), Kind: kind, Location: loc, Ref: ref, Plugins: []string{}, CreatedAt: time.Now().UTC()}
	if err := f.s.PutSource(ctx, src); err != nil {
		return nil, err
	}
	job, err := f.enqueue(ctx, call, ReadKind, sourceURI(src.ID), api.Values{"source": hexID(src.ID)})
	if err != nil {
		return nil, err
	}
	return f.t.MustStruct("SourceAdded", map[string]any{"source": value.UUID(src.ID), "job": job}), nil
}

func (f *pluginsFacet) removeSource(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, err := f.sourceID(in)
	if err != nil {
		return nil, err
	}
	if id == BuiltinSource {
		return nil, f.precondition(status.FailedPrecondition, "plugins.builtin_source", "the built-in source cannot be removed", "")
	}
	ins, err := f.s.Installed(ctx)
	if err != nil {
		return nil, err
	}
	var from []string
	for _, i := range ins {
		if i.Source == id {
			from = append(from, i.ID)
		}
	}
	if len(from) > 0 {
		msg := "plugins are installed from the source: " + strings.Join(from, ", ")
		return nil, f.precondition(status.FailedPrecondition, "plugins.source_in_use", msg, "uninstall them first")
	}
	return nil, f.s.RemoveSource(ctx, id)
}

func (f *pluginsFacet) check(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	c, err := f.t.Fields("CheckUpdates", in)
	if err != nil {
		return nil, err
	}
	params, subject := api.Values{}, ""
	if v, ok := c["source"]; ok && v != nil {
		src, err := f.source(ctx, v)
		if err != nil {
			return nil, err
		}
		params["source"], subject = hexID(src.ID), sourceURI(src.ID)
	}
	return f.enqueue(ctx, call, ReadKind, subject, params)
}

func (f *pluginsFacet) accept(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	a, err := f.t.Fields("AcceptUpdate", in)
	if err != nil {
		return nil, err
	}
	src, err := f.source(ctx, a["source"])
	if err != nil {
		return nil, err
	}
	commit := sval.String(a, "commit")
	if src.Kind == KindBuiltin {
		return nil, f.precondition(status.FailedPrecondition, "plugins.builtin_source", "the built-in source moves with Rookery's releases", "")
	}
	if commit == "" || commit != src.Latest || commit == src.Commit {
		msg := "the source has no newer commit " + commit
		return nil, f.precondition(status.FailedPrecondition, "plugins.not_checked", msg, "rookery plugin source check, then accept the commit it finds")
	}
	return f.enqueue(ctx, call, AcceptKind, sourceURI(src.ID), api.Values{"source": hexID(src.ID), "commit": commit})
}

// ---- plugins

// entry is a plugin as Plugins.list shows it.
type entry struct {
	in      Installed
	plugin  *provision.Plugin
	builtin bool
}

// entries are the installed plugins, with the built-in ones that are
// not installed over, by id.
func (f *pluginsFacet) entries(ctx context.Context) ([]entry, error) {
	b, err := provision.Builtin()
	if err != nil {
		return nil, err
	}
	bsrc, err := Builtin()
	if err != nil {
		return nil, err
	}
	byID := map[string]entry{}
	for id, p := range b {
		byID[id] = entry{plugin: p, builtin: true, in: Installed{ID: id, Source: BuiltinSource, Commit: bsrc.Commit, Version: p.Version,
			Name: p.Name, Description: p.Description, Halves: p.Halves, Enabled: true, InstalledAt: started, UpdatedAt: started}}
	}
	ins, err := f.s.Installed(ctx)
	if err != nil {
		return nil, err
	}
	for _, in := range ins {
		e := entry{in: in}
		if sn, err := f.s.Snapshot(ctx, in.Source, in.Commit); err == nil {
			if ps, err := (Snapshot{in.ID: sn[in.ID]}).Plugins(); err == nil {
				e.plugin = ps[in.ID]
			}
		}
		byID[in.ID] = e
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]entry, 0, len(ids))
	for _, id := range ids {
		out = append(out, byID[id])
	}
	return out, nil
}

// state is whether a plugin runs, and why not.
func (f *pluginsFacet) state(ctx context.Context, e entry) (st string, problem string, facets []string) {
	if !e.in.Enabled {
		return "disabled", "", nil
	}
	if !e.in.Halves {
		if e.plugin == nil {
			return "failed", "its snapshot could not be read", nil
		}
		return "active", "", nil
	}
	if f.d.Runtime == nil {
		return "failed", "the plugin runtime is off on this server: install Bun (rookery server install does)", nil
	}
	rs, ok, err := f.d.Runtime.State(ctx, e.in.ID)
	switch {
	case err != nil:
		return "failed", err.Error(), nil
	case !ok && e.builtin:
		return "disabled", "", nil
	case !ok:
		return "installing", "", nil
	case !rs.Enabled:
		return "disabled", "", rs.Facets
	case rs.Problem != "":
		return "failed", rs.Problem, rs.Facets
	case rs.Active:
		return "active", "", rs.Facets
	}
	return "installing", "", rs.Facets
}

func (f *pluginsFacet) pluginOut(ctx context.Context, e entry) value.Struct {
	st, problem, facets := f.state(ctx, e)
	features, provisioners := []any{}, []any{}
	if e.plugin != nil {
		for _, x := range e.plugin.Features {
			features = append(features, x.ID)
		}
		for _, x := range e.plugin.Provisioners {
			provisioners = append(provisioners, x.Type)
		}
	}
	fs := []any{}
	for _, x := range facets {
		fs = append(fs, x)
	}
	label := e.in.Name
	if label == "" {
		label = e.in.ID
	}
	fields := map[string]any{"id": e.in.ID, "label": label, "version": e.in.Version, "source": value.UUID(e.in.Source),
		"commit": e.in.Commit, "state": f.t.Enum("PluginState." + st), "features": features, "provisioners": provisioners,
		"facets": fs, "installedAt": e.in.InstalledAt, "updatedAt": e.in.UpdatedAt}
	if e.in.Description != "" {
		fields["description"] = e.in.Description
	}
	if problem != "" {
		fields["problem"] = f.failure(9, problem)
	}
	return f.t.MustStruct("PluginInfo", fields)
}

func (f *pluginsFacet) listPlugins(ctx context.Context, _ *session.ServerCall) (any, error) {
	es, err := f.entries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(es))
	for _, e := range es {
		out = append(out, f.pluginOut(ctx, e))
	}
	return out, nil
}

func (f *pluginsFacet) entry(ctx context.Context, id string) (entry, error) {
	es, err := f.entries(ctx)
	if err != nil {
		return entry{}, err
	}
	for _, e := range es {
		if e.in.ID == id {
			return e, nil
		}
	}
	return entry{}, f.t.NotFound("plugin", id)
}

func (f *pluginsFacet) getPlugin(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, _ := in.(string)
	e, err := f.entry(ctx, id)
	if err != nil {
		return nil, err
	}
	return f.pluginOut(ctx, e), nil
}

func (f *pluginsFacet) install(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := f.t.Fields("InstallPlugins", in)
	if err != nil {
		return nil, err
	}
	src, err := f.source(ctx, r["source"])
	if err != nil {
		return nil, err
	}
	if src.Commit == "" {
		return nil, f.precondition(status.FailedPrecondition, "plugins.source_unread", "the source has not been read yet", "follow the job that reads it")
	}
	has := map[string]bool{}
	for _, p := range src.Plugins {
		has[p] = true
	}
	installed, err := f.s.Installed(ctx)
	if err != nil {
		return nil, err
	}
	there := map[string]bool{}
	for _, i := range installed {
		there[i.ID] = true
	}
	ids := []any{}
	for _, v := range sval.List(r, "plugins") {
		id, _ := v.(string)
		switch {
		case !has[id]:
			return nil, f.t.NotFound("plugin in the source", id)
		case there[id]:
			return nil, f.exists("the plugin", id)
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, f.t.Invalid([]string{"plugins"}, "name the plugins to install")
	}
	return f.enqueue(ctx, call, InstallKind, sourceURI(src.ID), api.Values{"source": hexID(src.ID), "commit": src.Commit, "plugins": ids})
}

func (f *pluginsFacet) uninstall(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, _ := in.(string)
	ins, err := f.s.Installed(ctx)
	if err != nil {
		return nil, err
	}
	for _, i := range ins {
		if i.ID == id {
			return f.enqueue(ctx, call, UninstallKind, "", api.Values{"plugin": id})
		}
	}
	return nil, f.t.NotFound("installed plugin", id)
}

func (f *pluginsFacet) setEnabled(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := f.t.Fields("SetEnabled", in)
	if err != nil {
		return nil, err
	}
	on, _ := r["enabled"].(bool)
	e, err := f.entry(ctx, sval.String(r, "plugin"))
	if err != nil {
		return nil, err
	}
	if e.in.Halves && f.d.Runtime != nil {
		if _, ok, err := f.d.Runtime.State(ctx, e.in.ID); err != nil {
			return nil, err
		} else if ok {
			if err := f.d.Runtime.SetEnabled(ctx, e.in.ID, on); err != nil {
				return nil, err
			}
		}
	}
	if e.in.Enabled != on {
		// A built-in plugin turned off is recorded as installed, so it
		// stays off.
		e.in.Enabled, e.in.UpdatedAt = on, time.Now().UTC()
		if err := f.s.PutInstalled(ctx, e.in); err != nil {
			return nil, err
		}
	}
	return f.pluginOut(ctx, e), nil
}

func (f *pluginsFacet) contributions(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	q, err := f.t.Fields("ContributionQuery", in)
	if err != nil {
		return nil, err
	}
	point := sval.String(q, "point")
	es, err := f.entries(ctx)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, e := range es {
		if e.plugin == nil || len(e.plugin.Manifest) == 0 {
			continue
		}
		if st, _, _ := f.state(ctx, e); st != "active" {
			continue
		}
		var m struct {
			Contributes map[string]json.RawMessage `json:"contributes"`
		}
		if json.Unmarshal(e.plugin.Manifest, &m) != nil {
			continue
		}
		var items []map[string]any
		if json.Unmarshal(m.Contributes[point], &items) != nil {
			continue
		}
		for i, it := range items {
			id, _ := it["id"].(string)
			if id == "" {
				id = fmt.Sprint(i)
			}
			out = append(out, f.t.MustStruct("Contribution", map[string]any{"plugin": e.in.ID, "id": id,
				"value": sval.ValueOut(f.t, map[string]any(it))}))
		}
	}
	return out, nil
}

// ---- webhooks

func (f *pluginsFacet) listWebhooks(ctx context.Context, _ *session.ServerCall) (any, error) {
	out := []any{}
	if f.d.Webhooks == nil {
		return out, nil
	}
	ws, err := f.d.Webhooks.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range ws {
		ds := []any{}
		for _, d := range w.Deliveries {
			ds = append(ds, f.t.MustStruct("Delivery", map[string]any{"at": d.At, "status": uint64(d.Status)}))
		}
		out = append(out, f.t.MustStruct("Webhook", map[string]any{"plugin": w.Plugin, "name": w.Name, "path": w.Path,
			"ready": w.Ready, "hasSecret": w.HasSecret, "deliveries": ds}))
	}
	return out, nil
}

func (f *pluginsFacet) setSecret(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := f.t.Fields("WebhookSecret", in)
	if err != nil {
		return nil, err
	}
	plugin, name := sval.String(r, "plugin"), sval.String(r, "name")
	if f.d.Webhooks == nil {
		return nil, f.t.NotFound("webhook", plugin+"/"+name)
	}
	secret, _ := r["secret"].([]byte)
	err = f.d.Webhooks.SetSecret(ctx, plugin, name, secret)
	switch {
	case errors.Is(err, api.ErrNotFound):
		return nil, f.t.NotFound("webhook", plugin+"/"+name)
	case errors.Is(err, api.ErrInvalid):
		return nil, f.t.Invalid([]string{"secret"}, strings.TrimPrefix(err.Error(), api.ErrInvalid.Error()+": "))
	}
	return nil, err
}

// ---- jobs

func sourceParam(v api.Values) ([16]byte, error) {
	var id [16]byte
	s, _ := v["source"].(string)
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		return id, api.Fail(3, "plugins.params", "the job names no source")
	}
	copy(id[:], b)
	return id, nil
}

func logf(ctx context.Context, run api.JobRun, level, format string, args ...any) {
	_ = run.Log(ctx, api.LogLine{Level: level, Text: fmt.Sprintf(format, args...)})
}

// readJob reads one source, or every one but the built-in.
func (f *pluginsFacet) readJob(ctx context.Context, run api.JobRun) (api.Value, error) {
	job := run.Job()
	var srcs []Source
	if _, ok := job.Params["source"]; ok {
		id, err := sourceParam(job.Params)
		if err != nil {
			return nil, err
		}
		src, err := f.s.Source(ctx, id)
		if err != nil {
			return nil, err
		}
		srcs = []Source{src}
	} else {
		all, err := f.s.Sources(ctx)
		if err != nil {
			return nil, err
		}
		srcs = all
	}
	newer, failed := []any{}, 0
	for _, src := range srcs {
		if src.Kind == KindBuiltin {
			continue
		}
		now := time.Now().UTC()
		src.CheckedAt = &now
		err := f.read(ctx, &src)
		if err != nil {
			failed++
			src.Problem = err.Error()
			logf(ctx, run, api.LogError, "%s: %v", src.Location, err)
		} else {
			src.Problem = ""
			if src.Latest != "" && src.Latest != src.Commit {
				newer = append(newer, hexID(src.ID))
				logf(ctx, run, api.LogInfo, "%s: %s is newer than %s; accept it to move to it", src.Location, src.Latest, src.Commit)
			} else {
				logf(ctx, run, api.LogInfo, "%s: at %s, with %s", src.Location, src.Commit, strings.Join(src.Plugins, ", "))
			}
		}
		if err := f.s.PutSource(ctx, src); err != nil {
			return nil, err
		}
	}
	if failed > 0 && len(srcs) == 1 {
		return nil, api.Fail(14, "plugins.source_unreadable", srcs[0].Location+": "+srcs[0].Problem)
	}
	return api.Values{"newer": newer, "failed": int64(failed)}, nil
}

// read reads a source: a new one is pinned to the newest commit, a
// pinned one only learns of a newer one.
func (f *pluginsFacet) read(ctx context.Context, src *Source) error {
	if src.Commit == "" {
		commit, sn, err := fetch(ctx, *src, "")
		if err != nil {
			return err
		}
		return f.pin(ctx, src, commit, sn)
	}
	commit, _, err := latest(ctx, *src)
	if err != nil {
		return err
	}
	src.Latest = commit
	if commit == src.Commit {
		src.Latest = ""
	}
	return nil
}

func (f *pluginsFacet) pin(ctx context.Context, src *Source, commit string, sn Snapshot) error {
	if err := f.s.PutSnapshot(ctx, src.ID, commit, sn); err != nil {
		return err
	}
	ids := make([]string, 0, len(sn))
	for id := range sn {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	src.Commit, src.Latest, src.Plugins = commit, "", ids
	return nil
}

func (f *pluginsFacet) acceptJob(ctx context.Context, run api.JobRun) (api.Value, error) {
	job := run.Job()
	id, err := sourceParam(job.Params)
	if err != nil {
		return nil, err
	}
	commit, _ := job.Params["commit"].(string)
	src, err := f.s.Source(ctx, id)
	if err != nil {
		return nil, err
	}
	got, sn, err := fetch(ctx, src, commit)
	if errors.Is(err, api.ErrPrecondition) {
		return nil, api.Fail(9, "plugins.moved", err.Error())
	}
	if err != nil {
		return nil, api.Fail(14, "plugins.source_unreadable", err.Error())
	}
	if got != commit {
		return nil, api.Fail(9, "plugins.moved", fmt.Sprintf("the source gave %s for %s", got, commit))
	}
	old := src.Commit
	if err := f.pin(ctx, &src, commit, sn); err != nil {
		return nil, err
	}
	if err := f.s.PutSource(ctx, src); err != nil {
		return nil, err
	}
	logf(ctx, run, api.LogInfo, "%s: from %s to %s", src.Location, old, commit)
	ins, err := f.s.Installed(ctx)
	if err != nil {
		return nil, err
	}
	updated := []any{}
	for _, in := range ins {
		if in.Source != id {
			continue
		}
		if _, ok := sn[in.ID]; !ok {
			logf(ctx, run, api.LogWarn, "%s is not in the source at %s; it stays at %s", in.ID, commit, in.Commit)
			continue
		}
		if err := f.installOne(ctx, run, src, commit, sn, in.ID); err != nil {
			return nil, err
		}
		updated = append(updated, in.ID)
	}
	return api.Values{"commit": commit, "updated": updated}, nil
}

func (f *pluginsFacet) installJob(ctx context.Context, run api.JobRun) (api.Value, error) {
	job := run.Job()
	id, err := sourceParam(job.Params)
	if err != nil {
		return nil, err
	}
	commit, _ := job.Params["commit"].(string)
	src, err := f.s.Source(ctx, id)
	if err != nil {
		return nil, err
	}
	sn, err := f.s.Snapshot(ctx, id, commit)
	if err != nil {
		return nil, err
	}
	done := []any{}
	for _, v := range sliceParam(job.Params["plugins"]) {
		if err := f.installOne(ctx, run, src, commit, sn, v); err != nil {
			return nil, err
		}
		done = append(done, v)
	}
	return api.Values{"installed": done}, nil
}

func sliceParam(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// installOne installs or updates one plugin from a snapshot: its host
// and client halves into the runtime, from a folder under the state
// directory, and its record, which makes its features available.
func (f *pluginsFacet) installOne(ctx context.Context, run api.JobRun, src Source, commit string, sn Snapshot, id string) error {
	files, ok := sn[id]
	if !ok {
		return api.Fail(5, "plugins.not_in_source", id+" is not in the source at "+commit)
	}
	ps, err := Snapshot{id: files}.Plugins()
	if err != nil {
		return api.Fail(3, "plugins.invalid", err.Error())
	}
	p := ps[id]
	now := time.Now().UTC()
	in := Installed{ID: id, Source: src.ID, Commit: commit, Version: p.Version, Name: p.Name, Description: p.Description,
		Halves: p.Halves, Enabled: true, InstalledAt: now, UpdatedAt: now}
	if old, err := f.s.Installed(ctx); err == nil {
		for _, o := range old {
			if o.ID == id {
				in.Enabled, in.InstalledAt = o.Enabled, o.InstalledAt
			}
		}
	}
	if p.Halves {
		if f.d.Runtime == nil || f.d.StateDir == "" {
			return api.Fail(9, "plugins.no_runtime", id+" has a host or client half, and the plugin runtime is off on this server: install Bun (rookery server install does)")
		}
		dir := filepath.Join(f.d.StateDir, "plugins", id)
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		if err := extract(dir, files); err != nil {
			return err
		}
		if err := f.d.Runtime.Install(ctx, dir, hexID(src.ID), commit); err != nil {
			return api.Fail(9, "plugins.install_failed", id+": "+err.Error())
		}
		if !in.Enabled {
			if err := f.d.Runtime.SetEnabled(ctx, id, false); err != nil {
				return err
			}
		}
	}
	if err := f.s.PutInstalled(ctx, in); err != nil {
		return err
	}
	logf(ctx, run, api.LogInfo, "%s %s installed from %s at %s", id, p.Version, src.Location, commit)
	return nil
}

func (f *pluginsFacet) uninstallJob(ctx context.Context, run api.JobRun) (api.Value, error) {
	id, _ := run.Job().Params["plugin"].(string)
	ins, err := f.s.Installed(ctx)
	if err != nil {
		return nil, err
	}
	var in *Installed
	for i := range ins {
		if ins[i].ID == id {
			in = &ins[i]
		}
	}
	if in == nil {
		return nil, api.Fail(5, "plugins.not_installed", id+" is not installed")
	}
	if in.Halves && f.d.Runtime != nil {
		if _, ok, err := f.d.Runtime.State(ctx, id); err != nil {
			return nil, err
		} else if ok {
			if err := f.d.Runtime.Uninstall(ctx, id); err != nil {
				return nil, api.Fail(9, "plugins.uninstall_failed", id+": "+err.Error())
			}
		}
		if f.d.StateDir != "" {
			_ = os.RemoveAll(filepath.Join(f.d.StateDir, "plugins", id))
		}
	}
	if err := f.s.RemoveInstalled(ctx, id); err != nil {
		return nil, err
	}
	n, err := forgetGrants(ctx, f.d.Platform, id)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		logf(ctx, run, api.LogInfo, "removed %d grants on %s's facets", n, id)
	}
	logf(ctx, run, api.LogInfo, "%s uninstalled", id)
	return api.Values{"uninstalled": id}, nil
}

// forgetGrants removes what was granted on a plugin: the hub grants on
// its facets (rookery.p.<id> and rookery.p.<id>.*) and the grants on
// plugin://<id>. It answers how many hub grants went.
func forgetGrants(ctx context.Context, p api.Platform, id string) (int, error) {
	gs, err := p.Grants().List(ctx)
	if err != nil {
		return 0, err
	}
	// platform/plugins.FacetPrefix, which the domain does not import.
	facet := "rookery.p." + id
	n := 0
	for _, g := range gs {
		if g.Facet == facet || strings.HasPrefix(g.Facet, facet+".") {
			if err := p.Grants().Remove(ctx, g); err != nil && !errors.Is(err, api.ErrNotFound) {
				return n, err
			}
			n++
		}
	}
	if err := p.Access().Forget(ctx, "plugin://"+id); err != nil && !errors.Is(err, api.ErrNotFound) {
		return n, err
	}
	return n, nil
}
