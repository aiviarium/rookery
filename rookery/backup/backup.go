// Package backup writes and restores a whole Rookery server as one
// archive: a consistent copy of its state, which holds the built-in
// issuer's accounts and keys and the files its sealed values need.
//
// The archive is one tar.gz, with manifest.json first. Every file it
// holds is listed there with its SHA-256 and size, and a restore checks
// them all before it changes anything.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/store"
)

// Version is the version of the archive's layout, in manifest.json.
const Version = 1

// The archive's name in the server's backups folder.
const (
	Prefix = "rookery-backup-"
	Suffix = ".tar.gz"
	Stamp  = "20060102T150405Z"
)

// ManifestName is the archive's first file.
const ManifestName = "manifest.json"

// Manifest is manifest.json, the first file of a backup.
type Manifest struct {
	Version   int            `json:"version"`
	Created   time.Time      `json:"created"`
	Rookery   string         `json:"rookery"`
	Files     []ManifestFile `json:"files"`
	Skipped   []Skipped      `json:"skipped,omitempty"`
	Excluded  []string       `json:"excluded"`
	Restoring string         `json:"restoring"`
	// Backend is the kind of the database the archive's state is of,
	// store.BackendSQLite or store.BackendPostgres, and Schema the newest
	// migration it had. An archive that names none is SQLite's.
	Backend string `json:"backend,omitempty"`
	Schema  int    `json:"schema,omitempty"`
}

// ManifestFile is a file of the archive with its SHA-256 in hex.
type ManifestFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	// Mode is the file's permission bits, kept for the files a restore
	// writes into the etc directory, which services read at start.
	Mode uint32 `json:"mode,omitempty"`
}

// Skipped is a file left out, and why.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Excluded is what a backup never holds.
var Excluded = []string{
	"plugin folders (rebuilt from the state)",
}

// StoreName is the SQLite store's consistent copy in an archive, and
// StoreDumpName a Postgres store's dump.
const (
	StoreName     = "state/store.db"
	StoreDumpName = "state/store.dump"
)

// stateName is the archive's file for the state of a backend.
func stateName(backend string) string {
	if backend == store.BackendPostgres {
		return StoreDumpName
	}
	return StoreName
}

// earlierStoreName is the store of a release before the one backend in an
// archive it made, which a restore refuses.
const earlierStoreName = "state/rookery.db"

// Required are the files every archive holds besides its state, which is
// StoreName or StoreDumpName. A restore refuses one without them.
var Required = []string{"secrets/seal.key", "etc/server.json", "hub/selfsigned.key"}

// Snapshotter is a state that takes a consistent copy of itself.
type Snapshotter interface {
	Snapshot(ctx context.Context, out string) error
	// Backend is the kind of its database, and Schema the newest
	// migration the database has: the manifest keeps both.
	Backend() string
	Schema(ctx context.Context) (int, error)
}

// RelayFileName is the server's pairing with its relay in an archive.
const RelayFileName = "etc/relay.json"

// Options say what a backup holds and where it reads it.
type Options struct {
	// State is a consistent copy of Rookery's store.
	State Snapshotter
	// ServerFile, SecretKeyFile, BootstrapFile and HubKeyFile are the
	// files the server runs from.
	ServerFile    string
	SecretKeyFile string
	BootstrapFile string
	HubKeyFile    string
	// RelayFile is the server's pairing with its relay, which holds the
	// relay credential: a restored server keeps its relay. "" or missing
	// when it has none.
	RelayFile string
	// Version is the rookery program's version, which the manifest keeps.
	Version string
	// Now is the clock, for tests.
	Now func() time.Time
}

// Archive is a finished archive in a file.
type Archive struct {
	Path string
	Sum  []byte
	Size int64
}

type source struct {
	name     string
	path     string
	optional bool
}

// Create writes a backup to out, which must not exist.
func Create(ctx context.Context, o Options, out string) (*Archive, error) {
	if o.State == nil {
		return nil, errors.New("backup: a state to copy is required")
	}
	now := time.Now()
	if o.Now != nil {
		now = o.Now()
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp(filepath.Dir(out), "backup-files-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	db := filepath.Join(work, "store")
	if err := o.State.Snapshot(ctx, db); err != nil {
		return nil, err
	}
	backend := o.State.Backend()
	schema, err := o.State.Schema(ctx)
	if err != nil {
		return nil, fmt.Errorf("backup: the state's schema: %w", err)
	}
	srcs := []source{
		{stateName(backend), db, false},
		{"secrets/seal.key", o.SecretKeyFile, false},
		{"secrets/hub-bootstrap", o.BootstrapFile, false},
		{"etc/server.json", o.ServerFile, false},
		{"hub/selfsigned.key", o.HubKeyFile, false},
	}
	if o.RelayFile != "" {
		srcs = append(srcs, source{RelayFileName, o.RelayFile, true})
	}
	m := Manifest{Version: Version, Created: now.UTC(), Rookery: o.Version, Excluded: Excluded, Backend: backend, Schema: schema,
		Restoring: "Run `rookery server restore ARCHIVE` as root on the server: it checks every file against this manifest before it changes anything. Unpacking by hand skips those checks."}
	var present []source
	modes := map[string]os.FileMode{}
	for _, s := range srcs {
		if s.path == "" {
			if s.optional {
				continue
			}
			return nil, fmt.Errorf("backup: the server does not name where %s is", s.name)
		}
		fi, err := os.Stat(s.path)
		if err == nil && fi.IsDir() {
			err = errors.New("is a directory")
		}
		if err != nil {
			if s.optional {
				m.Skipped = append(m.Skipped, Skipped{Path: s.name, Reason: reason(err)})
				continue
			}
			return nil, fmt.Errorf("backup: cannot read %s: %s", s.name, reason(err))
		}
		if strings.HasPrefix(s.name, "etc/") {
			modes[s.name] = fi.Mode().Perm()
		}
		present = append(present, s)
	}
	// The files' sums go in the manifest, which comes first.
	for _, s := range present {
		sum, size, err := hashFile(s.path)
		if err != nil {
			if s.optional {
				m.Skipped = append(m.Skipped, Skipped{Path: s.name, Reason: reason(err)})
				continue
			}
			return nil, fmt.Errorf("backup: cannot read %s: %s", s.name, reason(err))
		}
		mf := ManifestFile{Path: s.name, SHA256: hex.EncodeToString(sum), Size: size}
		if mode, ok := modes[s.name]; ok {
			mf.Mode = uint32(mode)
		}
		m.Files = append(m.Files, mf)
	}
	of, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(of, h)}
	gz := gzip.NewWriter(cw)
	tw := tar.NewWriter(gz)
	werr := func() error {
		mj, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: ManifestName, Mode: 0o600, Size: int64(len(mj)), ModTime: now}); err != nil {
			return err
		}
		if _, err := tw.Write(mj); err != nil {
			return err
		}
		listed := map[string]bool{}
		for _, mf := range m.Files {
			listed[mf.Path] = true
		}
		for _, s := range present {
			if !listed[s.name] {
				continue
			}
			if err := addFile(tw, s, now, m); err != nil {
				return err
			}
		}
		if err := tw.Close(); err != nil {
			return err
		}
		return gz.Close()
	}()
	if err := errors.Join(werr, of.Close()); err != nil {
		_ = os.Remove(out)
		return nil, err
	}
	return &Archive{Path: out, Sum: h.Sum(nil), Size: cw.n}, nil
}

// addFile copies a file into the archive, holding it to the size and sum
// the manifest names: a file that changed between the two reads is an error.
func addFile(tw *tar.Writer, s source, now time.Time, m Manifest) error {
	var want ManifestFile
	for _, mf := range m.Files {
		if mf.Path == s.name {
			want = mf
		}
	}
	in, err := os.Open(s.path)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := tw.WriteHeader(&tar.Header{Name: s.name, Mode: 0o600, Size: want.Size, ModTime: now}); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tw, h), io.LimitReader(in, want.Size))
	if err != nil {
		return err
	}
	if n != want.Size || hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
		return fmt.Errorf("backup: %s changed while the backup was made; try again", s.name)
	}
	return nil
}

func hashFile(path string) ([]byte, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return h.Sum(nil), n, err
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func reason(err error) string {
	if errors.Is(err, os.ErrNotExist) {
		return "it does not exist"
	}
	if errors.Is(err, os.ErrPermission) {
		return "the rookery account cannot read it"
	}
	return err.Error()
}

// Name is an archive's file name for a time.
func Name(at time.Time) string { return Prefix + at.UTC().Format(Stamp) + Suffix }

// Info is one archive in the backups folder.
type Info struct {
	Name      string
	Size      int64
	CreatedAt time.Time
}

// Path is a backup's file in dir.
func Path(dir, name string) string { return filepath.Join(dir, name) }

// Valid reports whether name is a backup's own file name,
// rookery-backup-<UTC time>.tar.gz, with no folder in it.
func Valid(name string) bool {
	return name == filepath.Base(name) && len(name) > len(Prefix)+len(Suffix) && len(name) < 128 &&
		name[:len(Prefix)] == Prefix && name[len(name)-len(Suffix):] == Suffix
}

// List answers the backups in dir, newest first. A dir that is not there
// has none.
func List(dir string) ([]Info, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range ents {
		if e.IsDir() || !Valid(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			return nil, err
		}
		at := fi.ModTime().UTC()
		if t, err := time.Parse(Stamp, e.Name()[len(Prefix):len(e.Name())-len(Suffix)]); err == nil {
			at = t
		}
		out = append(out, Info{Name: e.Name(), Size: fi.Size(), CreatedAt: at})
	}
	sortInfos(out)
	return out, nil
}

func sortInfos(out []Info) {
	for i := 1; i < len(out); i++ {
		for j := i; j > 0; j-- {
			if out[j].CreatedAt.After(out[j-1].CreatedAt) ||
				(out[j].CreatedAt.Equal(out[j-1].CreatedAt) && out[j].Name > out[j-1].Name) {
				out[j], out[j-1] = out[j-1], out[j]
				continue
			}
			break
		}
	}
}
