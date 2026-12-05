package serverfacet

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
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
)

// BackupVersion is the version of the archive's layout, in manifest.json.
const BackupVersion = 1

// Manifest is manifest.json, the first file of a backup.
type Manifest struct {
	Version   int            `json:"version"`
	Created   time.Time      `json:"created"`
	Rookery   string         `json:"rookery"`
	Files     []ManifestFile `json:"files"`
	Skipped   []Skipped      `json:"skipped,omitempty"`
	Excluded  []string       `json:"excluded"`
	Restoring string         `json:"restoring"`
}

// ManifestFile is a file of the archive with its SHA-256 in hex.
type ManifestFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Skipped is a file left out because the rookery account cannot read it.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Excluded is what a backup never holds.
var Excluded = []string{
	"Zitadel's database (its own backup is the install's, not Rookery's)",
	"the offline CA's key (it stays on the machine that made it)",
	"plugin folders and web builds (rebuilt from the state)",
}

type source struct {
	name     string // in the archive
	path     string
	optional bool
}

// snapshotter is a state that takes a consistent copy of itself.
type snapshotter interface {
	Snapshot(ctx context.Context, out string) error
}

// backupArchive is a finished archive in a file.
type backupArchive struct {
	path string
	sum  []byte
	size int64
}

// buildBackup writes the archive into dir (made 0700), whose files the
// caller removes with it.
func (f *serverFacet) buildBackup(ctx context.Context, dir string, now time.Time) (*backupArchive, error) {
	b := f.d.Backup
	if b == nil {
		return nil, unavailable("this server has no files to back up")
	}
	snap, ok := f.d.State.(snapshotter)
	if !ok {
		return nil, unavailable("this server's state cannot be copied")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	db := filepath.Join(dir, "state.db")
	if err := snap.Snapshot(ctx, db); err != nil {
		return nil, err
	}
	srcs := []source{
		{"state/rookery.db", db, false},
		{"secrets/seal.key", b.SecretKeyFile, false},
		{"secrets/hub-bootstrap", b.BootstrapFile, false},
		{"etc/server.json", b.ServerFile, false},
		{"hub/selfsigned.key", b.HubKeyFile, false},
	}
	for _, c := range b.MeshCerts {
		srcs = append(srcs, source{"mesh/ca/" + filepath.Base(c), c, true})
	}
	m := Manifest{Version: BackupVersion, Created: now.UTC(), Rookery: f.version(), Excluded: Excluded,
		Restoring: "Unpack the archive and put each file back where its path says, with rookery serve stopped"}
	var present []source
	for _, s := range srcs {
		if s.path == "" {
			if s.optional {
				continue
			}
			return nil, unavailable("the server does not name where " + s.name + " is")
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
			return nil, unavailable("cannot read " + s.name + ": " + reason(err))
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
			return nil, unavailable("cannot read " + s.name + ": " + reason(err))
		}
		m.Files = append(m.Files, ManifestFile{Path: s.name, SHA256: hex.EncodeToString(sum), Size: size})
	}
	out := filepath.Join(dir, "backup.tar.gz")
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
		if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(mj)), ModTime: now}); err != nil {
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
		return nil, err
	}
	return &backupArchive{path: out, sum: h.Sum(nil), size: cw.n}, nil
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
		return unavailable(s.name + " changed while the backup was made; try again")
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

func unavailable(msg string) error { return &session.Error{Code: status.Unavailable, Message: msg} }

// backup streams a backup of the server. It is built in a directory of
// rookery serve's own (0700) that goes when the call ends, and the content
// is never logged.
func (f *serverFacet) backup(ctx context.Context, call *session.ServerCall) (any, error) {
	who, err := f.d.Who(ctx, call)
	if err != nil {
		return nil, err
	}
	if err := facet.NeedAdmin(who); err != nil {
		return nil, err
	}
	if f.d.StateDir == "" {
		return nil, unavailable("this server has no directory to build a backup in")
	}
	if err := os.MkdirAll(f.d.StateDir, 0o700); err != nil {
		return nil, err
	}
	// What an earlier call left when the server died under it.
	if old, _ := filepath.Glob(filepath.Join(f.d.StateDir, "backup-*")); len(old) > 0 {
		for _, p := range old {
			if fi, err := os.Stat(p); err == nil && fi.IsDir() && time.Since(fi.ModTime()) > time.Hour {
				_ = os.RemoveAll(p)
			}
		}
	}
	tmp, err := os.MkdirTemp(f.d.StateDir, "backup-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	now := time.Now()
	a, err := f.buildBackup(ctx, tmp, now)
	if err != nil {
		return nil, err
	}
	rf, err := os.Open(a.path)
	if err != nil {
		return nil, err
	}
	defer rf.Close()
	name := "rookery-backup-" + now.UTC().Format("20060102T150405Z") + ".tar.gz"
	if err := call.Respond(ctx, f.t.MustStruct("ServerBackup", map[string]any{"name": name, "sha256": a.sum, "size": uint64(a.size), "data": value.Token(1)})); err != nil {
		return nil, err
	}
	w := call.Writer(ctx, 1)
	if _, err := io.Copy(w, rf); err != nil {
		return nil, fmt.Errorf("streaming the backup: %w", err)
	}
	return nil, w.Close()
}
