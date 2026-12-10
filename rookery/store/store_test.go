package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// What the store kept is there when the file is opened again, and what is
// sealed opens with the same key.
func TestPersistenceAcrossReopen(t *testing.T) {
	t.Parallel()
	c := ctx(t)
	path := filepath.Join(t.TempDir(), "store.db")
	a := storetest.NewAt(t, path)
	host, err := a.Hosts().Create(c, rk.Host{Name: "studio", Type: rk.HostNest, Labels: map[string]string{"zone": "b"}})
	must(t, err)
	must(t, a.HubLinks().Put(c, rk.HubLink{Node: "rookery", SecretName: "rk-1", Credential: []byte("link-credential-text")}))
	must(t, a.Grants().Put(c, rk.Grant{Principal: "user:ada", Facet: "rookery.hosts", Level: "use"}))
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
	must(t, a.Plugins().Put(c, pluginmanager.Record{ID: "fixture", Version: "1.0.0", Manifest: []byte(`{"id":"fixture"}`), Definition: []byte{0xa0}, Enabled: true}))
	a.Close()

	// The sealed values are not in the file as they were written.
	raw, err := os.ReadFile(path)
	must(t, err)
	for _, plain := range []string{"link-credential-text", "secret-text-in-the-clear"} {
		if bytes.Contains(raw, []byte(plain)) {
			t.Fatalf("%q is in the file unsealed", plain)
		}
	}

	b := storetest.NewAt(t, path)
	if got, err := b.Hosts().GetByName(c, "studio"); err != nil || got.ID != host.ID || got.Labels["zone"] != "b" {
		t.Fatalf("host: %+v %v", got, err)
	}
	if l, err := b.HubLinks().Get(c, "rookery"); err != nil || string(l.Credential) != "link-credential-text" {
		t.Fatalf("link: %+v %v", l, err)
	}
	if gs, _ := b.Grants().List(c); len(gs) != 1 {
		t.Fatalf("grants: %+v", gs)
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
	if l, _ := b.Access().Level(c, "user:ada", nil, "host://ab"); l != rk.LevelUse {
		t.Fatalf("access: %v", l)
	}
	if l, _ := b.Access().Level(c, "user:bob", nil, "host://ab"); l != rk.LevelManage {
		t.Fatalf("owner: %v", l)
	}
	if h, _ := b.Audit().Head(c); h != seq {
		t.Fatalf("audit head %d, want %d", h, seq)
	}
	if r, err := b.Plugins().Get(c, "fixture"); err != nil || r.Version != "1.0.0" {
		t.Fatalf("plugin: %+v %v", r, err)
	}
	// A seq is not used again once the record has been through a restart.
	next, err := b.Audit().Record(c, rk.AuditEntry{Actor: "user:ada", Action: "hosts.remove"})
	must(t, err)
	if next <= seq {
		t.Fatalf("seq %d after %d", next, seq)
	}
}

// hosts counts the hosts in a SQLite store's file.
func hosts(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	must(t, err)
	defer db.Close()
	var n int
	must(t, db.QueryRow("SELECT count(*) FROM storage WHERE namespace = 'rookery' AND key LIKE 'records/hosts/%'").Scan(&n))
	return n
}

func integrity(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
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
	s := storetest.NewAt(t, filepath.Join(dir, "store.db"))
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
			must(t, store.SnapshotFile(c, filepath.Join(dir, "store.db"), out))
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
		if n := int64(hosts(t, out)); n < before || n > after+1 {
			t.Fatalf("snapshot %d holds %d hosts, between %d and %d expected", i, n, before, after)
		}
		<-progress // the writer is still going
	}
	// A file that exists is not overwritten, and a failed one leaves nothing.
	if err := s.Snapshot(c, filepath.Join(dir, "snap-a.db")); err == nil {
		t.Fatal("a snapshot over a file")
	}
	if err := store.SnapshotFile(c, filepath.Join(dir, "none.db"), filepath.Join(dir, "x.db")); err == nil {
		t.Fatal("a snapshot of no database")
	}
	if _, err := os.Stat(filepath.Join(dir, "x.db")); err == nil {
		t.Fatal("a snapshot of no database left a file")
	}
}

// The plugin store is the one the plugin manager keeps (pluginmanager.Store).
func TestPluginStore(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, st *store.Store) {
		c := ctx(t)
		ps := st.Plugins()
		if err := ps.Put(c, pluginmanager.Record{ID: "fixture", Dir: "/p", Version: "1.0.0", Manifest: []byte(`{"id":"fixture"}`), Definition: []byte{0xa0}, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		first, err := ps.Get(c, "fixture")
		must(t, err)
		if err := ps.SetProblem(c, "fixture", "broke"); err != nil {
			t.Fatal(err)
		}
		r, err := ps.Get(c, "fixture")
		if err != nil || r.Problem != "broke" || !r.Enabled || r.Dir != "/p" || !r.InstalledAt.Equal(first.InstalledAt) || r.UpdatedAt.IsZero() {
			t.Fatalf("%+v %v", r, err)
		}
		_, err = ps.Get(c, "none")
		is(t, err, rk.ErrNotFound, "a missing plugin")
		if err := ps.Put(c, pluginmanager.Record{ID: "fixture", Dir: "/p", Version: "1.0.1", Manifest: []byte(`{"id":"fixture"}`), Definition: []byte{0xa0}, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		if r, _ := ps.Get(c, "fixture"); r.Version != "1.0.1" || r.Problem != "" || !r.InstalledAt.Equal(first.InstalledAt) {
			t.Fatalf("saved: %+v", r)
		}
		must(t, ps.Put(c, pluginmanager.Record{ID: "other", Version: "1.0.0", Manifest: []byte(`{}`), Definition: []byte{0xa0}}))
		if rs, _ := ps.List(c); len(rs) != 2 || rs[0].ID != "fixture" || rs[1].ID != "other" {
			t.Fatalf("list: %+v", rs)
		}
		if err := ps.Delete(c, "fixture"); err != nil {
			t.Fatal(err)
		}
		if rs, _ := ps.List(c); len(rs) != 1 {
			t.Fatal(rs)
		}
		// Delete of a plugin that isn't there is no error, as on Postgres.
		if err := ps.Delete(c, "fixture"); err != nil {
			t.Fatal(err)
		}
	})
}

// A cancelled call gives the writer back: the next write goes through.
func TestACancelledWriteLeavesTheStoreUsable(t *testing.T) {
	t.Parallel()
	each(t, func(t *testing.T, st *store.Store) {
		c := ctx(t)
		s := st
		dead, cancel := context.WithCancel(c)
		cancel()
		if _, err := s.Hosts().Create(dead, rk.Host{Name: "a", Type: rk.HostManaged}); err == nil {
			t.Fatal("a cancelled create")
		}
		if _, err := s.Hosts().Create(c, rk.Host{Name: "a", Type: rk.HostManaged}); err != nil {
			t.Fatal(err)
		}
	})
}

// What a restore reads of a Postgres store without opening it: the newest
// migration it has, and whether it holds anything a restore would replace.
func TestPostgresFacts(t *testing.T) {
	t.Parallel()
	url := pgtest.URL(t)
	c := ctx(t)
	if v, err := store.PostgresVersion(c, url); err != nil || v != store.NewestVersion(store.BackendPostgres) {
		t.Fatalf("the version of a migrated database: %d, %v; this program knows %d", v, err, store.NewestVersion(store.BackendPostgres))
	}
	if has, err := store.PostgresHasData(c, url); err != nil || has {
		t.Fatalf("a database with no hosts holds data: %v, %v", has, err)
	}
	o := storetest.Options(t, "")
	o.Postgres = url
	s, err := store.Open(c, o)
	must(t, err)
	t.Cleanup(s.Close)
	if s.Backend() != store.BackendPostgres {
		t.Fatalf("the backend is %q", s.Backend())
	}
	if v, err := s.Schema(c); err != nil || v != store.NewestVersion(store.BackendPostgres) {
		t.Fatalf("the store's schema: %d, %v", v, err)
	}
	if _, err := s.Hosts().Create(c, rk.Host{Name: "studio", Type: rk.HostManaged}); err != nil {
		t.Fatal(err)
	}
	if has, err := store.PostgresHasData(c, url); err != nil || !has {
		t.Fatalf("a database with a host holds no data: %v, %v", has, err)
	}
}
