package apps_test

import (
	"testing"

	"github.com/aiviarium/rookery/magpie/apps"
	"github.com/aiviarium/rookery/magpie/apps/appstest"
	pgapps "github.com/aiviarium/rookery/magpie/pg/apps"
	"github.com/aiviarium/rookery/magpie/pg/pgtest"
)

func TestConformance(t *testing.T) {
	appstest.Run(t, func(t *testing.T) func() apps.Storage {
		url := pgtest.URL(t)
		return func() apps.Storage { return pgapps.Storage{Pool: pgtest.Pool(t, url)} }
	})
}
