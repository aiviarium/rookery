// Package backup writes and restores a whole Rookery server as one
// archive: a consistent copy of its state, the mesh's CA certificates,
// the identity provider's database and the files its sealed values need.
//
// The archive is one tar.gz, with manifest.json first. Every file it
// holds is listed there with its SHA-256 and size, and a restore checks
// them all before it changes anything. The offline CA's key is in it only
// on a single-machine install, which keeps the key itself.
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

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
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
	// OfflineCA records that the archive holds the offline CA's key,
	// which only a single-machine install keeps.
	OfflineCA bool `json:"offline_ca,omitempty"`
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
	"the offline CA's key, unless this machine keeps it (a single-machine install)",
	"plugin folders and web builds (rebuilt from the state)",
}

// OfflineCAKeyName is the offline CA's key in the archive.
const OfflineCAKeyName = "secrets/" + install.OfflineCAKeyFile

// Required are the files every archive holds. A restore refuses one
// without them.
var Required = []string{"state/rookery.db", "secrets/seal.key", "etc/server.json", "hub/selfsigned.key"}

// DockerCredential is a credential a Docker project's services read at
// start, which a backup takes along: its path in the etc directory, such as
// "login-client.pat", and where it is.
type DockerCredential struct {
	Name string
	Path string
}

// Identity is the identity provider a backup takes along: its database
// in the install's Postgres, and the files the install writes for it. Host
// names that Postgres when the backup runs on the same network as it, as
// a Docker project's upgrader does, and PasswordFile is its superuser
// password there; otherwise Container is the Docker container to run
// tools in.
type Identity struct {
	Container    string
	Host         string
	PasswordFile string
	Database     string
	Files        []string
}

// IdentityFor is the identity provider a server's backup takes along, or
// nil when the install has none.
func IdentityFor(c *config.Server) *Identity {
	if c == nil || c.Zitadel == nil {
		return nil
	}
	id := &Identity{Database: install.IdentityDatabase, Files: install.IdentityFiles(c.DataDir)}
	if c.Install != nil && c.Install.Docker {
		id.Host, id.PasswordFile = "postgres", install.PostgresPasswordFile(c.DataDir)
	} else {
		id.Container = install.PostgresName
	}
	return id
}

// Command is how a tool reaches the database: through the install's
// Postgres container, or, on the project's network, as a client of the
// postgres service with the password read from its file. The password is
// never an argument.
func (id *Identity) Command(stdinFlag bool, tool string, args ...string) (string, []string) {
	if id.Host != "" {
		script := `PGPASSWORD="$(cat '` + id.PasswordFile + `')" exec "$0" "$@"`
		return "sh", append([]string{"-c", script, tool, "-h", id.Host}, args...)
	}
	argv := []string{"exec"}
	if stdinFlag {
		argv = append(argv, "-i")
	}
	argv = append(argv, id.Container, tool)
	return "docker", append(argv, args...)
}

// Snapshotter is a state that takes a consistent copy of itself.
type Snapshotter interface {
	Snapshot(ctx context.Context, out string) error
}

// RelayFileName is the server's pairing with its relay in an archive.
const RelayFileName = "etc/relay.json"

// Options say what a backup holds and where it reads it.
type Options struct {
	// State is a consistent copy of Rookery's state.
	State Snapshotter
	// ServerFile, SecretKeyFile, BootstrapFile and HubKeyFile are the
	// files the server runs from. MeshCerts are the mesh's CA
	// certificates.
	ServerFile    string
	SecretKeyFile string
	BootstrapFile string
	HubKeyFile    string
	MeshCerts     []string
	// RelayFile is the server's pairing with its relay, which holds the
	// relay credential: a restored server keeps its relay. "" or missing
	// when it has none.
	RelayFile string
	// Identity is the identity provider, or nil when the install has
	// none.
	Identity *Identity
	// OfflineCAKey is the single-machine offline CA's key, which this
	// machine keeps; "" when it keeps none.
	OfflineCAKey string
	// Version is the rookery program's version, which the manifest keeps.
	Version string
	// System runs docker; tests replace it.
	System install.System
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
	sys := o.System
	if sys == nil {
		sys = install.Exec{}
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
	db := filepath.Join(work, "state.db")
	if err := o.State.Snapshot(ctx, db); err != nil {
		return nil, err
	}
	srcs := []source{
		{"state/rookery.db", db, false},
		{"secrets/seal.key", o.SecretKeyFile, false},
		{"secrets/hub-bootstrap", o.BootstrapFile, false},
		{"etc/server.json", o.ServerFile, false},
		{"hub/selfsigned.key", o.HubKeyFile, false},
	}
	if o.OfflineCAKey != "" {
		srcs = append(srcs, source{OfflineCAKeyName, o.OfflineCAKey, true})
	}
	if o.RelayFile != "" {
		srcs = append(srcs, source{RelayFileName, o.RelayFile, true})
	}
	for _, c := range o.MeshCerts {
		srcs = append(srcs, source{"mesh/ca/" + filepath.Base(c), c, true})
	}
	m := Manifest{Version: Version, Created: now.UTC(), Rookery: o.Version, Excluded: Excluded,
		Restoring: "Run `rookery server restore ARCHIVE` as root on the server: it checks every file against this manifest, and puts the identity provider's database back too. Unpacking by hand leaves the identity provider behind."}
	if o.Identity != nil {
		dump := filepath.Join(work, "zitadel.dump")
		name, args := o.Identity.Command(false, "pg_dump", "-Fc", "-U", "postgres", o.Identity.Database)
		b, err := sys.Run(ctx, nil, name, args...)
		if err != nil {
			return nil, fmt.Errorf("the identity provider's database: %w", err)
		}
		if err := os.WriteFile(dump, b, 0o600); err != nil {
			return nil, err
		}
		srcs = append(srcs, source{"identity/" + o.Identity.Database + ".dump", dump, false})
		for _, f := range o.Identity.Files {
			srcs = append(srcs, source{"identity/" + filepath.Base(f), f, true})
		}
	} else {
		m.Skipped = append(m.Skipped, Skipped{Path: "identity/", Reason: "this server has no identity provider containers"})
	}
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
	for _, mf := range m.Files {
		if mf.Path == OfflineCAKeyName {
			m.OfflineCA = true
		}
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
