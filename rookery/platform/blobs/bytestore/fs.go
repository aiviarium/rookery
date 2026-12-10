package bytestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
)

// FS keeps bytes as files under a directory, named by their hash in
// <hex[:2]>/<hex>.
type FS struct{ dir string }

// NewFS makes a filesystem store under dir, making it when missing.
func NewFS(dir string) (*FS, error) {
	if dir == "" {
		return nil, errors.New("bytestore: a directory is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("bytestore: the directory %s: %w", dir, err)
	}
	return &FS{dir: dir}, nil
}

// Dir is the directory the store keeps its files under.
func (f *FS) Dir() string { return f.dir }

func (f *FS) path(sum [32]byte) string {
	h := hex.EncodeToString(sum[:])
	return filepath.Join(f.dir, h[:2], h)
}

// Put implements Store.
func (f *FS) Put(ctx context.Context, sum [32]byte, size int64, r io.Reader) error {
	if size < 0 {
		return fmt.Errorf("%w: size %d", ErrMismatch, size)
	}
	if ok, err := f.Exists(ctx, sum); err != nil {
		return err
	} else if ok {
		return nil
	}
	tmp, err := os.CreateTemp(f.dir, ".put-*")
	if err != nil {
		return fmt.Errorf("bytestore: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	limit := size
	if size < math.MaxInt64 {
		limit++
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(ctxReader{ctx, r}, limit))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n != size || !bytes.Equal(h.Sum(nil), sum[:]) {
		return fmt.Errorf("%w: %d bytes with hash %x came, not %d bytes with hash %x", ErrMismatch, n, h.Sum(nil), size, sum)
	}
	return f.place(tmp.Name(), sum)
}

// PutFile moves a file already in the store's tree into its place by hash.
// The caller has checked its size and hash already; the size is checked
// again.
func (f *FS) PutFile(ctx context.Context, sum [32]byte, size int64, path string) error {
	if size < 0 {
		return fmt.Errorf("%w: size %d", ErrMismatch, size)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.Size() != size {
		return fmt.Errorf("%w: %d bytes at %s, not %d", ErrMismatch, fi.Size(), path, size)
	}
	if ok, err := f.Exists(ctx, sum); err != nil {
		return err
	} else if ok {
		return nil
	}
	return f.place(path, sum)
}

func (f *FS) place(path string, sum [32]byte) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	dst := f.path(sum)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.Rename(path, dst)
}

// Open implements Store.
func (f *FS) Open(ctx context.Context, sum [32]byte, off, n int64) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := os.Open(f.path(sum))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %x", ErrNotFound, sum)
	}
	if err != nil {
		return nil, err
	}
	fi, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	size := fi.Size()
	if off < 0 || off > size {
		_ = file.Close()
		return nil, fmt.Errorf("%w: offset %d is past the end, %d", api.ErrInvalid, off, size)
	}
	if n < 0 || n > size-off {
		n = size - off
	}
	return struct {
		io.Reader
		io.Closer
	}{io.NewSectionReader(file, off, n), file}, nil
}

// Exists implements Store.
func (f *FS) Exists(ctx context.Context, sum [32]byte) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	_, err := os.Stat(f.path(sum))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// Delete implements Store.
func (f *FS) Delete(ctx context.Context, sum [32]byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := os.Remove(f.path(sum))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Walk implements Store.
func (f *FS) Walk(ctx context.Context, fn func(sum [32]byte, size int64) error) error {
	return filepath.WalkDir(f.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(f.dir, path)
		if err != nil {
			return err
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 64 {
			return nil
		}
		if parts[0] != parts[1][:2] {
			return nil
		}
		b, err := hex.DecodeString(parts[1])
		if err != nil || len(b) != 32 {
			return nil
		}
		var sum [32]byte
		copy(sum[:], b)
		info, err := d.Info()
		if err != nil {
			return err
		}
		return fn(sum, info.Size())
	})
}

// Sweep implements Store.
func (f *FS) Sweep(ctx context.Context, before time.Time) error {
	ents, err := os.ReadDir(f.dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.IsDir() || !strings.HasPrefix(e.Name(), ".put-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(before) {
			_ = os.Remove(filepath.Join(f.dir, e.Name()))
		}
	}
	return nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
