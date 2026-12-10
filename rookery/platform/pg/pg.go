// Package pg is the platform's Postgres backend: the facilities (pg/store) and
// each part's storage (pg/<part>). Nothing outside pg/ reaches Postgres.
package pg

import (
	"log/slog"

	pgdata "github.com/aiviarium/rookery/rookery/platform/pg/data"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/messages"
	"github.com/aiviarium/rookery/rookery/platform/parts"
	"github.com/aiviarium/rookery/rookery/platform/pg/apps"
	"github.com/aiviarium/rookery/rookery/platform/pg/blobs"
	"github.com/aiviarium/rookery/rookery/platform/pg/entities"
	"github.com/aiviarium/rookery/rookery/platform/pg/settings"
)

// Storages are the parts' storage in pool. The data layer checks access
// with the platform's facilities and wakes on its signals.
func Storages(pool *pgxpool.Pool, platform api.Facilities, signals data.Signals, log *slog.Logger) (parts.Storages, error) {
	d, err := pgdata.New(pgdata.Options{Pool: pool, Platform: platform, Signals: signals, Log: log})
	if err != nil {
		return parts.Storages{}, err
	}
	return parts.Storages{Data: d, Apps: apps.Storage{Pool: pool}, Blobs: blobs.Storage{Pool: pool}, Entities: entities.Storage{Pool: pool}, Settings: settings.Storage{Pool: pool},
		Documents: func(o documents.Options) (*documents.Documents, error) {
			o.Data = d
			return documents.New(o)
		},
		Messages: func(o messages.Options) (*messages.Messages, error) {
			o.Data = d
			return messages.New(o)
		}}, nil
}
