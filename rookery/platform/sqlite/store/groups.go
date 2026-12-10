package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/internal/names"
	"github.com/aiviarium/rookery/rookery/platform/internal/signal"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

// ---- groups

type groups struct{ s *Store }

// A member is a row of group_members: the group that holds it and the
// member's principal. A person's row names their principal, so it stays
// while they are disabled and is left out of the answers.
const memberCols = `m.member, coalesce(u.name, '')`

// liveMember is a member that counts: not a disabled person.
const liveMember = `NOT coalesce(u.disabled, 0)`

const groupCols = `g.name, g.description, g.builtin, (SELECT count(*) FROM group_members m
	LEFT JOIN users u ON u.principal = m.member WHERE m.group_id = g.id AND ` + liveMember + `)`

func scanGroup(row scanner) (api.Group, error) {
	var g api.Group
	var n int64
	err := row.Scan(&g.Name, &g.Description, &g.Builtin, &n)
	g.Members, g.Principal = int(n), "group:"+g.Name
	return g, err
}

// down is the groups a group (?1, by name) holds, itself and those inside
// it, up to api.MaxNesting levels: the members of the group are one level
// below it.
const down = `WITH RECURSIVE down(id, depth) AS (
		SELECT g.id, 0 FROM groups g WHERE g.name = ?1
		UNION
		SELECT n.id, down.depth + 1 FROM down JOIN group_members m ON m.group_id = down.id
			JOIN groups n ON m.member = 'group:' || n.name WHERE down.depth < 15)`

// up is the principals in the JSON array ?1 and the groups that hold them,
// up to api.MaxNesting levels, unless ?2 is a disabled person, who is in
// none.
const up = `WITH RECURSIVE up(principal, depth) AS (
		SELECT j.value, 0 FROM json_each(?1) j
			WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.principal = ?2 AND u.disabled)
		UNION
		SELECT 'group:' || g.name, up.depth + 1 FROM up JOIN group_members m ON m.member = up.principal
			JOIN groups g ON g.id = m.group_id WHERE up.depth < 16)`

// groupName is the name of the group a principal names, as a group Rookery
// keeps.
func groupName(group string) (string, error) {
	kind, err := names.Member(group)
	switch {
	case err != nil || kind == names.Person || kind == names.Guest:
		return "", fmt.Errorf("%q is not a group such as group:<name>: %w", group, api.ErrInvalid)
	case kind == names.Forwarded:
		return "", fmt.Errorf("%s is held by the identity provider, which Rookery keeps no members of: %w", group, api.ErrInvalid)
	}
	return names.GroupName(group), nil
}

func (x groups) List(ctx context.Context) ([]api.Group, error) {
	rows, err := dbtx.On(ctx, x.s.w).QueryContext(ctx, "SELECT "+groupCols+" FROM groups g ORDER BY g.name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Group{}
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (x groups) Get(ctx context.Context, group string) (api.Group, []api.Member, error) {
	name, err := groupName(group)
	if err != nil {
		return api.Group{}, nil, err
	}
	g, err := scanGroup(dbtx.On(ctx, x.s.w).QueryRowContext(ctx, "SELECT "+groupCols+" FROM groups g WHERE g.name = ?", name))
	if err != nil {
		return g, nil, notFound(err, "group "+group)
	}
	all, err := x.Members(ctx, group)
	return g, slices.DeleteFunc(all, func(m api.Member) bool { return m.Via != group }), err
}

func (x groups) Members(ctx context.Context, group string) ([]api.Member, error) {
	name, err := groupName(group)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := dbtx.On(ctx, x.s.w).QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM groups WHERE name = ?)", name).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("group %s: %w", group, api.ErrNotFound)
	}
	rows, err := dbtx.On(ctx, x.s.w).QueryContext(ctx, down+` SELECT DISTINCT `+memberCols+`, 'group:' || g.name
		FROM down JOIN groups g ON g.id = down.id JOIN group_members m ON m.group_id = g.id
		LEFT JOIN users u ON u.principal = m.member WHERE `+liveMember, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Member{}
	for rows.Next() {
		var m api.Member
		if err := rows.Scan(&m.Principal, &m.Name, &m.Via); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Principal != out[j].Principal {
			return out[i].Principal < out[j].Principal
		}
		return out[i].Via < out[j].Via
	})
	return out, rows.Err()
}

// startOf is the principals a principal set starts from, as a JSON array:
// the principal and the groups the hub forwarded.
func startOf(principal string, forwarded []string) string {
	b, _ := json.Marshal(append([]string{principal}, api.ForwardedGroups(forwarded)...))
	return string(b)
}

func (x groups) Of(ctx context.Context, principal string) ([]api.Group, error) {
	rows, err := dbtx.On(ctx, x.s.w).QueryContext(ctx, up+" SELECT "+groupCols+` FROM groups g
		WHERE 'group:' || g.name IN (SELECT principal FROM up WHERE depth > 0) ORDER BY g.name`, startOf(principal, nil), principal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Group{}
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (x groups) Create(ctx context.Context, name, description string) (api.Group, error) {
	if err := names.Group(name); err != nil {
		return api.Group{}, err
	}
	id := ids.New()
	if _, err := dbtx.On(ctx, x.s.w).ExecContext(ctx, `INSERT INTO groups (id, name, description, created_at) VALUES (?, ?, ?, ?)`,
		idArg(id), name, description, now()); err != nil {
		if IsUnique(err) {
			return api.Group{}, fmt.Errorf("group %s: %w", name, api.ErrExists)
		}
		return api.Group{}, err
	}
	dbtx.AfterCommit(ctx, func() { x.s.signal(signal.Access) })
	return scanGroup(dbtx.On(ctx, x.s.w).QueryRowContext(ctx, "SELECT "+groupCols+" FROM groups g WHERE g.id = ?", idArg(id)))
}

// liveAdmins counts the members of admins who count, directly or through
// nesting: people who are not disabled, guests and groups the identity
// provider holds, not the groups Rookery keeps, which hold others.
func liveAdmins(ctx context.Context, tx *sql.Tx) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, down+` SELECT count(DISTINCT m.member) FROM down JOIN group_members m ON m.group_id = down.id
		LEFT JOIN users u ON u.principal = m.member
		WHERE `+liveMember+` AND NOT EXISTS (SELECT 1 FROM groups n WHERE m.member = 'group:' || n.name)`, api.AdminsGroup).Scan(&n)
	return n, err
}

// keepAdmins runs a change inside a transaction and refuses it when it
// leaves admins with nobody who counts, and rolls it back. The store has
// one writer, so no other write goes between the checks.
func keepAdmins(ctx context.Context, x groups, change func(ctx context.Context, tx *sql.Tx) error) error {
	return dbtx.Begin(ctx, x.s.w, func(ctx context.Context, tx *sql.Tx) error {
		before, err := liveAdmins(ctx, tx)
		if err != nil {
			return err
		}
		if err := change(ctx, tx); err != nil {
			return err
		}
		after, err := liveAdmins(ctx, tx)
		if err != nil {
			return err
		}
		if before > 0 && after == 0 {
			return fmt.Errorf("they are the last administrator: %w", api.ErrPrecondition)
		}
		return nil
	})
}

func (x groups) Delete(ctx context.Context, group string) error {
	name, err := groupName(group)
	if err != nil {
		return err
	}
	return keepAdmins(ctx, x, func(ctx context.Context, tx *sql.Tx) error {
		var id []byte
		var builtin bool
		err := tx.QueryRowContext(ctx, "SELECT id, builtin FROM groups WHERE name = ?", name).Scan(&id, &builtin)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if builtin {
			return fmt.Errorf("group %s is built in: %w", name, api.ErrPrecondition)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM grants WHERE principal = ?", group); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM group_members WHERE member = ?", group); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM groups WHERE id = ?", id); err != nil {
			return err
		}
		dbtx.AfterCommit(ctx, func() { x.s.signal(signal.Access) })
		return nil
	})
}

func (x groups) AddMember(ctx context.Context, group, member string) error {
	name, err := groupName(group)
	if err != nil {
		return err
	}
	kind, err := names.Member(member)
	if err != nil {
		return err
	}
	// The store has one writer, so no other add goes between the check
	// for a cycle and the insert.
	return dbtx.Begin(ctx, x.s.w, func(ctx context.Context, tx *sql.Tx) error {
		var id []byte
		if err := tx.QueryRowContext(ctx, "SELECT id FROM groups WHERE name = ?", name).Scan(&id); err != nil {
			return notFound(err, "group "+group)
		}
		switch kind {
		case names.Person:
			var ok bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE principal = ?)", member).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("person %s: %w", member, api.ErrNotFound)
			}
		case names.Rookery:
			var ok, inside bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM groups WHERE name = ?)", names.GroupName(member)).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("group %s: %w", member, api.ErrNotFound)
			}
			// The new member would hold the group if the group is
			// in it already, or is it.
			if err := tx.QueryRowContext(ctx, `WITH RECURSIVE below(id) AS (
					SELECT g.id FROM groups g WHERE g.name = ?1
					UNION
					SELECT n.id FROM below JOIN group_members m ON m.group_id = below.id
						JOIN groups n ON m.member = 'group:' || n.name)
				SELECT EXISTS (SELECT 1 FROM below WHERE id = ?2)`, names.GroupName(member), id).Scan(&inside); err != nil {
				return err
			}
			if inside {
				return fmt.Errorf("%s holds %s already, or is it: %w", member, group, api.ErrInvalid)
			}
		}
		t, err := tx.ExecContext(ctx, "INSERT INTO group_members (group_id, member) VALUES (?, ?) ON CONFLICT DO NOTHING", id, member)
		if err != nil {
			return err
		}
		if n, _ := t.RowsAffected(); n > 0 {
			dbtx.AfterCommit(ctx, func() { x.s.signal(signal.Access) })
		}
		return nil
	})
}

func (x groups) RemoveMember(ctx context.Context, group, member string) error {
	name, err := groupName(group)
	if err != nil {
		return err
	}
	return keepAdmins(ctx, x, func(ctx context.Context, tx *sql.Tx) error {
		t, err := tx.ExecContext(ctx, `DELETE FROM group_members WHERE member = ?2
			AND group_id = (SELECT id FROM groups WHERE name = ?1)`, name, member)
		if err != nil {
			return err
		}
		if n, _ := t.RowsAffected(); n > 0 {
			dbtx.AfterCommit(ctx, func() { x.s.signal(signal.Access) })
		}
		return nil
	})
}

func (x groups) PrincipalsOf(ctx context.Context, principal string, forwarded []string) ([]string, error) {
	rows, err := dbtx.On(ctx, x.s.w).QueryContext(ctx, up+" SELECT DISTINCT principal FROM up", startOf(principal, forwarded), principal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		found = append(found, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return api.PrincipalSet(principal, found), nil
}

func (x groups) IsAdmin(ctx context.Context, principal string, forwarded []string) (bool, error) {
	ps, err := x.PrincipalsOf(ctx, principal, forwarded)
	return slices.Contains(ps, "group:"+api.AdminsGroup), err
}
