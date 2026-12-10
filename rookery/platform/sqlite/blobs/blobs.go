// Package blobs is blobs.Storage on SQLite: the table blobs, kept by the
// one writer transaction, which also excludes the files' placement.
package blobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

// Storage keeps the blobs' records in DB.
type Storage struct{ DB *sql.DB }

var _ blobs.Storage = Storage{}

// Insert implements blobs.Storage. One writer transaction serialises the
// insert, so place runs before any other blob with the same bytes is
// inserted or deleted, as the advisory lock does on Postgres.
func (s Storage) Insert(ctx context.Context, b *blobs.Blob, place func() error) error {
	return dbtx.Begin(ctx, s.DB, func(ctx context.Context, tx *sql.Tx) error {
		var at int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO blobs (id, sha256, size, content_type, name, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING created_at`,
			dbtx.IDArg(b.ID), b.SHA256, int64(b.Size), b.ContentType, b.Name, b.CreatedBy, dbtx.Now()).Scan(&at); err != nil {
			return err
		}
		b.CreatedAt = dbtx.At(at)
		return place()
	})
}

// Get implements blobs.Storage.
func (s Storage) Get(ctx context.Context, id [16]byte) (blobs.Blob, error) {
	out := blobs.Blob{ID: id}
	var size, at int64
	err := dbtx.On(ctx, s.DB).QueryRowContext(ctx, `SELECT sha256, size, content_type, name, created_by, created_at
		FROM blobs WHERE id = ?`, dbtx.IDArg(id)).
		Scan(&out.SHA256, &size, &out.ContentType, &out.Name, &out.CreatedBy, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return out, fmt.Errorf("%w: no blob %s", api.ErrNotFound, ids.Hex(id))
	}
	if err != nil {
		return out, err
	}
	out.Size, out.CreatedAt = uint64(size), dbtx.At(at)
	return out, nil
}

// Delete implements blobs.Storage.
func (s Storage) Delete(ctx context.Context, id [16]byte, last func(sum []byte)) (bool, error) {
	found := false
	err := dbtx.Begin(ctx, s.DB, func(ctx context.Context, tx *sql.Tx) error {
		var sum []byte
		err := tx.QueryRowContext(ctx, "SELECT sha256 FROM blobs WHERE id = ?", dbtx.IDArg(id)).Scan(&sum)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM blobs WHERE id = ?", dbtx.IDArg(id))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		found = true
		var others int64
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM blobs WHERE sha256 = ?)", sum).Scan(&others); err != nil {
			return err
		}
		if others == 0 {
			last(sum)
		}
		return nil
	})
	return found, err
}

// WithSHA256 implements blobs.Storage.
func (s Storage) WithSHA256(ctx context.Context, sum []byte) ([][16]byte, error) {
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, "SELECT id FROM blobs WHERE sha256 = ? ORDER BY created_at, id", sum)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][16]byte
	for rows.Next() {
		var id []byte
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, dbtx.IDOf(id))
	}
	return out, rows.Err()
}

// List implements blobs.Storage: every blob's record, oldest first.
func (s Storage) List(ctx context.Context) ([]blobs.Blob, error) {
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, `SELECT id, sha256, size, content_type, name, created_by, created_at
		FROM blobs ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []blobs.Blob
	for rows.Next() {
		var b blobs.Blob
		var id []byte
		var size, at int64
		if err := rows.Scan(&id, &b.SHA256, &size, &b.ContentType, &b.Name, &b.CreatedBy, &at); err != nil {
			return nil, err
		}
		b.ID, b.Size, b.CreatedAt = dbtx.IDOf(id), uint64(size), dbtx.At(at)
		out = append(out, b)
	}
	return out, rows.Err()
}
