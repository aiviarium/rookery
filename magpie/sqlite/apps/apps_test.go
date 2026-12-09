package apps_test

import (
	"testing"

	"github.com/aiviarium/rookery/magpie/apps"
	"github.com/aiviarium/rookery/magpie/apps/appstest"
	sqliteapps "github.com/aiviarium/rookery/magpie/sqlite/apps"
	"github.com/aiviarium/rookery/magpie/sqlite/sqlitetest"
)

func TestConformance(t *testing.T) {
	appstest.Run(t, func(t *testing.T) func() apps.Storage {
		d := sqlitetest.New(t)
		return func() apps.Storage { return sqliteapps.Storage{DB: d.Open(t).Writer()} }
	})
}
