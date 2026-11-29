// Package pluginsfacet is the facet rookery.plugins (interface
// rookery.plugins@1): plugin sources pinned by commit, the plugins
// installed from them, and the webhooks plugins declare.
//
// A source is Rookery's built-in plugins, a folder on the server or a git
// repository. Reading one takes a snapshot of its plugins at a commit (a
// git commit, or the SHA-256 of a folder's files) into the platform's
// storage, so every server builds bundles from the same files, and a
// newer commit is only seen by check until someone accepts it. A plugin
// with a host or client half is also installed into the plugin runtime
// (platform/plugins.Manager) from a folder under rookery serve's state
// directory; its host features are what profiles use, through Available.
package pluginsfacet

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"testing/fstest"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/provision"
)

// Namespace is the storage namespace of sources, snapshots and installs.
const Namespace = "rookery.plugins"

// Source kinds.
const (
	KindBuiltin = "builtin"
	KindFolder  = "folder"
	KindGit     = "git"
)

// BuiltinSource is the id of the built-in source.
var BuiltinSource = [16]byte{0x01, 0x93, 0x00, 0x00, 0x00, 0x00, 0x70, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01}

// Source is a plugin source.
type Source struct {
	ID        [16]byte   `json:"id"`
	Kind      string     `json:"kind"`
	Location  string     `json:"location"`
	Ref       string     `json:"ref,omitempty"`
	Commit    string     `json:"commit"`
	Latest    string     `json:"latest,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	Plugins   []string   `json:"plugins"`
	Problem   string     `json:"problem,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

// Installed is a plugin installed from a source.
type Installed struct {
	ID          string    `json:"id"`
	Source      [16]byte  `json:"source"`
	Commit      string    `json:"commit"`
	Version     string    `json:"version"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Halves      bool      `json:"halves"`
	Enabled     bool      `json:"enabled"`
	InstalledAt time.Time `json:"installedAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Store keeps sources and installs in the platform's storage.
type Store struct{ P api.Platform }

func skey(k string) api.StorageKey {
	return api.StorageKey{Namespace: Namespace, Scope: api.StorageGlobal, Key: k}
}

func (s Store) get(ctx context.Context, k string, v any) (bool, error) {
	e, err := s.P.Storage().Get(ctx, skey(k))
	if err != nil || e == nil {
		return false, err
	}
	m, _ := e.Value.(map[string]any)
	txt, _ := m["json"].(string)
	return true, json.Unmarshal([]byte(txt), v)
}

func (s Store) put(ctx context.Context, k string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.P.Storage().Set(ctx, skey(k), api.Values{"json": string(b)}, nil)
	return err
}

func (s Store) list(ctx context.Context, prefix string, each func(v []byte) error) error {
	after := ""
	for {
		es, next, err := s.P.Storage().List(ctx, api.StorageList{Namespace: Namespace, Scope: api.StorageGlobal, Prefix: prefix, After: after, Limit: 1000})
		if err != nil {
			return err
		}
		for _, e := range es {
			m, _ := e.Value.(map[string]any)
			txt, _ := m["json"].(string)
			if err := each([]byte(txt)); err != nil {
				return err
			}
		}
		if next == "" {
			return nil
		}
		after = next
	}
}

func hexID(id [16]byte) string { return hex.EncodeToString(id[:]) }

// Builtin is the built-in source, at the commit of this release's
// plugins.
func Builtin() (Source, error) {
	p, err := provision.Builtin()
	if err != nil {
		return Source{}, err
	}
	files, err := collect(provision.BuiltinFS(), ".")
	if err != nil {
		return Source{}, err
	}
	ids := make([]string, 0, len(p))
	for id := range p {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return Source{ID: BuiltinSource, Kind: KindBuiltin, Location: "rookery", Commit: contentCommit(files), Plugins: ids}, nil
}

// Sources are the sources, the built-in one first.
func (s Store) Sources(ctx context.Context) ([]Source, error) {
	b, err := Builtin()
	if err != nil {
		return nil, err
	}
	out := []Source{b}
	err = s.list(ctx, "source/", func(v []byte) error {
		var src Source
		if err := json.Unmarshal(v, &src); err != nil {
			return err
		}
		out = append(out, src)
		return nil
	})
	return out, err
}

// Source finds a source; api.ErrNotFound when there is none.
func (s Store) Source(ctx context.Context, id [16]byte) (Source, error) {
	if id == BuiltinSource {
		return Builtin()
	}
	var src Source
	ok, err := s.get(ctx, "source/"+hexID(id), &src)
	if err == nil && !ok {
		err = api.ErrNotFound
	}
	return src, err
}

// PutSource stores a source.
func (s Store) PutSource(ctx context.Context, src Source) error {
	if src.Kind == KindBuiltin {
		return fmt.Errorf("%w: the built-in source is not stored", api.ErrInvalid)
	}
	return s.put(ctx, "source/"+hexID(src.ID), src)
}

// RemoveSource forgets a source and its snapshots.
func (s Store) RemoveSource(ctx context.Context, id [16]byte) error {
	if _, err := s.P.Storage().Delete(ctx, skey("source/"+hexID(id)), nil); err != nil {
		return err
	}
	es, _, err := s.P.Storage().List(ctx, api.StorageList{Namespace: Namespace, Scope: api.StorageGlobal, Prefix: "snapshot/" + hexID(id) + "/", Limit: 1000})
	if err != nil {
		return err
	}
	for _, e := range es {
		if _, err := s.P.Storage().Delete(ctx, skey(e.Key), nil); err != nil {
			return err
		}
	}
	return nil
}

// Installed lists the installed plugins, without the built-in ones.
func (s Store) Installed(ctx context.Context) ([]Installed, error) {
	var out []Installed
	err := s.list(ctx, "installed/", func(v []byte) error {
		var in Installed
		if err := json.Unmarshal(v, &in); err != nil {
			return err
		}
		out = append(out, in)
		return nil
	})
	return out, err
}

// PutInstalled records an install.
func (s Store) PutInstalled(ctx context.Context, in Installed) error {
	return s.put(ctx, "installed/"+in.ID, in)
}

// RemoveInstalled forgets an install.
func (s Store) RemoveInstalled(ctx context.Context, id string) error {
	_, err := s.P.Storage().Delete(ctx, skey("installed/"+id), nil)
	return err
}

// ---- snapshots

// Snapshot is a source's plugins at a commit: files by plugin id, then
// path inside the plugin.
type Snapshot map[string]map[string][]byte

// Plugins reads the snapshot's plugins.
func (sn Snapshot) Plugins() (map[string]*provision.Plugin, error) {
	out := map[string]*provision.Plugin{}
	for id, files := range sn {
		m := fstest.MapFS{}
		for name, b := range files {
			m[name] = &fstest.MapFile{Data: b, Mode: 0o644}
		}
		p, err := provision.ReadPlugin(m)
		if err != nil {
			return nil, err
		}
		if p.ID != id {
			return nil, fmt.Errorf("the folder of plugin %s says its id is %s", id, p.ID)
		}
		out[id] = p
	}
	return out, nil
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
		return fmt.Errorf("%w: the source's plugins are %d bytes, more than %d", api.ErrInvalid, len(b), MaxSnapshot)
	}
	_, err = s.P.Storage().Set(ctx, skey("snapshot/"+hexID(src)+"/"+commit), api.Values{"tar": b}, nil)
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
		return nil, fmt.Errorf("%w: no snapshot of the source at %s", api.ErrNotFound, commit)
	}
	m, _ := e.Value.(map[string]any)
	b, _ := m["tar"].([]byte)
	return unpackSnapshot(b)
}

func builtinSnapshot() (Snapshot, error) {
	files, err := collect(provision.BuiltinFS(), ".")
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

// skippedDirs are never part of a plugin.
var skippedDirs = map[string]bool{".git": true, "node_modules": true, "target": true}

// collect reads every file below root.
func collect(fsys fs.FS, root string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(fsys, root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skippedDirs[d.Name()] && name != root {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		rel := name
		if root != "." {
			rel = strings.TrimPrefix(strings.TrimPrefix(name, root), "/")
		}
		out[rel] = b
		return nil
	})
	return out, err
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
// plugin.json, at most four levels down, by the id it declares.
func readTree(dir string) (Snapshot, error) {
	sn := Snapshot{}
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skippedDirs[d.Name()] || strings.Count(name, "/") >= 4 {
				return fs.SkipDir
			}
			return nil
		}
		if d.Name() != "plugin.json" {
			return nil
		}
		pdir := path.Dir(name)
		files, err := collect(root, pdir)
		if err != nil {
			return err
		}
		var m struct{ ID string }
		if err := json.Unmarshal(files["plugin.json"], &m); err != nil || m.ID == "" {
			return fmt.Errorf("%s: no id in plugin.json", name)
		}
		if _, dup := sn[m.ID]; dup {
			return fmt.Errorf("two folders hold the plugin %s", m.ID)
		}
		sn[m.ID] = files
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(sn) == 0 {
		return nil, fmt.Errorf("%w: no plugin.json in %s or below it", api.ErrInvalid, dir)
	}
	if _, err := sn.Plugins(); err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrInvalid, err)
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

// GitTimeout bounds one git command.
const GitTimeout = 2 * time.Minute

func git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, GitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false")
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
			return "", nil, fmt.Errorf("%w: the folder is at %s now, not %s; check it again", api.ErrPrecondition, c, commit)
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
func Available(p api.Platform) func(ctx context.Context) (map[string]*provision.Plugin, error) {
	return func(ctx context.Context) (map[string]*provision.Plugin, error) {
		out, err := provision.Builtin()
		if err != nil {
			return nil, err
		}
		s := Store{P: p}
		ins, err := s.Installed(ctx)
		if err != nil {
			return nil, err
		}
		for _, in := range ins {
			if !in.Enabled {
				delete(out, in.ID)
				continue
			}
			sn, err := s.Snapshot(ctx, in.Source, in.Commit)
			if err != nil {
				return nil, fmt.Errorf("plugin %s: %w", in.ID, err)
			}
			ps, err := Snapshot{in.ID: sn[in.ID]}.Plugins()
			if err != nil {
				return nil, fmt.Errorf("plugin %s: %w", in.ID, err)
			}
			out[in.ID] = ps[in.ID]
		}
		return out, nil
	}
}
