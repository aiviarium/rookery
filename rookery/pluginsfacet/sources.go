// Package pluginsfacet is the facet rookery.plugins (interface
// rookery.plugins@2): plugin sources pinned by commit, the plugins
// installed from them.
//
// A source is Rookery's built-in plugins, a folder on the server or a git
// repository. Reading one takes a snapshot of its plugins at a commit (a
// git commit, or the SHA-256 of a folder's files) into the platform's
// storage, so every server builds bundles from the same files, and a
// newer commit is only seen by check until someone accepts it.
//
// Installing a plugin is reviewed first: review evaluates its
// plugin.heron and shows its metadata and its definition together, with
// their digest; install and accept take the digest, and the plugin manager
// (pluginmanager.Manager) keeps one record of it with the definition
// as accepted. Profiles use its features through Available, from that
// record.
package pluginsfacet

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing/fstest"
	"time"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/internal/stored"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/webbuild"

	builtin "github.com/aiviarium/rookery/rookery/plugins"
)

// Namespace is the storage namespace of sources and snapshots.
const Namespace = "rookery.plugins"

// Source kinds.
const (
	KindBuiltin = "builtin"
	KindFolder  = "folder"
	KindGit     = "git"
	KindDev     = "dev"
	// KindRelease is a release address whose releases hold the plugins as
	// BundleFile; it always follows releases.
	KindRelease = "release"
)

// DevCommit is the commit string recorded for plugins loaded from a local
// folder in development.
const DevCommit = "dev"

// Uploaded folder sources live in a folder of their own, beside the web
// builds in Rookery's data folder: <sources dir>/<source id>/<archive
// digest>/.
const (
	// PluginSourcesDir is their folder, beside the hub's web builds.
	PluginSourcesDir = "plugin-sources"
	// MaxUploadArchive is the largest archive a client may upload.
	MaxUploadArchive = 64 << 20
	// MaxUploadUnpacked is the most an uploaded archive may unpack to.
	MaxUploadUnpacked = 256 << 20
	// MaxUploadEntries is the most files and folders an uploaded archive
	// may hold.
	MaxUploadEntries = 20000
)

// UploadLimits bound an uploaded folder source's archive.
func UploadLimits() webbuild.Limits {
	return webbuild.Limits{Archive: MaxUploadArchive, Unpacked: MaxUploadUnpacked, File: MaxUploadUnpacked, Entries: MaxUploadEntries}
}

// SourcesRoot is where uploaded folder sources live: a sibling of the web
// builds the hub serves, or "" when this server keeps none.
func SourcesRoot(web *webbuild.Store) string {
	if web == nil || web.Dir == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(web.Dir), PluginSourcesDir)
}

// uploaded reports whether a source's content was uploaded: its folder is
// under root.
func uploaded(root string, src Source) bool {
	if root == "" || src.Kind != KindFolder {
		return false
	}
	rel, err := filepath.Rel(root, src.Location)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// BuiltinSource is the id of the built-in source.
var BuiltinSource = [16]byte{0x01, 0x93, 0x00, 0x00, 0x00, 0x00, 0x70, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01}

// Source is a plugin source.
type Source struct {
	ID       [16]byte `json:"id"`
	Kind     string   `json:"kind"`
	Location string   `json:"location"`
	// Name is what a source an upload made is called; empty for others.
	Name      string     `json:"name,omitempty"`
	Ref       string     `json:"ref,omitempty"`
	Commit    string     `json:"commit"`
	Latest    string     `json:"latest,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	Plugins   []string   `json:"plugins"`
	Problem   string     `json:"problem,omitempty"`
	// Keys are the public keys it trusts; with any, only plugins one of
	// them signed install from it.
	Keys      []string  `json:"keys,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Releases makes a git source follow its newest published release
	// instead of a ref, from ReleaseURL when it is set, else from GitHub.
	// Version is the release Commit is, and LatestVersion the one Latest
	// is.
	Releases      bool   `json:"releases,omitempty"`
	ReleaseURL    string `json:"releaseUrl,omitempty"`
	Version       string `json:"version,omitempty"`
	LatestVersion string `json:"latestVersion,omitempty"`
}

// Store keeps sources and their snapshots in the platform's storage.
type Store struct{ P rk.State }

func skey(k string) rk.StorageKey {
	return rk.StorageKey{Namespace: Namespace, Scope: rk.StorageGlobal, Key: k}
}

func (s Store) records() stored.Records {
	return stored.Records{Storage: s.P.Storage(), Namespace: Namespace}
}

func (s Store) get(ctx context.Context, k string, v any) (bool, error) {
	e, err := s.records().Get(ctx, k, v)
	return e != nil, err
}

func hexID(id [16]byte) string { return hex.EncodeToString(id[:]) }

// Builtin is the built-in source, at the commit of this release's
// plugins.
func Builtin() (Source, error) {
	files, err := collect(builtin.FS(), ".")
	if err != nil {
		return Source{}, err
	}
	ids := builtin.IDs()
	return Source{ID: BuiltinSource, Kind: KindBuiltin, Location: "rookery", Commit: contentCommit(files), Plugins: ids}, nil
}

// Sources are the sources, the built-in one first.
func (s Store) Sources(ctx context.Context) ([]Source, error) {
	b, err := Builtin()
	if err != nil {
		return nil, err
	}
	out := []Source{b}
	srcs, err := stored.List[Source](ctx, s.records(), "source/")
	return append(out, srcs...), err
}

// Source finds a source; rk.ErrNotFound when there is none.
func (s Store) Source(ctx context.Context, id [16]byte) (Source, error) {
	if id == BuiltinSource {
		return Builtin()
	}
	var src Source
	ok, err := s.get(ctx, "source/"+hexID(id), &src)
	if err == nil && !ok {
		err = rk.ErrNotFound
	}
	return src, err
}

// PutSource stores a source.
func (s Store) PutSource(ctx context.Context, src Source) error {
	if src.Kind == KindBuiltin {
		return fmt.Errorf("%w: the built-in source is not stored", rk.ErrInvalid)
	}
	return s.records().Put(ctx, "source/"+hexID(src.ID), src, nil)
}

// RemoveSource forgets a source and its snapshots.
func (s Store) RemoveSource(ctx context.Context, id [16]byte) error {
	if err := s.records().Delete(ctx, "source/"+hexID(id)); err != nil {
		return err
	}
	for _, prefix := range []string{"snapshot/", "release/"} {
		es, _, err := s.P.Storage().List(ctx, rk.StorageList{Namespace: Namespace, Scope: rk.StorageGlobal, Prefix: prefix + hexID(id) + "/", Limit: 1000})
		if err != nil {
			return err
		}
		for _, e := range es {
			if err := s.records().Delete(ctx, e.Key); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- snapshots

// Snapshot is a source's plugins at a commit: files by plugin id, then
// path inside the plugin.
type Snapshot map[string]map[string][]byte

// TypeScript says the snapshot's plugin id is of the earlier format: its
// folder holds plugin.ts or plugin.json and lacks plugin.heron.
func (sn Snapshot) TypeScript(id string) bool {
	files := sn[id]
	return plugindef.Format(func(n string) bool { _, ok := files[n]; return ok }) == "typescript"
}

// Manifests reads the snapshot's plugins' metadata, calling none of their
// tasks and refusing none written for a newer Rookery, so a source check
// can list them. A plugin of the earlier format is listed by its
// plugin.json, and one whose definition doesn't read by its id alone, with
// no version: its review says why.
func (sn Snapshot) Manifests(ctx context.Context) (map[string]*plugindef.Manifest, error) {
	out := map[string]*plugindef.Manifest{}
	for id, files := range sn {
		if sn.TypeScript(id) {
			out[id] = typeScriptManifest(files, id)
			continue
		}
		m, err := plugindef.Metadata(ctx, sn.FS(id))
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out[id] = &plugindef.Manifest{ID: id, Name: id}
			continue
		}
		if m.ID != id {
			return nil, fmt.Errorf("the folder of plugin %s says its id is %s", id, m.ID)
		}
		out[id] = m
	}
	return out, nil
}

// typeScriptManifest is a plugin of the earlier format as a source lists
// it: its plugin.json, or its id alone when that doesn't read.
func typeScriptManifest(files map[string][]byte, id string) *plugindef.Manifest {
	if m, err := plugindef.ParseManifestSyntax(files["plugin.json"]); err == nil && m.ID == id {
		return m
	}
	return &plugindef.Manifest{ID: id, Name: id}
}

// FS is a plugin's files as a file system.
func (sn Snapshot) FS(id string) fs.FS {
	m := fstest.MapFS{}
	for name, b := range sn[id] {
		m[name] = &fstest.MapFile{Data: b, Mode: 0o644}
	}
	return m
}

// MaxSnapshot bounds a source's plugins.
const MaxSnapshot = 32 << 20

func (sn Snapshot) pack() ([]byte, error) {
	var names []string
	for id, files := range sn {
		for n := range files {
			names = append(names, id+"/"+n)
		}
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, n := range names {
		id, rel, _ := strings.Cut(n, "/")
		b := sn[id][rel]
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(b); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func unpackSnapshot(b []byte) (Snapshot, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	sn := Snapshot{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return sn, nil
		}
		if err != nil {
			return nil, err
		}
		id, rel, ok := strings.Cut(h.Name, "/")
		if !ok {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, MaxSnapshot))
		if err != nil {
			return nil, err
		}
		if sn[id] == nil {
			sn[id] = map[string][]byte{}
		}
		sn[id][rel] = data
	}
}

// PutSnapshot stores a source's snapshot at a commit.
func (s Store) PutSnapshot(ctx context.Context, src [16]byte, commit string, sn Snapshot) error {
	b, err := sn.pack()
	if err != nil {
		return err
	}
	if len(b) > MaxSnapshot {
		return fmt.Errorf("%w: the source's plugins are %d bytes, more than %d", rk.ErrInvalid, len(b), MaxSnapshot)
	}
	_, err = s.P.Storage().Set(ctx, skey("snapshot/"+hexID(src)+"/"+commit), rk.Values{"tar": b}, nil)
	return err
}

// Snapshot reads a source's snapshot at a commit.
func (s Store) Snapshot(ctx context.Context, src [16]byte, commit string) (Snapshot, error) {
	if src == BuiltinSource {
		return builtinSnapshot()
	}
	e, err := s.P.Storage().Get(ctx, skey("snapshot/"+hexID(src)+"/"+commit))
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, fmt.Errorf("%w: no snapshot of the source at %s", rk.ErrNotFound, commit)
	}
	m, _ := e.Value.(map[string]any)
	b, _ := m["tar"].([]byte)
	return unpackSnapshot(b)
}

func builtinSnapshot() (Snapshot, error) {
	files, err := collect(builtin.FS(), ".")
	if err != nil {
		return nil, err
	}
	return split(files), nil
}

// split turns files by "<id>/<path>" into a snapshot.
func split(files map[string][]byte) Snapshot {
	sn := Snapshot{}
	for n, b := range files {
		id, rel, ok := strings.Cut(n, "/")
		if !ok {
			continue
		}
		if sn[id] == nil {
			sn[id] = map[string][]byte{}
		}
		sn[id][rel] = b
	}
	return sn
}

// collect reads every file of a plugin below root.
func collect(fsys fs.FS, root string) (map[string][]byte, error) {
	return plugindef.ReadFiles(fsys, root)
}

// contentCommit is a folder's commit: the SHA-256 of its files' names and
// contents.
func contentCommit(files map[string][]byte) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(files[n]))
		h.Write(files[n])
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// readTree finds the plugins in a checked-out tree: every folder with a
// plugin.heron, at most four levels down, by the id its plugin node
// declares. A folder of the earlier format, with plugin.ts or plugin.json
// and no plugin.heron, is kept by plugin.json's id or its folder's name,
// so its review can refuse it.
func readTree(dir string) (Snapshot, error) {
	sn := Snapshot{}
	root := os.DirFS(dir)
	seen := map[string]bool{}
	err := fs.WalkDir(root, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if plugindef.Skipped(d.Name()) || strings.Count(name, "/") >= 4 {
				return fs.SkipDir
			}
			return nil
		}
		switch d.Name() {
		case plugindef.DefinitionFile, "plugin.ts", "plugin.json":
		default:
			return nil
		}
		pdir := path.Dir(name)
		if seen[pdir] {
			return nil
		}
		seen[pdir] = true
		files, err := collect(root, pdir)
		if err != nil {
			return err
		}
		folder := path.Base(pdir)
		if pdir == "." {
			folder = filepath.Base(dir)
		}
		var id string
		if src, ok := files[plugindef.DefinitionFile]; ok {
			if id = plugindef.HeronID(src); id == "" {
				return fmt.Errorf("%s: %s declares no plugin node", pdir, plugindef.DefinitionFile)
			}
		} else {
			id = plugindef.TypeScriptID(files["plugin.json"], folder)
		}
		if _, dup := sn[id]; dup {
			return fmt.Errorf("two folders hold the plugin %s", id)
		}
		sn[id] = files
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(sn) == 0 {
		return nil, fmt.Errorf("%w: no %s in %s or below it", rk.ErrInvalid, plugindef.DefinitionFile, dir)
	}
	return sn, nil
}

func snapshotCommit(sn Snapshot) string {
	files := map[string][]byte{}
	for id, fs := range sn {
		for n, b := range fs {
			files[id+"/"+n] = b
		}
	}
	return contentCommit(files)
}

// errArchiveTooLarge says an archive went over MaxUploadArchive while it
// was read.
var errArchiveTooLarge = errors.New("the archive is larger than its limit")

// receiveArchive writes an uploaded archive to path and answers its
// SHA-256 and size. It reads one byte over the limit, to tell an archive
// over it from one of exactly the limit.
func receiveArchive(r io.Reader, path string) (digest string, size int64, err error) {
	f, err := os.Create(path)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, MaxUploadArchive+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	if n > MaxUploadArchive {
		return "", 0, errArchiveTooLarge
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// contentDirs are an uploaded source's content folders, the newest first.
func contentDirs(root string, id [16]byte) ([]string, error) {
	parent := filepath.Join(root, hexID(id))
	es, err := os.ReadDir(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	type dir struct {
		path string
		at   time.Time
	}
	var ds []dir
	for _, e := range es {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		ds = append(ds, dir{filepath.Join(parent, e.Name()), info.ModTime()})
	}
	sort.Slice(ds, func(i, j int) bool {
		if !ds[i].at.Equal(ds[j].at) {
			return ds[i].at.After(ds[j].at)
		}
		return ds[i].path > ds[j].path
	})
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.path
	}
	return out, nil
}

// keepContent deletes an uploaded source's content folders but its
// current one and the newest other, after an accept.
func keepContent(root string, src Source) error {
	dirs, err := contentDirs(root, src.ID)
	if err != nil {
		return err
	}
	current := filepath.Clean(src.Location)
	kept := false
	for _, d := range dirs {
		switch {
		case d == current:
		case !kept:
			kept = true
		default:
			if err := os.RemoveAll(d); err != nil {
				return err
			}
		}
	}
	return nil
}

// removeContent deletes an uploaded source's folder.
func removeContent(root string, id [16]byte) error {
	if root == "" {
		return nil
	}
	return os.RemoveAll(filepath.Join(root, hexID(id)))
}

// GitTimeout bounds one git command.
const GitTimeout = 2 * time.Minute

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, GitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false"), gitEnv...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// latest is the commit a source's ref points at now.
func latest(ctx context.Context, src Source) (string, Snapshot, error) {
	switch src.Kind {
	case KindFolder:
		sn, err := readTree(src.Location)
		if err != nil {
			return "", nil, err
		}
		return snapshotCommit(sn), sn, nil
	case KindGit:
		ref := src.Ref
		if ref == "" {
			ref = "HEAD"
		}
		out, err := git(ctx, "", "ls-remote", src.Location, ref)
		if err != nil {
			return "", nil, err
		}
		commit, _, _ := strings.Cut(out, "\t")
		if len(commit) < 40 {
			return "", nil, fmt.Errorf("%s has no ref %s", src.Location, ref)
		}
		return commit, nil, nil
	}
	return src.Commit, nil, nil
}

// fetch reads a source at a commit ("" for the newest on its ref).
func fetch(ctx context.Context, src Source, commit string) (string, Snapshot, error) {
	switch src.Kind {
	case KindFolder:
		c, sn, err := latest(ctx, src)
		if err != nil {
			return "", nil, err
		}
		if commit != "" && c != commit {
			return "", nil, fmt.Errorf("%w: the folder is at %s now, not %s; check it again", rk.ErrPrecondition, c, commit)
		}
		return c, sn, nil
	case KindGit:
		dir, err := os.MkdirTemp("", "rookery-source-")
		if err != nil {
			return "", nil, err
		}
		defer os.RemoveAll(dir)
		if commit == "" {
			if commit, _, err = latest(ctx, src); err != nil {
				return "", nil, err
			}
		}
		for _, args := range [][]string{{"init", "-q"}, {"fetch", "-q", "--depth", "1", src.Location, commit}, {"checkout", "-q", "FETCH_HEAD"}} {
			if _, err := git(ctx, dir, args...); err != nil {
				return "", nil, err
			}
		}
		head, err := git(ctx, dir, "rev-parse", "HEAD")
		if err != nil {
			return "", nil, err
		}
		sn, err := readTree(dir)
		return head, sn, err
	case KindDev:
		return "", nil, errors.New("a dev plugin is loaded from its folder at start")
	case KindRelease:
		return "", nil, fmt.Errorf("%w: a release source's plugins are read when it is checked; check it again", rk.ErrPrecondition)
	}
	return "", nil, errors.New("the built-in source is read from the release")
}

// extract writes a plugin's files under dir.
func extract(dir string, files map[string][]byte) error {
	for n, b := range files {
		p := filepath.Join(dir, filepath.FromSlash(n))
		if !strings.HasPrefix(p, filepath.Clean(dir)+string(filepath.Separator)) {
			return fmt.Errorf("the plugin holds %q, which is outside it", n)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Available are the plugins profiles can use: the built-in ones, and
// those installed from sources over them, without those turned off.
// Each is read from its record, with the definition it was accepted
// with; its files are read from its snapshot when a bundle needs them.
func Available(p rk.State, recs facet.PluginRecords) func(ctx context.Context) (map[string]*provision.Plugin, error) {
	return func(ctx context.Context) (map[string]*provision.Plugin, error) {
		out, err := provision.Builtin()
		if err != nil {
			return nil, err
		}
		if recs == nil {
			return out, nil
		}
		rs, err := recs.List(ctx)
		if err != nil {
			return nil, err
		}
		s := Store{P: p}
		for _, r := range rs {
			if !r.Enabled {
				delete(out, r.ID)
				continue
			}
			pl, err := recordPlugin(ctx, s, r)
			if err != nil {
				return nil, fmt.Errorf("plugin %s: %w", r.ID, err)
			}
			out[r.ID] = pl
		}
		return out, nil
	}
}

// recordPlugin is the plugin of a record, its files read from its
// snapshot on first use.
func recordPlugin(ctx context.Context, s Store, r facet.PluginRecord) (*provision.Plugin, error) {
	m, err := plugindef.ParseManifest(r.Manifest)
	if err != nil {
		return nil, err
	}
	d, err := plugindef.DecodeDefinition(r.Definition)
	if err != nil {
		return nil, err
	}
	src, err := parseID(r.Source)
	if err != nil {
		return nil, err
	}
	files := &lazyFS{load: func() (fs.FS, error) {
		sn, err := s.Snapshot(context.WithoutCancel(ctx), src, r.Commit)
		if err != nil {
			return nil, err
		}
		if sn[r.ID] == nil {
			return nil, fmt.Errorf("%w: the snapshot at %s has no %s", rk.ErrNotFound, r.Commit, r.ID)
		}
		return sn.FS(r.ID), nil
	}}
	p, err := provision.NewPlugin(m, d, files)
	if err != nil {
		return nil, err
	}
	// Its code is the commit the admin accepted, which the tasks of its
	// features read to fetch exactly that.
	from, err := s.Source(ctx, src)
	if err != nil {
		return nil, fmt.Errorf("its source: %w", err)
	}
	p.Source = provision.Source{Kind: from.Kind, Location: from.Location, Commit: r.Commit}
	if from.Kind == KindBuiltin {
		p.Source.Commit = ""
	}
	if from.Releases {
		info, err := s.Release(ctx, src, r.Commit)
		if err != nil {
			return nil, err
		}
		if info != nil {
			p.Source.Version, p.Source.Release, p.Source.SHA256 = info.Version, info.Base, info.SHA256
		}
	}
	return p, nil
}

func parseID(s string) ([16]byte, error) {
	var id [16]byte
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		return id, fmt.Errorf("%w: %q is not a source id", rk.ErrInvalid, s)
	}
	copy(id[:], b)
	return id, nil
}

// lazyFS reads its files when first opened.
type lazyFS struct {
	once sync.Once
	load func() (fs.FS, error)
	fs   fs.FS
	err  error
}

func (l *lazyFS) Open(name string) (fs.File, error) {
	l.once.Do(func() { l.fs, l.err = l.load() })
	if l.err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: l.err}
	}
	return l.fs.Open(name)
}
