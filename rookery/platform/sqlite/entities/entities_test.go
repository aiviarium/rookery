package entities_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/entities/entitiestest"
	sqliteentities "github.com/aiviarium/rookery/rookery/platform/sqlite/entities"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

func TestConformance(t *testing.T) {
	entitiestest.Run(t, func(t *testing.T) func() entitiestest.Backend {
		db := sqlitetest.New(t)
		return func() entitiestest.Backend {
			s := db.Open(t)
			return entitiestest.Backend{Storage: sqliteentities.Storage{DB: s.Writer()}}
		}
	})
}
