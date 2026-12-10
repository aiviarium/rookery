package settings_test

import (
	"context"
	"encoding/hex"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
	pgsettings "github.com/aiviarium/rookery/rookery/platform/pg/settings"
	"github.com/aiviarium/rookery/rookery/platform/settings/settingstest"
)

func TestConformance(t *testing.T) {
	settingstest.Run(t, func(t *testing.T) func() settingstest.Backend {
		url := pgtest.URL(t)
		return func() settingstest.Backend {
			pool := pgtest.Pool(t, url)
			return settingstest.Backend{Storage: pgsettings.Storage{Pool: pool},
				NewSpace: func(ctx context.Context, id [16]byte, parent *[16]byte) error {
					slug := "s-" + hex.EncodeToString(id[:8])
					_, err := pool.Exec(ctx, `INSERT INTO rookery.spaces (id, slug, name, kind, owner, parent) VALUES ($1, $2, $2, 'board', 'user:ada', $3)`,
						id, slug, parent)
					return err
				}}
		}
	})
}
