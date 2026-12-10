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
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/dbdump"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/store"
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
	// EtcDir is where the machine's own configuration is (default
	// config.EtcDir).
	EtcDir string
	// NewestSchema is the newest state migration of a backend that this
	// program knows (store.NewestVersion); a restore refuses an archive
	// newer than it.
	NewestSchema func(backend string) int
	// Force replaces an install that holds hosts or users.
	Force bool
	// Chown gives a restored file to the rookery account, as the install
	// does (default: to the account when this machine has it, else
	// nothing).
	Chown func(path string) error
	// KeepAddress takes this machine's address fields from Server, so
	// that a server moved to a new address keeps it.
	KeepAddress bool
	// HubURL is written into the marker that makes rookery serve tell
	// every host its new address, when KeepAddress is set.
	HubURL string
	// Version is the program's version, which the restored server must
	// report.
	Version string
	// System runs systemctl (default install.Exec).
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
// hub key and relay pairing, with rookery serve stopped and started again around it. It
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
	if !o.Force {
		has, err := hasData(ctx, o.Server)
		if err != nil {
			return fmt.Errorf("backup: looking for data to replace: %w", err)
		}
		if has {
			return errors.New("backup: this install holds hosts or users; restore with --force to replace it")
		}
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
	if st.listed(earlierStoreName) {
		return fail(fmt.Errorf("backup: %s holds the store of a release before the one backend, which this release does not restore: install the server afresh and enrol its hosts again", path))
	}
	for _, name := range Required {
		if !st.listed(name) {
			return fail(fmt.Errorf("backup: %s does not hold %s; make it with `rookery server backup`", path, name))
		}
	}
	backend := st.backend()
	if want := serverBackend(o.Server); backend != want {
		return fail(fmt.Errorf("backup: %s holds the state of a %s server, and this server keeps its state in %s: restore it on a server of the same kind", path, backend, want))
	}
	if !st.listed(stateName(backend)) {
		return fail(fmt.Errorf("backup: %s does not hold %s; make it with `rookery server backup`", path, stateName(backend)))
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
	v := st.manifest.Schema
	if backend == store.BackendSQLite {
		var err error
		if v, err = store.FileVersion(ctx, st.file(StoreName)); err != nil {
			return fail(fmt.Errorf("backup: the archive's store: %w", err))
		}
	}
	if newest := o.NewestSchema; newest != nil && v > newest(backend) {
		return fail(fmt.Errorf("backup: %s was made by a newer rookery (store %d); this one knows %d: upgrade rookery first", path, v, newest(backend)))
	}
	return st, nil
}

// backend is the kind of database the archive's state is of: a manifest
// that names none is SQLite's.
func (s *staged) backend() string {
	if s.manifest.Backend == "" {
		return store.BackendSQLite
	}
	return s.manifest.Backend
}

// serverBackend is the kind of database a server keeps its state in.
func serverBackend(c *config.Server) string {
	if c.Database != nil {
		return store.BackendPostgres
	}
	return store.BackendSQLite
}

// hasData reports whether the server's state holds hosts or users.
func hasData(ctx context.Context, c *config.Server) (bool, error) {
	if c.Database == nil {
		return store.HasData(ctx, config.StoreFile(c.DataDir))
	}
	url, err := c.DatabaseURL()
	if err != nil {
		return false, err
	}
	if d := dbdump.Of(url); d.User != "" {
		// A restore runs as root, and a database on its Unix socket takes
		// only the account that is its role: it asks as the tools do.
		d.Dir = config.ServeDir(c.DataDir)
		return store.PostgresHasDataAs(ctx, d)
	}
	return store.PostgresHasData(ctx, url)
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
	case name == StoreName:
		return config.StoreFile(data), true
	case name == StoreDumpName:
		// It goes into the database, not into a file.
		return "", true
	case name == "etc/server.json":
		return o.ServerFile, true
	case strings.HasPrefix(name, "etc/") && base != "":
		return filepath.Join(o.EtcDir, filepath.FromSlash(strings.TrimPrefix(name, "etc/"))), true
	case strings.HasPrefix(name, "secrets/") && base != "":
		return filepath.Join(config.SecretsDir(data), base), true
	case strings.HasPrefix(name, "hub/") && base != "":
		return filepath.Join(config.HubDir(data), base), true
	}
	return "", false
}

// restoreRun is one restore, with what it replaced so that it can undo it.
type restoreRun struct {
	o    RestoreOptions
	st   *staged
	logf func(level, text string)
	// replaced are files this restore put back, newest last, with the
	// file they replaced and whether there was one.
	replaced []replaced
	// dbPrevious is the dump of the database as it was, once the archive's
	// has gone in.
	dbPrevious string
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
		// The database is this server's own, whatever the archive's was:
		// its credential is a file of this install, which no archive holds.
		if r.o.KeepAddress || r.o.Server.Database != nil {
			var from, to config.Server
			if err := json.Unmarshal(b, &to); err != nil {
				return fmt.Errorf("backup: the archive's server.json: %w", err)
			}
			from = *r.o.Server
			if r.o.KeepAddress {
				keepAddress(&to, &from)
			}
			keepDatabase(&to, &from)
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
	if r.st.backend() == store.BackendPostgres {
		if err := r.putDatabase(ctx); err != nil {
			return err
		}
	}
	for _, name := range []string{StoreName, "secrets/seal.key", "secrets/hub-bootstrap", "hub/selfsigned.key"} {
		if src := r.st.file(name); src != "" {
			if err := r.replaceFile(name, src); err != nil {
				return err
			}
			r.log("info", "put "+name+" back")
		}
	}
	// The other files of the archive.
	for _, mf := range r.st.manifest.Files {
		switch mf.Path {
		case "etc/server.json", StoreName, StoreDumpName, "secrets/seal.key", "secrets/hub-bootstrap",
			"hub/selfsigned.key":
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
	if r.st.backend() == store.BackendSQLite {
		for _, ext := range []string{"-wal", "-shm"} {
			_ = os.Remove(config.StoreFile(r.o.Server.DataDir) + ext)
		}
	}
	return nil
}

// database is the server's Postgres database, as the tools reach it.
func (r *restoreRun) database() (dbdump.Database, error) {
	url, err := r.o.Server.DatabaseURL()
	if err != nil {
		return dbdump.Database{}, err
	}
	d := dbdump.Of(url)
	d.Dir = config.ServeDir(r.o.Server.DataDir)
	return d, nil
}

// putDatabase puts the archive's dump into the server's database, after
// keeping a dump of what it holds now, which undo puts back. The dump goes
// in whole or not at all.
func (r *restoreRun) putDatabase(ctx context.Context) error {
	d, err := r.database()
	if err != nil {
		return err
	}
	prev := filepath.Join(r.st.dir, "previous", "store.dump")
	if err := os.MkdirAll(filepath.Dir(prev), 0o700); err != nil {
		return err
	}
	if err := dbdump.Dump(ctx, d, prev); err != nil {
		return fmt.Errorf("backup: keeping the database as it is: %w", err)
	}
	if err := dbdump.Restore(ctx, d, r.st.file(StoreDumpName)); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	r.dbPrevious = prev
	r.log("info", "put the database back")
	return nil
}

// keepDatabase takes the database, which is a file of this install's own,
// from the running server.
func keepDatabase(to, from *config.Server) {
	to.Database = from.Database
	if from.Install == nil || to.Install == nil {
		return
	}
	to.Install.Database = from.Install.Database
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
	if err := r.own(name, tmp); err != nil {
		return fmt.Errorf("backup: giving %s to %s: %w", name, config.Account, err)
	}
	return os.Rename(tmp, dest)
}

// own gives a restored file the owner the install gives it: server.json
// stays root's, and the state, the secrets, the hub's key and the relay
// pairing are the rookery account's. Docker mode's services run as root.
func (r *restoreRun) own(name, path string) error {
	if name == "etc/server.json" || r.o.Server.Install != nil && r.o.Server.Install.Docker {
		return nil
	}
	if r.o.Chown != nil {
		return r.o.Chown(path)
	}
	u, err := user.Lookup(config.Account)
	if err != nil {
		return nil // no rookery account here: root alone reads it
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return os.Chown(path, uid, gid)
}

// undo puts back what it replaced and starts the server again.
func (r *restoreRun) undo(ctx context.Context, cause error) error {
	ctx = context.WithoutCancel(ctx)
	if r.dbPrevious != "" {
		if d, err := r.database(); err != nil {
			r.log("error", fmt.Sprintf("cannot put the database back: %v", err))
		} else if err := dbdump.Restore(ctx, d, r.dbPrevious); err != nil {
			r.log("error", fmt.Sprintf("cannot put the database back: %v", err))
		}
	}
	for i := len(r.replaced) - 1; i >= 0; i-- {
		x := r.replaced[i]
		_ = os.Remove(x.dest)
		if x.existed {
			if err := copyFile(x.prev, x.dest, 0o600); err != nil {
				r.log("error", fmt.Sprintf("cannot put %s back: %v", x.dest, err))
			}
		}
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
// archive's admin and identity settings.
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
