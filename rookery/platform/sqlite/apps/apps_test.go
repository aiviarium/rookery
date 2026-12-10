package apps_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/apps"
	"github.com/aiviarium/rookery/rookery/platform/apps/appstest"
	sqliteapps "github.com/aiviarium/rookery/rookery/platform/sqlite/apps"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

func TestConformance(t *testing.T) {
	appstest.Run(t, func(t *testing.T) func() apps.Storage {
		d := sqlitetest.New(t)
		return func() apps.Storage { return sqliteapps.Storage{DB: d.Open(t).Writer()} }
	})
}
