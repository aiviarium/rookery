package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"github.com/aiviarium/rookery/platform/plugins"
	"github.com/aiviarium/rookery/rookery/rk"
)

// pluginStore is the installed plugins and the Web Profile's sealed keys,
// as platform/plugins keeps them.
type pluginStore struct{ s *Store }

var _ plugins.Store = pluginStore{}

const recordCols = "id, dir, source, source_commit, version, manifest, definition, enabled, problem, installed_at, updated_at"

func scanRecord(row scanner) (plugins.Record, error) {
	var r plugins.Record
	var installed, updated int64
	err := row.Scan(&r.ID, &r.Dir, &r.Source, &r.Commit, &r.Version, &r.Manifest, &r.Definition, &r.Enabled, &r.Problem, &installed, &updated)
	r.InstalledAt, r.UpdatedAt = fromDB(installed), fromDB(updated)
	return r, err
}

func (p pluginStore) List(ctx context.Context) ([]plugins.Record, error) {
	rows, err := p.s.r.QueryContext(ctx, "SELECT "+recordCols+" FROM plugins ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []plugins.Record
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p pluginStore) Get(ctx context.Context, id string) (plugins.Record, error) {
	r, err := scanRecord(p.s.r.QueryRowContext(ctx, "SELECT "+recordCols+" FROM plugins WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return plugins.Record{}, fmt.Errorf("plugin %s: %w", id, rk.ErrNotFound)
	}
	return r, err
}

func putRecord(ctx context.Context, tx *sql.Tx, r plugins.Record) error {
	at := toDB(now())
	_, err := tx.ExecContext(ctx, `INSERT INTO plugins (id, dir, source, source_commit, version, manifest, definition, enabled, problem, installed_at, updated_at)
		VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?10)
		ON CONFLICT (id) DO UPDATE SET dir = ?2, source = ?3, source_commit = ?4, version = ?5, manifest = ?6,
			definition = ?7, enabled = ?8, problem = ?9, updated_at = ?10`,
		r.ID, r.Dir, r.Source, r.Commit, r.Version, r.Manifest, r.Definition, boolArg(r.Enabled), r.Problem, at)
	return err
}

func (p pluginStore) Put(ctx context.Context, r plugins.Record) error {
	return p.s.write(ctx, func(tx *sql.Tx, _ *notes) error { return putRecord(ctx, tx, r) })
}

func (p pluginStore) Delete(ctx context.Context, id string) error {
	return p.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM plugins WHERE id = ?", id)
		return err
	})
}

func (p pluginStore) SetProblem(ctx context.Context, id, problem string) error {
	return p.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		_, err := tx.ExecContext(ctx, "UPDATE plugins SET problem = ?, updated_at = ? WHERE id = ?", problem, toDB(now()), id)
		return err
	})
}

func (p pluginStore) Key(ctx context.Context, name string) ([]byte, bool, error) {
	return key(ctx, p.s.r, name)
}

func key(ctx context.Context, q querier, name string) ([]byte, bool, error) {
	var b []byte
	err := q.QueryRowContext(ctx, "SELECT sealed FROM web_keys WHERE name = ?", name).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return b, err == nil, err
}

func (p pluginStore) AddKey(ctx context.Context, name string, sealed []byte) ([]byte, error) {
	var out []byte
	err := p.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO web_keys (name, sealed, created_at) VALUES (?, ?, ?) ON CONFLICT (name) DO NOTHING",
			name, sealed, toDB(now())); err != nil {
			return err
		}
		var err error
		out, _, err = key(ctx, tx, name)
		return err
	})
	return out, err
}

func (p pluginStore) Interfaces(ctx context.Context, plugin string) ([][]byte, error) {
	rows, err := p.s.r.QueryContext(ctx, "SELECT document FROM plugin_interfaces WHERE plugin = ? ORDER BY seq", plugin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]byte
	for rows.Next() {
		var doc []byte
		if err := rows.Scan(&doc); err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, rows.Err()
}

func addInterfaces(ctx context.Context, tx *sql.Tx, plugin string, docs [][]byte) error {
	for _, doc := range docs {
		if len(doc) == 0 {
			continue
		}
		sum := sha256.Sum256(doc)
		if _, err := tx.ExecContext(ctx, `INSERT INTO plugin_interfaces (plugin, digest, document, seq, added_at)
			VALUES (?, ?, ?, (SELECT coalesce(max(seq), 0) + 1 FROM plugin_interfaces), ?) ON CONFLICT (plugin, digest) DO NOTHING`,
			plugin, sum[:], doc, toDB(now())); err != nil {
			return err
		}
	}
	return nil
}

func (p pluginStore) AddInterfaces(ctx context.Context, plugin string, docs [][]byte) error {
	return p.s.write(ctx, func(tx *sql.Tx, _ *notes) error { return addInterfaces(ctx, tx, plugin, docs) })
}

func (p pluginStore) Save(ctx context.Context, r plugins.Record, docs [][]byte) error {
	return p.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		if err := putRecord(ctx, tx, r); err != nil {
			return err
		}
		return addInterfaces(ctx, tx, r.ID, docs)
	})
}
