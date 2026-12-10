// Package dbtx carries a SQLite transaction on the context, so code that
// runs inside a write queries through it, as pg/dbtx does for Postgres.
//
// The store has one writer: *sql.DB with SetMaxOpenConns(1), opened with
// _txlock=immediate, so every Begin starts BEGIN IMMEDIATE
// (storage.backend.one_writer).
package dbtx

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"
)

// Querier is what a *sql.DB and a *sql.Tx have in common.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

var (
	_ Querier = (*sql.DB)(nil)
	_ Querier = (*sql.Tx)(nil)
)

type key struct{}

type open struct {
	db    *sql.DB
	tx    *sql.Tx
	after *[]func()
}

// With is ctx carrying tx, a transaction of db.
func With(ctx context.Context, db *sql.DB, tx *sql.Tx) context.Context {
	q := []func(){}
	return context.WithValue(ctx, key{}, open{db: db, tx: tx, after: &q})
}

func withAfter(ctx context.Context, db *sql.DB, tx *sql.Tx, after *[]func()) context.Context {
	return context.WithValue(ctx, key{}, open{db: db, tx: tx, after: after})
}

// AfterCommit queues fn on ctx's transaction, to run after a successful
// commit; a rollback drops it. Without a transaction fn runs now.
func AfterCommit(ctx context.Context, fn func()) {
	o, ok := ctx.Value(key{}).(open)
	if !ok || o.tx == nil || o.after == nil {
		fn()
		return
	}
	*o.after = append(*o.after, fn)
}

// Tx is the transaction of db that ctx carries, if any.
func Tx(ctx context.Context, db *sql.DB) (*sql.Tx, bool) {
	o, ok := ctx.Value(key{}).(open)
	if !ok || o.db != db {
		return nil, false
	}
	return o.tx, true
}

// On is the transaction of db that ctx carries, or else db.
func On(ctx context.Context, db *sql.DB) Querier {
	if tx, ok := Tx(ctx, db); ok {
		return tx
	}
	return db
}

// Begin runs f in a transaction of db and commits when f returns nil. In a
// transaction already it is a savepoint of that one. f's context carries
// the new transaction.
func Begin(ctx context.Context, db *sql.DB, f func(ctx context.Context, tx *sql.Tx) error) error {
	if tx, ok := Tx(ctx, db); ok {
		return savepoint(ctx, db, tx, f)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	after := []func(){}
	if err := f(withAfter(ctx, db, tx, &after), tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, fn := range after {
		fn()
	}
	return nil
}

var savepoints struct {
	sync.Mutex
	n int
}

func savepoint(ctx context.Context, db *sql.DB, tx *sql.Tx, f func(ctx context.Context, tx *sql.Tx) error) error {
	savepoints.Lock()
	savepoints.n++
	name := fmt.Sprintf("rookery_%d", savepoints.n)
	savepoints.Unlock()
	if _, err := tx.ExecContext(ctx, "SAVEPOINT "+name); err != nil {
		return err
	}
	after := []func(){}
	if err := f(withAfter(ctx, db, tx, &after), tx); err != nil {
		_, _ = tx.ExecContext(ctx, "ROLLBACK TO "+name)
		_, _ = tx.ExecContext(ctx, "RELEASE "+name)
		return err
	}
	if _, err := tx.ExecContext(ctx, "RELEASE "+name); err != nil {
		return err
	}
	if o, ok := ctx.Value(key{}).(open); ok && o.after != nil {
		*o.after = append(*o.after, after...)
	}
	return nil
}

// LockKey takes an in-process lock for key, for work a single writer
// transaction does not serialise. It returns the unlock function.
// storage.backend.one_writer makes it unnecessary inside a write.
func LockKey(ctx context.Context, key int64) (unlock func()) {
	locks.Lock()
	m, ok := locks.held[key]
	if !ok {
		m = &keyLock{}
		locks.held[key] = m
	}
	locks.Unlock()
	if err := m.acquire(ctx); err != nil {
		return func() {}
	}
	return func() { m.release() }
}

var locks struct {
	sync.Mutex
	held map[int64]*keyLock
}

func init() { locks.held = map[int64]*keyLock{} }

type keyLock struct {
	mu sync.Mutex
}

func (l *keyLock) acquire(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		l.mu.Lock()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		go func() {
			<-done
			l.mu.Unlock()
		}()
		return ctx.Err()
	}
}

func (l *keyLock) release() { l.mu.Unlock() }

// Now is the current time in Unix microseconds, the database's unit
// (storage.backend.times_to_the_microsecond).
func Now() int64 { return time.Now().UTC().UnixMicro() }

// Micros is a time in the database's unit.
func Micros(t time.Time) int64 { return t.UTC().UnixMicro() }

// At is a time kept in the database.
func At(n int64) time.Time { return time.UnixMicro(n).UTC() }

// AtP is an optional time kept in the database.
func AtP(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := At(n.Int64)
	return &t
}

// Bool is a boolean as SQLite keeps it.
func Bool(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// IDArg is a 16-byte id as a database value.
func IDArg(id [16]byte) []byte { return id[:] }

// IDOf reads a 16-byte id.
func IDOf(b []byte) [16]byte {
	var id [16]byte
	copy(id[:], b)
	return id
}

// JSONValue is a JSON value or NULL.
func JSONValue(b []byte) any {
	if b == nil {
		return nil
	}
	return string(b)
}

// In writes ?, ?, ? for n values.
func In(n int) string {
	if n == 0 {
		return "NULL"
	}
	s := "?"
	for i := 1; i < n; i++ {
		s += ", ?"
	}
	return s
}
