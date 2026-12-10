// Package apps is apps.Storage on SQLite: the apps table.
package apps

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/apps"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

// Storage keeps the apps' records in db.
type Storage struct{ DB *sql.DB }

var _ apps.Storage = Storage{}

const columns = "namespace, version, declared_by, declared_at"

func scan(row *sql.Row) (apps.Record, error) {
	var x apps.Record
	var at int64
	err := row.Scan(&x.Namespace, &x.Version, &x.DeclaredBy, &at)
	x.DeclaredAt = dbtx.At(at)
	return x, err
}

// Put implements apps.Storage.
func (s Storage) Put(ctx context.Context, r apps.Record) error {
	_, err := dbtx.On(ctx, s.DB).ExecContext(ctx, `INSERT INTO apps (namespace, version, declared_by, declared_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (namespace) DO UPDATE SET version = EXCLUDED.version, declared_by = EXCLUDED.declared_by, declared_at = EXCLUDED.declared_at`,
		r.Namespace, r.Version, r.DeclaredBy, dbtx.Now())
	return err
}

// Get implements apps.Storage.
func (s Storage) Get(ctx context.Context, ns string) (apps.Record, error) {
	r, err := scan(dbtx.On(ctx, s.DB).QueryRowContext(ctx, "SELECT "+columns+" FROM apps WHERE namespace = ?", ns))
	if errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("%w: no app %s", api.ErrNotFound, ns)
	}
	return r, err
}

// List implements apps.Storage.
func (s Storage) List(ctx context.Context) ([]apps.Record, error) {
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, "SELECT "+columns+" FROM apps ORDER BY namespace")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []apps.Record{}
	for rows.Next() {
		var x apps.Record
		var at int64
		if err := rows.Scan(&x.Namespace, &x.Version, &x.DeclaredBy, &at); err != nil {
			return nil, err
		}
		x.DeclaredAt = dbtx.At(at)
		out = append(out, x)
	}
	return out, rows.Err()
}

// Delete implements apps.Storage.
func (s Storage) Delete(ctx context.Context, ns string) (bool, error) {
	t, err := dbtx.On(ctx, s.DB).ExecContext(ctx, "DELETE FROM apps WHERE namespace = ?", ns)
	if err != nil {
		return false, err
	}
	n, _ := t.RowsAffected()
	return n > 0, nil
}
