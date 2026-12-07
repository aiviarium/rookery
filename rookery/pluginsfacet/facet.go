package pluginsfacet

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/webbuild"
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
	return &pluginsFacet{d: d, s: Store{P: d.State}, t: sval.New(conform.Facet(interfaces.Plugins, Name))}
}

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := newFacet(d)
	return conform.Bind(interfaces.Plugins, Name, map[string]session.Handler{
		"Sources.list":       session.HandlerFunc(f.listSources),
		"Sources.add":        session.HandlerFunc(f.addSource),
		"Sources.upload":     session.HandlerFunc(f.uploadSource),
		"Sources.remove":     session.HandlerFunc(f.removeSource),
		"Sources.check":      session.HandlerFunc(f.check),
		"Sources.accept":     session.HandlerFunc(f.accept),
		"Sources.trust":      session.HandlerFunc(f.trust),
		"Sources.set":        session.HandlerFunc(f.setSource),
		"Sources.plugins":    session.HandlerFunc(f.listSourcePlugins),
		"Plugins.list":       session.HandlerFunc(f.listPlugins),
		"Plugins.get":        session.HandlerFunc(f.getPlugin),
		"Plugins.install":    session.HandlerFunc(f.install),
		"Plugins.uninstall":  session.HandlerFunc(f.uninstall),
		"Plugins.setEnabled": session.HandlerFunc(f.setEnabled),
		"Plugins.review":     session.HandlerFunc(f.review),
	})
}

// Jobs are the facet's job kinds. Each runs once: reading a source or
// installing a plugin that a stopped server left half done is retried
// by a person, who sees why.
func Jobs(d facet.Deps) []facet.Job {
	f := newFacet(d)
	once := rk.HandlerOptions{Once: true}
	return []facet.Job{
		{Kind: ReadKind, Handler: rk.JobHandlerFunc(f.readJob), Options: once},
		{Kind: AcceptKind, Handler: rk.JobHandlerFunc(f.acceptJob), Options: once},
		{Kind: InstallKind, Handler: rk.JobHandlerFunc(f.installJob), Options: once},
		{Kind: UninstallKind, Handler: rk.JobHandlerFunc(f.uninstallJob), Options: once},
	}
}

// NewID returns a fresh UUIDv7 for a plugin source.
func NewID() [16]byte {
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

func (f *pluginsFacet) enqueue(ctx context.Context, call *session.ServerCall, kind, subject string, params rk.Values) (value.Struct, error) {
	j, err := f.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: kind, Subject: subject, Params: params, MaxAttempts: 1,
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
	if src.Name != "" {
		fields["name"] = src.Name
	}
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
	if len(src.Keys) > 0 {
		fields["keys"] = anyStrings(src.Keys)
	}
	if src.Releases {
		fields["releases"] = true
		if src.ReleaseURL != "" {
			fields["releaseUrl"] = src.ReleaseURL
		}
		if src.Version != "" {
			fields["version"] = src.Version
		}
		if src.LatestVersion != "" && src.Latest != "" && src.Latest != src.Commit {
			fields["latestVersion"] = src.LatestVersion
		}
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
	if errors.Is(err, rk.ErrNotFound) {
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
	releases, _ := a["releases"].(bool)
	releaseURL := strings.TrimRight(strings.TrimSpace(sval.String(a, "releaseUrl")), "/")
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
	case kind == KindFolder && releases:
		return nil, f.t.Invalid([]string{"releases"}, "a folder has no releases; a git source follows them")
	}
	if err := f.checkFollow(loc, ref, releases, releaseURL); err != nil {
		return nil, err
	}
	if kind == KindFolder {
		loc = filepath.Clean(loc)
	}
	srcs, err := f.s.Sources(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range srcs {
		if s.Kind == kind && s.Location == loc && s.Ref == ref && s.Releases == releases && s.ReleaseURL == releaseURL {
			return nil, f.exists("the source", hexID(s.ID))
		}
	}
	keys, err := f.keys(sval.List(a, "keys"))
	if err != nil {
		return nil, err
	}
	src := Source{ID: NewID(), Kind: kind, Location: loc, Ref: ref, Plugins: []string{}, Keys: keys, CreatedAt: time.Now().UTC(),
		Releases: releases, ReleaseURL: releaseURL}
	if err := f.s.PutSource(ctx, src); err != nil {
		return nil, err
	}
	job, err := f.enqueue(ctx, call, ReadKind, sourceURI(src.ID), rk.Values{"source": hexID(src.ID)})
	if err != nil {
		return nil, err
	}
	return f.t.MustStruct("SourceAdded", map[string]any{"source": value.UUID(src.ID), "job": job}), nil
}

// uploadSource takes a folder source's content from a client as a tar.gz
// archive: it makes a source, or replaces one an upload made, and reads it
// as a job, as add does for a folder.
func (f *pluginsFacet) uploadSource(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	a, err := f.t.Fields("SourceUpload", in)
	if err != nil {
		return nil, err
	}
	tok, ok := a["data"].(value.Token)
	if !ok {
		return nil, f.t.Invalid([]string{"data"}, "the archive is a byte stream")
	}
	root := SourcesRoot(f.d.Web)
	if root == "" {
		return nil, f.precondition(status.FailedPrecondition, "plugins.no_sources_dir", "this server keeps no uploaded plugin sources", "add a folder source on the server instead")
	}
	if n, ok := a["size"].(uint64); ok && int64(n) > MaxUploadArchive {
		return nil, callFail(status.ResourceExhausted, "the archive is larger than %d bytes", MaxUploadArchive)
	}
	want := strings.ToLower(sval.String(a, "sha256"))
	if want != "" && !webbuild.ValidDigest(want) {
		return nil, f.t.Invalid([]string{"sha256"}, "64 hex digits")
	}
	var src Source
	if v, ok := a["source"]; ok && v != nil {
		if src, err = f.source(ctx, v); err != nil {
			return nil, err
		}
		if !uploaded(root, src) {
			return nil, f.precondition(status.FailedPrecondition, "plugins.source_not_uploaded",
				"only a folder source an upload made takes its content from an upload", "upload a new source instead")
		}
	} else {
		name := strings.TrimSpace(sval.String(a, "name"))
		if !validSourceName(name) {
			return nil, f.t.Invalid([]string{"name"}, "a name of 1 to 128 characters, without a path separator or a line break")
		}
		srcs, err := f.s.Sources(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range srcs {
			if s.Name == name && uploaded(root, s) {
				return nil, f.exists("the source", hexID(s.ID))
			}
		}
		src = Source{ID: NewID(), Kind: KindFolder, Name: name, Plugins: []string{}, CreatedAt: time.Now().UTC()}
	}
	parent := filepath.Join(root, hexID(src.ID))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(parent, ".upload-")
	if err != nil {
		return nil, err
	}
	// A refused upload leaves no folder behind; a source it stored keeps
	// its content.
	stored := false
	defer func() {
		_ = os.RemoveAll(tmp)
		if !stored {
			_ = os.Remove(parent)
		}
	}()
	archive := filepath.Join(tmp, "source.tar.gz")
	sum, _, err := receiveArchive(streamReader{ctx, call.Reader(uint64(tok))}, archive)
	if errors.Is(err, errArchiveTooLarge) {
		return nil, callFail(status.ResourceExhausted, "the archive is larger than %d bytes", MaxUploadArchive)
	}
	if err != nil {
		return nil, err
	}
	if want != "" && sum != want {
		return nil, callFail(status.DataLoss, "the archive's SHA-256 is %s, not %s", sum, want)
	}
	// The folder is named by the archive, so the same archive is unpacked
	// once, and an accepted one is reused rather than written again.
	dest := filepath.Join(parent, sum)
	if _, err := os.Stat(dest); err != nil {
		content := filepath.Join(tmp, "content")
		if err := os.MkdirAll(content, 0o755); err != nil {
			return nil, err
		}
		if _, _, err := webbuild.UnpackAny(archive, content, UploadLimits()); err != nil {
			return nil, f.t.Invalid([]string{"data"}, err.Error())
		}
		if err := os.Rename(content, dest); err != nil {
			return nil, err
		}
	}
	src.Location = dest
	// A candidate the old content's check found is not this content's.
	src.Latest, src.LatestVersion = "", ""
	if err := f.s.PutSource(ctx, src); err != nil {
		return nil, err
	}
	stored = true
	job, err := f.enqueue(ctx, call, ReadKind, sourceURI(src.ID), rk.Values{"source": hexID(src.ID)})
	if err != nil {
		return nil, err
	}
	return f.t.MustStruct("SourceAdded", map[string]any{"source": value.UUID(src.ID), "job": job}), nil
}

// validSourceName checks the name of a source an upload makes.
func validSourceName(name string) bool {
	return name != "" && len(name) <= 128 && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00\n")
}

// streamReader reads a call's byte stream with its context.
type streamReader struct {
	ctx context.Context
	r   *session.ByteReader
}

func (r streamReader) Read(p []byte) (int, error) { return r.r.ReadContext(r.ctx, p) }

// callFail is a call error with a code and a message, for a code that
// carries no detail here.
func callFail(code status.Code, format string, a ...any) error {
	return &session.Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

// checkFollow checks what a git source follows: a ref or its releases.
func (f *pluginsFacet) checkFollow(loc, ref string, releases bool, releaseURL string) error {
	switch {
	case strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "\x00\n"):
		return f.t.Invalid([]string{"ref"}, "a ref does not start with - or hold a line break")
	case releaseURL != "" && !releases:
		return f.t.Invalid([]string{"releaseUrl"}, "a release address is for a source that follows releases")
	case releases && ref != "":
		return f.t.Invalid([]string{"ref"}, "a source follows either a ref or releases, not both")
	case releaseURL != "" && !strings.HasPrefix(releaseURL, "https://") && !strings.HasPrefix(releaseURL, "http://"):
		return f.t.Invalid([]string{"releaseUrl"}, "a release address is an http or https URL")
	case releases && releaseURL == "" && release.GitHubRepo(loc) == "":
		return f.t.Invalid([]string{"releases"}, "a source that follows releases needs a GitHub repository or a release address")
	}
	return nil
}

// setSource changes what a git source follows and reads it again. The
// installed plugins stay on their commit until someone accepts the one the
// read finds, so their features and config are kept throughout.
func (f *pluginsFacet) setSource(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	a, err := f.t.Fields("SetSource", in)
	if err != nil {
		return nil, err
	}
	src, err := f.source(ctx, a["source"])
	if err != nil {
		return nil, err
	}
	if src.Kind != KindGit {
		return nil, f.precondition(status.FailedPrecondition, "plugins.not_git", "only a git source follows a ref or releases", "")
	}
	ref := strings.TrimSpace(sval.String(a, "ref"))
	releases, _ := a["releases"].(bool)
	releaseURL := strings.TrimRight(strings.TrimSpace(sval.String(a, "releaseUrl")), "/")
	if err := f.checkFollow(src.Location, ref, releases, releaseURL); err != nil {
		return nil, err
	}
	if src.Ref != ref || src.Releases != releases || src.ReleaseURL != releaseURL {
		src.Ref, src.Releases, src.ReleaseURL = ref, releases, releaseURL
		// The candidate and the release were the old way's.
		src.Latest, src.LatestVersion, src.Version, src.Problem = "", "", "", ""
		if err := f.s.PutSource(ctx, src); err != nil {
			return nil, err
		}
	}
	return f.enqueue(ctx, call, ReadKind, sourceURI(src.ID), rk.Values{"source": hexID(src.ID)})
}

// keys reads public keys, Ed25519 or hybrid and the latter in either form,
// each key once.
func (f *pluginsFacet) keys(l []any) ([]string, error) {
	var out, ids []string
	for _, v := range l {
		s, _ := v.(string)
		t, err := plugindef.ParseKey(s)
		if err != nil {
			return nil, f.t.Invalid([]string{"keys"}, err.Error())
		}
		id, _ := plugindef.KeyID(t)
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *pluginsFacet) trust(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	a, err := f.t.Fields("TrustKeys", in)
	if err != nil {
		return nil, err
	}
	src, err := f.source(ctx, a["source"])
	if err != nil {
		return nil, err
	}
	if src.Kind == KindBuiltin {
		return nil, f.precondition(status.FailedPrecondition, "plugins.builtin_source", "the built-in plugins come with Rookery and are not signed", "")
	}
	if src.Kind == KindDev {
		return nil, f.precondition(status.FailedPrecondition, "plugins.dev_source", "a dev plugin is loaded from a local folder and is not signed", "")
	}
	if src.Keys, err = f.keys(sval.List(a, "keys")); err != nil {
		return nil, err
	}
	if err := f.s.PutSource(ctx, src); err != nil {
		return nil, err
	}
	clearSourceCache(src.ID)
	return f.sourceOut(src), nil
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
	recs, err := f.records(ctx)
	if err != nil {
		return nil, err
	}
	var from []string
	for _, r := range recs {
		if r.Source == hexID(id) {
			from = append(from, r.ID)
		}
	}
	if len(from) > 0 {
		msg := "plugins are installed from the source: " + strings.Join(from, ", ")
		return nil, f.precondition(status.FailedPrecondition, "plugins.source_in_use", msg, "uninstall them first")
	}
	src, err := f.s.Source(ctx, id)
	if err != nil && !errors.Is(err, rk.ErrNotFound) {
		return nil, err
	}
	if err := f.s.RemoveSource(ctx, id); err != nil {
		return nil, err
	}
	clearSourceCache(id)
	root := SourcesRoot(f.d.Web)
	if err == nil && uploaded(root, src) {
		if err := removeContent(root, id); err != nil {
			return nil, err
		}
	}
	return nil, nil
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
	params, subject := rk.Values{}, ""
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
	if src.Kind == KindDev {
		return nil, f.precondition(status.FailedPrecondition, "plugins.dev_source", "a dev plugin is loaded from a local folder; restart to read it again", "")
	}
	if commit == "" || commit != src.Latest || commit == src.Commit {
		msg := "the source has no newer commit " + commit
		return nil, f.precondition(status.FailedPrecondition, "plugins.not_checked", msg, "rookery plugin source check, then accept the commit it finds")
	}
	digests, _, err := f.accepted(sval.List(a, "plugins"))
	if err != nil {
		return nil, err
	}
	return f.enqueue(ctx, call, AcceptKind, sourceURI(src.ID), rk.Values{"source": hexID(src.ID), "commit": commit, "digests": digests})
}

// ---- plugins

// entry is a plugin as Plugins.list shows it: its record, or a built-in
// plugin's, and the plugin read from it.
type entry struct {
	rec     facet.PluginRecord
	plugin  *provision.Plugin
	builtin bool
}

func (f *pluginsFacet) records(ctx context.Context) ([]facet.PluginRecord, error) {
	if f.d.PluginRecords == nil {
		return nil, nil
	}
	return f.d.PluginRecords.List(ctx)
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
		byID[id] = entry{plugin: p, builtin: true, rec: facet.PluginRecord{ID: id, Source: hexID(BuiltinSource), Commit: bsrc.Commit,
			Version: p.Version, Manifest: p.Manifest.Raw, Definition: p.Definition.Encoded, Enabled: true, InstalledAt: started, UpdatedAt: started}}
	}
	recs, err := f.records(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		e := entry{rec: r, builtin: r.Source == hexID(BuiltinSource)}
		if e.builtin && byID[r.ID].plugin != nil {
			// A built-in plugin turned off: its record says only that.
			e.plugin = byID[r.ID].plugin
			e.rec.Manifest, e.rec.Definition, e.rec.Commit, e.rec.Version = e.plugin.Manifest.Raw, e.plugin.Definition.Encoded, bsrc.Commit, e.plugin.Version
		} else if p, err := recordPlugin(ctx, f.s, r); err == nil {
			e.plugin = p
		}
		byID[r.ID] = e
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

// serverRuntimeOff says a plugin has a server half and this server's
// server-side plugin runtime is off.
func (f *pluginsFacet) serverRuntimeOff(m *plugindef.Manifest) bool {
	return m.Entry.Server != "" && f.d.Runtime != nil && !f.d.Runtime.ServerRuntime()
}

// halves says a plugin needs the runtime: it has a server or client half.
func halves(p *provision.Plugin) bool {
	m := p.Manifest
	return m.Entry.Server != "" || m.Entry.Client != ""
}

// state is whether a plugin runs, and why not.
func (f *pluginsFacet) state(ctx context.Context, e entry) (st string, problem string, facets []string, restarts int) {
	switch {
	case !e.rec.Enabled:
		return "disabled", "", nil, 0
	case e.plugin == nil:
		return "failed", "its record or its snapshot could not be read", nil, 0
	case e.builtin || !halves(e.plugin):
		return "active", "", nil, 0
	case f.d.Runtime == nil:
		return "failed", "the plugin runtime is off on this server", nil, 0
	case e.plugin.Manifest.Entry.Server != "" && !f.d.Runtime.ServerRuntime():
		return "failed", facet.ServerRuntimeOffMessage(e.rec.ID), nil, 0
	}
	rs, ok, err := f.d.Runtime.State(ctx, e.rec.ID)
	switch {
	case err != nil:
		return "failed", err.Error(), nil, 0
	case !ok:
		return "installing", "", nil, 0
	case rs.Problem != "":
		return "failed", rs.Problem, rs.Facets, rs.Restarts
	case rs.Active:
		return "active", "", rs.Facets, rs.Restarts
	}
	return "installing", "", rs.Facets, rs.Restarts
}

// definitionOut is a stored definition as rookery.plugins's
// PluginDefinition.
func definitionOut(b []byte) (any, error) {
	d, err := plugindef.DecodeDefinition(b)
	if err != nil {
		return nil, err
	}
	return d.Value()
}

func (f *pluginsFacet) pluginOut(ctx context.Context, e entry) (value.Struct, error) {
	st, problem, facets, restarts := f.state(ctx, e)
	fs := []any{}
	for _, x := range facets {
		fs = append(fs, x)
	}
	src, _ := parseID(e.rec.Source)
	fields := map[string]any{"id": e.rec.ID, "label": e.rec.ID, "version": e.rec.Version, "source": value.UUID(src),
		"commit": e.rec.Commit, "state": f.t.Enum("PluginState." + st), "permissions": []any{}, "facets": fs,
		"installedAt": e.rec.InstalledAt, "updatedAt": e.rec.UpdatedAt}
	if e.plugin != nil {
		m := e.plugin.Manifest
		fields["label"] = m.Name
		if m.Description != "" {
			fields["description"] = m.Description
		}
		if m.Icon != "" {
			fields["icon"] = m.Icon
		}
		fields["permissions"] = anyStrings(m.Permissions)
	}
	def, err := definitionOut(e.rec.Definition)
	if err != nil {
		// A record that cannot be read shows an empty definition and why.
		empty, eerr := (&plugindef.Definition{}).Encode()
		if eerr != nil {
			return value.Struct{}, eerr
		}
		if def, eerr = definitionOut(empty); eerr != nil {
			return value.Struct{}, eerr
		}
		if problem == "" {
			problem = "its definition: " + err.Error()
			fields["state"] = f.t.Enum("PluginState.failed")
		}
	}
	fields["definition"] = def
	if restarts > 0 {
		fields["restarts"] = uint64(restarts)
	}
	if problem != "" {
		fields["problem"] = f.failure(9, problem)
	}
	if rel, err := f.s.Release(ctx, src, e.rec.Commit); err == nil && rel != nil {
		fields["release"] = rel.Version
	}
	return f.t.Struct("PluginInfo", fields)
}

func anyStrings(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func (f *pluginsFacet) listPlugins(ctx context.Context, _ *session.ServerCall) (any, error) {
	es, err := f.entries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(es))
	for _, e := range es {
		v, err := f.pluginOut(ctx, e)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (f *pluginsFacet) entry(ctx context.Context, id string) (entry, error) {
	es, err := f.entries(ctx)
	if err != nil {
		return entry{}, err
	}
	for _, e := range es {
		if e.rec.ID == id {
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
	return f.pluginOut(ctx, e)
}

// installed is the record of a plugin installed from a source, if any.
func (f *pluginsFacet) installed(ctx context.Context, id string) (*facet.PluginRecord, error) {
	recs, err := f.records(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		if r.ID == id && r.Source != hexID(BuiltinSource) {
			return &r, nil
		}
	}
	return nil, nil
}

// accepted reads the plugins and digests of InstallPlugins and
// AcceptUpdate as job parameters: digests in hex by plugin id.
func (f *pluginsFacet) accepted(l []any) (map[string]any, []any, error) {
	digests, ids := map[string]any{}, []any{}
	for _, v := range l {
		a, err := f.t.Fields("AcceptedPlugin", v)
		if err != nil {
			return nil, nil, err
		}
		id := sval.String(a, "plugin")
		d, _ := a["digest"].([]byte)
		if len(d) == 0 {
			return nil, nil, f.t.Invalid([]string{"plugins"}, "each plugin carries the digest of its review; review it first")
		}
		if _, dup := digests[id]; dup {
			return nil, nil, f.t.Invalid([]string{"plugins"}, id+" is named twice")
		}
		digests[id] = hex.EncodeToString(d)
		ids = append(ids, id)
	}
	return digests, ids, nil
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
	if src.Kind == KindBuiltin {
		return nil, f.t.Invalid([]string{"source"}, "the built-in plugins are there already")
	}
	if src.Kind == KindDev {
		return nil, f.t.Invalid([]string{"source"}, "dev plugins are installed already")
	}
	digests, ids, err := f.accepted(sval.List(r, "plugins"))
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, f.t.Invalid([]string{"plugins"}, "name the plugins to install")
	}
	for _, v := range ids {
		id := v.(string)
		if !slices.Contains(src.Plugins, id) {
			return nil, f.t.NotFound("plugin in the source", id)
		}
		if rec, err := f.installed(ctx, id); err != nil {
			return nil, err
		} else if rec != nil {
			return nil, f.exists("the plugin", id)
		}
	}
	return f.enqueue(ctx, call, InstallKind, sourceURI(src.ID), rk.Values{"source": hexID(src.ID), "commit": src.Commit, "plugins": ids, "digests": digests})
}

func (f *pluginsFacet) uninstall(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, _ := in.(string)
	rec, err := f.installed(ctx, id)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, f.t.NotFound("installed plugin", id)
	}
	uses, err := f.uses(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(uses) > 0 {
		return nil, f.precondition(status.FailedPrecondition, "plugins.in_use", id+" is in use: "+strings.Join(uses, ", "),
			"take its features out of those profiles first")
	}
	return f.enqueue(ctx, call, UninstallKind, "", rk.Values{"plugin": id})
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
	if e.rec.Enabled == on {
		return f.pluginOut(ctx, e)
	}
	if f.d.PluginRecords == nil {
		return nil, f.precondition(status.FailedPrecondition, "plugins.no_records", "this server keeps no plugin records", "")
	}
	now := time.Now().UTC()
	switch {
	case e.builtin && on:
		// A built-in plugin has a record only while it is off.
		if err := f.d.PluginRecords.Delete(ctx, e.rec.ID); err != nil && !errors.Is(err, rk.ErrNotFound) {
			return nil, err
		}
	case e.builtin:
		e.rec.Enabled, e.rec.InstalledAt, e.rec.UpdatedAt = false, now, now
		if err := f.d.PluginRecords.Put(ctx, e.rec); err != nil {
			return nil, err
		}
	case f.d.Runtime != nil:
		if err := f.d.Runtime.SetEnabled(ctx, e.rec.ID, on); err != nil {
			return nil, err
		}
	default:
		e.rec.Enabled, e.rec.UpdatedAt = on, now
		if err := f.d.PluginRecords.Put(ctx, e.rec); err != nil {
			return nil, err
		}
	}
	e, err = f.entry(ctx, e.rec.ID)
	if err != nil {
		return nil, err
	}
	return f.pluginOut(ctx, e)
}

// ---- jobs

func sourceParam(v rk.Values) ([16]byte, error) {
	var id [16]byte
	s, _ := v["source"].(string)
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		return id, rk.Fail(3, "plugins.params", "the job names no source")
	}
	copy(id[:], b)
	return id, nil
}

func logf(ctx context.Context, run rk.JobRun, level, format string, args ...any) {
	_ = run.Log(ctx, rk.LogLine{Level: level, Text: fmt.Sprintf(format, args...)})
}

// readJob reads one source, or every one but the built-in.
func (f *pluginsFacet) readJob(ctx context.Context, run rk.JobRun) (rk.Value, error) {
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
		if src.Kind == KindBuiltin || src.Kind == KindDev {
			continue
		}
		now := time.Now().UTC()
		src.CheckedAt = &now
		err := f.read(ctx, &src)
		if err != nil {
			failed++
			src.Problem = err.Error()
			logf(ctx, run, rk.LogError, "%s: %v", src.Location, err)
		} else {
			src.Problem = ""
			if src.Latest != "" && src.Latest != src.Commit {
				newer = append(newer, hexID(src.ID))
				logf(ctx, run, rk.LogInfo, "%s: %s is newer than %s; accept it to move to it", src.Location, src.Latest, src.Commit)
			} else {
				logf(ctx, run, rk.LogInfo, "%s: at %s, with %s", src.Location, src.Commit, strings.Join(src.Plugins, ", "))
			}
		}
		if err := f.s.PutSource(ctx, src); err != nil {
			return nil, err
		}
	}
	if failed > 0 && len(srcs) == 1 {
		return nil, rk.Fail(14, "plugins.source_unreadable", srcs[0].Location+": "+srcs[0].Problem)
	}
	return rk.Values{"newer": newer, "failed": int64(failed)}, nil
}

// read reads a source: a new one is pinned to the newest commit, a
// pinned one only learns of a newer one.
func (f *pluginsFacet) read(ctx context.Context, src *Source) error {
	// A read can bring a new commit; the list and reviews of the old one
	// go with it.
	clearSourceCache(src.ID)
	if src.Releases {
		return f.readRelease(ctx, src)
	}
	if src.Commit == "" {
		commit, sn, err := fetch(ctx, *src, "")
		if err != nil {
			return err
		}
		return f.pin(ctx, src, commit, sn)
	}
	commit, sn, err := latest(ctx, *src)
	if err != nil {
		return err
	}
	src.Latest = commit
	if commit == src.Commit {
		src.Latest = ""
		return nil
	}
	// The newer commit's snapshot is kept, so review reads it at once and
	// accept installs what was reviewed.
	if sn == nil {
		var got string
		if got, sn, err = fetch(ctx, *src, commit); err != nil {
			return err
		}
		if got != commit {
			return fmt.Errorf("the source gave %s for %s", got, commit)
		}
	}
	return f.s.PutSnapshot(ctx, src.ID, commit, sn)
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
	src.Commit, src.Latest, src.LatestVersion, src.Plugins = commit, "", "", ids
	return nil
}

func (f *pluginsFacet) acceptJob(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	id, err := sourceParam(job.Params)
	if err != nil {
		return nil, err
	}
	commit, _ := job.Params["commit"].(string)
	digests, _ := job.Params["digests"].(map[string]any)
	src, err := f.s.Source(ctx, id)
	if err != nil {
		return nil, err
	}
	sn, err := f.s.Snapshot(ctx, id, commit)
	if errors.Is(err, rk.ErrNotFound) {
		var got string
		got, sn, err = fetch(ctx, src, commit)
		if err == nil && got != commit {
			err = fmt.Errorf("%w: the source gave %s for %s", rk.ErrPrecondition, got, commit)
		}
		if errors.Is(err, rk.ErrPrecondition) {
			return nil, rk.Fail(9, "plugins.moved", err.Error())
		}
		if err == nil {
			err = f.s.PutSnapshot(ctx, id, commit, sn)
		}
	}
	if err != nil {
		return nil, rk.Fail(14, "plugins.source_unreadable", err.Error())
	}
	rel, err := f.acceptedRelease(ctx, src, commit, sn)
	if err != nil {
		return nil, err
	}
	recs, err := f.records(ctx)
	if err != nil {
		return nil, err
	}
	// Every plugin to update is evaluated and checked before any is.
	type step struct {
		ev      *evaluated
		changes []profileChange
	}
	var steps []step
	for _, r := range recs {
		if r.Source != hexID(id) {
			continue
		}
		if _, ok := sn[r.ID]; !ok {
			logf(ctx, run, rk.LogWarn, "%s is not in the source at %s; it stays at %s", r.ID, commit, r.Commit)
			continue
		}
		ev, err := f.evaluateAccepted(ctx, src, sn, r.ID, digests)
		if err != nil {
			return nil, err
		}
		changes, refused, err := f.upgrade(ctx, ev, r.Version)
		if err != nil {
			return nil, err
		}
		if refused != "" {
			return nil, rk.Fail(9, "plugins.incompatible", r.ID+" "+ev.plugin.Version+": "+refused)
		}
		steps = append(steps, step{ev, changes})
	}
	old := src.Commit
	if err := f.pin(ctx, &src, commit, sn); err != nil {
		return nil, err
	}
	if rel != nil {
		src.Version = rel.Version
	}
	if err := f.s.PutSource(ctx, src); err != nil {
		return nil, err
	}
	logf(ctx, run, rk.LogInfo, "%s: from %s to %s", src.Location, old, commit)
	updated := []any{}
	for _, st := range steps {
		if err := f.installEvaluated(ctx, run, src, commit, st.ev); err != nil {
			return nil, err
		}
		ps := profiles.Store{P: f.d.State}
		for _, c := range st.changes {
			if _, err := ps.Put(ctx, c.host, c.base, c.profile, "plugin:"+st.ev.plugin.ID); err != nil {
				logf(ctx, run, rk.LogWarn, "%s's profile: %v; set its values of %s again", c.host.Name, err, st.ev.plugin.ID)
				continue
			}
			logf(ctx, run, rk.LogInfo, "%s's profile: the values of %s carried to %s by its migrate", c.host.Name, st.ev.plugin.ID, st.ev.plugin.Version)
		}
		updated = append(updated, st.ev.plugin.ID)
	}
	// An uploaded source keeps its current content and the one before it.
	root := SourcesRoot(f.d.Web)
	if uploaded(root, src) {
		if err := keepContent(root, src); err != nil {
			logf(ctx, run, rk.LogWarn, "its older content: %v", err)
		}
	}
	return rk.Values{"commit": commit, "updated": updated}, nil
}

// evaluateAccepted evaluates a plugin into its folder under the state
// directory and checks it is what was reviewed, signed by a key the
// source trusts when it trusts any.
func (f *pluginsFacet) evaluateAccepted(ctx context.Context, src Source, sn Snapshot, id string, digests map[string]any) (*evaluated, error) {
	want, _ := digests[id].(string)
	if want == "" {
		return nil, rk.Fail(9, "plugins.not_reviewed", id+" was not reviewed at this commit; review it and accept again")
	}
	if f.d.StateDir == "" {
		return nil, rk.Fail(9, "plugins.no_runtime", "this server keeps no plugin folders")
	}
	if sn.TypeScript(id) {
		return nil, plugindef.TypeScriptError(id)
	}
	ev, err := f.evaluate(ctx, src, sn, id, filepath.Join(f.d.StateDir, "plugins", id))
	var fe *rk.FailureError
	switch {
	case errors.As(err, &fe):
		return nil, err
	case errors.Is(err, plugindef.ErrIncompatibleRookery):
		return nil, rk.Fail(9, "plugins.requires", err.Error())
	case errors.Is(err, rk.ErrPrecondition):
		return nil, rk.Fail(9, "plugins.no_runtime", err.Error())
	case err != nil:
		return nil, rk.Fail(3, "plugins.invalid", id+": "+err.Error())
	}
	if why := ev.plugin.Definition.PlatformPartsProblem(); why != "" {
		return nil, rk.Fail(3, "plugins.invalid", id+": "+why)
	}
	if hex.EncodeToString(ev.digest) != want {
		return nil, rk.Fail(3, "plugins.changed", id+" evaluates to something other than what was reviewed; review it again")
	}
	if ev.untrusted != "" {
		return nil, rk.Fail(7, "plugins.untrusted", id+": "+ev.untrusted)
	}
	if f.serverRuntimeOff(ev.plugin.Manifest) {
		return nil, rk.Fail(9, facet.ServerRuntimeOffReason, facet.ServerRuntimeOffMessage(id))
	}
	if why := f.requiresProblem(ctx, ev.plugin.Manifest); why != "" {
		return nil, rk.Fail(9, "plugins.requires", id+": "+why)
	}
	return ev, nil
}

func (f *pluginsFacet) installJob(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	id, err := sourceParam(job.Params)
	if err != nil {
		return nil, err
	}
	commit, _ := job.Params["commit"].(string)
	digests, _ := job.Params["digests"].(map[string]any)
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
		ev, err := f.evaluateAccepted(ctx, src, sn, v, digests)
		if err != nil {
			return nil, err
		}
		if err := f.installEvaluated(ctx, run, src, commit, ev); err != nil {
			return nil, err
		}
		done = append(done, v)
	}
	return rk.Values{"installed": done}, nil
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

// installEvaluated hands a plugin as reviewed to the runtime, which
// writes its one record and starts its halves.
func (f *pluginsFacet) installEvaluated(ctx context.Context, run rk.JobRun, src Source, commit string, ev *evaluated) error {
	p := ev.plugin
	err := f.d.Runtime.Install(ctx, facet.PluginInstall{Dir: ev.dir, Source: hexID(src.ID), Commit: commit, Manifest: p.Manifest, Definition: p.Definition})
	if err != nil {
		return rk.Fail(9, "plugins.install_failed", p.ID+": "+err.Error())
	}
	logf(ctx, run, rk.LogInfo, "%s %s installed from %s at %s", p.ID, p.Version, src.Location, commit)
	return nil
}

func (f *pluginsFacet) uninstallJob(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	id, _ := run.Job().Params["plugin"].(string)
	rec, err := f.installed(ctx, id)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, rk.Fail(5, "plugins.not_installed", id+" is not installed")
	}
	if uses, err := f.uses(ctx, id); err != nil {
		return nil, err
	} else if len(uses) > 0 {
		return nil, rk.Fail(9, "plugins.in_use", id+" is in use: "+strings.Join(uses, ", "))
	}
	switch {
	case f.d.Runtime != nil:
		if err := f.d.Runtime.Uninstall(ctx, id); err != nil && !errors.Is(err, rk.ErrNotFound) {
			return nil, rk.Fail(9, "plugins.uninstall_failed", id+": "+err.Error())
		}
	default:
		p, err := recordPlugin(ctx, f.s, *rec)
		if err == nil && halves(p) {
			return nil, rk.Fail(9, "plugins.no_runtime", id+" has parts only the plugin runtime removes, and it is off on this server")
		}
		if err := f.d.PluginRecords.Delete(ctx, id); err != nil {
			return nil, err
		}
	}
	if f.d.StateDir != "" {
		_ = os.RemoveAll(filepath.Join(f.d.StateDir, "plugins", id))
	}
	n, err := forgetGrants(ctx, f.d.State, id)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		logf(ctx, run, rk.LogInfo, "removed %d grants on %s's facets", n, id)
	}
	logf(ctx, run, rk.LogInfo, "%s uninstalled", id)
	return rk.Values{"uninstalled": id}, nil
}

// forgetGrants removes what was granted on a plugin: the hub grants on
// its facets (rookery.p.<id> and rookery.p.<id>.*) and the grants on
// plugin://<id>. It answers how many hub grants went.
func forgetGrants(ctx context.Context, p rk.State, id string) (int, error) {
	gs, err := p.Grants().List(ctx)
	if err != nil {
		return 0, err
	}
	// pluginmanager.FacetPrefix, which this package does not import.
	facet := "rookery.p." + id
	n := 0
	for _, g := range gs {
		if g.Facet == facet || strings.HasPrefix(g.Facet, facet+".") {
			if err := p.Grants().Remove(ctx, g); err != nil && !errors.Is(err, rk.ErrNotFound) {
				return n, err
			}
			n++
		}
	}
	if err := p.Access().Forget(ctx, "plugin://"+id); err != nil && !errors.Is(err, rk.ErrNotFound) {
		return n, err
	}
	return n, nil
}
