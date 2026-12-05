package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/platform/jobs"
	"github.com/aiviarium/rookery/rookery/internal/signal"
	"github.com/aiviarium/rookery/rookery/rk"
)

// access is grants and owners on resources. Rookery's resources are not
// inside one another, so there are no parents and nothing is inherited.
// A grant or an owner goes into the hub's document (a host's grants are
// its node's policy), so a change to either is a change of the desired state.
type access struct{ s *Store }

func checkPrincipal(p string) error {
	if _, _, guest := guestOf(p); p == "*" || guest {
		return nil
	}
	kind, id, ok := strings.Cut(p, ":")
	if ok && kind == "plugin" {
		// A plugin acting on its own holds what it is granted, like a person.
		return plugindef.ValidID(id)
	}
	if !ok || id == "" || kind != "user" && kind != "group" && kind != "node" {
		return fmt.Errorf("%q is not a principal such as user:<sub>, group:<name>, node:<id>, plugin:<id>, peer:<hub>/user:<sub> or *: %w", p, rk.ErrInvalid)
	}
	return nil
}

// guestOf reads a federated guest's principal, peer:<hub>/user:<sub>.
func guestOf(principal string) (hub, sub string, ok bool) {
	rest, ok := strings.CutPrefix(principal, "peer:")
	if !ok {
		return "", "", false
	}
	hub, user, ok := strings.Cut(rest, "/")
	if !ok || hub == "" {
		return "", "", false
	}
	sub, ok = strings.CutPrefix(user, "user:")
	if !ok || sub == "" || strings.Contains(sub, "/") {
		return "", "", false
	}
	return hub, sub, true
}

func (x access) Grant(ctx context.Context, g rk.ResourceGrant) (rk.ResourceGrant, error) {
	if err := jobs.CheckResource(g.Resource); err != nil {
		return g, err
	}
	if err := checkPrincipal(g.Principal); err != nil {
		return g, err
	}
	if g.Level < rk.LevelView || g.Level > rk.LevelManage {
		return g, fmt.Errorf("a level is view, use or manage: %w", rk.ErrInvalid)
	}
	at := now()
	err := x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO grants (resource, principal, level, created_by, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (resource, principal) DO UPDATE SET level = excluded.level, created_by = excluded.created_by, created_at = excluded.created_at`,
			g.Resource, g.Principal, int(g.Level), g.CreatedBy, toDB(at))
		if err == nil {
			n.add(signal.Changes)
		}
		return err
	})
	g.CreatedAt = at
	return g, err
}

func (x access) Revoke(ctx context.Context, resource, principal string) error {
	return x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM grants WHERE resource = ? AND principal = ?", resource, principal)
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return fmt.Errorf("no grant of %s on %s: %w", principal, resource, rk.ErrNotFound)
		}
		n.add(signal.Changes)
		return nil
	})
}

func (x access) Grants(ctx context.Context, resource string) (rk.ResourceGrants, error) {
	out := rk.ResourceGrants{Grants: []rk.ResourceGrant{}, Inherited: []rk.ResourceGrant{}}
	err := x.s.r.QueryRowContext(ctx, "SELECT principal FROM owners WHERE resource = ?", resource).Scan(&out.Owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	rows, err := x.s.r.QueryContext(ctx, `SELECT resource, principal, level, created_by, created_at FROM grants
		WHERE resource = ? ORDER BY level DESC, principal`, resource)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var g rk.ResourceGrant
		var level, at int64
		if err := rows.Scan(&g.Resource, &g.Principal, &level, &g.CreatedBy, &at); err != nil {
			return out, err
		}
		g.Level, g.CreatedAt = rk.Level(level), fromDB(at)
		out.Grants = append(out.Grants, g)
	}
	return out, rows.Err()
}

// Level is manage for Rookery itself and for the resource's owner, and
// else the highest of the grants to the principal and, for a person or a
// node, to everyone signed in (*). It does not look at the principal's
// groups: the caller asks for each of them and takes the highest.
func (x access) Level(ctx context.Context, principal, resource string) (rk.Level, error) {
	return level(ctx, x.s.r, principal, resource)
}

func level(ctx context.Context, q querier, principal, resource string) (rk.Level, error) {
	if principal == rk.System.Principal {
		return rk.LevelManage, nil
	}
	var l int64
	err := q.QueryRowContext(ctx, `SELECT CASE
			WHEN EXISTS (SELECT 1 FROM owners WHERE resource = ?1 AND principal = ?2) THEN 3
			ELSE coalesce((SELECT max(level) FROM grants WHERE resource = ?1 AND principal IN (?2, ?3)), 0) END`,
		resource, principal, everyone(principal)).Scan(&l)
	return rk.Level(l), err
}

// everyone is "*" for the principals it stands for, and the principal
// itself, which only repeats it, for the others: a plugin does not hold what
// is granted to everyone signed in.
func everyone(principal string) string {
	if strings.HasPrefix(principal, "user:") || strings.HasPrefix(principal, "node:") {
		return "*"
	}
	return principal
}

func (x access) Filter(ctx context.Context, principal string, resources []string, atLeast rk.Level) ([]string, error) {
	if len(resources) > 1000 {
		return nil, fmt.Errorf("filter at most 1000 resources: %w", rk.ErrInvalid)
	}
	out := []string{}
	for _, r := range resources {
		l, err := level(ctx, x.s.r, principal, r)
		if err != nil {
			return nil, err
		}
		if l >= atLeast {
			out = append(out, r)
		}
	}
	return out, nil
}

func (x access) SetOwner(ctx context.Context, resource, principal string) error {
	if err := jobs.CheckResource(resource); err != nil {
		return err
	}
	return x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		if principal == "" {
			res, err := tx.ExecContext(ctx, "DELETE FROM owners WHERE resource = ?", resource)
			if err == nil {
				if c, _ := res.RowsAffected(); c > 0 {
					n.add(signal.Changes)
				}
			}
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO owners (resource, principal) VALUES (?, ?)
			ON CONFLICT (resource) DO UPDATE SET principal = excluded.principal`, resource, principal)
		if err == nil {
			n.add(signal.Changes)
		}
		return err
	})
}

// SetParent refuses: Rookery's resources have no parents.
func (x access) SetParent(context.Context, string, string) error {
	return fmt.Errorf("the resources of Rookery have no parents: %w", rk.ErrInvalid)
}

func (x access) Forget(ctx context.Context, resource string) error {
	return x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		var gone int64
		for _, q := range []string{"DELETE FROM grants WHERE resource = ?", "DELETE FROM owners WHERE resource = ?"} {
			res, err := tx.ExecContext(ctx, q, resource)
			if err != nil {
				return err
			}
			c, _ := res.RowsAffected()
			gone += c
		}
		if gone > 0 {
			n.add(signal.Changes)
		}
		return nil
	})
}
