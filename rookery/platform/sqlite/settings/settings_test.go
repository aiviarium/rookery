package settings_test

import (
	"context"
	"encoding/hex"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/settings/settingstest"
	sqlitesettings "github.com/aiviarium/rookery/rookery/platform/sqlite/settings"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

func TestConformance(t *testing.T) {
	settingstest.Run(t, func(t *testing.T) func() settingstest.Backend {
		d := sqlitetest.New(t)
		return func() settingstest.Backend {
			db := d.Open(t).Writer()
			return settingstest.Backend{Storage: sqlitesettings.Storage{DB: db},
				NewSpace: func(ctx context.Context, id [16]byte, parent *[16]byte) error {
					slug := "s-" + hex.EncodeToString(id[:8])
					var p any
					if parent != nil {
						p = parent[:]
					}
					now := time.Now().UTC().UnixMicro()
					_, err := db.ExecContext(ctx, `INSERT INTO spaces (id, slug, name, kind, owner, created_at, updated_at, parent, description)
						VALUES (?, ?, ?, 'board', 'user:ada', ?, ?, ?, '')`, id[:], slug, slug, now, now, p)
					return err
				}}
		}
	})
}
