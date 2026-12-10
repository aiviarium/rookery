package data_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/data/datatest"
	sqlitedata "github.com/aiviarium/rookery/rookery/platform/sqlite/data"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/sqlitetest"
)

func TestConformance(t *testing.T) {
	datatest.Run(t, func(t *testing.T) func() datatest.Backend {
		db := sqlitetest.New(t)
		return func() datatest.Backend {
			s := db.Open(t)
			d, err := sqlitedata.New(sqlitedata.Options{Pool: s.Writer(), Platform: s, Signals: s})
			if err != nil {
				t.Fatal(err)
			}
			return datatest.Backend{Storage: d, Platform: s, Signals: s,
				TrimFeed: func(ctx context.Context, through uint64) error {
					_, err := s.Writer().ExecContext(ctx, "UPDATE change_counter SET trimmed_through = ? WHERE singleton = 1", through)
					return err
				},
				Seed:        seed(s.Writer()),
				Sweep:       d.SweepForTest,
				Gap:         s.SignalAllForTest,
				MuteSignals: s.MuteSignalsForTest}
		}
	})
}

func seed(db *sql.DB) func(ctx context.Context, ns string, def data.CollectionDef, rows []datatest.SeedRow) error {
	return func(ctx context.Context, ns string, def data.CollectionDef, rows []datatest.SeedRow) error {
		table := `"p_` + strings.ReplaceAll(ns, "-", "_") + `__` + def.Name + `"`
		for _, row := range rows {
			cols := []string{"id", "space_id", "user_id", "created_at", "created_by"}
			vals := []any{row.ID[:], nil, nil, time.Now().UTC().UnixMicro(), row.CreatedBy}
			if row.Space != ([16]byte{}) {
				vals[1] = row.Space[:]
			}
			if row.User != ([16]byte{}) {
				vals[2] = row.User[:]
			}
			if row.CreatedAt != nil {
				vals[3] = row.CreatedAt.UTC().UnixMicro()
			}
			if def.IsLog() {
				cols = append(cols, "seq")
				vals = append(vals, row.Seq)
			} else {
				rev := row.Rev
				if rev == 0 {
					rev = 1
				}
				cols = append(cols, "rev", "updated_at", "deleted_at")
				vals = append(vals, rev, time.Now().UTC().UnixMicro(), nil)
				if row.UpdatedAt != nil {
					vals[len(vals)-2] = row.UpdatedAt.UTC().UnixMicro()
				}
				if row.DeletedAt != nil {
					vals[len(vals)-1] = row.DeletedAt.UTC().UnixMicro()
				}
			}
			for _, f := range def.Fields {
				cols = append(cols, `"`+f.Name+`"`)
				vals = append(vals, row.Values[f.Name])
			}
			marks := make([]string, len(vals))
			for i := range marks {
				marks[i] = "?"
			}
			_, err := db.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(cols, ", "), strings.Join(marks, ", ")), vals...)
			if err != nil {
				return err
			}
		}
		return nil
	}
}
