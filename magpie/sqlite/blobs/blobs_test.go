package blobs_test

import (
	"testing"

	"github.com/aiviarium/rookery/magpie/blobs"
	"github.com/aiviarium/rookery/magpie/blobs/blobstest"
	sqliteblobs "github.com/aiviarium/rookery/magpie/sqlite/blobs"
	"github.com/aiviarium/rookery/magpie/sqlite/sqlitetest"
)

func TestConformance(t *testing.T) {
	blobstest.Run(t, func(t *testing.T) func() blobs.Storage {
		d := sqlitetest.New(t)
		return func() blobs.Storage { return sqliteblobs.Storage{DB: d.Open(t).Writer()} }
	})
}
