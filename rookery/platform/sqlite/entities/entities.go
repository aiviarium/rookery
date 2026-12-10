// Package entities is entities.Storage on SQLite: the entities, refs and
// aliases tables, with an FTS5 index kept by the writes.
package entities

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

// Storage keeps the index in db.
type Storage struct{ DB *sql.DB }

var _ entities.Storage = Storage{}

// Put implements entities.Storage.
func (s Storage) Put(ctx context.Context, namespace string, x entities.Entity, text string, refs []string) (time.Time, error) {
	var updated time.Time
	err := dbtx.Begin(ctx, s.DB, func(ctx context.Context, tx *sql.Tx) error {
		var have string
		err := tx.QueryRowContext(ctx, "SELECT namespace FROM entities WHERE uri = ?", x.URI).Scan(&have)
		if err == nil && namespace != "" && have != x.Namespace {
			return fmt.Errorf("%w: %s is %s's entity", api.ErrDenied, x.URI, have)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var space any
		if x.Space != nil {
			space = x.Space[:]
		}
		var at int64
		sql := `INSERT INTO entities (scheme, id, uri, namespace, title, subtitle, icon, space_id, parent, private, owner, search_text, updated_at)
			VALUES (?, ?, ?, ?, ?, nullif(?, ''), nullif(?, ''), ?, nullif(?, ''), ?, nullif(?, ''), ?, ?)
			ON CONFLICT (scheme, id) DO UPDATE SET namespace = EXCLUDED.namespace, title = EXCLUDED.title, subtitle = EXCLUDED.subtitle,
			  icon = EXCLUDED.icon, space_id = EXCLUDED.space_id, parent = EXCLUDED.parent, private = EXCLUDED.private, owner = EXCLUDED.owner,
			  search_text = EXCLUDED.search_text, updated_at = EXCLUDED.updated_at`
		res, err := tx.ExecContext(ctx, sql, x.Scheme, x.ID, x.URI, x.Namespace, x.Title, x.Subtitle, x.Icon, space, x.Parent, dbtx.Bool(x.Private), x.Owner, text, dbtx.Now())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("entities: insert affected %d", n)
		}
		if err := tx.QueryRowContext(ctx, "SELECT updated_at FROM entities WHERE uri = ?", x.URI).Scan(&at); err != nil {
			return err
		}
		if err != nil {
			return err
		}
		updated = time.UnixMicro(at).UTC()
		if _, err := tx.ExecContext(ctx, "DELETE FROM entities_fts WHERE uri = ?", x.URI); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO entities_fts (uri, title, subtitle, text) VALUES (?, ?, ?, ?)",
			x.URI, x.Title, x.Subtitle, text); err != nil {
			return err
		}
		return setRefs(ctx, tx, x.URI, "", refs)
	})
	return updated, err
}

func setRefs(ctx context.Context, tx *sql.Tx, src, field string, targets []string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM refs WHERE src = ? AND field = ?", src, field); err != nil {
		return err
	}
	for _, t := range targets {
		if _, err := tx.ExecContext(ctx, "INSERT INTO refs (src, field, dst) VALUES (?, ?, ?) ON CONFLICT DO NOTHING", src, field, t); err != nil {
			return err
		}
	}
	return nil
}

// SetRefs implements entities.Storage.
func (s Storage) SetRefs(ctx context.Context, src, field string, targets []string) error {
	return dbtx.Begin(ctx, s.DB, func(ctx context.Context, tx *sql.Tx) error { return setRefs(ctx, tx, src, field, targets) })
}

// Namespace implements entities.Storage.
func (s Storage) Namespace(ctx context.Context, uri string) (string, bool, error) {
	var have string
	err := dbtx.On(ctx, s.DB).QueryRowContext(ctx, "SELECT namespace FROM entities WHERE uri = ?", uri).Scan(&have)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return have, err == nil, err
}

// Delete implements entities.Storage.
func (s Storage) Delete(ctx context.Context, uri string) error {
	return dbtx.Begin(ctx, s.DB, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM entities WHERE uri = ?", uri); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM entities_fts WHERE uri = ?", uri); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM refs WHERE src = ?", uri)
		return err
	})
}

// PutAlias implements entities.Storage.
func (s Storage) PutAlias(ctx context.Context, uri, target, namespace string) error {
	_, err := dbtx.On(ctx, s.DB).ExecContext(ctx, `INSERT INTO entity_aliases (uri, target, namespace, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (uri) DO UPDATE SET target = EXCLUDED.target, namespace = EXCLUDED.namespace, created_at = EXCLUDED.created_at`,
		uri, target, namespace, dbtx.Now())
	return err
}

// Aliases implements entities.Storage.
func (s Storage) Aliases(ctx context.Context, uris []string) (map[string]string, error) {
	out := map[string]string{}
	if len(uris) == 0 {
		return out, nil
	}
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, "SELECT uri, target FROM entity_aliases WHERE uri IN ("+dbtx.In(len(uris))+")", toAny(uris)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u, t string
		if err := rows.Scan(&u, &t); err != nil {
			return nil, err
		}
		out[u] = t
	}
	return out, rows.Err()
}

const columns = "uri, scheme, id, namespace, title, coalesce(subtitle, ''), coalesce(icon, ''), space_id, coalesce(parent, ''), private, coalesce(owner, ''), updated_at"

const columnsQ = "entities.uri, entities.scheme, entities.id, entities.namespace, entities.title, coalesce(entities.subtitle, ''), coalesce(entities.icon, ''), entities.space_id, coalesce(entities.parent, ''), entities.private, coalesce(entities.owner, ''), entities.updated_at"

func scanEntity(row scanner) (entities.Entity, error) {
	var x entities.Entity
	var space []byte
	var at int64
	err := row.Scan(&x.URI, &x.Scheme, &x.ID, &x.Namespace, &x.Title, &x.Subtitle, &x.Icon, &space, &x.Parent, &x.Private, &x.Owner, &at)
	if space != nil {
		id := dbtx.IDOf(space)
		x.Space = &id
	}
	x.UpdatedAt = time.UnixMicro(at).UTC()
	return x, err
}

type scanner interface{ Scan(...any) error }

// Load implements entities.Storage.
func (s Storage) Load(ctx context.Context, uris []string) (map[string]entities.Entity, error) {
	out := map[string]entities.Entity{}
	if len(uris) == 0 {
		return out, nil
	}
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, "SELECT "+columns+" FROM entities WHERE uri IN ("+dbtx.In(len(uris))+")", toAny(uris)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		x, err := scanEntity(rows)
		if err != nil {
			return nil, err
		}
		out[x.URI] = x
	}
	return out, rows.Err()
}

// Find implements entities.Storage.
func (s Storage) Find(ctx context.Context, f entities.Find) ([]entities.Found, error) {
	where := []string{"1"}
	var args []any
	arg := func(x any) string { args = append(args, x); return "?" }
	score := "0.0"
	order := "entities.updated_at DESC, entities.uri"
	if len(f.Words) > 0 {
		p := arg(prefixQuery(f.Words))
		where = append(where, "entities_fts MATCH "+p)
		if !f.NoScore {
			score = "-bm25(entities_fts, 10.0, 5.0, 1.0)"
			order = "score DESC, entities.updated_at DESC, entities.uri"
		}
	}
	if len(f.Spaces) > 0 {
		vals := make([]any, len(f.Spaces))
		for i := range f.Spaces {
			vals[i] = f.Spaces[i][:]
		}
		where = append(where, "entities.space_id IN ("+in(&args, vals)+")")
	}
	if len(f.Schemes) > 0 {
		vals := make([]any, len(f.Schemes))
		for i := range f.Schemes {
			vals[i] = f.Schemes[i]
		}
		where = append(where, "entities.scheme IN ("+in(&args, vals)+")")
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 50
	}
	snippet := "''"
	if len(f.Words) > 0 {
		snippet = "snippet(entities_fts, 3, '', '', '…', 20)"
	}
	q := "SELECT " + columnsQ + ", " + score + " AS score, " + snippet + " FROM entities"
	if len(f.Words) > 0 {
		q += " JOIN entities_fts ON entities_fts.uri = entities.uri"
	}
	q += " WHERE " + strings.Join(where, " AND ") + " ORDER BY " + order + " LIMIT " + strconv.Itoa(limit) + " OFFSET " + strconv.Itoa(f.Offset)
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entities.Found
	for rows.Next() {
		var x entities.Found
		var space []byte
		var at int64
		if err := rows.Scan(&x.URI, &x.Scheme, &x.ID, &x.Namespace, &x.Title, &x.Subtitle, &x.Icon, &space, &x.Parent, &x.Private, &x.Owner, &at, &x.Score, &x.Snippet); err != nil {
			return nil, err
		}
		x.UpdatedAt = time.UnixMicro(at).UTC()
		if space != nil {
			id := dbtx.IDOf(space)
			x.Space = &id
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Text implements entities.Storage.
func (s Storage) Text(ctx context.Context, uri string) (string, error) {
	var st string
	err := dbtx.On(ctx, s.DB).QueryRowContext(ctx, "SELECT search_text FROM entities WHERE uri = ?", uri).Scan(&st)
	return st, err
}

// Refs implements entities.Storage.
func (s Storage) Refs(ctx context.Context, uri string, to bool) ([]entities.Ref, error) {
	q := "SELECT src, field, dst FROM refs WHERE src = ? ORDER BY rowid, dst"
	if to {
		q = `SELECT src, field, dst FROM refs
			WHERE dst = ? OR dst IN (SELECT uri FROM entity_aliases WHERE target = ?) ORDER BY rowid, src`
	}
	rows, err := dbtx.On(ctx, s.DB).QueryContext(ctx, q, uri)
	if to {
		rows, err = dbtx.On(ctx, s.DB).QueryContext(ctx, q, uri, uri)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entities.Ref
	for rows.Next() {
		var x entities.Ref
		if err := rows.Scan(&x.From, &x.Field, &x.To); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func prefixQuery(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"*`
	}
	return strings.Join(q, " AND ")
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i := range s {
		out[i] = s[i]
	}
	return out
}

func in(args *[]any, vals []any) string {
	marks := make([]string, len(vals))
	for i := range vals {
		*args = append(*args, vals[i])
		marks[i] = "?"
	}
	return strings.Join(marks, ", ")
}
