package bytestore_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore"
	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore/bytestoretest"
)

func s3Options(t *testing.T) bytestore.S3Options {
	t.Helper()
	pathStyle := true
	if v := os.Getenv("ROOKERY_TEST_S3_PATH_STYLE"); v != "" {
		pathStyle = v == "1" || v == "true"
	}
	o := bytestore.S3Options{
		Endpoint:  os.Getenv("ROOKERY_TEST_S3_ENDPOINT"),
		Bucket:    os.Getenv("ROOKERY_TEST_S3_BUCKET"),
		Region:    os.Getenv("ROOKERY_TEST_S3_REGION"),
		AccessKey: os.Getenv("ROOKERY_TEST_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("ROOKERY_TEST_S3_SECRET_KEY"),
		// The test stores run locally over HTTP with path-style addressing.
		Insecure:  true,
		PathStyle: pathStyle,
	}
	if o.Endpoint == "" {
		t.Skip("ROOKERY_TEST_S3_ENDPOINT is not set")
	}
	if o.Bucket == "" {
		o.Bucket = "rookery-test"
	}
	return o
}

// client makes a MinIO client for the test's store, for its bucket.
func client(t *testing.T, o bytestore.S3Options) *minio.Client {
	t.Helper()
	endpoint := strings.TrimPrefix(strings.TrimPrefix(o.Endpoint, "http://"), "https://")
	insecure := o.Insecure || strings.HasPrefix(o.Endpoint, "http://")
	var creds *credentials.Credentials
	if o.AccessKey != "" {
		creds = credentials.NewStaticV4(o.AccessKey, o.SecretKey, "")
	} else {
		creds = credentials.NewChainCredentials([]credentials.Provider{
			&credentials.EnvAWS{}, &credentials.EnvMinio{}, &credentials.IAM{},
		})
	}
	c, err := minio.New(endpoint, &minio.Options{Creds: creds, Secure: !insecure, Region: o.Region,
		BucketLookup: minio.BucketLookupPath})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func ensureBucket(t *testing.T, c *minio.Client, o bytestore.S3Options) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ok, err := c.BucketExists(ctx, o.Bucket)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		if err := c.MakeBucket(ctx, o.Bucket, minio.MakeBucketOptions{Region: o.Region}); err != nil {
			t.Fatal(err)
		}
	}
}

func randomPrefix() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "rookery-test-" + hex.EncodeToString(b[:])
}

func TestS3(t *testing.T) {
	o := s3Options(t)
	c := client(t, o)
	ensureBucket(t, c, o)
	bytestoretest.Run(t, func(t *testing.T) bytestore.Store {
		t.Helper()
		one := o
		one.Prefix = randomPrefix()
		s, err := bytestore.NewS3(context.Background(), one)
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

func TestS3MissingBucket(t *testing.T) {
	t.Run("storage.blobs.s3_bucket_checked", func(t *testing.T) {
		o := s3Options(t)
		o.Bucket = fmt.Sprintf("missing-%d", time.Now().UnixNano())
		if _, err := bytestore.NewS3(context.Background(), o); err == nil {
			t.Fatal("a missing bucket is accepted")
		}
	})
}
