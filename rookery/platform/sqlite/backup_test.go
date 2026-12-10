package sqlite_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/sqlite"
	sqliteblobs "github.com/aiviarium/rookery/rookery/platform/sqlite/blobs"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

// A backup reads a running SQLite install's records and bytes beside the
// server: a second process's reader and the one writer share the WAL, and
// the byte store is the only place it writes.
func TestBackup(t *testing.T) {
	ctx := context.Background()
	d := sqlitetest.New(t)
	st := d.Open(t)
	sum := sha256.Sum256([]byte("the bytes"))
	b := blobs.Blob{ID: ids.New(), Name: "a.txt", ContentType: "text/plain", Size: 9, SHA256: sum[:], CreatedBy: "user:ada"}
	if err := (sqliteblobs.Storage{DB: st.Writer()}).Insert(ctx, &b, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	bytesdir := t.TempDir()
	dir, err := bytestore.NewFS(bytesdir)
	if err != nil {
		t.Fatal(err)
	}
	bs, err := sqlite.OpenBackup(ctx, d.Path, t.TempDir(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer bs.Close()
	list, err := bs.List(ctx)
	if err != nil || len(list) != 1 || !bytes.Equal(list[0].SHA256, sum[:]) {
		t.Fatalf("the blobs: %v %v", list, err)
	}
	has, err := bs.HasData(ctx)
	if err != nil || !has {
		t.Fatalf("holds data: %v %v", has, err)
	}
	schema, err := bs.Schema(ctx)
	if err != nil || schema != sqlite.NewestSchema() {
		t.Fatalf("the schema: %d %v, want %d", schema, err, sqlite.NewestSchema())
	}
}
