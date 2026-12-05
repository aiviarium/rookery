package state

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"

	"github.com/aiviarium/rookery/rookery/rk"
)

type secrets struct{ s *Store }

func checkSecret(k rk.SecretKey) error {
	if k.Namespace == "" {
		return fmt.Errorf("a secret has a namespace: %w", rk.ErrInvalid)
	}
	return checkSecretName(k.Name)
}

func checkSecretName(name string) error {
	if name == "" || len(name) > 200 || strings.ContainsFunc(name, unicode.IsControl) {
		return fmt.Errorf("a secret's name is 1 to 200 characters, without control characters: %w", rk.ErrInvalid)
	}
	return nil
}

// A sealed value is bound to its row: a copy in another row does not open.
func secretContext(k rk.SecretKey) string {
	return "secrets/" + k.Namespace + "/" + k.Owner + "/" + k.Name
}

func (x secrets) Set(ctx context.Context, k rk.SecretKey, value []byte, by string) error {
	if err := checkSecret(k); err != nil {
		return err
	}
	if len(value) > rk.MaxSecret {
		return fmt.Errorf("a secret is at most 64 KiB: %w", rk.ErrInvalid)
	}
	sealed := x.s.o.Key.Seal(value, secretContext(k))
	return x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO secrets (namespace, owner, name, sealed, updated_by, updated_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (namespace, owner, name) DO UPDATE SET sealed = excluded.sealed, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			k.Namespace, k.Owner, k.Name, sealed, by, toDB(now()))
		return err
	})
}

func (x secrets) Get(ctx context.Context, k rk.SecretKey) ([]byte, error) {
	return x.get(ctx, x.s.r, k)
}

func (x secrets) get(ctx context.Context, q querier, k rk.SecretKey) ([]byte, error) {
	var sealed []byte
	err := q.QueryRowContext(ctx, "SELECT sealed FROM secrets WHERE namespace = ? AND owner = ? AND name = ?", k.Namespace, k.Owner, k.Name).Scan(&sealed)
	if err != nil {
		return nil, notFound(err, "secret "+k.Namespace+"/"+k.Name)
	}
	v, err := x.s.o.Key.Open(sealed, secretContext(k))
	if err != nil {
		return nil, fmt.Errorf("opening secret %s/%s: %w", k.Namespace, k.Name, err)
	}
	return v, nil
}

func (x secrets) List(ctx context.Context, q rk.SecretQuery) ([]rk.SecretInfo, error) {
	var where []string
	var args []any
	if q.Namespace != "" {
		where = append(where, "namespace = ?")
		args = append(args, q.Namespace)
	}
	if q.Owners != nil {
		if len(q.Owners) == 0 {
			return nil, nil
		}
		where = append(where, "owner IN ("+placeholders(len(q.Owners))+")")
		for _, o := range q.Owners {
			args = append(args, o)
		}
	}
	query := "SELECT namespace, owner, name, updated_at, updated_by FROM secrets"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	rows, err := x.s.r.QueryContext(ctx, query+" ORDER BY namespace, name, owner", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.SecretInfo
	for rows.Next() {
		var i rk.SecretInfo
		var at int64
		if err := rows.Scan(&i.Key.Namespace, &i.Key.Owner, &i.Key.Name, &at, &i.UpdatedBy); err != nil {
			return nil, err
		}
		i.UpdatedAt = fromDB(at)
		out = append(out, i)
	}
	return out, rows.Err()
}

func (x secrets) Delete(ctx context.Context, k rk.SecretKey) (bool, error) {
	var deleted bool
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM secrets WHERE namespace = ? AND owner = ? AND name = ?", k.Namespace, k.Owner, k.Name)
		if err != nil {
			return err
		}
		c, _ := res.RowsAffected()
		deleted = c > 0
		return nil
	})
	return deleted, err
}

// Rename opens the value and seals it again under its new name.
func (x secrets) Rename(ctx context.Context, k rk.SecretKey, name, by string) error {
	if err := checkSecretName(name); err != nil {
		return err
	}
	return x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		v, err := x.get(ctx, tx, k)
		if err != nil {
			return err
		}
		to := k
		to.Name = name
		_, err = tx.ExecContext(ctx, `UPDATE secrets SET name = ?, sealed = ?, updated_by = ?, updated_at = ?
			WHERE namespace = ? AND owner = ? AND name = ?`, name, x.s.o.Key.Seal(v, secretContext(to)), by, toDB(now()), k.Namespace, k.Owner, k.Name)
		if isUnique(err) {
			return fmt.Errorf("there is a secret %s already: %w", name, rk.ErrExists)
		}
		return err
	})
}
