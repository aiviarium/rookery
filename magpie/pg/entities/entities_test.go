package entities_test

import (
	"testing"

	"github.com/aiviarium/rookery/magpie/entities/entitiestest"
	pgentities "github.com/aiviarium/rookery/magpie/pg/entities"
	"github.com/aiviarium/rookery/magpie/pg/pgtest"
)

func TestConformance(t *testing.T) {
	entitiestest.Run(t, func(t *testing.T) func() entitiestest.Backend {
		url := pgtest.URL(t)
		return func() entitiestest.Backend {
			return entitiestest.Backend{Storage: pgentities.Storage{Pool: pgtest.Pool(t, url)}}
		}
	})
}
