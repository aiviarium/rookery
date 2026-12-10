// Package store is Rookery's state on the platform's one backend: Postgres
// for a server, SQLite for a single machine. Rookery's records (hosts, hub
// links, hub grants and installed plugins) are stored values in namespace
// rookery, and its jobs, values, secrets, grants on resources and audit
// record are the platform's own facilities. *Store implements rk.State.
package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/aiviarium/sparrow/signin"
	signinpg "github.com/aiviarium/sparrow/signin/pgstore"
	signinsqlite "github.com/aiviarium/sparrow/signin/sqlitestore"

	"github.com/aiviarium/rookery/rookery/dbdump"
	"github.com/aiviarium/rookery/rookery/internal/signal"
	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/jobs"
	"github.com/aiviarium/rookery/rookery/platform/parts"
	"github.com/aiviarium/rookery/rookery/platform/pg"
	pgstore "github.com/aiviarium/rookery/rookery/platform/pg/store"
	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/platform/sqlite"
	sqlitestore "github.com/aiviarium/rookery/rookery/platform/sqlite/store"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Options configure Open.
type Options struct {
	// Postgres is the URL of a server's database; "" keeps the store in
	// SQLite at Path.
	Postgres string
	// Path is the SQLite database file. Its directory exists, and has mode
	// 0700.
	Path string
	// Key seals secrets and hub-link credentials.
	Key *seal.Key
	// Jobs tune the job runner; tests shorten it.
	Jobs jobs.Options
	// Synchronous is SQLite's synchronous pragma: "" is normal, and tests
	// pass "off".
	Synchronous string
	Log         *slog.Logger
}

// backend is what both of the platform's stores offer.
type backend interface {
	api.Platform
}

// Store is Rookery's state on the platform's backend.
type Store struct {
	o      Options
	p      backend
	signin signin.Storage
	sqlite *sqlitestore.Store // nil on Postgres
	pg     *pgstore.Store     // nil on SQLite

	// mu orders the writes of Rookery's records, which one process makes:
	// a name taken or free stays so until the write that checked it ends.
	mu  sync.Mutex
	sig *signal.Broker

	closeOnce sync.Once
}

var _ rk.State = (*Store)(nil)

// Open opens the backend, migrating it, and the sign-in's tables in it.
func Open(ctx context.Context, o Options) (*Store, error) {
	if o.Key == nil {
		return nil, errors.New("store: a sealing key is required")
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Store{o: o, sig: signal.New()}
	if o.Jobs.Log == nil {
		o.Jobs.Log = log
	}
	if o.Postgres != "" {
		st, err := pgstore.Open(ctx, pgstore.Options{URL: o.Postgres, Key: o.Key, Jobs: o.Jobs, Logger: log})
		if err != nil {
			return nil, fmt.Errorf("store: %w", err)
		}
		ss := signinpg.Storage{Pool: st.Pool(), Schema: SigninSchema}
		if err := ss.Migrate(ctx); err != nil {
			st.Close()
			return nil, fmt.Errorf("store: the sign-in's tables: %w", err)
		}
		s.p, s.signin, s.pg = st, ss, st
		return s, nil
	}
	if o.Path == "" {
		return nil, errors.New("store: a database path or a Postgres URL is required")
	}
	st, err := sqlitestore.Open(ctx, sqlitestore.Options{Path: o.Path, Key: o.Key, Jobs: o.Jobs, Synchronous: o.Synchronous, Logger: log})
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	ss := signinsqlite.Storage{DB: st.Writer()}
	if err := ss.Migrate(ctx); err != nil {
		st.Close()
		return nil, fmt.Errorf("store: the sign-in's tables: %w", err)
	}
	s.p, s.signin, s.sqlite = st, ss, st
	return s, nil
}

// The kinds of database a store has, which a backup's manifest names.
const (
	BackendSQLite   = "sqlite"
	BackendPostgres = "postgres"
)

// SigninSchema is the Postgres schema of the sign-in's tables, beside the
// platform's.
const SigninSchema = pgstore.Schema

// Close closes the backend. It is safe to call more than once.
func (s *Store) Close() { s.closeOnce.Do(s.p.Close) }

// Platform is the platform's facilities on the same backend.
func (s *Store) Platform() api.Platform { return s.p }

// Parts opens the platform's parts beyond the facilities on the same
// backend: data, apps, entities, settings, blobs, documents, issues,
// messages and sources. o names the data directory, the byte store and
// the settings; the store fills in the rest.
func (s *Store) Parts(ctx context.Context, o parts.Options) (*parts.Parts, error) {
	log := s.o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	var err error
	if s.sqlite != nil {
		o.Storages, err = sqlite.Storages(s.sqlite, s.sqlite, s.sqlite, log.With("part", "data"))
		o.Signals = s.sqlite
	} else {
		o.Storages, err = pg.Storages(s.pg.Pool(), s.pg, s.pg, log.With("part", "data"))
		o.Signals = s.pg
	}
	if err != nil {
		return nil, fmt.Errorf("store: the platform's parts: %w", err)
	}
	o.Platform, o.Key, o.Log = s.p, s.o.Key, log
	return parts.Open(ctx, o)
}

// Signin is the storage of the embedded issuer, in the same database.
func (s *Store) Signin() signin.Storage { return s.signin }

// Backend is the kind of the store's database, as a backup's manifest
// names it: BackendSQLite or BackendPostgres.
func (s *Store) Backend() string {
	if s.sqlite != nil {
		return BackendSQLite
	}
	return BackendPostgres
}

// Schema is the newest migration the store's database has.
func (s *Store) Schema(ctx context.Context) (int, error) {
	if s.sqlite != nil {
		return s.sqlite.Migration(ctx)
	}
	return s.pg.Migration(ctx)
}

// Snapshot writes a consistent copy of the store to out, a new file with
// mode 0600, while it goes on writing: a SQLite database's own copy, or a
// Postgres database's dump, which pg_dump takes in one snapshot.
func (s *Store) Snapshot(ctx context.Context, out string) error {
	if s.sqlite == nil {
		d := dbdump.Of(s.o.Postgres)
		d.Dir = filepath.Dir(out)
		return dbdump.Dump(ctx, d, out)
	}
	if _, err := s.sqlite.Writer().ExecContext(ctx, "VACUUM INTO ?", out); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return os.Chmod(out, 0o600)
}

func (s *Store) Hosts() rk.Hosts       { return hosts{s} }
func (s *Store) HubLinks() rk.HubLinks { return hubLinks{s} }
func (s *Store) Grants() rk.Grants     { return hubGrants{s} }
func (s *Store) Changes() rk.Changes   { return changes{s} }
func (s *Store) Jobs() rk.Jobs         { return s.p.Jobs() }
func (s *Store) Storage() rk.Storage   { return s.p.Storage() }
func (s *Store) Secrets() rk.Secrets   { return s.p.Secrets() }
func (s *Store) Access() rk.Access     { return access{s.p.Access(), s} }
func (s *Store) Audit() rk.Audit       { return s.p.Audit() }
func (s *Store) Leases() rk.Leases     { return s.p.Leases() }

// Plugins is the installed plugins.
func (s *Store) Plugins() pluginmanager.Store { return plugins{s} }

// changes tells of changes to the desired state.
type changes struct{ s *Store }

// Subscribe implements rk.Changes.
func (x changes) Subscribe(ctx context.Context) <-chan struct{} {
	return x.s.sig.Subscribe(ctx, signal.Changes)
}

// changed tells the subscribers once a write of the desired state ended.
func (s *Store) changed() { s.sig.Notify(signal.Changes) }

// access is the platform's grants on resources, telling of each change: a
// host's grants and owner go into the hub's document as its node's policy.
type access struct {
	api.Access
	s *Store
}

func (a access) told(err error) error {
	if err == nil {
		a.s.changed()
	}
	return err
}

func (a access) Grant(ctx context.Context, g rk.ResourceGrant) (rk.ResourceGrant, error) {
	g, err := a.Access.Grant(ctx, g)
	return g, a.told(err)
}

func (a access) Revoke(ctx context.Context, resource, principal string) error {
	return a.told(a.Access.Revoke(ctx, resource, principal))
}

func (a access) SetOwner(ctx context.Context, resource, principal string) error {
	return a.told(a.Access.SetOwner(ctx, resource, principal))
}

func (a access) SetParent(ctx context.Context, resource, parent string) error {
	return a.told(a.Access.SetParent(ctx, resource, parent))
}

func (a access) Forget(ctx context.Context, resource string) error {
	return a.told(a.Access.Forget(ctx, resource))
}
