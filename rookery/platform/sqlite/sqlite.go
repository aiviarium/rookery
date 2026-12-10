// Package sqlite is the platform's SQLite backend: the facilities (sqlite/store)
// and each part's storage (sqlite/<part>). Nothing outside sqlite/ reaches
// SQLite, as nothing outside pg/ reaches Postgres.
package sqlite

import (
	"log/slog"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/issues"
	"github.com/aiviarium/rookery/rookery/platform/messages"
	"github.com/aiviarium/rookery/rookery/platform/parts"
	"github.com/aiviarium/rookery/rookery/platform/sources"
	sqlapps "github.com/aiviarium/rookery/rookery/platform/sqlite/apps"
	sqlblobs "github.com/aiviarium/rookery/rookery/platform/sqlite/blobs"
	sqldata "github.com/aiviarium/rookery/rookery/platform/sqlite/data"
	sqlentities "github.com/aiviarium/rookery/rookery/platform/sqlite/entities"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/migrations"
	sqlsettings "github.com/aiviarium/rookery/rookery/platform/sqlite/settings"
	sqlsources "github.com/aiviarium/rookery/rookery/platform/sqlite/sources"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/store"
)

// Storages are the parts' storage in the store. The data layer checks
// access with the platform's facilities and wakes on its signals.
func Storages(st *store.Store, platform api.Facilities, signals data.Signals, log *slog.Logger) (parts.Storages, error) {
	d, err := sqldata.New(sqldata.Options{Pool: st.Writer(), Platform: platform, Signals: signals, Log: log})
	if err != nil {
		return parts.Storages{}, err
	}
	return parts.Storages{
		Data:     d,
		Apps:     sqlapps.Storage{DB: st.Writer()},
		Blobs:    sqlblobs.Storage{DB: st.Writer()},
		Entities: sqlentities.Storage{DB: st.Writer()},
		Documents: func(o documents.Options) (*documents.Documents, error) {
			o.Data = d
			return documents.New(o)
		},
		Settings: sqlsettings.Storage{DB: st.Writer()},
		Sources: func(d sources.Deps) (sources.Storage, error) {
			return sqlsources.New(sqlsources.Options{DB: st.Writer(), Platform: d.Platform, Entities: d.Entities, Log: d.Log})
		},
		Messages: func(o messages.Options) (*messages.Messages, error) {
			o.Data = d
			return messages.New(o)
		},
		Issues: func(o issues.Options) (*issues.Issues, error) {
			o.Data = d
			return issues.New(o)
		},
	}, nil
}

// NewestSchema is the newest migration this program knows: a backup made
// with a newer one is refused.
func NewestSchema() int {
	ms, err := migrations.All()
	if err != nil || len(ms) == 0 {
		return 0
	}
	return ms[len(ms)-1].Version
}
