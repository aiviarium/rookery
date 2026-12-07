package backup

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
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
	"github.com/aiviarium/rookery/rookery/state"
)

// DefaultHealthTimeout is how long a restored server has to come up, and
// again the one before if it is put back.
const DefaultHealthTimeout = 3 * time.Minute

// RestoreOptions configure Restore.
type RestoreOptions struct {
	// Server is the running install's server.json, and ServerFile where
	// it is written.
	Server     *config.Server
	ServerFile string
	// Identity is the install's identity provider, or nil when it has
	// none. It defaults to IdentityFor(Server).
	Identity *Identity
	// EtcDir is where the machine's own configuration and the mesh's
	// certificates are (default config.EtcDir).
	EtcDir string
	// NewestSchema is the newest state migration this program knows; a
	// restore refuses an archive newer than it.
	NewestSchema int
	// Force replaces an install that holds hosts or users.
	Force bool
	// OfflineCAKey is the offline CA's key the caller gave, which is
	// used instead of the archive's; "" uses the archive's alone.
	OfflineCAKey string
	// KeepAddress takes this machine's address fields from Server, so
	// that a server moved to a new address keeps it.
	KeepAddress bool
	// HubURL is written into the marker that makes rookery serve tell
	// every host its new address, when KeepAddress is set.
	HubURL string
	// Version is the program's version, which the restored server must
	// report.
	Version string
	// System runs systemctl and docker (default install.Exec).
	System install.System
	// Service is the unit a restore stops and starts (default
	// install.ServeUnit); Units are the units health checks (default the
	// hub and rookery serve).
	Service string
	Units   []string
	// Socket is rookery serve's local socket (default Server.Socket()).
	Socket string
	// Healthy waits for the server after a restore; nil checks that the
	// units are active and the local socket answers with Version, linked.
	Healthy func(ctx context.Context) error
	// HealthTimeout and HealthEvery bound that wait (default 3 minutes
	// and 2 seconds).
	HealthTimeout, HealthEvery time.Duration
	// OnStop, if set, is called just after the server is stopped and
	// before anything is replaced.
	OnStop func()
	// Log gets each line, beside what the command prints.
	Log func(level, text string)
	// Now is the clock, for tests.
	Now func() time.Time
}

// Restore puts the backup at path back: its state, secrets, server.json,
// hub and mesh certificates, and the identity provider's database and
// keys, with rookery serve stopped and started again around it. It
// refuses an archive of another version or a newer schema, one that does
// not verify, and an install that holds hosts or users unless forced.
// Files it replaced are put back when the restored server does not come
// up healthy.
func Restore(ctx context.Context, o RestoreOptions, path string) error {
	if o.Server == nil {
		return errors.New("backup: server.json is required")
	}
	if o.System == nil {
		o.System = install.Exec{}
	}
	if o.EtcDir == "" {
		o.EtcDir = config.EtcDir
	}
	if o.Service == "" {
		o.Service = install.ServeUnit
	}
	if len(o.Units) == 0 {
		o.Units = []string{install.HubUnit, install.ServeUnit}
	}
	if o.Socket == "" {
		o.Socket = o.Server.Socket()
	}
	if o.Identity == nil {
		o.Identity = IdentityFor(o.Server)
	}
	if o.HealthTimeout == 0 {
		o.HealthTimeout = DefaultHealthTimeout
	}
	if o.HealthEvery == 0 {
		o.HealthEvery = 2 * time.Second
	}
	logf := func(level, text string) {
		if o.Log != nil {
			o.Log(level, text)
		}
	}
	dataDir := o.Server.DataDir
	if dataDir == "" {
		return errors.New("backup: server.json names no data directory")
	}
	if err := os.MkdirAll(config.ServeDir(dataDir), 0o700); err != nil {
		return err
	}
	// The whole archive is read and checked before anything changes: one
	// cut short or damaged must not replace the state and some files.
	st, err := stage(ctx, o, path)
	if err != nil {
		return err
	}
	defer os.RemoveAll(st.dir)
	if err := checkOfflineCA(o, st); err != nil {
		return err
	}
	if st.identity() && o.Server.Zitadel == nil {
		return fmt.Errorf("backup: %s holds an identity provider's database, and this install has none", path)
	}
	has, err := state.HasData(ctx, config.StateFile(dataDir))
	if err != nil {
		return fmt.Errorf("backup: looking for data to replace: %w", err)
	}
	if has && !o.Force {
		return errors.New("backup: this install holds hosts or users; restore with --force to replace it")
	}
	logf("info", "the archive checks out: "+joinFiles(st.manifest.Files))
	if _, err := o.System.Run(ctx, nil, "systemctl", "stop", o.Service); err != nil {
		return fmt.Errorf("backup: stopping %s: %w", o.Service, err)
	}
	stopped := true
	if o.OnStop != nil {
		o.OnStop()
	}
	start := func(ctx context.Context) error {
		if !stopped {
			return nil
		}
		stopped = false
		if _, err := o.System.Run(ctx, nil, "systemctl", "start", o.Service); err != nil {
			return fmt.Errorf("backup: starting %s: %w", o.Service, err)
		}
		return nil
	}
	r := &restoreRun{o: o, st: st, logf: logf}
	if err := r.putFiles(ctx); err != nil {
		return r.undo(ctx, err)
	}
	if st.identity() {
		if err := r.putIdentity(ctx, st.file("identity/"+identityDump)); err != nil {
			return r.undo(ctx, err)
		}
	} else if o.Server.Zitadel != nil {
		logf("info", "the archive has no identity provider's database; this install's is kept")
	}
	if err := start(ctx); err != nil {
		return r.undo(ctx, err)
	}
	if err := r.waitHealthy(ctx); err != nil {
		return r.undo(ctx, err)
	}
	if o.KeepAddress {
		if o.HubURL == "" {
			return errors.New("backup: --keep-address needs the hub's URL")
		}
		if err := os.WriteFile(filepath.Join(config.ServeDir(dataDir), "rehome"), []byte(o.HubURL+"\n"), 0o644); err != nil {
			return err
		}
	}
	logf("info", "the server runs again, restored from "+path)
	return nil
}

const identityDump = "zitadel.dump"

// safeName reports whether an archive's name stays under the folder it is
// unpacked into.
func safeName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(name))
	if clean != name {
		return false
	}
	for _, p := range strings.Split(name, "/") {
		if p == ".." || p == "." || p == "" {
			return false
		}
	}
	return true
}

// staged is a verified archive, unpacked into a directory of its own.
type staged struct {
	manifest Manifest
	dir      string
	files    map[string]string // archive path → file in dir
}

func (s *staged) file(name string) string { return s.files[name] }
func (s *staged) identity() bool          { _, ok := s.files["identity/"+identityDump]; return ok }

// stage reads the archive into dir, checks every file against the
// manifest and the state against this program's newest migration. It
// changes nothing.
func stage(ctx context.Context, o RestoreOptions, path string) (*staged, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("backup: %s is not a backup: %w", path, err)
	}
	defer gz.Close()
	dir, err := os.MkdirTemp(config.ServeDir(o.Server.DataDir), "restore-")
	if err != nil {
		return nil, err
	}
	st := &staged{dir: dir, files: map[string]string{}}
	fail := func(err error) (*staged, error) {
		os.RemoveAll(dir)
		return nil, err
	}
	tr := tar.NewReader(gz)
	var manifestRaw []byte
	sums := map[string][32]byte{}
	sizes := map[string]int64{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fail(fmt.Errorf("backup: reading %s: %w", path, err))
		}
		if h.Typeflag != tar.TypeReg {
			if _, err := io.Copy(io.Discard, tr); err != nil {
				return fail(err)
			}
			continue
		}
		if h.Name == ManifestName {
			manifestRaw, err = io.ReadAll(io.LimitReader(tr, 1<<20))
			if err != nil {
				return fail(err)
			}
			continue
		}
		if _, ok := destOf(o, h.Name); !ok || !safeName(h.Name) || strings.Contains(h.Name, "..") {
			// A file a later format added, or one that leaves the
			// archive's own folders: it is skipped.
			if _, err := io.Copy(io.Discard, tr); err != nil {
				return fail(err)
			}
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(h.Name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return fail(err)
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return fail(err)
		}
		hsh := sha256.New()
		n, err := io.Copy(io.MultiWriter(out, hsh), io.LimitReader(tr, h.Size))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fail(err)
		}
		if n != h.Size {
			return fail(fmt.Errorf("backup: %s is cut short in %s", h.Name, path))
		}
		var sum [32]byte
		copy(sum[:], hsh.Sum(nil))
		sums[h.Name], sizes[h.Name] = sum, n
		st.files[h.Name] = dst
	}
	if manifestRaw == nil {
		return fail(fmt.Errorf("backup: %s has no %s", path, ManifestName))
	}
	if err := json.Unmarshal(manifestRaw, &st.manifest); err != nil {
		return fail(fmt.Errorf("backup: %s: %w", path, err))
	}
	if st.manifest.Version != Version {
		return fail(fmt.Errorf("backup: %s is version %d; this rookery reads version %d", path, st.manifest.Version, Version))
	}
	for _, name := range Required {
		if !st.listed(name) {
			return fail(fmt.Errorf("backup: %s does not hold %s; make it with `rookery server backup`", path, name))
		}
	}
	for _, mf := range st.manifest.Files {
		sum, ok := sums[mf.Path]
		if !ok {
			return fail(fmt.Errorf("backup: %s is in the manifest, not the archive", mf.Path))
		}
		if hex.EncodeToString(sum[:]) != mf.SHA256 || sizes[mf.Path] != mf.Size {
			return fail(fmt.Errorf("backup: %s in %s does not match its manifest", mf.Path, path))
		}
	}
	v, err := state.FileVersion(ctx, st.file("state/rookery.db"))
	if err != nil {
		return fail(fmt.Errorf("backup: the archive's state: %w", err))
	}
	if o.NewestSchema > 0 && v > o.NewestSchema {
		return fail(fmt.Errorf("backup: %s was made by a newer rookery (state %d); this one knows %d: upgrade rookery first", path, v, o.NewestSchema))
	}
	return st, nil
}

func (s *staged) manifestFile(name string) (ManifestFile, bool) {
	for _, mf := range s.manifest.Files {
		if mf.Path == name {
			return mf, true
		}
	}
	return ManifestFile{}, false
}

func (s *staged) listed(name string) bool {
	_, ok := s.manifestFile(name)
	return ok
}

// destOf maps an archive's path to where it goes on this machine. A file
// with no place is not restored.
func destOf(o RestoreOptions, name string) (string, bool) {
	data, base := o.Server.DataDir, filepath.Base(name)
	switch {
	case name == "state/rookery.db":
		return config.StateFile(data), true
	case name == "etc/server.json":
		return o.ServerFile, true
	case strings.HasPrefix(name, "etc/") && base != "":
		return filepath.Join(o.EtcDir, filepath.FromSlash(strings.TrimPrefix(name, "etc/"))), true
	case strings.HasPrefix(name, "secrets/") && base != "":
		return filepath.Join(config.SecretsDir(data), base), true
	case strings.HasPrefix(name, "identity/") && base != "":
		return filepath.Join(config.SecretsDir(data), base), true
	case strings.HasPrefix(name, "hub/") && base != "":
		return filepath.Join(config.HubDir(data), base), true
	case strings.HasPrefix(name, "mesh/ca/") && base != "":
		return filepath.Join(o.EtcDir, "mesh", "ca", base), true
	}
	return "", false
}

// checkOfflineCA refuses a restore that would leave this machine's
// single-machine offline CA key for another CA. It changes nothing, so it
// runs before the server stops.
func checkOfflineCA(o RestoreOptions, st *staged) error {
	if st.manifest.OfflineCA && st.file(OfflineCAKeyName) == "" {
		return errors.New("backup: the archive records an offline CA key and holds none; make it again with `rookery server backup`")
	}
	have := filepath.Join(o.EtcDir, "mesh", "ca", filepath.Base(config.MeshOfflineCert))
	if o.OfflineCAKey != "" {
		if _, err := os.Stat(o.OfflineCAKey); err != nil {
			return fmt.Errorf("--offline-ca: %w", err)
		}
		cert := st.file("mesh/ca/offline.crt")
		if cert == "" {
			cert = have
		}
		if _, err := pki.LoadCA(cert, o.OfflineCAKey); err != nil {
			return fmt.Errorf("%s is not the key of the restored mesh CA", o.OfflineCAKey)
		}
		return nil
	}
	if st.manifest.OfflineCA {
		return nil
	}
	if _, err := os.Stat(install.OfflineCAKeyPath(o.Server.DataDir)); err != nil {
		return nil // this install keeps no offline CA key
	}
	restored := st.file("mesh/ca/offline.crt")
	if restored == "" {
		return nil
	}
	a, err := pki.LoadCA(restored, "")
	if err != nil {
		return fmt.Errorf("backup: the archive's offline CA: %w", err)
	}
	b, err := pki.LoadCA(have, "")
	if err != nil {
		return nil // nothing readable to compare with
	}
	if a.Fingerprint() != b.Fingerprint() {
		return errors.New("this backup has no offline CA key and the restored mesh CA doesn't match this machine's; restore with --offline-ca FILE (the key from the original machine)")
	}
	return nil
}

// shareOfflineCAKey lets the rookery account read the offline CA's key, so
// that the next backup takes it along. Docker mode's services are root.
func shareOfflineCAKey(o RestoreOptions) error {
	if o.Server.Install != nil && o.Server.Install.Docker {
		return nil
	}
	return install.ShareOfflineCAKey(o.Server.DataDir)
}

// restoreRun is one restore, with what it replaced so that it can undo it.
type restoreRun struct {
	o    RestoreOptions
	st   *staged
	logf func(level, text string)
	// replaced are files this restore put back, newest last, with the
	// file they replaced and whether there was one.
	replaced []replaced
	// identityDump is the identity database before the restore, if this
	// install has one.
	identityDump string
	identityDone bool
}

type replaced struct {
	dest, prev string
	existed    bool
}

func (r *restoreRun) log(level, text string) { r.logf(level, text) }

// putFiles puts the archive's files back by path, keeping each file it
// replaces in the staging directory until the server is healthy.
func (r *restoreRun) putFiles(ctx context.Context) error {
	// server.json first: a restore with --keep-address writes this
	// machine's address fields over the archive's.
	if src := r.st.file("etc/server.json"); src != "" {
		b, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if r.o.KeepAddress {
			var from, to config.Server
			if err := json.Unmarshal(b, &to); err != nil {
				return fmt.Errorf("backup: the archive's server.json: %w", err)
			}
			from = *r.o.Server
			keepAddress(&to, &from)
			if b, err = json.MarshalIndent(to, "", "  "); err != nil {
				return err
			}
			b = append(b, '\n')
		}
		if err := r.replace("etc/server.json", b, 0o644); err != nil {
			return err
		}
		r.log("info", "put server.json back")
	}
	// The state goes next, then the keys it needs and the rest.
	for _, name := range []string{"state/rookery.db", "secrets/seal.key", "secrets/hub-bootstrap", "hub/selfsigned.key"} {
		if src := r.st.file(name); src != "" {
			if err := r.replaceFile(name, src); err != nil {
				return err
			}
			r.log("info", "put "+name+" back")
		}
	}
	// The identity provider's keys, and the mesh's CAs.
	for _, mf := range r.st.manifest.Files {
		switch mf.Path {
		case "etc/server.json", "state/rookery.db", "secrets/seal.key", "secrets/hub-bootstrap",
			"hub/selfsigned.key", "identity/" + identityDump:
			continue
		}
		if src := r.st.file(mf.Path); src != "" {
			if err := r.replaceFile(mf.Path, src); err != nil {
				return err
			}
			r.log("info", "put "+mf.Path+" back")
		}
	}
	// A state written by an older rookery may have left its write-ahead
	// log beside the one it replaced.
	for _, ext := range []string{"-wal", "-shm"} {
		_ = os.Remove(config.StateFile(r.o.Server.DataDir) + ext)
	}
	// The key the caller gave goes in last, so it wins over the
	// archive's, and the rookery account can read it for the next backup.
	if r.o.OfflineCAKey != "" {
		b, err := os.ReadFile(r.o.OfflineCAKey)
		if err != nil {
			return err
		}
		if err := r.replace(OfflineCAKeyName, b, 0o600); err != nil {
			return err
		}
		r.log("info", "put the offline CA's key back")
	}
	if r.st.file(OfflineCAKeyName) != "" || r.o.OfflineCAKey != "" {
		if err := shareOfflineCAKey(r.o); err != nil {
			return err
		}
	}
	return nil
}

func (r *restoreRun) replaceFile(name, src string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if name == "etc/server.json" {
		mode = 0o644
	}
	// The etc files are read by services, which need the mode they had.
	if mf, ok := r.st.manifestFile(name); ok && mf.Mode != 0 {
		mode = os.FileMode(mf.Mode)
	}
	return r.replace(name, b, mode)
}

func (r *restoreRun) replace(name string, b []byte, mode os.FileMode) error {
	dest, ok := destOf(r.o, name)
	if !ok {
		return fmt.Errorf("backup: %s has no place on this server", name)
	}
	prev := filepath.Join(r.st.dir, "previous", fmt.Sprintf("%d", len(r.replaced)))
	if err := os.MkdirAll(filepath.Dir(prev), 0o700); err != nil {
		return err
	}
	existed := false
	if _, err := os.Stat(dest); err == nil {
		existed = true
		if err := copyFile(dest, prev, 0o600); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	r.replaced = append(r.replaced, replaced{dest: dest, prev: prev, existed: existed})
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp := dest + ".restore"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

// putIdentity replaces the identity provider's database with the
// archive's: the install's own is dumped first so that a rollback can put
// it back.
func (r *restoreRun) putIdentity(ctx context.Context, dump string) error {
	if r.o.Server.Zitadel != nil {
		if r.o.Identity == nil {
			return errors.New("backup: this install has no identity provider to dump")
		}
		path := filepath.Join(r.st.dir, "previous-identity.dump")
		name, args := r.o.Identity.Command(false, "pg_dump", "-Fc", "-U", "postgres", r.o.Identity.Database)
		b, err := r.o.System.Run(ctx, nil, name, args...)
		if err != nil {
			return fmt.Errorf("backup: keeping this install's identity database: %w", err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return err
		}
		r.identityDump = path
	}
	// From here the database may be gone, so a rollback puts this
	// install's dump back.
	r.identityDone = r.identityDump != ""
	if err := r.restoreIdentity(ctx, dump); err != nil {
		return err
	}
	r.log("info", "restored the identity provider's database")
	return nil
}

func (r *restoreRun) restoreIdentity(ctx context.Context, dump string) error {
	if r.o.Identity == nil {
		return errors.New("backup: this install has no identity provider to restore")
	}
	run := func(stdin io.Reader, name string, args ...string) error {
		if _, err := r.o.System.Run(ctx, stdin, name, args...); err != nil {
			return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
		}
		return nil
	}
	psql := func(sql string) error {
		name, args := r.o.Identity.Command(false, "psql", "-q", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-c", sql)
		return run(nil, name, args...)
	}
	terminate := "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '" + r.o.Identity.Database + "' AND pid <> pg_backend_pid()"
	if err := psql(terminate); err != nil {
		return fmt.Errorf("backup: stopping the identity provider's database: %w", err)
	}
	for _, sql := range []string{
		"DROP DATABASE IF EXISTS " + r.o.Identity.Database,
		"CREATE DATABASE " + r.o.Identity.Database + " OWNER " + r.o.Identity.Database,
	} {
		if err := psql(sql); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
	}
	f, err := os.Open(dump)
	if err != nil {
		return err
	}
	defer f.Close()
	// The objects are created as the database's own role, which Zitadel
	// then runs as: with --no-owner and a superuser connection they would
	// be Postgres's, and Zitadel's init could not grant on its schema.
	name, args := r.o.Identity.Command(true, "pg_restore", "-U", "postgres", "-d", r.o.Identity.Database,
		"--clean", "--if-exists", "--no-owner", "--role="+r.o.Identity.Database)
	if err := run(f, name, args...); err != nil {
		return fmt.Errorf("backup: restoring the identity provider's database: %w", err)
	}
	return nil
}

// undo puts back what it replaced and starts the server again.
func (r *restoreRun) undo(ctx context.Context, cause error) error {
	ctx = context.WithoutCancel(ctx)
	for i := len(r.replaced) - 1; i >= 0; i-- {
		x := r.replaced[i]
		_ = os.Remove(x.dest)
		if x.existed {
			if err := copyFile(x.prev, x.dest, 0o600); err != nil {
				r.log("error", fmt.Sprintf("cannot put %s back: %v", x.dest, err))
			}
		}
	}
	if r.identityDone && r.identityDump != "" {
		if err := r.restoreIdentity(ctx, r.identityDump); err != nil {
			r.log("error", fmt.Sprintf("cannot put this install's identity database back: %v", err))
		}
	}
	if err := shareOfflineCAKey(r.o); err != nil {
		r.log("error", fmt.Sprintf("cannot share the offline CA's key: %v", err))
	}
	if _, err := r.o.System.Run(ctx, nil, "systemctl", "start", r.o.Service); err != nil {
		r.log("error", fmt.Sprintf("cannot start %s: %v", r.o.Service, err))
	}
	healthy := r.o.Healthy
	if healthy == nil {
		healthy = r.defaultHealthy
	}
	if err := healthy(ctx); err != nil {
		return fmt.Errorf("%v; the files before were put back, and the server did not come up healthy: %v", cause, err)
	}
	return fmt.Errorf("%v; the files before were put back, and the server runs again", cause)
}

func (r *restoreRun) waitHealthy(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, r.o.HealthTimeout)
	defer cancel()
	healthy := r.o.Healthy
	if healthy == nil {
		healthy = r.defaultHealthy
	}
	var last error
	for {
		if last = healthy(ctx); last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the server did not come up healthy within %v: %v", r.o.HealthTimeout, last)
		case <-time.After(r.o.HealthEvery):
		}
	}
}

// defaultHealthy is the check an upgrade uses: the units are active, and
// rookery serve says it runs the version and holds the hub link.
func (r *restoreRun) defaultHealthy(ctx context.Context) error {
	for _, u := range r.o.Units {
		if out, err := r.o.System.Run(ctx, nil, "systemctl", "is-active", u); err != nil || strings.TrimSpace(string(out)) != "active" {
			return fmt.Errorf("%s is not active", u)
		}
	}
	st, err := localsock.GetStatus(ctx, r.o.Socket)
	if err != nil {
		return err
	}
	switch {
	case r.o.Version != "" && st.Version != r.o.Version:
		return fmt.Errorf("rookery serve runs %s", st.Version)
	case st.Leader && !st.Linked:
		return errors.New("rookery serve is not linked to the hub yet")
	}
	return nil
}

// keepAddress takes this machine's address fields from from, leaving the
// archive's admin, identity and mesh settings.
func keepAddress(to, from *config.Server) {
	to.Hub.Listen = append([]string(nil), from.Hub.Listen...)
	to.Hub.Names = append([]string(nil), from.Hub.Names...)
	to.Hub.Edge = from.Hub.Edge
	to.Hub.CertFile = from.Hub.CertFile
	if from.Install == nil {
		return
	}
	if to.Install == nil {
		to.Install = &config.Install{}
	}
	to.Install.Address = from.Install.Address
	to.Install.Private = from.Install.Private
	to.Install.EdgeAddress = from.Install.EdgeAddress
	to.Install.Domain = from.Install.Domain
	to.Install.HubName = from.Install.HubName
	to.Install.IdentityName = from.Install.IdentityName
	to.Install.Relay = from.Install.Relay
}

func copyFile(src, dst string, mode os.FileMode) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(dst, b, mode); err != nil {
		return err
	}
	return os.Chmod(dst, mode)
}

func joinFiles(files []ManifestFile) string {
	var b bytes.Buffer
	for i, f := range files {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(f.Path)
	}
	return b.String()
}
