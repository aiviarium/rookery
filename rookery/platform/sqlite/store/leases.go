package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

type leases struct{ s *Store }

func checkTTL(ttl time.Duration) error {
	if ttl <= 0 || ttl > 24*time.Hour {
		return fmt.Errorf("a lease lasts from a millisecond to a day: %w", api.ErrInvalid)
	}
	return nil
}

func scanLease(row scanner) (api.FencedLease, error) {
	var l api.FencedLease
	var fence int64
	var expires sql.NullInt64
	err := row.Scan(&l.Name, &l.Holder, &fence, &expires)
	l.Fence = uint64(fence)
	if expires.Valid {
		l.ExpiresAt = at(expires.Int64)
	}
	return l, err
}

func (x leases) Acquire(ctx context.Context, name, holder string, ttl time.Duration) (api.FencedLease, error) {
	if err := checkTTL(ttl); err != nil {
		return api.FencedLease{}, err
	}
	if name == "" || holder == "" {
		return api.FencedLease{}, fmt.Errorf("a lease has a name and a holder: %w", api.ErrInvalid)
	}
	nowm := now()
	until := nowm + int64(ttl/time.Microsecond)
	var fence int64
	err := dbtx.Begin(ctx, x.s.w, func(ctx context.Context, tx *sql.Tx) error {
		var held sql.NullString
		var expires sql.NullInt64
		err := tx.QueryRowContext(ctx, "SELECT fence, holder, expires_at FROM leases WHERE name = ?", name).Scan(&fence, &held, &expires)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			fence = 1
			_, err = tx.ExecContext(ctx, "INSERT INTO leases (name, holder, fence, expires_at) VALUES (?, ?, ?, ?)", name, holder, fence, until)
			return err
		case err != nil:
			return err
		case !held.Valid || !expires.Valid || expires.Int64 <= nowm || held.String == holder:
			if !held.Valid || held.String != holder || (expires.Valid && expires.Int64 <= nowm) {
				fence++
			}
			_, err = tx.ExecContext(ctx, "UPDATE leases SET holder = ?, fence = ?, expires_at = ? WHERE name = ?", holder, fence, until, name)
			return err
		default:
			return fmt.Errorf("lease %s is held by another: %w", name, api.ErrConflict)
		}
	})
	if err != nil {
		return api.FencedLease{}, err
	}
	return api.FencedLease{Name: name, Holder: holder, Fence: uint64(fence), ExpiresAt: at(until)}, nil
}

func (x leases) Renew(ctx context.Context, name, holder string, fence uint64, ttl time.Duration) (api.FencedLease, error) {
	if err := checkTTL(ttl); err != nil {
		return api.FencedLease{}, err
	}
	until := now() + int64(ttl/time.Microsecond)
	var got int64
	err := dbtx.On(ctx, x.s.w).QueryRowContext(ctx, `UPDATE leases SET expires_at = ? WHERE name = ? AND holder = ? AND fence = ? AND expires_at > ?
		RETURNING expires_at`, until, name, holder, int64(fence), now()).Scan(&got)
	if errors.Is(err, sql.ErrNoRows) {
		return api.FencedLease{}, fmt.Errorf("lease %s at fence %d is not the holder's any more: %w", name, fence, api.ErrConflict)
	}
	return api.FencedLease{Name: name, Holder: holder, Fence: fence, ExpiresAt: at(got)}, err
}

func (x leases) Release(ctx context.Context, name, holder string, fence uint64) error {
	_, err := dbtx.On(ctx, x.s.w).ExecContext(ctx, `UPDATE leases SET holder = NULL, expires_at = NULL WHERE name = ? AND holder = ? AND fence = ?`,
		name, holder, int64(fence))
	return err
}

func (x leases) Inspect(ctx context.Context, name string) (*api.FencedLease, error) {
	l, err := scanLease(dbtx.On(ctx, x.s.w).QueryRowContext(ctx, `SELECT name, holder, fence, expires_at FROM leases
		WHERE name = ? AND holder IS NOT NULL AND expires_at > ?`, name, now()))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}
