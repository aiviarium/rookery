package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/aiviarium/rookery/rookery/internal/dyn"
	"github.com/aiviarium/rookery/rookery/rk"
)

type storage struct{ s *Store }

// maxValue is the largest stored value, as it is kept.
const maxValue = 1 << 20

// checkStorageKey holds Rookery to global values: it keeps none for a space
// or a person.
func checkStorageKey(k rk.StorageKey) error {
	if k.Scope != rk.StorageGlobal {
		return fmt.Errorf("stored values are global in Rookery, not %q ones: %w", k.Scope, rk.ErrInvalid)
	}
	if k.Owner != "" {
		return fmt.Errorf("a global value has no owner: %w", rk.ErrInvalid)
	}
	if k.Namespace == "" || len(k.Key) == 0 || len(k.Key) > 500 {
		return fmt.Errorf("a stored value has a namespace and a key of 1 to 500 bytes: %w", rk.ErrInvalid)
	}
	return nil
}

func scanEntry(row scanner) (rk.Entry, error) {
	var e rk.Entry
	var v []byte
	var rev, updated int64
	if err := row.Scan(&e.Key, &v, &rev, &updated); err != nil {
		return e, err
	}
	e.Revision, e.UpdatedAt = uint64(rev), fromDB(updated)
	var err error
	e.Value, err = dyn.Unmarshal(v)
	return e, err
}

func (x storage) Get(ctx context.Context, k rk.StorageKey) (*rk.Entry, error) {
	if err := checkStorageKey(k); err != nil {
		return nil, err
	}
	e, err := scanEntry(x.s.r.QueryRowContext(ctx, `SELECT key, value, revision, updated_at FROM storage
		WHERE namespace = ? AND scope = 'global' AND owner = '' AND key = ?`, k.Namespace, k.Key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &e, err
}

// setTx stores one value in an open transaction and answers its revision.
func (x storage) setTx(ctx context.Context, tx *sql.Tx, k rk.StorageKey, v rk.Value, ifRevision *uint64) (int64, error) {
	if err := checkStorageKey(k); err != nil {
		return 0, err
	}
	val, err := dyn.Marshal(v)
	if err != nil {
		return 0, err
	}
	if len(val) > maxValue {
		return 0, fmt.Errorf("a stored value is at most 1 MiB: %w", rk.ErrInvalid)
	}
	var cur int64
	err = tx.QueryRowContext(ctx, "SELECT revision FROM storage WHERE namespace = ? AND scope = 'global' AND owner = '' AND key = ?",
		k.Namespace, k.Key).Scan(&cur)
	found := !errors.Is(err, sql.ErrNoRows)
	if err != nil && found {
		return 0, err
	}
	if ifRevision != nil && (!found && *ifRevision != 0 || found && int64(*ifRevision) != cur) {
		return 0, fmt.Errorf("%s is not at revision %d: %w", k.Key, *ifRevision, rk.ErrConflict)
	}
	rev := cur + 1
	_, err = tx.ExecContext(ctx, `INSERT INTO storage (namespace, scope, owner, key, value, revision, updated_at) VALUES (?, 'global', '', ?, ?, ?, ?)
		ON CONFLICT (namespace, scope, owner, key) DO UPDATE SET value = excluded.value, revision = excluded.revision, updated_at = excluded.updated_at`,
		k.Namespace, k.Key, string(val), rev, toDB(now()))
	return rev, err
}

func (x storage) Set(ctx context.Context, k rk.StorageKey, v rk.Value, ifRevision *uint64) (uint64, error) {
	var rev int64
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		var err error
		rev, err = x.setTx(ctx, tx, k, v, ifRevision)
		return err
	})
	return uint64(rev), err
}

func (x storage) SetMany(ctx context.Context, sets []rk.StorageSet) ([]uint64, error) {
	revs := make([]uint64, len(sets))
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		for i, s := range sets {
			rev, err := x.setTx(ctx, tx, s.Key, s.Value, s.IfRevision)
			if err != nil {
				return err
			}
			revs[i] = uint64(rev)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return revs, nil
}

func (x storage) Delete(ctx context.Context, k rk.StorageKey, ifRevision *uint64) (bool, error) {
	if err := checkStorageKey(k); err != nil {
		return false, err
	}
	var deleted bool
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		deleted = false
		var cur int64
		err := tx.QueryRowContext(ctx, "SELECT revision FROM storage WHERE namespace = ? AND scope = 'global' AND owner = '' AND key = ?",
			k.Namespace, k.Key).Scan(&cur)
		if errors.Is(err, sql.ErrNoRows) {
			if ifRevision == nil || *ifRevision == 0 {
				return nil
			}
			return fmt.Errorf("%s is not at revision %d: %w", k.Key, *ifRevision, rk.ErrConflict)
		}
		if err != nil {
			return err
		}
		if ifRevision != nil && int64(*ifRevision) != cur {
			return fmt.Errorf("%s is at revision %d, not %d: %w", k.Key, cur, *ifRevision, rk.ErrConflict)
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM storage WHERE namespace = ? AND scope = 'global' AND owner = '' AND key = ?", k.Namespace, k.Key)
		deleted = err == nil
		return err
	})
	return deleted, err
}

func (x storage) List(ctx context.Context, l rk.StorageList) ([]rk.Entry, string, error) {
	if err := checkStorageKey(rk.StorageKey{Namespace: l.Namespace, Scope: l.Scope, Owner: l.Owner, Key: "-"}); err != nil {
		return nil, "", err
	}
	limit := l.Limit
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 1000)
	rows, err := x.s.r.QueryContext(ctx, `SELECT key, value, revision, updated_at FROM storage
		WHERE namespace = ? AND scope = 'global' AND owner = '' AND substr(key, 1, length(?)) = ? AND key > ?
		ORDER BY key LIMIT ?`, l.Namespace, l.Prefix, l.Prefix, l.After, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var es []rk.Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, "", err
		}
		es = append(es, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(es) > limit {
		es = es[:limit]
		next = es[limit-1].Key
	}
	return es, next, nil
}
