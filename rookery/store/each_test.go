package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
	"github.com/aiviarium/rookery/rookery/store"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// each runs f on a new store on SQLite, then on Postgres, which is skipped
// without ROOKERY_TEST_POSTGRES.
func each(t *testing.T, f func(t *testing.T, st *store.Store)) {
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		f(t, storetest.New(t))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		f(t, postgres(t))
	})
}

// postgres opens a store on a new database of the test server.
func postgres(t *testing.T) *store.Store {
	t.Helper()
	url := pgtest.URL(t)
	o := storetest.Options(t, "")
	o.Postgres = url
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s, err := store.Open(c, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}
