package state_test

import (
	"bytes"
	"context"
	"database/sql"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aiviarium/rookery/platform/plugins"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/state"
	"github.com/aiviarium/rookery/rookery/state/statetest"
)

// What the store kept is there when the file is opened again, and what is
// sealed opens with the same key.
func TestPersistenceAcrossReopen(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	path := filepath.Join(t.TempDir(), "rookery.db")
	a := statetest.NewAt(t, path)
	host, err := a.Hosts().Create(c, rk.Host{Name: "studio", Type: rk.HostNest, Labels: map[string]string{"zone": "b"}})
	must(t, err)
	must(t, a.HubLinks().Put(c, rk.HubLink{Node: "rookery", SecretName: "rk-1", Credential: []byte("link-credential-text")}))
	must(t, a.Grants().Put(c, rk.Grant{Principal: "user:ada", Facet: "rookery.hosts", Level: "use"}))
	_, err = a.Mesh().Allocate(c, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: "h1"}, rk.MeshRange{First: netip.MustParseAddr("10.42.0.1"), Last: netip.MustParseAddr("10.42.0.9")})
	must(t, err)
	job, err := a.Jobs().Enqueue(c, rk.NewJob{Kind: "x.y", Params: rk.Values{"n": int64(2)}})
	must(t, err)
	_, err = a.Storage().Set(c, gkey("k"), rk.Values{"v": "kept"}, nil)
	must(t, err)
	must(t, a.Secrets().Set(c, rk.SecretKey{Namespace: "rookery", Name: "ca"}, []byte("secret-text-in-the-clear"), "node:rookery"))
	_, err = a.Access().Grant(c, rk.ResourceGrant{Resource: "host://ab", Principal: "user:ada", Level: rk.LevelUse})
	must(t, err)
	must(t, a.Access().SetOwner(c, "host://ab", "user:bob"))
	seq, err := a.Audit().Record(c, rk.AuditEntry{Actor: "user:ada", Action: "hosts.add"})
	must(t, err)
	must(t, a.Plugins().Save(c, plugins.Record{ID: "fixture", Version: "1.0.0", Manifest: []byte(`{"id":"fixture"}`), Definition: []byte{0xa0}, Enabled: true}, [][]byte{[]byte("doc")}))
	a.Close()

	// The sealed values are not in the file as they were written.
	raw, err := os.ReadFile(path)
	must(t, err)
	for _, plain := range []string{"link-credential-text", "secret-text-in-the-clear"} {
		if bytes.Contains(raw, []byte(plain)) {
			t.Fatalf("%q is in the file unsealed", plain)
		}
	}

	b := statetest.NewAt(t, path)
	if got, err := b.Hosts().GetByName(c, "studio"); err != nil || got.ID != host.ID || got.Labels["zone"] != "b" {
		t.Fatalf("host: %+v %v", got, err)
	}
	if l, err := b.HubLinks().Get(c, "rookery"); err != nil || string(l.Credential) != "link-credential-text" {
		t.Fatalf("link: %+v %v", l, err)
	}
	if gs, _ := b.Grants().List(c); len(gs) != 1 {
		t.Fatalf("grants: %+v", gs)
	}
	if m, err := b.Mesh().Address(c, rk.MeshOwner{Kind: rk.MeshOwnerHost, ID: "h1"}); err != nil || m.Address != netip.MustParseAddr("10.42.0.1") {
		t.Fatalf("mesh: %+v %v", m, err)
	}
	if j, err := b.Jobs().Get(c, job.ID); err != nil || j.Kind != "x.y" || j.Params["n"] != int64(2) {
		t.Fatalf("job: %+v %v", j, err)
	}
	if e, err := b.Storage().Get(c, gkey("k")); err != nil || e == nil || e.Value.(map[string]any)["v"] != "kept" {
		t.Fatalf("stored: %+v %v", e, err)
	}
	if v, err := b.Secrets().Get(c, rk.SecretKey{Namespace: "rookery", Name: "ca"}); err != nil || string(v) != "secret-text-in-the-clear" {
		t.Fatalf("secret: %q %v", v, err)
	}
	if l, _ := b.Access().Level(c, "user:ada", "host://ab"); l != rk.LevelUse {
		t.Fatalf("access: %v", l)
	}
	if l, _ := b.Access().Level(c, "user:bob", "host://ab"); l != rk.LevelManage {
		t.Fatalf("owner: %v", l)
	}
	if h, _ := b.Audit().Head(c); h != seq {
		t.Fatalf("audit head %d, want %d", h, seq)
	}
	if r, err := b.Plugins().Get(c, "fixture"); err != nil || r.Version != "1.0.0" {
		t.Fatalf("plugin: %+v %v", r, err)
	}
	if docs, _ := b.Plugins().Interfaces(c, "fixture"); len(docs) != 1 {
		t.Fatalf("interfaces: %q", docs)
	}
	// A seq is not used again once the record has been through a restart.
	next, err := b.Audit().Record(c, rk.AuditEntry{Actor: "user:ada", Action: "hosts.remove"})
	must(t, err)
	if next <= seq {
		t.Fatalf("seq %d after %d", next, seq)
	}
}

// A second process on the same file is refused while the first holds it,
// and may open it once the first closed it.
func TestFlockRefusesASecondOpen(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "rookery.db")
	a, err := state.Open(context.Background(), statetest.Options(t, path))
	must(t, err)
	_, err = state.Open(context.Background(), statetest.Options(t, path))
	if err == nil || !strings.Contains(err.Error(), "another rookery serve uses "+path) {
		t.Fatalf("a second open: %v", err)
	}
	a.Close()
	b, err := state.Open(context.Background(), statetest.Options(t, path))
	must(t, err)
	b.Close()
	b.Close() // twice is fine
}

func TestFileModes(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "rookery.db")
	s, err := state.Open(context.Background(), statetest.Options(t, path))
	must(t, err)
	defer s.Close()
	// Writing makes the journal's files exist.
	_, err = s.Hosts().Create(ctx(t), rk.Host{Name: "studio", Type: rk.HostManaged})
	must(t, err)
	for _, p := range []string{path, path + "-wal", path + "-shm", path + ".lock"} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s has mode %v, want 0600", p, fi.Mode().Perm())
		}
	}
}

// What is in the journal when the store closes is in the file, which a
// copy of the file alone then holds whole.
func TestCloseFoldsTheJournalIn(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "rookery.db")
	s := statetest.NewAt(t, path)
	_, err := s.Hosts().Create(ctx(t), rk.Host{Name: "studio", Type: rk.HostManaged})
	must(t, err)
	s.Close()
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() != 0 {
		t.Fatalf("the journal holds %d bytes after Close", fi.Size())
	}
	copyTo := filepath.Join(t.TempDir(), "copy.db")
	raw, err := os.ReadFile(path)
	must(t, err)
	must(t, os.WriteFile(copyTo, raw, 0o600))
	if n := count(t, copyTo, "hosts"); n != 1 {
		t.Fatalf("a copy of the file holds %d hosts, want 1", n)
	}
}

// count opens the database at path on its own and counts a table's rows.
func count(t *testing.T, path, table string) int {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+path+"?mode=ro&immutable=0")
	must(t, err)
	defer db.Close()
	var n int
	must(t, db.QueryRow("SELECT count(*) FROM "+table).Scan(&n))
	return n
}

func integrity(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+path)
	must(t, err)
	defer db.Close()
	var res string
	must(t, db.QueryRow("PRAGMA integrity_check").Scan(&res))
	return res
}

// A snapshot is one point in time, whole, while writes go on.
func TestSnapshotWhileWriting(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	dir := t.TempDir()
	s := statetest.NewAt(t, filepath.Join(dir, "rookery.db"))
	var created atomic.Int64
	progress := make(chan struct{}, 1)
	stop := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := s.Hosts().Create(c, rk.Host{Name: "h" + string(rune('a'+i%26)) + strings.Repeat("x", i/26), Type: rk.HostManaged}); err != nil {
				t.Error(err)
				return
			}
			created.Add(1)
			select {
			case progress <- struct{}{}:
			default:
			}
		}
	}()
	defer func() { close(stop); <-finished }()
	<-progress
	for i := range 4 {
		out := filepath.Join(dir, "snap-"+string(rune('a'+i))+".db")
		before := created.Load()
		if i%2 == 0 {
			must(t, s.Snapshot(c, out))
		} else {
			must(t, state.Snapshot(c, filepath.Join(dir, "rookery.db"), out))
		}
		after := created.Load()
		if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("the snapshot's file: %v %v", fi, err)
		}
		if res := integrity(t, out); res != "ok" {
			t.Fatalf("snapshot %d: integrity check says %q", i, res)
		}
		// Every host created before the snapshot began is in it, none from
		// after it ended, and at most the one being written meanwhile.
		if n := int64(count(t, out, "hosts")); n < before || n > after+1 {
			t.Fatalf("snapshot %d holds %d hosts, between %d and %d expected", i, n, before, after)
		}
		<-progress // the writer is still going
	}
	// A file that exists is not overwritten, and a failed one leaves nothing.
	if err := s.Snapshot(c, filepath.Join(dir, "snap-a.db")); err == nil {
		t.Fatal("a snapshot over a file")
	}
	if err := state.Snapshot(c, filepath.Join(dir, "none.db"), filepath.Join(dir, "x.db")); err == nil {
		t.Fatal("a snapshot of no database")
	}
	if _, err := os.Stat(filepath.Join(dir, "x.db")); err == nil {
		t.Fatal("a snapshot of no database left a file")
	}
}

// A database a newer rookery migrated is refused, and left as it was.
func TestNewerSchemaRefused(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "rookery.db")
	statetest.NewAt(t, path).Close()
	db, err := sql.Open("sqlite3", "file:"+path)
	must(t, err)
	_, err = db.Exec("INSERT INTO schema_migrations (version, name, applied_at) VALUES (9999, 'from_the_future', 0)")
	must(t, err)
	must(t, db.Close())
	_, err = state.Open(context.Background(), statetest.Options(t, path))
	if err == nil || !strings.Contains(err.Error(), "migration 9999") || !strings.Contains(err.Error(), "run a newer rookery") {
		t.Fatalf("a newer schema: %v", err)
	}
	// The refusal gave the lock up, and changed nothing.
	db, err = sql.Open("sqlite3", "file:"+path)
	must(t, err)
	defer db.Close()
	var n int
	must(t, db.QueryRow("SELECT count(*) FROM schema_migrations").Scan(&n))
	if n != 2 {
		t.Fatalf("%d migrations recorded after a refusal, want 2", n)
	}
	_, err = db.Exec("DELETE FROM schema_migrations WHERE version = 9999")
	must(t, err)
	statetest.NewAt(t, path).Close()
}

// The migrations apply to an empty file, once, and again changes nothing.
func TestMigrationsApplyOnce(t *testing.T) {
	t.Parallel()
	ms, err := state.Migrations()
	must(t, err)
	if len(ms) == 0 || ms[0].Version != 1 || ms[0].Name != "state" {
		t.Fatalf("migrations: %+v", ms)
	}
	path := filepath.Join(t.TempDir(), "rookery.db")
	s, err := state.Open(context.Background(), statetest.Options(t, path))
	must(t, err)
	s.Close()
	db, err := sql.Open("sqlite3", "file:"+path)
	must(t, err)
	defer db.Close()
	var n int
	must(t, db.QueryRow("SELECT count(*) FROM schema_migrations").Scan(&n))
	if n != len(ms) {
		t.Fatalf("%d migrations recorded, want %d", n, len(ms))
	}
	applied, err := state.Migrate(context.Background(), db)
	must(t, err)
	if applied != 0 {
		t.Fatalf("migrating again applied %d", applied)
	}
}

// The plugin store is the one platform/plugins keeps on Postgres.
func TestPluginStore(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	st := statetest.New(t).Plugins()
	if err := st.Put(c, plugins.Record{ID: "fixture", Dir: "/p", Version: "1.0.0", Manifest: []byte(`{"id":"fixture"}`), Definition: []byte{0xa0}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	first, err := st.Get(c, "fixture")
	must(t, err)
	if err := st.SetProblem(c, "fixture", "broke"); err != nil {
		t.Fatal(err)
	}
	r, err := st.Get(c, "fixture")
	if err != nil || r.Problem != "broke" || !r.Enabled || r.Dir != "/p" || !r.InstalledAt.Equal(first.InstalledAt) || r.UpdatedAt.IsZero() {
		t.Fatalf("%+v %v", r, err)
	}
	_, err = st.Get(c, "none")
	is(t, err, rk.ErrNotFound, "a missing plugin")
	a, err := st.AddKey(c, "root", []byte("one"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := st.AddKey(c, "root", []byte("two"))
	if string(a) != "one" || string(b) != "one" {
		t.Fatalf("keys %q %q", a, b)
	}
	if k, ok, err := st.Key(c, "root"); err != nil || !ok || string(k) != "one" {
		t.Fatalf("key %q %v %v", k, ok, err)
	}
	if _, ok, err := st.Key(c, "other"); err != nil || ok {
		t.Fatalf("a missing key: %v %v", ok, err)
	}
	if err := st.Save(c, plugins.Record{ID: "fixture", Dir: "/p", Version: "1.0.1", Manifest: []byte(`{"id":"fixture"}`), Definition: []byte{0xa0}, Enabled: true},
		[][]byte{[]byte("doc-a"), []byte("doc-b"), []byte("doc-a")}); err != nil {
		t.Fatal(err)
	}
	if r, _ := st.Get(c, "fixture"); r.Version != "1.0.1" || r.Problem != "" || !r.InstalledAt.Equal(first.InstalledAt) {
		t.Fatalf("saved: %+v", r)
	}
	docs, err := st.Interfaces(c, "fixture")
	if err != nil || len(docs) != 2 || !bytes.Equal(docs[0], []byte("doc-a")) || !bytes.Equal(docs[1], []byte("doc-b")) {
		t.Fatalf("interfaces %q %v", docs, err)
	}
	// Documents come back in the order they came in, across plugins too.
	must(t, st.Put(c, plugins.Record{ID: "other", Version: "1.0.0", Manifest: []byte(`{}`), Definition: []byte{0xa0}}))
	must(t, st.AddInterfaces(c, "other", [][]byte{[]byte("doc-c")}))
	must(t, st.AddInterfaces(c, "fixture", [][]byte{[]byte("doc-d"), nil, []byte("doc-b")}))
	if docs, _ := st.Interfaces(c, "fixture"); len(docs) != 3 || string(docs[2]) != "doc-d" {
		t.Fatalf("interfaces after adding: %q", docs)
	}
	// An interface of a plugin that is not installed is refused.
	if err := st.AddInterfaces(c, "nobody", [][]byte{[]byte("x")}); err == nil {
		t.Fatal("interfaces of no plugin")
	}
	if rs, _ := st.List(c); len(rs) != 2 || rs[0].ID != "fixture" || rs[1].ID != "other" {
		t.Fatalf("list: %+v", rs)
	}
	if err := st.Delete(c, "fixture"); err != nil {
		t.Fatal(err)
	}
	if docs, err := st.Interfaces(c, "fixture"); err != nil || len(docs) != 0 {
		t.Fatalf("interfaces after delete %q %v", docs, err)
	}
	if rs, _ := st.List(c); len(rs) != 1 {
		t.Fatal(rs)
	}
	// Delete of a plugin that isn't there is no error, as on Postgres.
	if err := st.Delete(c, "fixture"); err != nil {
		t.Fatal(err)
	}
}

// A cancelled call gives the writer back: the next write goes through.
func TestACancelledWriteLeavesTheStoreUsable(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	s := statetest.New(t)
	dead, cancel := context.WithCancel(c)
	cancel()
	if _, err := s.Hosts().Create(dead, rk.Host{Name: "a", Type: rk.HostManaged}); err == nil {
		t.Fatal("a cancelled create")
	}
	if _, err := s.Hosts().Create(c, rk.Host{Name: "a", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
}
