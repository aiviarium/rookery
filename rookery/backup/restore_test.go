package backup_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/config"
	rkinstall "github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
)

type fakeSystem struct {
	calls []string
}

func (f *fakeSystem) Run(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if name == "systemctl" {
		return []byte("active"), nil
	}
	if name == "docker" {
		for _, a := range args {
			switch a {
			case "pg_dump":
				return []byte("identity-dump-bytes"), nil
			case "pg_restore":
				if stdin != nil {
					_, _ = io.Copy(io.Discard, stdin)
				}
				return nil, nil
			case "psql":
				return nil, nil
			}
		}
	}
	return nil, fmt.Errorf("unexpected command: %s", line)
}

func (f *fakeSystem) index(sub string) int {
	for i, c := range f.calls {
		if strings.Contains(c, sub) {
			return i
		}
	}
	return -1
}

// snapshot writes a state file with a schema version and, when hosts is
// set, one host.
type snapshot struct {
	src string
}

func (s snapshot) Snapshot(ctx context.Context, out string) error {
	b, err := os.ReadFile(s.src)
	if err != nil {
		return err
	}
	return os.WriteFile(out, b, 0o600)
}

func makeState(t *testing.T, path string, version int, hosts bool) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE schema_migrations (version INTEGER, name TEXT, applied_at INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, 'test', 0)", version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE hosts (id BLOB)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE hub_links (id BLOB)"); err != nil {
		t.Fatal(err)
	}
	if hosts {
		if _, err := db.Exec("INSERT INTO hosts (id) VALUES (x'00')"); err != nil {
			t.Fatal(err)
		}
	}
}

// makeArchive writes a server backup into dir and answers its path.
func makeArchive(t *testing.T, dir string, identity bool) string {
	t.Helper()
	return makeArchiveWith(t, dir, archiveFiles{identity: identity})
}

// archiveFiles says what an archive holds besides the required files.
type archiveFiles struct {
	identity bool
	// offlineCAKey and offlineCACert are files to put in the archive,
	// as a single-machine install's key and the mesh's offline CA.
	offlineCAKey, offlineCACert string
	// relay puts the server's pairing with its relay in the archive.
	relay bool
}

func makeArchiveWith(t *testing.T, dir string, f archiveFiles) string {
	t.Helper()
	current := filepath.Join(dir, "current")
	db := filepath.Join(dir, "state.db")
	makeState(t, db, 1, true)
	certs := []string{write(t, filepath.Join(current, "mesh", "online.crt"), "online")}
	if f.offlineCACert != "" {
		certs = append(certs, write(t, filepath.Join(current, "mesh", "offline.crt"), string(must(t, f.offlineCACert))))
	}
	o := backup.Options{
		State:         snapshot{src: db},
		ServerFile:    write(t, filepath.Join(current, "etc", "server.json"), `{"dataDir":"`+dir+`"}`),
		SecretKeyFile: write(t, filepath.Join(current, "secrets", "seal.key"), "seal-key"),
		BootstrapFile: write(t, filepath.Join(current, "secrets", "hub-bootstrap"), "bootstrap"),
		HubKeyFile:    write(t, filepath.Join(current, "hub", "selfsigned.key"), "hub-key"),
		MeshCerts:     certs,
		System:        &fakeSystem{},
		Version:       "test",
	}
	if f.identity {
		o.Identity = &backup.Identity{Container: "rookery-postgres", Database: "zitadel",
			Files: []string{write(t, filepath.Join(current, "secrets", "zitadel-masterkey"), "masterkey")}}
	}
	if f.offlineCAKey != "" {
		o.OfflineCAKey = write(t, filepath.Join(current, "secrets", rkinstall.OfflineCAKeyFile), string(must(t, f.offlineCAKey)))
	}
	if f.relay {
		o.RelayFile = write(t, filepath.Join(current, "etc", "relay.json"), `{"address":"198.51.100.7","credential":"made-up-credential"}`)
		if err := os.Chmod(o.RelayFile, 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		o.RelayFile = filepath.Join(current, "etc", "relay.json")
	}
	out := filepath.Join(dir, "archive.tar.gz")
	if _, err := backup.Create(context.Background(), o, out); err != nil {
		t.Fatal(err)
	}
	return out
}

// caFiles makes a mesh CA and answers its certificate and key files.
func caFiles(t *testing.T, dir, name string) (cert, key string) {
	t.Helper()
	ca, err := pki.NewCA("rookery-offline-"+name, []string{"offline"}, []netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return write(t, filepath.Join(dir, name+".crt"), string(ca.CertPEM())),
		write(t, filepath.Join(dir, name+".key"), string(ca.KeyPEM()))
}

// singleInstall writes the offline CA's key and certificate a
// single-machine install keeps, so a restore sees one.
func singleInstall(t *testing.T, dir, cert, key string) {
	t.Helper()
	write(t, filepath.Join(dir, "mesh", "ca", "offline.crt"), string(must(t, cert)))
	write(t, rkinstall.OfflineCAKeyPath(dir), string(must(t, key)))
}

func write(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// install is a server's directories with the files a restore replaces.
func install(t *testing.T, dir string, identity bool) (*config.Server, map[string]string) {
	t.Helper()
	state := config.StateFile(dir)
	makeState(t, state, 1, false)
	old := map[string]string{
		"state":       string(must(t, state)),
		"seal":        "old-seal",
		"server.json": "old-server-json",
	}
	write(t, filepath.Join(config.SecretsDir(dir), "seal.key"), old["seal"])
	write(t, filepath.Join(dir, "etc", "server.json"), old["server.json"])
	write(t, filepath.Join(config.HubDir(dir), "selfsigned.key"), "old-hub-key")
	c := &config.Server{DataDir: dir, SecretKeyFile: filepath.Join(config.SecretsDir(dir), "seal.key"), Zitadel: nil}
	if identity {
		c.Zitadel = &config.Zitadel{OrgID: "org", ProjectID: "project", KeyFile: filepath.Join(config.SecretsDir(dir), "zitadel-users-key")}
	}
	return c, old
}

func must(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func opts(c *config.Server) backup.RestoreOptions {
	return backup.RestoreOptions{Server: c, ServerFile: filepath.Join(c.DataDir, "etc", "server.json"),
		EtcDir: c.DataDir, NewestSchema: 3, System: &fakeSystem{}, Version: "test",
		Healthy: func(context.Context) error { return nil }}
}

func TestRestorePutsTheArchiveBack(t *testing.T) {
	dir := t.TempDir()
	archive := makeArchive(t, dir, true)
	c, _ := install(t, dir, true)
	o := opts(c)
	o.Force = true
	if err := backup.Restore(context.Background(), o, archive); err != nil {
		t.Fatal(err)
	}
	if got := string(must(t, filepath.Join(config.SecretsDir(dir), "seal.key"))); got != "seal-key" {
		t.Fatalf("seal key %q", got)
	}
	if got := string(must(t, filepath.Join(config.SecretsDir(dir), "zitadel-masterkey"))); got != "masterkey" {
		t.Fatalf("identity file %q", got)
	}
	if got := string(must(t, filepath.Join(config.HubDir(dir), "selfsigned.key"))); got != "hub-key" {
		t.Fatalf("hub key %q", got)
	}
	v, err := stateVersion(config.StateFile(dir))
	if err != nil || v != 1 {
		t.Fatalf("state version %d, %v", v, err)
	}
	sys := o.System.(*fakeSystem)
	if sys.index("systemctl stop") < 0 || sys.index("systemctl start") < 0 || sys.index("pg_restore") < 0 {
		t.Fatalf("commands: %v", sys.calls)
	}
	if sys.index("systemctl stop") > sys.index("pg_restore") {
		t.Fatal("the server was stopped after the identity database was replaced")
	}
}

// The offline CA's key goes in only when this machine keeps one, and it
// is as private as the archive's other secrets.
func TestArchiveHoldsTheOfflineCAKeyOnlyWhenItIsHere(t *testing.T) {
	dir := t.TempDir()
	cert, key := caFiles(t, dir, "a")
	with := makeArchiveWith(t, dir, archiveFiles{offlineCAKey: key, offlineCACert: cert})
	files := readArchive(t, with)
	if m := manifestOf(t, files); !m.OfflineCA {
		t.Fatalf("the manifest does not record the offline CA: %+v", m)
	}
	if _, ok := files[backup.OfflineCAKeyName]; !ok {
		t.Fatalf("the archive holds no %s", backup.OfflineCAKeyName)
	}
	if fi, err := os.Stat(with); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the archive's mode: %v", err)
	}
	if mode := tarMode(t, with, backup.OfflineCAKeyName); mode != 0o600 {
		t.Fatalf("the key's mode in the archive: %o", mode)
	}
	other := t.TempDir()
	without := makeArchiveWith(t, other, archiveFiles{})
	files = readArchive(t, without)
	if m := manifestOf(t, files); m.OfflineCA {
		t.Fatalf("the manifest records an offline CA that is not there: %+v", m)
	}
	if _, ok := files[backup.OfflineCAKeyName]; ok {
		t.Fatalf("the archive holds %s without one", backup.OfflineCAKeyName)
	}
}

// A single-machine install's key goes back where it was, even over one
// this machine had for another CA.
func TestRestorePutsTheOfflineCAKeyBack(t *testing.T) {
	dir := t.TempDir()
	aCert, aKey := caFiles(t, dir, "a")
	bCert, bKey := caFiles(t, dir, "b")
	singleInstall(t, dir, bCert, bKey)
	archive := makeArchiveWith(t, dir, archiveFiles{offlineCAKey: aKey, offlineCACert: aCert})
	c, _ := install(t, dir, false)
	o := opts(c)
	o.Force = true
	if err := backup.Restore(context.Background(), o, archive); err != nil {
		t.Fatal(err)
	}
	if got := string(must(t, rkinstall.OfflineCAKeyPath(dir))); got != string(must(t, aKey)) {
		t.Fatalf("the key is not the archive's: %q", got)
	}
	if fi, err := os.Stat(rkinstall.OfflineCAKeyPath(dir)); err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("the key's mode: %v %v", fi.Mode(), err)
	}
}

// A backup without the key is refused on a single-machine install whose
// CA is another's, before anything changes.
func TestRestoreRefusesAKeyForAnotherCA(t *testing.T) {
	dir := t.TempDir()
	aCert, aKey := caFiles(t, dir, "a")
	bCert, _ := caFiles(t, dir, "b")
	singleInstall(t, dir, aCert, aKey)
	archive := makeArchiveWith(t, dir, archiveFiles{offlineCACert: bCert})
	c, _ := install(t, dir, false)
	o := opts(c)
	o.Force = true
	err := backup.Restore(context.Background(), o, archive)
	if err == nil || !strings.Contains(err.Error(), "this backup has no offline CA key") {
		t.Fatalf("err %v", err)
	}
	if calls := o.System.(*fakeSystem).calls; len(calls) != 0 {
		t.Fatalf("the restore changed something first: %v", calls)
	}
}

// --offline-ca gives the key for an archive without one, and is held to
// the restored CA.
func TestRestoreOfflineCAFlag(t *testing.T) {
	dir := t.TempDir()
	aCert, aKey := caFiles(t, dir, "a")
	bCert, bKey := caFiles(t, dir, "b")
	singleInstall(t, dir, aCert, aKey)
	archive := makeArchiveWith(t, dir, archiveFiles{offlineCACert: bCert})
	c, _ := install(t, dir, false)
	o := opts(c)
	o.Force = true
	o.OfflineCAKey = aKey
	if err := backup.Restore(context.Background(), o, archive); err == nil || !strings.Contains(err.Error(), "is not the key of the restored mesh CA") {
		t.Fatalf("err %v", err)
	}
	o.OfflineCAKey = bKey
	if err := backup.Restore(context.Background(), o, archive); err != nil {
		t.Fatal(err)
	}
	if got := string(must(t, rkinstall.OfflineCAKeyPath(dir))); got != string(must(t, bKey)) {
		t.Fatalf("the key is not the one given: %q", got)
	}
}

func tarMode(t *testing.T, path, name string) os.FileMode {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			t.Fatalf("%s is not in %s", name, path)
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == name {
			return os.FileMode(h.Mode)
		}
	}
}

func TestRestoreRefusesANewerSchema(t *testing.T) {
	dir := t.TempDir()
	archive := makeArchive(t, dir, false)
	c, _ := install(t, dir, false)
	o := opts(c)
	// Patch the archive's state to a newer schema.
	rewriteState(t, archive, 9999)
	o.Force = true
	if err := backup.Restore(context.Background(), o, archive); err == nil || !strings.Contains(err.Error(), "newer rookery") {
		t.Fatalf("err %v", err)
	}
}

func TestRestoreRefusesDataWithoutForce(t *testing.T) {
	dir := t.TempDir()
	archive := makeArchive(t, dir, false)
	c, _ := install(t, dir, false)
	// The install holds a host already.
	addHost(t, config.StateFile(dir))
	o := opts(c)
	if err := backup.Restore(context.Background(), o, archive); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err %v", err)
	}
}

func TestRestoreRefusesABadChecksum(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.tar.gz")
	files := map[string]string{"state/rookery.db": "", "secrets/seal.key": "abc", "etc/server.json": "{}", "hub/selfsigned.key": "key"}
	var list []backup.ManifestFile
	for name, text := range files {
		list = append(list, backup.ManifestFile{Path: name, SHA256: sum([]byte(text)), Size: int64(len(text))})
	}
	for i := range list {
		if list[i].Path == "secrets/seal.key" {
			list[i].SHA256 = strings.Repeat("0", 64)
		}
	}
	writeArchive(t, path, backup.Manifest{Version: backup.Version, Files: list}, files)
	c, _ := install(t, dir, false)
	o := opts(c)
	o.Force = true
	if err := backup.Restore(context.Background(), o, path); err == nil || !strings.Contains(err.Error(), "does not match its manifest") {
		t.Fatalf("err %v", err)
	}
}

func TestRestoreRollsBackWhenTheServerDoesNotComeUp(t *testing.T) {
	dir := t.TempDir()
	archive := makeArchive(t, dir, false)
	c, old := install(t, dir, false)
	o := opts(c)
	o.Force = true
	o.HealthTimeout, o.HealthEvery = 50*time.Millisecond, 10*time.Millisecond
	o.Healthy = func(context.Context) error { return errors.New("not healthy") }
	if err := backup.Restore(context.Background(), o, archive); err == nil || !strings.Contains(err.Error(), "the files before were put back") {
		t.Fatalf("err %v", err)
	}
	if got := string(must(t, filepath.Join(config.SecretsDir(dir), "seal.key"))); got != old["seal"] {
		t.Fatalf("the seal key was not put back: %q", got)
	}
	if got := string(must(t, filepath.Join(dir, "etc", "server.json"))); got != old["server.json"] {
		t.Fatalf("server.json was not put back: %q", got)
	}
}

func addHost(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO hosts (id) VALUES (x'01')"); err != nil {
		t.Fatal(err)
	}
}

func stateVersion(path string) (int, error) {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var v sql.NullInt64
	err = db.QueryRow("SELECT MAX(version) FROM schema_migrations").Scan(&v)
	return int(v.Int64), err
}

// rewriteState replaces the archive's state database with one of another
// schema version.
func rewriteState(t *testing.T, path string, version int) {
	t.Helper()
	dir := t.TempDir()
	db := filepath.Join(dir, "state.db")
	makeState(t, db, version, true)
	b := must(t, db)
	replaceInArchive(t, path, "state/rookery.db", b)
}

// replaceInArchive rewrites one file in an archive, with its manifest
// entry.
func replaceInArchive(t *testing.T, path, name string, data []byte) {
	t.Helper()
	files := readArchive(t, path)
	manifest := manifestOf(t, files)
	replace := func(list []backup.ManifestFile) {
		for i := range list {
			if list[i].Path == name {
				list[i].Size = int64(len(data))
				list[i].SHA256 = sum(data)
			}
		}
	}
	replace(manifest.Files)
	files[name] = data
	b, _ := json.Marshal(manifest)
	files[backup.ManifestName] = b
	writeTar(t, path, files)
}

func readArchive(t *testing.T, path string) map[string][]byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	out := map[string][]byte{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out[h.Name], _ = io.ReadAll(tr)
	}
}

func manifestOf(t *testing.T, files map[string][]byte) backup.Manifest {
	t.Helper()
	var m backup.Manifest
	if err := json.Unmarshal(files[backup.ManifestName], &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// writeArchive writes a tar.gz with a manifest and named files.
func writeArchive(t *testing.T, path string, m backup.Manifest, files map[string]string) {
	t.Helper()
	raw := map[string][]byte{}
	for k, v := range files {
		raw[k] = []byte(v)
	}
	b, _ := json.Marshal(m)
	raw[backup.ManifestName] = b
	writeTar(t, path, raw)
}

func writeTar(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return fmt.Sprintf("%x", h)
}

// A Docker project's tools reach Postgres over the project's network and
// read the password from its file, never from argv; a host install's use
// the container.
func TestIdentityCommand(t *testing.T) {
	id := &backup.Identity{Host: "postgres", PasswordFile: "/var/lib/rookery/secrets/postgres-password", Database: "zitadel"}
	name, args := id.Command(false, "pg_dump", "-Fc", "-U", "postgres", "zitadel")
	if name != "sh" || len(args) != 9 || args[0] != "-c" ||
		args[1] != `PGPASSWORD="$(cat '/var/lib/rookery/secrets/postgres-password')" exec "$0" "$@"` ||
		args[2] != "pg_dump" || args[3] != "-h" || args[4] != "postgres" || args[5] != "-Fc" || args[6] != "-U" || args[8] != "zitadel" {
		t.Fatalf("the network command is %s %v", name, args)
	}
	for _, a := range append([]string{name}, args...) {
		if strings.Contains(a, "Rk-") || strings.Contains(a, "password=") {
			t.Fatalf("a password is in argv: %v", args)
		}
	}
	id = &backup.Identity{Container: "rookery-postgres"}
	name, args = id.Command(true, "pg_restore", "-U", "postgres", "-d", "zitadel")
	if name != "docker" || strings.Join(args, " ") != "exec -i rookery-postgres pg_restore -U postgres -d zitadel" {
		t.Fatalf("the container command is %s %v", name, args)
	}
}

// A server restored from a backup keeps its relay: the pairing, with its
// credential, goes in the archive and back, as private as the rest.
func TestBackupKeepsTheRelay(t *testing.T) {
	dir := t.TempDir()
	archive := makeArchiveWith(t, dir, archiveFiles{relay: true})
	files := readArchive(t, archive)
	if _, ok := files[backup.RelayFileName]; !ok {
		t.Fatalf("the archive holds no %s", backup.RelayFileName)
	}
	if mode := tarMode(t, archive, backup.RelayFileName); mode != 0o600 {
		t.Fatalf("the pairing's mode in the archive: %o", mode)
	}
	c, _ := install(t, dir, false)
	o := opts(c)
	o.Force = true
	if err := backup.Restore(context.Background(), o, archive); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(o.EtcDir, "relay.json")
	if got := string(must(t, p)); !strings.Contains(got, "made-up-credential") {
		t.Fatalf("the restored pairing %q", got)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the restored pairing's mode: %v %v", fi.Mode(), err)
	}
	// Without a relay the archive holds none.
	if _, ok := readArchive(t, makeArchiveWith(t, t.TempDir(), archiveFiles{}))[backup.RelayFileName]; ok {
		t.Fatal("an archive without a relay holds a pairing")
	}
}
