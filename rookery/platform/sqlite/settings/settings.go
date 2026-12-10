// Package settings is settings.Storage on SQLite: the setting_decls and
// setting_values tables.
package settings

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/settings"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

// Storage keeps the settings in db.
type Storage struct{ DB *sql.DB }

var _ settings.Storage = Storage{}

// SetDeclarations implements settings.Storage.
func (s Storage) SetDeclarations(ctx context.Context, app string, decls map[string][]byte) error {
	return dbtx.Begin(ctx, s.DB, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM setting_decls WHERE namespace = ?", app); err != nil {
			return err
		}
		for k, b := range decls {
			if _, err := tx.ExecContext(ctx, "INSERT INTO setting_decls (namespace, key, decl) VALUES (?, ?, ?)", app, k, b); err != nil {
				return err
			}
		}
		return nil
	})
}

// ForgetDeclarations implements settings.Storage.
func (s Storage) ForgetDeclarations(ctx context.Context, app string, purge bool) error {
	return dbtx.Begin(ctx, s.DB, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM setting_decls WHERE namespace = ?", app); err != nil || !purge {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM setting_values WHERE namespace = ?", app)
		return err
	})
}

// Declarations implements settings.Storage.
func (s Storage) Declarations(ctx context.Context, namespace string) ([][]byte, error) {
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, "SELECT decl FROM setting_decls WHERE namespace = ? ORDER BY key", namespace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := [][]byte{}
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// DeclarationCounts implements settings.Storage.
func (s Storage) DeclarationCounts(ctx context.Context) (map[string]int, error) {
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, "SELECT namespace, count(*) FROM setting_decls GROUP BY namespace")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var ns string
		var n int
		if err := rows.Scan(&ns, &n); err != nil {
			return nil, err
		}
		out[ns] = n
	}
	return out, rows.Err()
}

// PutValue implements settings.Storage.
func (s Storage) PutValue(ctx context.Context, namespace, key string, scope settings.Scope, subject string, v settings.Stored, by string) error {
	_, err := dbtx.On(ctx, s.DB).ExecContext(ctx, `INSERT INTO setting_values (namespace, key, scope, subject, value, sealed, locked, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (namespace, key, scope, subject)
		DO UPDATE SET value = EXCLUDED.value, sealed = EXCLUDED.sealed, locked = EXCLUDED.locked, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		namespace, key, string(scope), subject, v.Value, v.Sealed, dbtx.Bool(v.Locked), by, dbtx.Now())
	return err
}

// DeleteValue implements settings.Storage.
func (s Storage) DeleteValue(ctx context.Context, namespace, key string, scope settings.Scope, subject string) (bool, error) {
	t, err := dbtx.On(ctx, s.DB).ExecContext(ctx, `DELETE FROM setting_values WHERE namespace = ? AND key = ? AND scope = ? AND subject = ?`,
		namespace, key, string(scope), subject)
	if err != nil {
		return false, err
	}
	n, _ := t.RowsAffected()
	return n > 0, nil
}

// Values implements settings.Storage.
func (s Storage) Values(ctx context.Context, namespace string, key *string, layers []settings.At) (map[string]map[string]settings.Stored, error) {
	where := make([]string, len(layers))
	args := []any{namespace}
	if key != nil {
		args = append(args, *key)
	}
	for i, a := range layers {
		where[i] = "(v.scope = ? AND v.subject = ?)"
		args = append(args, string(a.Scope), a.Subject())
	}
	sql := `SELECT v.key, v.scope, v.subject, v.value, v.sealed, v.locked FROM setting_values v WHERE v.namespace = ?`
	if key != nil {
		sql += " AND v.key = ?"
	}
	if len(where) == 0 {
		return map[string]map[string]settings.Stored{}, nil
	}
	sql += " AND (" + strings.Join(where, " OR ") + ")"
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]settings.Stored{}
	for rows.Next() {
		var k, sc, subj string
		var value, sealed []byte
		var locked int64
		if err := rows.Scan(&k, &sc, &subj, &value, &sealed, &locked); err != nil {
			return nil, err
		}
		if out[k] == nil {
			out[k] = map[string]settings.Stored{}
		}
		out[k][sc+"|"+subj] = settings.Stored{Value: value, Sealed: sealed, Locked: locked != 0}
	}
	return out, rows.Err()
}

// Ancestors implements settings.Storage.
func (s Storage) Ancestors(ctx context.Context, id [16]byte) ([][16]byte, error) {
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, `WITH RECURSIVE up(id, parent, depth) AS (
			SELECT id, parent, 0 FROM spaces WHERE id = ?
			UNION ALL
			SELECT s.id, s.parent, up.depth + 1 FROM spaces s JOIN up ON s.id = up.parent WHERE up.depth < 32
		) SELECT id FROM up ORDER BY depth DESC`, dbtx.IDArg(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := [][16]byte{}
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		out = append(out, dbtx.IDOf(b))
	}
	return out, rows.Err()
}

var _ = fmt.Sprintf
