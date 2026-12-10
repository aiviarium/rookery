package entities_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/entities/entitiestest"
	pgentities "github.com/aiviarium/rookery/rookery/platform/pg/entities"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
)

func TestConformance(t *testing.T) {
	entitiestest.Run(t, func(t *testing.T) func() entitiestest.Backend {
		url := pgtest.URL(t)
		return func() entitiestest.Backend {
			return entitiestest.Backend{Storage: pgentities.Storage{Pool: pgtest.Pool(t, url)}}
		}
	})
}
