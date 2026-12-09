// Package bytestore keeps blob bytes by their SHA-256, apart from the
// records that say what each blob is. A store is a directory on the
// filesystem or an S3-compatible bucket; the records stay in the database.
//
// Bytes are named by their hash, so blobs with the same bytes share one
// object. A put verifies the hash and size it is given before the bytes
// are kept under them.
package bytestore

import (
	"context"
	"errors"
	"io"
	"time"
)

// Errors besides the api's.
var (
	// ErrNotFound means no bytes are kept under a hash.
	ErrNotFound = errors.New("bytes not found")
	// ErrMismatch means bytes do not match their hash or size.
	ErrMismatch = errors.New("bytes do not match their hash or size")
)

// Store keeps blob bytes by their SHA-256.
type Store interface {
	// Put keeps exactly size bytes from r under sum, their SHA-256. Bytes
	// that don't match sum or size are refused with ErrMismatch, and
	// nothing is kept. Put of a sum that exists is a no-op that returns
	// nil (after draining nothing).
	Put(ctx context.Context, sum [32]byte, size int64, r io.Reader) error
	// Open reads n bytes from off (n < 0: to the end). ErrNotFound when
	// missing. off beyond the size is an error wrapping api.ErrInvalid.
	Open(ctx context.Context, sum [32]byte, off, n int64) (io.ReadCloser, error)
	// Exists says whether bytes are kept under sum.
	Exists(ctx context.Context, sum [32]byte) (bool, error)
	// Delete removes the bytes; missing is not an error.
	Delete(ctx context.Context, sum [32]byte) error
	// Walk calls fn for every complete object.
	Walk(ctx context.Context, fn func(sum [32]byte, size int64) error) error
	// Sweep removes partial writes older than before: fs temp files, S3
	// incomplete multipart uploads under the prefix.
	Sweep(ctx context.Context, before time.Time) error
}
