// Package bytestoretest checks that an implementation of bytestore.Store
// behaves as the blob store expects. The filesystem and S3-compatible
// stores run the same checks (storage.conformance.byte_store_suite).
package bytestoretest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore"
)

// Run runs every check against stores made by open. Each check gets a
// store of its own, so checks run in any order and in parallel.
func Run(t *testing.T, open func(t *testing.T) bytestore.Store) {
	t.Run("storage.blobs.byte_store", func(t *testing.T) { t.Parallel(); putOpen(t, open(t)) })
	t.Run("storage.blobs.ranged_reads", func(t *testing.T) { t.Parallel(); opens(t, open(t)) })
	t.Run("storage.blobs.byte_store (exists and delete)", func(t *testing.T) { t.Parallel(); existsDelete(t, open(t)) })
	t.Run("storage.blobs.put_verified", func(t *testing.T) { t.Parallel(); mismatches(t, open(t)) })
	t.Run("storage.blobs.bytes_shared", func(t *testing.T) { t.Parallel(); concurrent(t, open(t)) })
	t.Run("storage.blobs.byte_store (walk)", func(t *testing.T) { t.Parallel(); walk(t, open(t)) })
	t.Run("storage.blobs.partial_bytes_swept", func(t *testing.T) { t.Parallel(); sweep(t, open(t)) })
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return c
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func put(t *testing.T, s bytestore.Store, data []byte) [32]byte {
	t.Helper()
	sum := sha256.Sum256(data)
	must(t, s.Put(ctx(t), sum, int64(len(data)), bytes.NewReader(data)))
	return sum
}

func read(t *testing.T, s bytestore.Store, sum [32]byte, off, n int64) []byte {
	t.Helper()
	r, err := s.Open(ctx(t), sum, off, n)
	must(t, err)
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	must(t, err)
	return b
}

func putOpen(t *testing.T, s bytestore.Store) {
	c := ctx(t)
	sum := put(t, s, []byte("0123456789"))
	ok, err := s.Exists(c, sum)
	must(t, err)
	if !ok {
		t.Fatal("the bytes are not there after a put")
	}
	if got := read(t, s, sum, 0, -1); string(got) != "0123456789" {
		t.Fatalf("the bytes: %q", got)
	}
}

func opens(t *testing.T, s bytestore.Store) {
	sum := put(t, s, []byte("0123456789"))
	cases := []struct {
		off, n int64
		want   string
	}{{0, 3, "012"}, {4, 3, "456"}, {5, -1, "56789"}, {0, 100, "0123456789"}, {10, -1, ""}}
	for _, c := range cases {
		if got := read(t, s, sum, c.off, c.n); string(got) != c.want {
			t.Fatalf("read at %d for %d: %q, want %q", c.off, c.n, got, c.want)
		}
	}
	if _, err := s.Open(ctx(t), sum, 11, -1); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("an offset past the end: %v", err)
	}
}

func existsDelete(t *testing.T, s bytestore.Store) {
	c := ctx(t)
	var missing [32]byte
	ok, err := s.Exists(c, missing)
	must(t, err)
	if ok {
		t.Fatal("fresh bytes exist")
	}
	must(t, s.Delete(c, missing))
	sum := put(t, s, []byte("gone"))
	ok, err = s.Exists(c, sum)
	must(t, err)
	if !ok {
		t.Fatal("the bytes are not there after a put")
	}
	must(t, s.Delete(c, sum))
	ok, err = s.Exists(c, sum)
	must(t, err)
	if ok {
		t.Fatal("the bytes are there after a delete")
	}
	must(t, s.Delete(c, sum))
	if _, err := s.Open(ctx(t), sum, 0, -1); !errors.Is(err, bytestore.ErrNotFound) {
		t.Fatalf("opening deleted bytes: %v", err)
	}
}

func mismatches(t *testing.T, s bytestore.Store) {
	c := ctx(t)
	data := []byte("0123456789")
	sum := sha256.Sum256(data)

	wrong := sum
	wrong[0] ^= 1
	if err := s.Put(c, wrong, int64(len(data)), bytes.NewReader(data)); !errors.Is(err, bytestore.ErrMismatch) {
		t.Fatalf("a wrong hash: %v", err)
	}
	if ok, err := s.Exists(c, wrong); err != nil || ok {
		t.Fatalf("a wrong hash kept bytes: %v %v", ok, err)
	}

	if err := s.Put(c, sum, int64(len(data)+1), bytes.NewReader(data)); !errors.Is(err, bytestore.ErrMismatch) {
		t.Fatalf("a short put: %v", err)
	}
	if err := s.Put(c, sum, int64(len(data)-1), bytes.NewReader(data)); !errors.Is(err, bytestore.ErrMismatch) {
		t.Fatalf("a long put: %v", err)
	}
	if ok, err := s.Exists(c, sum); err != nil || ok {
		t.Fatalf("a mismatch kept bytes: %v %v", ok, err)
	}
}

func concurrent(t *testing.T, s bytestore.Store) {
	c := ctx(t)
	data := []byte("two writers, one hash")
	sum := sha256.Sum256(data)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- s.Put(c, sum, int64(len(data)), bytes.NewReader(data))
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		must(t, err)
	}
	if got := read(t, s, sum, 0, -1); !bytes.Equal(got, data) {
		t.Fatalf("the bytes: %q", got)
	}
}

func walk(t *testing.T, s bytestore.Store) {
	one := put(t, s, []byte("one"))
	two := put(t, s, []byte("two"))
	want := map[[32]byte]int64{one: 3, two: 3}
	got := map[[32]byte]int64{}
	must(t, s.Walk(ctx(t), func(sum [32]byte, size int64) error {
		got[sum] = size
		return nil
	}))
	if len(got) != len(want) {
		t.Fatalf("walk answered %d objects, want %d", len(got), len(want))
	}
	for sum, size := range want {
		if got[sum] != size {
			t.Fatalf("walk size of %x: %d, want %d", sum, got[sum], size)
		}
	}
}

func sweep(t *testing.T, s bytestore.Store) {
	sum := put(t, s, []byte("kept"))
	must(t, s.Sweep(ctx(t), time.Now().Add(time.Hour)))
	if ok, err := s.Exists(ctx(t), sum); err != nil || !ok {
		t.Fatalf("sweep removed complete bytes: %v %v", ok, err)
	}
}
