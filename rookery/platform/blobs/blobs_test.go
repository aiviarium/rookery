package blobs_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	pgblobs "github.com/aiviarium/rookery/rookery/platform/pg/blobs"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
)

func TestBlobs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	dir := t.TempDir()
	b, err := blobs.Open(blobs.Options{Storage: pgblobs.Storage{Pool: pool}, Dir: dir, MaxSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("0123456789"), 10000)
	sum := sha256.Sum256(data)
	size := uint64(len(data))
	one, err := b.Put(ctx, blobs.Put{Name: "a.txt", ContentType: "text/plain", Size: &size, SHA256: sum[:], By: "user:ada"}, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if one.Size != size || !bytes.Equal(one.SHA256, sum[:]) || one.CreatedBy != "user:ada" {
		t.Fatalf("%+v", one)
	}
	two, err := b.Put(ctx, blobs.Put{Name: "b.txt", By: "user:bo"}, bytes.NewReader(data))
	if err != nil || two.ContentType != "application/octet-stream" {
		t.Fatalf("%+v %v", two, err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*"))
	if len(files) != 1 {
		t.Fatalf("the same bytes are not shared: %v", files)
	}
	got, err := b.Get(ctx, one.ID)
	if err != nil {
		t.Fatal(err)
	}
	r, n, err := b.Open(got, 5, 10)
	if err != nil || n != 10 {
		t.Fatal(n, err)
	}
	part, _ := io.ReadAll(r)
	_ = r.Close()
	if string(part) != "5678901234" {
		t.Fatalf("a ranged read: %q", part)
	}
	if _, _, err := b.Open(got, size+1, 0); !errors.Is(err, blobs.ErrRange) {
		t.Fatalf("past the end: %v", err)
	}

	// Limits and hashes.
	big := uint64(2 << 20)
	if _, err := b.Put(ctx, blobs.Put{Name: "x", Size: &big}, bytes.NewReader(nil)); !errors.Is(err, blobs.ErrTooLarge) {
		t.Fatalf("declared too large: %v", err)
	}
	if _, err := b.Put(ctx, blobs.Put{Name: "x"}, bytes.NewReader(make([]byte, 2<<20))); !errors.Is(err, blobs.ErrTooLarge) {
		t.Fatalf("too large: %v", err)
	}
	if _, err := b.Put(ctx, blobs.Put{Name: "x", SHA256: make([]byte, 32)}, bytes.NewReader(data)); !errors.Is(err, blobs.ErrMismatch) {
		t.Fatalf("a wrong hash: %v", err)
	}
	if _, err := b.Put(ctx, blobs.Put{Name: "a/b"}, bytes.NewReader(data)); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("a bad name: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".put-*")); len(left) != 0 {
		t.Fatalf("partial files left: %v", left)
	}

	// A backup lists every record, and a restore writes a file back.
	list, err := b.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %+v %v", list, err)
	}
	seen := map[[16]byte]bool{}
	for _, l := range list {
		seen[l.ID] = true
	}
	if !seen[one.ID] || !seen[two.ID] {
		t.Fatalf("list: %+v", list)
	}
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	if err := b.Restore(sum[:], bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(files[0]); err != nil {
		t.Fatal("the restored file is not there")
	}
	if err := b.Restore(sum[:], bytes.NewReader([]byte("not it"))); !errors.Is(err, blobs.ErrMismatch) {
		t.Fatalf("a wrong restore: %v", err)
	}

	// The file goes with the last blob that has its bytes.
	if ok, err := b.Delete(ctx, one.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := os.Stat(files[0]); err != nil {
		t.Fatal("the shared file went with the first blob")
	}
	if ok, _ := b.Delete(ctx, one.ID); ok {
		t.Fatal("deleted twice")
	}
	if ok, err := b.Delete(ctx, two.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := os.Stat(files[0]); !os.IsNotExist(err) {
		t.Fatal("the file stayed")
	}
	if _, err := b.Get(ctx, two.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatal(err)
	}
}

// A link is a blob of its own for bytes that are kept already, which the
// bytes outlive until the last one goes.
func TestLink(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	dir := t.TempDir()
	b, err := blobs.Open(blobs.Options{Storage: pgblobs.Storage{Pool: pool}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	one, err := b.Put(ctx, blobs.Put{Name: "a.txt", ContentType: "text/plain", By: "user:ada"}, bytes.NewReader([]byte("shared bytes")))
	if err != nil {
		t.Fatal(err)
	}
	two, err := b.Link(ctx, one, "b.txt", "user:bo")
	if err != nil {
		t.Fatal(err)
	}
	if two.ID == one.ID || two.Name != "b.txt" || two.CreatedBy != "user:bo" || two.ContentType != "text/plain" || two.Size != one.Size ||
		!bytes.Equal(two.SHA256, one.SHA256) || two.CreatedAt.IsZero() {
		t.Fatalf("%+v of %+v", two, one)
	}
	if got, err := b.Get(ctx, two.ID); err != nil || got.ID != two.ID || got.Name != "b.txt" {
		t.Fatalf("%+v %v", got, err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*", "*")); len(files) != 1 {
		t.Fatalf("a link copies the bytes: %v", files)
	}
	if _, err := b.Link(ctx, one, "a/b", ""); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("a bad name: %v", err)
	}
	// The first blob goes, and the link still reads; the last one takes the bytes.
	if ok, err := b.Delete(ctx, one.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r, _, err := b.Open(two, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(r); string(got) != "shared bytes" {
		t.Fatalf("%q", got)
	}
	_ = r.Close()
	if ok, err := b.Delete(ctx, two.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := b.Link(ctx, two, "c.txt", ""); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("a link to bytes that are gone: %v", err)
	}
	if list, _ := b.List(ctx); len(list) != 0 {
		t.Fatalf("a refused link left a record: %+v", list)
	}
}
