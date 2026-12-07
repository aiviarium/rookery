package serverfacet_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serverfacet"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

func code(err error) status.Code {
	var se *session.Error
	if errors.As(err, &se) {
		return se.Code
	}
	return status.OK
}

func put(t *testing.T, p, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

type world struct {
	e   *testenv.Env
	who testenv.Actor
	dir string
	c   *node.Node
}

func newWorld(t *testing.T) (*world, func(*testing.T) (map[string]any, io.Reader, error)) {
	return newWorldWith(t, nil)
}

// newWorldWith makes the world after edit has changed the backup's settings.
func newWorldWith(t *testing.T, edit func(*facet.Backup)) (*world, func(*testing.T) (map[string]any, io.Reader, error)) {
	e := testenv.New(t)
	dir := t.TempDir()
	st := statetest.New(t)
	for _, n := range []string{"forge", "anvil"} {
		if _, err := st.Hosts().Create(e.Ctx, rk.Host{Name: n, Type: rk.HostManaged}); err != nil {
			t.Fatal(err)
		}
	}
	w := &world{e: e, dir: dir}
	b := &facet.Backup{
		ServerFile:    put(t, filepath.Join(dir, "etc", "server.json"), `{"dataDir":"/d"}`),
		SecretKeyFile: put(t, filepath.Join(dir, "secrets", "seal.key"), "seal-key-bytes"),
		BootstrapFile: put(t, filepath.Join(dir, "secrets", "hub-bootstrap"), "bootstrap"),
		HubKeyFile:    put(t, filepath.Join(dir, "hub", "selfsigned.key"), "hub-key"),
		MeshCerts:     []string{put(t, filepath.Join(dir, "mesh", "online.crt"), "online cert"), filepath.Join(dir, "mesh", "offline.crt")},
		OfflineCAKey:  put(t, filepath.Join(dir, "secrets", install.OfflineCAKeyFile), "offline-ca-key"),
		BackupsDir:    filepath.Join(dir, "backups"),
	}
	if edit != nil {
		edit(b)
	}
	f, err := serverfacet.Build(facet.Deps{State: st, StateDir: filepath.Join(dir, "serve"), Backup: b, Caller: w.who.Get})
	if err != nil {
		t.Fatal(err)
	}
	c := e.Direct(f)
	w.c = c
	call := func(t *testing.T) (map[string]any, io.Reader, error) {
		cc, err := c.Open(e.Ctx, serverfacet.Name, "Server.backup", nil, nil)
		if err != nil {
			return nil, nil, err
		}
		res, err := cc.Response(e.Ctx)
		if err != nil {
			return nil, nil, err
		}
		r, err := testenv.Types(c, serverfacet.Name).Fields("ServerBackup", res)
		if err != nil {
			t.Fatal(err)
		}
		return r, cc.Reader(uint64(r["data"].(value.Token))), nil
	}
	return w, call
}

func TestBackupArchive(t *testing.T) {
	w, call := newWorld(t)
	w.who.Set(rk.Actor{Principal: "local", Local: true})
	r, rd, err := call(t)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(rd)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(raw); !bytes.Equal(sum[:], r["sha256"].([]byte)) || uint64(len(raw)) != r["size"].(uint64) {
		t.Fatal("the response's sha256 or size is not the archive's")
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name], _ = io.ReadAll(tr)
	}
	var m serverfacet.Manifest
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"secrets/seal.key": "seal-key-bytes", "secrets/hub-bootstrap": "bootstrap", "etc/server.json": `{"dataDir":"/d"}`,
		"hub/selfsigned.key": "hub-key", "mesh/ca/online.crt": "online cert", backup.OfflineCAKeyName: "offline-ca-key"}
	if len(m.Files) != len(want)+1 || len(files) != len(m.Files)+1 {
		t.Fatalf("manifest %+v, archive holds %d files", m.Files, len(files))
	}
	for _, f := range m.Files {
		data, ok := files[f.Path]
		if !ok {
			t.Fatalf("%s is in the manifest, not the archive", f.Path)
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != f.SHA256 || int64(len(data)) != f.Size {
			t.Fatalf("%s does not match the manifest", f.Path)
		}
		if f.Path != "state/rookery.db" && string(data) != want[f.Path] {
			t.Fatalf("%s: %q", f.Path, data)
		}
	}
	if len(m.Skipped) != 1 || m.Skipped[0].Path != "mesh/ca/offline.crt" || len(m.Excluded) == 0 {
		t.Fatalf("skipped %+v, excluded %v", m.Skipped, m.Excluded)
	}
	if !m.OfflineCA {
		t.Fatal("the manifest does not record the offline CA key")
	}
	// The snapshot is a database that opens and has the hosts.
	db := filepath.Join(t.TempDir(), "rookery.db")
	put(t, db, string(files["state/rookery.db"]))
	s := statetest.NewAt(t, db)
	page, err := s.Hosts().List(w.e.Ctx, rk.HostQuery{})
	if err != nil || len(page.Hosts) != 2 {
		t.Fatalf("the snapshot's hosts: %+v, %v", page, err)
	}
	// Nothing is left in the build directory.
	if left, _ := filepath.Glob(filepath.Join(w.dir, "serve", "backup-*")); len(left) > 0 {
		// The server removes it when the call ends, which can be a moment after the stream.
		w.e.Eventually("the build directory is removed", func() bool {
			left, _ = filepath.Glob(filepath.Join(w.dir, "serve", "backup-*"))
			return len(left) == 0
		})
	}
}

func TestBackupMethodsAreForAdminsOnly(t *testing.T) {
	w, _ := newWorld(t)
	w.who.Set(rk.Actor{Principal: testenv.MemberPrincipal, Groups: []string{testenv.MemberGroup}})
	ty := testenv.Types(w.c, serverfacet.Name)
	calls := map[string]any{
		"Server.backups":        nil,
		"Server.downloadBackup": ty.MustStruct("DownloadBackupInput", map[string]any{"name": "rookery-backup-20260101T000000Z.tar.gz"}),
		"Server.uploadBackup":   ty.MustStruct("BackupPut", map[string]any{"name": "rookery-backup-20260101T000000Z.tar.gz", "size": uint64(1), "data": value.Token(1)}),
		"Server.restore":        "rookery-backup-20260101T000000Z.tar.gz",
		"Server.restoreHere":    "rookery-backup-20260101T000000Z.tar.gz",
	}
	for m, in := range calls {
		cc, err := w.c.Open(w.e.Ctx, serverfacet.Name, m, in, nil)
		if err == nil {
			_, err = cc.Response(w.e.Ctx)
		}
		if code(err) != status.PermissionDenied {
			t.Fatalf("%s: %v", m, err)
		}
	}
}

// A server that still runs an earlier release's identity stack says that
// the stack's database is not in its backup.
func TestBackupSaysALegacyIdentityStackIsNotInIt(t *testing.T) {
	w, call := newWorldWith(t, func(b *facet.Backup) { b.LegacyIdentity = true })
	w.who.Set(rk.Actor{Principal: "local", Local: true})
	_, rd, err := call(t)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(rd)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var m serverfacet.Manifest
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		if strings.HasPrefix(h.Name, "identity/") {
			t.Fatalf("the archive holds %s", h.Name)
		}
		if h.Name == "manifest.json" {
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(m.Skipped) == 0 || m.Skipped[0].Path != "identity/" {
		t.Fatalf("skipped %+v", m.Skipped)
	}
}

func TestBackupIsForAdminsOnly(t *testing.T) {
	w, call := newWorld(t)
	for name, a := range map[string]rk.Actor{
		"member": {Principal: testenv.MemberPrincipal, Groups: []string{testenv.MemberGroup}},
		"ops":    {Principal: testenv.MemberPrincipal, Groups: []string{"ops"}},
		"nobody": {Principal: testenv.NobodyPrincipal},
	} {
		w.who.Set(a)
		if _, _, err := call(t); code(err) != status.PermissionDenied {
			t.Fatalf("%s: %v", name, err)
		}
	}
	w.who.Set(rk.Actor{Principal: testenv.AdminPrincipal, Groups: []string{testenv.AdminGroup}})
	if _, _, err := call(t); err != nil {
		t.Fatalf("an admin: %v", err)
	}
}
