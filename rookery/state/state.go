// Package state is Rookery's own state on SQLite: hosts, hub links and
// grants, the mesh, jobs, stored values, sealed secrets, grants on
// resources, the audit record and the installed plugins, in one file that
// one process uses at a time. *Store implements rk.State.
//
// Every write method runs in one transaction on the single writer
// connection (BEGIN IMMEDIATE), and tells the waiting subscribers once it
// has committed. A method that holds a transaction never calls another
// public method of the store: the writer is one connection, so it would
// wait for itself. Logic two methods share takes the *sql.Tx.
package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"
	sqlite3driver "github.com/ncruces/go-sqlite3/driver" // registers "sqlite3"

	"github.com/aiviarium/rookery/rookery/internal/signal"
	"github.com/aiviarium/rookery/rookery/jobs"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/seal"
)

// Options configure Open.
type Options struct {
	// Path is the database file. Its directory exists, and has mode 0700.
	Path string
	// Key seals secrets and hub-link credentials.
	Key *seal.Key
	// Jobs tune the job runner; tests shorten it.
	Jobs jobs.Options
	// Synchronous is the database's synchronous pragma: "" is normal, and
	// tests pass "off".
	Synchronous string
	Log         *slog.Logger
}

// Store is Rookery's state in one SQLite file.
type Store struct {
	o    Options
	log  *slog.Logger
	lock *os.File
	w    *sql.DB // the writer: one connection
	r    *sql.DB // readers, which never write

	sig  *signal.Broker
	jobs *jobs.Jobs

	closeOnce sync.Once
}

var _ rk.State = (*Store)(nil)

// Open takes the file's lock, makes the file (mode 0600) when it is
// missing, opens it and applies the migrations it does not have yet. A
// database newer than this binary is refused.
func Open(ctx context.Context, o Options) (*Store, error) {
	if o.Key == nil {
		return nil, errors.New("state: a sealing key is required")
	}
	if o.Path == "" {
		return nil, errors.New("state: a database path is required")
	}
	switch o.Synchronous {
	case "", "normal", "off", "full":
	default:
		return nil, fmt.Errorf("state: synchronous %q is normal, off or full", o.Synchronous)
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	lock, err := lockFile(o.Path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("state: another rookery serve uses %s: %w", o.Path, err)
	}
	s, err := open(ctx, o, log, lock)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return s, nil
}

func open(ctx context.Context, o Options, log *slog.Logger, lock *os.File) (*Store, error) {
	// The files are made here, so their mode is ours: the driver makes the
	// journal's files with the process's umask alone. SQLite drops the ones
	// of an empty database, so every connection sets their mode again.
	for _, p := range []string{o.Path, o.Path + "-wal", o.Path + "-shm"} {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, fmt.Errorf("state: %w", err)
		}
		_ = f.Close()
	}
	private := func(*sqlite3.Conn) error {
		for _, suffix := range []string{"-wal", "-shm"} {
			if err := os.Chmod(o.Path+suffix, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	w, err := sqlite3driver.Open(dsn(o.Path, false, o.Synchronous), private)
	if err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}
	w.SetMaxOpenConns(1)
	r, err := sqlite3driver.Open(dsn(o.Path, true, o.Synchronous), private)
	if err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("state: %w", err)
	}
	r.SetMaxOpenConns(4)
	fail := func(err error) (*Store, error) {
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}
	if err := w.PingContext(ctx); err != nil {
		return fail(fmt.Errorf("state: opening %s: %w", o.Path, err))
	}
	if _, err := Migrate(ctx, w); err != nil {
		return fail(err)
	}
	if err := r.PingContext(ctx); err != nil {
		return fail(fmt.Errorf("state: opening %s: %w", o.Path, err))
	}
	s := &Store{o: o, log: log, lock: lock, w: w, r: r, sig: signal.New()}
	if o.Jobs.Log == nil {
		o.Jobs.Log = log
	}
	s.jobs = jobs.New(queue{s}, o.Jobs)
	return s, nil
}

// OpenFile opens the state at path with the sealing key in keyFile.
func OpenFile(ctx context.Context, path, keyFile string, log *slog.Logger) (*Store, error) {
	key, err := seal.LoadKey(keyFile)
	if err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}
	return Open(ctx, Options{Path: path, Key: key, Log: log})
}

// dsn is the connection string of the writer, or of a reader: the same
// pragmas, and no writing.
func dsn(path string, reader bool, synchronous string) string {
	if synchronous == "" {
		synchronous = "normal"
	}
	// Order matters to the driver: the busy timeout comes first.
	q := url.Values{"_pragma": {
		"busy_timeout(10000)", "journal_mode(wal)", "foreign_keys(1)", "synchronous(" + synchronous + ")",
	}}
	if reader {
		q.Add("_pragma", "query_only(1)")
	} else {
		q.Set("_txlock", "immediate")
	}
	return "file:" + dsnPath(path) + "?" + q.Encode()
}

// dsnPath is a file name as a URI's path.
func dsnPath(path string) string { return (&url.URL{Path: path}).EscapedPath() }

// DB is the state's writer: one connection that begins every transaction
// immediately, which the embedded issuer keeps its own tables in, beside
// Rookery's.
func (s *Store) DB() *sql.DB { return s.w }

// Close folds the journal into the database, closes it and gives up the
// file's lock. It is safe to call more than once.
func (s *Store) Close() {
	s.closeOnce.Do(func() {
		_ = s.r.Close()
		// The checkpoint leaves one file behind, which is what a backup of
		// the file alone needs.
		if _, err := s.w.ExecContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			s.log.Warn("state: checkpointing the journal failed", "err", err)
		}
		_ = s.w.Close()
		unlockFile(s.lock)
	})
}

func (s *Store) Hosts() rk.Hosts       { return hosts{s} }
func (s *Store) HubLinks() rk.HubLinks { return hubLinks{s} }
func (s *Store) Grants() rk.Grants     { return hubGrants{s} }
func (s *Store) Mesh() rk.Mesh         { return meshStore{s} }
func (s *Store) Changes() rk.Changes   { return changes{s} }
func (s *Store) Jobs() rk.Jobs         { return s.jobs }
func (s *Store) Storage() rk.Storage   { return storage{s} }
func (s *Store) Secrets() rk.Secrets   { return secrets{s} }
func (s *Store) Access() rk.Access     { return access{s} }
func (s *Store) Audit() rk.Audit       { return audit{s} }

// Plugins is the installed plugins and the Web Profile's sealed keys, in
// the same file.
func (s *Store) Plugins() pluginmanager.Store { return pluginStore{s} }

// changes tells of changes to the desired state.
type changes struct{ s *Store }

// Subscribe implements rk.Changes.
func (x changes) Subscribe(ctx context.Context) <-chan struct{} {
	return x.s.sig.Subscribe(ctx, signal.Changes)
}

// notes are the signals a write fires after it commits.
type notes struct{ keys []string }

func (n *notes) add(keys ...string) { n.keys = append(n.keys, keys...) }

// write runs fn in one transaction on the writer and, once it committed,
// tells the subscribers of the signals fn noted.
func (s *Store) write(ctx context.Context, fn func(tx *sql.Tx, n *notes) error) error {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	var n notes
	if err := fn(tx, &n); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, k := range n.keys {
		s.sig.Notify(k)
	}
	return nil
}

// querier is a *sql.DB or a *sql.Tx.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// toDB is a time as the database keeps it: UTC Unix microseconds.
func toDB(t time.Time) int64 { return t.UTC().UnixMicro() }

// fromDB reads a time toDB wrote.
func fromDB(v int64) time.Time { return time.UnixMicro(v).UTC() }

// timeArg is a nullable time.
func timeArg(t *time.Time) any {
	if t == nil {
		return nil
	}
	return toDB(*t)
}

// timePtr reads a nullable time.
func timePtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := fromDB(v.Int64)
	return &t
}

// now is the current time at the database's precision.
func now() time.Time { return time.UnixMicro(time.Now().UnixMicro()).UTC() }

func boolArg(b bool) int {
	if b {
		return 1
	}
	return 0
}

// idArg is a UUID as the database keeps it: its 16 bytes.
func idArg(id [16]byte) []byte { return id[:] }

// idPtrArg is a nullable UUID.
func idPtrArg(id *[16]byte) any {
	if id == nil {
		return nil
	}
	return id[:]
}

func readID(b []byte) ([16]byte, error) {
	var id [16]byte
	if len(b) != len(id) {
		return id, fmt.Errorf("state: an id of %d bytes", len(b))
	}
	copy(id[:], b)
	return id, nil
}

func isUnique(err error) bool {
	return errors.Is(err, sqlite3.CONSTRAINT_UNIQUE) || errors.Is(err, sqlite3.CONSTRAINT_PRIMARYKEY)
}

func isCheck(err error) bool {
	return errors.Is(err, sqlite3.CONSTRAINT_CHECK) || errors.Is(err, sqlite3.CONSTRAINT_NOTNULL)
}

func notFound(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%s: %w", what, rk.ErrNotFound)
	}
	return err
}

// placeholders is n question marks for an IN list.
func placeholders(n int) string {
	b := make([]byte, 0, 2*n)
	for i := range n {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
}
