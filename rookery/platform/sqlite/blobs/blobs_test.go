package blobs_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/blobs/blobstest"
	sqliteblobs "github.com/aiviarium/rookery/rookery/platform/sqlite/blobs"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

func TestConformance(t *testing.T) {
	blobstest.Run(t, func(t *testing.T) func() blobs.Storage {
		d := sqlitetest.New(t)
		return func() blobs.Storage { return sqliteblobs.Storage{DB: d.Open(t).Writer()} }
	})
}
