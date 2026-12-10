package blobs_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/blobs/blobstest"
	pgblobs "github.com/aiviarium/rookery/rookery/platform/pg/blobs"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
)

func TestConformance(t *testing.T) {
	blobstest.Run(t, func(t *testing.T) func() blobs.Storage {
		url := pgtest.URL(t)
		return func() blobs.Storage { return pgblobs.Storage{Pool: pgtest.Pool(t, url)} }
	})
}
