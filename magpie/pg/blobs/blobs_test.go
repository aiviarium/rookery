package blobs_test

import (
	"testing"

	"github.com/aiviarium/rookery/magpie/blobs"
	"github.com/aiviarium/rookery/magpie/blobs/blobstest"
	pgblobs "github.com/aiviarium/rookery/magpie/pg/blobs"
	"github.com/aiviarium/rookery/magpie/pg/pgtest"
)

func TestConformance(t *testing.T) {
	blobstest.Run(t, func(t *testing.T) func() blobs.Storage {
		url := pgtest.URL(t)
		return func() blobs.Storage { return pgblobs.Storage{Pool: pgtest.Pool(t, url)} }
	})
}
