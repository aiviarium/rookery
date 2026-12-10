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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/config"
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
	db, err := sql.Open("sqlite", path)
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
	for _, table := range []string{"storage (namespace TEXT, key TEXT)", "entities (id BLOB)", "blobs (id BLOB)"} {
		if _, err := db.Exec("CREATE TABLE " + table); err != nil {
			t.Fatal(err)
		}
	}
	if hosts {
		if _, err := db.Exec("INSERT INTO storage (namespace, key) VALUES ('rookery', 'records/hosts/00')"); err != nil {
			t.Fatal(err)
		}
	}
}

// makeArchive writes a server backup into dir and answers its path.
func makeArchive(t *testing.T, dir string) string {
	t.Helper()
	return makeArchiveWith(t, dir, archiveFiles{})
}

// archiveFiles says what an archive holds besides the required files.
type archiveFiles struct {
	// legacyIdentity is a server that still runs an earlier release's
	// identity stack.
	legacyIdentity bool
	// relay puts the server's pairing with its relay in the archive.
	relay bool
}

func makeArchiveWith(t *testing.T, dir string, f archiveFiles) string {
	t.Helper()
	current := filepath.Join(dir, "current")
	db := filepath.Join(dir, "state.db")
	makeState(t, db, 1, true)
	o := backup.Options{
		State:          snapshot{src: db},
		ServerFile:     write(t, filepath.Join(current, "etc", "server.json"), `{"dataDir":"`+dir+`"}`),
		SecretKeyFile:  write(t, filepath.Join(current, "secrets", "seal.key"), "seal-key"),
		BootstrapFile:  write(t, filepath.Join(current, "secrets", "hub-bootstrap"), "bootstrap"),
		HubKeyFile:     write(t, filepath.Join(current, "hub", "selfsigned.key"), "hub-key"),
		Version:        "test",
		LegacyIdentity: f.legacyIdentity,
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
func install(t *testing.T, dir string) (*config.Server, map[string]string) {
	t.Helper()
	state := config.StoreFile(dir)
	makeState(t, state, 1, false)
	old := map[string]string{
		"state":       string(must(t, state)),
		"seal":        "old-seal",
		"server.json": "old-server-json",
	}
	write(t, filepath.Join(config.SecretsDir(dir), "seal.key"), old["seal"])
	write(t, filepath.Join(dir, "etc", "server.json"), old["server.json"])
	write(t, filepath.Join(config.HubDir(dir), "selfsigned.key"), "old-hub-key")
	c := &config.Server{DataDir: dir, SecretKeyFile: filepath.Join(config.SecretsDir(dir), "seal.key")}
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
	archive := makeArchive(t, dir)
	c, _ := install(t, dir)
	o := opts(c)
	o.Force = true
	if err := backup.Restore(context.Background(), o, archive); err != nil {
		t.Fatal(err)
	}
	if got := string(must(t, filepath.Join(config.SecretsDir(dir), "seal.key"))); got != "seal-key" {
		t.Fatalf("seal key %q", got)
	}
	if got := string(must(t, filepath.Join(config.HubDir(dir), "selfsigned.key"))); got != "hub-key" {
		t.Fatalf("hub key %q", got)
	}
	v, err := stateVersion(config.StoreFile(dir))
	if err != nil || v != 1 {
		t.Fatalf("state version %d, %v", v, err)
	}
	sys := o.System.(*fakeSystem)
	if sys.index("systemctl stop") < 0 || sys.index("systemctl start") < 0 || sys.index("systemctl stop") > sys.index("systemctl start") {
		t.Fatalf("commands: %v", sys.calls)
	}
}

// An earlier release's archive holds the mesh's CA and offline key, which
// a restore skips; the relay pairing it holds, written by root then, goes
// back to the rookery account as the install gives it
// (rookery.network.mesh_leftovers.restore_without_mesh).
func TestRestoreSkipsTheMeshAndOwnsTheRest(t *testing.T) {
	dir := t.TempDir()
	archive := makeArchiveWith(t, dir, archiveFiles{relay: true})
	files := readArchive(t, archive)
	m := manifestOf(t, files)
	for name, data := range map[string][]byte{
		"mesh/ca/offline.crt":   []byte("made-up offline CA"),
		"mesh/online.crt":       []byte("made-up online cert"),
		backup.OfflineCAKeyName: []byte("made-up offline key"),
	} {
		m.Files = append(m.Files, backup.ManifestFile{Path: name, Size: int64(len(data)), SHA256: sum(data)})
		files[name] = data
	}
	m.OfflineCA = true
	files[backup.ManifestName], _ = json.Marshal(m)
	writeTar(t, archive, files)

	c, _ := install(t, dir)
	o := opts(c)
	o.Force = true
	var owned []string
	o.Chown = func(path string) error {
		owned = append(owned, strings.TrimSuffix(filepath.Base(path), ".restore"))
		return nil
	}
	var logged []string
	o.Log = func(level, text string) { logged = append(logged, text) }
	if err := backup.Restore(context.Background(), o, archive); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, "mesh"), filepath.Join(config.SecretsDir(dir), "mesh-offline-ca.key")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("the restore put %s back: %v", p, err)
		}
	}
	for _, want := range []string{"relay.json", "seal.key", "store.db", "selfsigned.key"} {
		if !slices.Contains(owned, want) {
			t.Fatalf("the restore did not give %s to the rookery account: %v", want, owned)
		}
	}
	if slices.Contains(owned, "server.json") {
		t.Fatalf("the restore gave server.json away: %v", owned)
	}
	if !slices.ContainsFunc(logged, func(l string) bool { return strings.Contains(l, "skipped mesh/ca/offline.crt") }) {
		t.Fatalf("the log does not say the mesh was skipped: %v", logged)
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
	archive := makeArchive(t, dir)
	c, _ := install(t, dir)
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
	archive := makeArchive(t, dir)
	c, _ := install(t, dir)
	// The install holds a host already.
	addHost(t, config.StoreFile(dir))
	o := opts(c)
	if err := backup.Restore(context.Background(), o, archive); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err %v", err)
	}
}

func TestRestoreRefusesABadChecksum(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.tar.gz")
	files := map[string]string{"state/store.db": "", "secrets/seal.key": "abc", "etc/server.json": "{}", "hub/selfsigned.key": "key"}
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
	c, _ := install(t, dir)
	o := opts(c)
	o.Force = true
	if err := backup.Restore(context.Background(), o, path); err == nil || !strings.Contains(err.Error(), "does not match its manifest") {
		t.Fatalf("err %v", err)
	}
}

// An archive of a release before the one backend is refused, saying to
// install afresh (rookery.setup.upgrade.no_earlier_store).
func TestRestoreRefusesAnEarlierStore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "earlier.tar.gz")
	files := map[string]string{"state/rookery.db": "", "secrets/seal.key": "abc", "etc/server.json": "{}", "hub/selfsigned.key": "key"}
	var list []backup.ManifestFile
	for name, text := range files {
		list = append(list, backup.ManifestFile{Path: name, SHA256: sum([]byte(text)), Size: int64(len(text))})
	}
	writeArchive(t, path, backup.Manifest{Version: backup.Version, Files: list}, files)
	c, _ := install(t, dir)
	o := opts(c)
	o.Force = true
	if err := backup.Restore(context.Background(), o, path); err == nil || !strings.Contains(err.Error(), "install the server afresh") {
		t.Fatalf("err %v", err)
	}
}

func TestRestoreRollsBackWhenTheServerDoesNotComeUp(t *testing.T) {
	dir := t.TempDir()
	archive := makeArchive(t, dir)
	c, old := install(t, dir)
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
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO storage (namespace, key) VALUES ('rookery', 'records/hosts/01')"); err != nil {
		t.Fatal(err)
	}
}

func stateVersion(path string) (int, error) {
	db, err := sql.Open("sqlite", path)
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
	replaceInArchive(t, path, "state/store.db", b)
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

// A server that still runs an earlier release's identity stack says in
// its backup that the stack's database is not in it.
func TestBackupSaysALegacyIdentityStackIsNotInIt(t *testing.T) {
	dir := t.TempDir()
	files := readArchive(t, makeArchiveWith(t, dir, archiveFiles{legacyIdentity: true}))
	m := manifestOf(t, files)
	if !slices.ContainsFunc(m.Skipped, func(s backup.Skipped) bool { return s.Path == "identity/" }) {
		t.Fatalf("the manifest's skipped files: %+v", m.Skipped)
	}
	for name := range files {
		if strings.HasPrefix(name, "identity/") {
			t.Fatalf("the archive holds %s", name)
		}
	}
	other := readArchive(t, makeArchiveWith(t, t.TempDir(), archiveFiles{}))
	if m := manifestOf(t, other); slices.ContainsFunc(m.Skipped, func(s backup.Skipped) bool { return s.Path == "identity/" }) {
		t.Fatalf("an install without the stack skips %+v", m.Skipped)
	}
}

// An archive of an earlier release holds the identity stack's database,
// which the built-in issuer cannot take: the restore says so before it
// changes anything.
func TestRestoreRefusesAnEarlierReleasesIdentityDump(t *testing.T) {
	dir := t.TempDir()
	archive := makeArchive(t, dir)
	files := readArchive(t, archive)
	m := manifestOf(t, files)
	dump := []byte("made-up identity dump")
	m.Files = append(m.Files, backup.ManifestFile{Path: "identity/zitadel.dump", Size: int64(len(dump)), SHA256: sum(dump)})
	files["identity/zitadel.dump"] = dump
	files[backup.ManifestName], _ = json.Marshal(m)
	writeTar(t, archive, files)

	c, old := install(t, dir)
	o := opts(c)
	o.Force = true
	err := backup.Restore(context.Background(), o, archive)
	if err == nil || !strings.Contains(err.Error(), "earlier release's identity stack") {
		t.Fatalf("err %v", err)
	}
	if got := string(must(t, filepath.Join(config.SecretsDir(dir), "seal.key"))); got != old["seal"] {
		t.Fatalf("the restore changed the seal key to %q", got)
	}
	if calls := o.System.(*fakeSystem).calls; len(calls) != 0 {
		t.Fatalf("the restore changed something first: %v", calls)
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
	c, _ := install(t, dir)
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
