package bytestore_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore"
	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore/bytestoretest"
)

func TestFS(t *testing.T) {
	bytestoretest.Run(t, func(t *testing.T) bytestore.Store {
		t.Helper()
		s, err := bytestore.NewFS(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

func TestFSPutFile(t *testing.T) {
	ctx := context.Background()
	s, err := bytestore.NewFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("staged bytes")
	sum := sha256.Sum256(data)
	path := filepath.Join(t.TempDir(), "staged")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.PutFile(ctx, sum, int64(len(data)), path); err != nil {
		t.Fatal(err)
	}
	ok, err := s.Exists(ctx, sum)
	if err != nil || !ok {
		t.Fatalf("after PutFile: %v %v", ok, err)
	}
	r, err := s.Open(ctx, sum, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var b bytes.Buffer
	if _, err := b.ReadFrom(r); err != nil || !bytes.Equal(b.Bytes(), data) {
		t.Fatalf("the stored bytes: %q %v", b.Bytes(), err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("PutFile copied instead of moving the staged file")
	}

	if err := os.WriteFile(path+"2", data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.PutFile(ctx, sum, int64(len(data)+1), path+"2"); !errors.Is(err, bytestore.ErrMismatch) {
		t.Fatalf("a wrong size: %v", err)
	}
}

func TestFSSweepTemps(t *testing.T) {
	dir := t.TempDir()
	s, err := bytestore.NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, ".put-old")
	fresh := filepath.Join(dir, ".put-fresh")
	if err := os.WriteFile(old, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fresh, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(old, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Sweep(context.Background(), time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the stale temp file is still there")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("the fresh temp file went")
	}
}
