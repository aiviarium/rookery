// Package storetest opens a store.Store for a test: on a copy of a
// database that is migrated once, with a test sealing key and jobs that
// lease and wait for a few hundred milliseconds.
package storetest

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/jobs"
	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/migrations"
	"github.com/aiviarium/rookery/rookery/store"
)

// New opens a store on a new database in the test's directory, closed
// when the test ends.
func New(tb testing.TB) *store.Store {
	tb.Helper()
	return NewAt(tb, filepath.Join(tb.TempDir(), "store.db"))
}

// NewAt opens a store on the database at path, which a copy of the
// migrated template makes when there is none. A test opens the same path a
// second time to see what survives a restart, after closing the first.
func NewAt(tb testing.TB, path string) *store.Store {
	tb.Helper()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := copyFile(template(tb), path); err != nil {
			tb.Fatal(err)
		}
	}
	s, err := store.Open(context.Background(), Options(tb, path))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(s.Close)
	return s
}

// keyText is the sealing key of this process's stores, so a store opened
// again on the same file can open what the first sealed.
var keyText = seal.Generate()

// Options are the options the tests' stores open with.
func Options(tb testing.TB, path string) store.Options {
	tb.Helper()
	k, err := seal.ParseKey(keyText)
	if err != nil {
		tb.Fatal(err)
	}
	return store.Options{
		Path:        path,
		Key:         k,
		Synchronous: "off",
		Jobs:        jobs.Options{Lease: 200 * time.Millisecond, Backoff: 50 * time.Millisecond},
	}
}

// template is a migrated database the tests copy, made once per set of
// migrations and kept in the user's cache directory, so a machine pays for
// it once. It falls back to a directory of the process's own.
func template(tb testing.TB) string {
	tb.Helper()
	dir, err := os.UserCacheDir()
	if err == nil {
		dir = filepath.Join(dir, "rookery")
		err = os.MkdirAll(dir, 0o700)
	}
	if err != nil {
		dir, err = os.MkdirTemp("", "rookery-store-")
		if err != nil {
			tb.Fatal(err)
		}
	}
	path := filepath.Join(dir, "store-template-"+migrations.Hash()+".db")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	// Built beside its place and renamed into it, so a test binary running
	// at the same time never sees half of it.
	tmp, err := os.MkdirTemp(dir, "build-")
	if err != nil {
		tb.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	built := filepath.Join(tmp, "template.db")
	o := Options(tb, built)
	s, err := store.Open(context.Background(), o)
	if err != nil {
		tb.Fatal(err)
	}
	s.Close() // folds the journal in: one file is the whole database
	if err := os.Rename(built, path); err != nil {
		tb.Fatal(err)
	}
	return path
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
