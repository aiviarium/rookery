package sources_test

import (
	"context"
	"encoding/hex"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/sources/sourcestest"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
	sqlitesources "github.com/aiviarium/rookery/rookery/platform/sqlite/sources"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

func TestConformance(t *testing.T) {
	sourcestest.Run(t, func(t *testing.T) func() sourcestest.Backend {
		d := sqlitetest.New(t)
		return func() sourcestest.Backend {
			st := d.Open(t)
			s, err := sqlitesources.New(sqlitesources.Options{DB: st.Writer(), Platform: st})
			if err != nil {
				t.Fatal(err)
			}
			return sourcestest.Backend{Storage: s, Platform: st,
				NewSpace: func(ctx context.Context, owner string) ([16]byte, error) {
					id := ids.New()
					slug := "s-" + hex.EncodeToString(id[:4])
					now := dbtx.Now()
					_, err := st.Writer().ExecContext(ctx, `INSERT INTO spaces (id, slug, name, kind, owner, created_at, updated_at, description)
						VALUES (?, ?, ?, 'board', ?, ?, ?, '')`, id[:], slug, slug, owner, now, now)
					if err != nil {
						return id, err
					}
					return id, st.Access().SetOwner(ctx, "space://"+ids.Hex(id), owner)
				}}
		}
	})
}
