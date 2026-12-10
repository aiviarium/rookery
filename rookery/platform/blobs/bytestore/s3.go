package bytestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/aiviarium/rookery/rookery/platform/api"
)

// S3Options configure an S3-compatible store.
type S3Options struct {
	Endpoint  string
	Bucket    string
	Region    string
	Prefix    string
	Insecure  bool
	PathStyle bool
	AccessKey string
	SecretKey string
}

// S3 keeps bytes in an S3-compatible bucket, under <prefix>/<hex[:2]>/<hex>.
type S3 struct {
	c      *minio.Client
	bucket string
	prefix string
}

// NewS3 makes an S3-compatible store and checks its bucket.
func NewS3(ctx context.Context, o S3Options) (*S3, error) {
	if o.Endpoint == "" || o.Bucket == "" {
		return nil, errors.New("bytestore: an endpoint and a bucket are required")
	}
	endpoint := strings.TrimSpace(o.Endpoint)
	switch {
	case strings.HasPrefix(endpoint, "http://"):
		endpoint = strings.TrimPrefix(endpoint, "http://")
		o.Insecure = true
	case strings.HasPrefix(endpoint, "https://"):
		endpoint = strings.TrimPrefix(endpoint, "https://")
		o.Insecure = false
	}
	var creds *credentials.Credentials
	if o.AccessKey != "" || o.SecretKey != "" {
		if o.AccessKey == "" || o.SecretKey == "" {
			return nil, errors.New("bytestore: an access key and a secret key go together")
		}
		creds = credentials.NewStaticV4(o.AccessKey, o.SecretKey, "")
	} else {
		creds = credentials.NewChainCredentials([]credentials.Provider{
			&credentials.EnvAWS{},
			&credentials.EnvMinio{},
			&credentials.IAM{},
		})
	}
	lookup := minio.BucketLookupAuto
	if o.PathStyle {
		lookup = minio.BucketLookupPath
	}
	c, err := minio.New(endpoint, &minio.Options{
		Creds:        creds,
		Secure:       !o.Insecure,
		Region:       o.Region,
		BucketLookup: lookup,
	})
	if err != nil {
		return nil, fmt.Errorf("bytestore: %s: %w", endpoint, err)
	}
	ok, err := c.BucketExists(ctx, o.Bucket)
	if err != nil {
		return nil, fmt.Errorf("bytestore: the bucket %s at %s: %w", o.Bucket, endpoint, err)
	}
	if !ok {
		return nil, fmt.Errorf("bytestore: the bucket %s does not exist at %s", o.Bucket, endpoint)
	}
	return &S3{c: c, bucket: o.Bucket, prefix: strings.Trim(o.Prefix, "/")}, nil
}

func (s *S3) key(sum [32]byte) string {
	h := hex.EncodeToString(sum[:])
	if s.prefix == "" {
		return h[:2] + "/" + h
	}
	return s.prefix + "/" + h[:2] + "/" + h
}

func (s *S3) objectPrefix() string {
	if s.prefix == "" {
		return ""
	}
	return s.prefix + "/"
}

// Put implements Store.
func (s *S3) Put(ctx context.Context, sum [32]byte, size int64, r io.Reader) error {
	if size < 0 {
		return fmt.Errorf("%w: size %d", ErrMismatch, size)
	}
	if ok, err := s.Exists(ctx, sum); err != nil {
		return err
	} else if ok {
		return nil
	}
	h := sha256.New()
	lr := io.LimitReader(ctxReader{ctx, r}, size+1)
	cr := &countingReader{r: io.TeeReader(lr, h)}
	if _, err := s.c.PutObject(ctx, s.bucket, s.key(sum), cr, size, minio.PutObjectOptions{ContentType: "application/octet-stream"}); err != nil {
		_ = s.c.RemoveObject(ctx, s.bucket, s.key(sum), minio.RemoveObjectOptions{})
		if cr.n != size {
			return fmt.Errorf("%w: %d bytes came, not %d", ErrMismatch, cr.n, size)
		}
		return err
	}
	var extra [1]byte
	more, _ := lr.Read(extra[:])
	if cr.n != size || more != 0 || !bytes.Equal(h.Sum(nil), sum[:]) {
		_ = s.c.RemoveObject(ctx, s.bucket, s.key(sum), minio.RemoveObjectOptions{})
		return fmt.Errorf("%w: %d bytes with hash %x came, not %d bytes with hash %x", ErrMismatch, cr.n, h.Sum(nil), size, sum)
	}
	return nil
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Open implements Store.
func (s *S3) Open(ctx context.Context, sum [32]byte, off, n int64) (io.ReadCloser, error) {
	info, err := s.c.StatObject(ctx, s.bucket, s.key(sum), minio.StatObjectOptions{})
	if err != nil {
		if isNotFound(err) {
			return nil, fmt.Errorf("%w: %x", ErrNotFound, sum)
		}
		return nil, err
	}
	size := info.Size
	if off < 0 || off > size {
		return nil, fmt.Errorf("%w: offset %d is past the end, %d", api.ErrInvalid, off, size)
	}
	if n < 0 || n > size-off {
		n = size - off
	}
	if n == 0 {
		return io.NopCloser(bytes.NewReader(nil)), nil
	}
	opts := minio.GetObjectOptions{}
	if err := opts.SetRange(off, off+n-1); err != nil {
		return nil, err
	}
	obj, err := s.c.GetObject(ctx, s.bucket, s.key(sum), opts)
	if err != nil {
		return nil, err
	}
	return obj, nil
}

// Exists implements Store.
func (s *S3) Exists(ctx context.Context, sum [32]byte) (bool, error) {
	_, err := s.c.StatObject(ctx, s.bucket, s.key(sum), minio.StatObjectOptions{})
	if err == nil {
		return true, nil
	}
	if isNotFound(err) {
		return false, nil
	}
	return false, err
}

// Delete implements Store.
func (s *S3) Delete(ctx context.Context, sum [32]byte) error {
	err := s.c.RemoveObject(ctx, s.bucket, s.key(sum), minio.RemoveObjectOptions{})
	if err != nil && isNotFound(err) {
		return nil
	}
	return err
}

// Walk implements Store.
func (s *S3) Walk(ctx context.Context, fn func(sum [32]byte, size int64) error) error {
	for obj := range s.c.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: s.objectPrefix(), Recursive: true}) {
		if obj.Err != nil {
			return obj.Err
		}
		sum, ok := s.parseKey(obj.Key)
		if !ok {
			continue
		}
		if err := fn(sum, obj.Size); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *S3) parseKey(key string) ([32]byte, bool) {
	var sum [32]byte
	rel := strings.TrimPrefix(key, s.objectPrefix())
	parts := strings.Split(rel, "/")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 64 || parts[0] != parts[1][:2] {
		return sum, false
	}
	b, err := hex.DecodeString(parts[1])
	if err != nil || len(b) != 32 {
		return sum, false
	}
	copy(sum[:], b)
	return sum, true
}

// Sweep implements Store.
func (s *S3) Sweep(ctx context.Context, before time.Time) error {
	for u := range s.c.ListIncompleteUploads(ctx, s.bucket, s.objectPrefix(), true) {
		if u.Err != nil {
			return u.Err
		}
		if u.Initiated.Before(before) {
			if err := s.c.RemoveIncompleteUpload(ctx, s.bucket, u.Key); err != nil && !isNotFound(err) {
				return err
			}
		}
	}
	return ctx.Err()
}

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	resp := minio.ToErrorResponse(err)
	return resp.StatusCode == http.StatusNotFound ||
		resp.Code == "NoSuchKey" || resp.Code == "NoSuchObject" || resp.Code == "NotFound"
}
