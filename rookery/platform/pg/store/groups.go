package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/jackc/pgx/v5"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/internal/names"
	"github.com/aiviarium/rookery/rookery/platform/pg/dbtx"
)

// ---- groups

type groups struct{ s *Store }

// groupsLock serializes the writes that move people through groups: the
// first person joining admins, a member added to a group that could close
// a cycle, and the changes that could leave admins with nobody.
const groupsLock int64 = 0x726f6f6b61646d6e // "rookadmn"

// A member is a row of group_members: the group that holds it and the
// member's principal. A person's row names their principal, so it stays
// while they are disabled and is left out of the answers.
const memberCols = `m.member, coalesce(u.name, '')`

// liveMember is a member that counts: not a disabled person.
const liveMember = `NOT coalesce(u.disabled, false)`

const groupCols = `g.name, g.description, g.builtin, (SELECT count(*) FROM rookery.group_members m
	LEFT JOIN rookery.users u ON u.principal = m.member WHERE m.group_id = g.id AND ` + liveMember + `)`

func scanGroup(row pgx.Row) (api.Group, error) {
	var g api.Group
	var n int64
	err := row.Scan(&g.Name, &g.Description, &g.Builtin, &n)
	g.Members, g.Principal = int(n), "group:"+g.Name
	return g, err
}

// down is the groups a group ($1, by name) holds, itself and those inside
// it, up to api.MaxNesting levels: the members of the group are one level
// below it.
const down = `WITH RECURSIVE down(id, depth) AS (
		SELECT g.id, 0 FROM rookery.groups g WHERE g.name = $1
		UNION
		SELECT n.id, down.depth + 1 FROM down JOIN rookery.group_members m ON m.group_id = down.id
			JOIN rookery.groups n ON m.member = 'group:' || n.name WHERE down.depth < 15)`

// up is the principals in $1 and the groups that hold them, up to
// api.MaxNesting levels, unless $2 is a disabled person, who is in none.
const up = `WITH RECURSIVE up(principal, depth) AS (
		SELECT p, 0 FROM unnest($1::text[]) p
			WHERE NOT EXISTS (SELECT 1 FROM rookery.users u WHERE u.principal = $2 AND u.disabled)
		UNION
		SELECT 'group:' || g.name, up.depth + 1 FROM up JOIN rookery.group_members m ON m.member = up.principal
			JOIN rookery.groups g ON g.id = m.group_id WHERE up.depth < 16)`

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
	rows, err := dbtx.On(ctx, x.s.pool).Query(ctx, "SELECT "+groupCols+` FROM rookery.groups g ORDER BY g.name COLLATE "C"`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Group, error) { return scanGroup(r) })
}

func (x groups) Get(ctx context.Context, group string) (api.Group, []api.Member, error) {
	name, err := groupName(group)
	if err != nil {
		return api.Group{}, nil, err
	}
	g, err := scanGroup(dbtx.On(ctx, x.s.pool).QueryRow(ctx, "SELECT "+groupCols+" FROM rookery.groups g WHERE g.name = $1", name))
	if err != nil {
		return g, nil, notFound(err, "group "+group)
	}
	all, err := x.Members(ctx, group)
	return g, slices.DeleteFunc(all, func(m api.Member) bool { return m.Via != group }), err
}

func sortMembers(ms []api.Member) {
	sort.Slice(ms, func(i, j int) bool {
		if ms[i].Principal != ms[j].Principal {
			return ms[i].Principal < ms[j].Principal
		}
		return ms[i].Via < ms[j].Via
	})
}

func (x groups) Members(ctx context.Context, group string) ([]api.Member, error) {
	name, err := groupName(group)
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := dbtx.On(ctx, x.s.pool).QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM rookery.groups WHERE name = $1)", name).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("group %s: %w", group, api.ErrNotFound)
	}
	rows, err := dbtx.On(ctx, x.s.pool).Query(ctx, down+` SELECT DISTINCT `+memberCols+`, 'group:' || g.name
		FROM down JOIN rookery.groups g ON g.id = down.id JOIN rookery.group_members m ON m.group_id = g.id
		LEFT JOIN rookery.users u ON u.principal = m.member WHERE `+liveMember, name)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Member, error) {
		var m api.Member
		return m, r.Scan(&m.Principal, &m.Name, &m.Via)
	})
	if out == nil {
		out = []api.Member{}
	}
	sortMembers(out)
	return out, err
}

func (x groups) Of(ctx context.Context, principal string) ([]api.Group, error) {
	rows, err := dbtx.On(ctx, x.s.pool).Query(ctx, up+" SELECT "+groupCols+` FROM rookery.groups g
		WHERE 'group:' || g.name IN (SELECT principal FROM up WHERE depth > 0) ORDER BY g.name COLLATE "C"`, []string{principal}, principal)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Group, error) { return scanGroup(r) })
	if out == nil {
		out = []api.Group{}
	}
	return out, err
}

func (x groups) Create(ctx context.Context, name, description string) (api.Group, error) {
	if err := names.Group(name); err != nil {
		return api.Group{}, err
	}
	g, err := scanGroup(dbtx.On(ctx, x.s.pool).QueryRow(ctx, `INSERT INTO rookery.groups AS g (id, name, description) VALUES ($1, $2, $3)
		RETURNING `+groupCols, ids.New(), name, description))
	if isUnique(err) {
		return g, fmt.Errorf("group %s: %w", name, api.ErrExists)
	}
	return g, err
}

// liveAdmins counts the members of admins who count, directly or through
// nesting: people who are not disabled, guests and groups the identity
// provider holds, not the groups Rookery keeps, which hold others.
func liveAdmins(ctx context.Context, tx pgx.Tx) (int, error) {
	var n int
	err := tx.QueryRow(ctx, down+` SELECT count(DISTINCT m.member) FROM down JOIN rookery.group_members m ON m.group_id = down.id
		LEFT JOIN rookery.users u ON u.principal = m.member
		WHERE `+liveMember+` AND NOT EXISTS (SELECT 1 FROM rookery.groups n WHERE m.member = 'group:' || n.name)`, api.AdminsGroup).Scan(&n)
	return n, err
}

// keepAdmins runs a change inside a transaction and refuses it when it
// leaves admins with nobody who counts, and rolls it back.
func keepAdmins(ctx context.Context, x groups, change func(ctx context.Context, tx pgx.Tx) error) error {
	return dbtx.Begin(ctx, x.s.pool, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", groupsLock); err != nil {
			return err
		}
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
	return keepAdmins(ctx, x, func(ctx context.Context, tx pgx.Tx) error {
		var id [16]byte
		var builtin bool
		err := tx.QueryRow(ctx, "SELECT id, builtin FROM rookery.groups WHERE name = $1", name).Scan(&id, &builtin)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if builtin {
			return fmt.Errorf("group %s is built in: %w", name, api.ErrPrecondition)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM rookery.grants WHERE principal = $1", group); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM rookery.group_members WHERE member = $1", group); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM rookery.groups WHERE id = $1", id)
		return err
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
	return dbtx.Begin(ctx, x.s.pool, func(ctx context.Context, tx pgx.Tx) error {
		// Two adds at once could each pass the check below and together
		// close a cycle, so they take turns.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", groupsLock); err != nil {
			return err
		}
		var id [16]byte
		if err := tx.QueryRow(ctx, "SELECT id FROM rookery.groups WHERE name = $1", name).Scan(&id); err != nil {
			return notFound(err, "group "+group)
		}
		switch kind {
		case names.Person:
			var ok bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM rookery.users WHERE principal = $1)", member).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("person %s: %w", member, api.ErrNotFound)
			}
		case names.Rookery:
			var ok, inside bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM rookery.groups WHERE name = $1)", names.GroupName(member)).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("group %s: %w", member, api.ErrNotFound)
			}
			// The new member would hold the group if the group is
			// in it already, or is it.
			if err := tx.QueryRow(ctx, `WITH RECURSIVE below(id) AS (
					SELECT g.id FROM rookery.groups g WHERE g.name = $1
					UNION
					SELECT n.id FROM below JOIN rookery.group_members m ON m.group_id = below.id
						JOIN rookery.groups n ON m.member = 'group:' || n.name)
				SELECT EXISTS (SELECT 1 FROM below WHERE id = $2)`, names.GroupName(member), id).Scan(&inside); err != nil {
				return err
			}
			if inside {
				return fmt.Errorf("%s holds %s already, or is it: %w", member, group, api.ErrInvalid)
			}
		}
		_, err := tx.Exec(ctx, "INSERT INTO rookery.group_members (group_id, member) VALUES ($1, $2) ON CONFLICT DO NOTHING", id, member)
		return err
	})
}

func (x groups) RemoveMember(ctx context.Context, group, member string) error {
	name, err := groupName(group)
	if err != nil {
		return err
	}
	return keepAdmins(ctx, x, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM rookery.group_members m USING rookery.groups g
			WHERE m.group_id = g.id AND g.name = $1 AND m.member = $2`, name, member)
		return err
	})
}

func (x groups) PrincipalsOf(ctx context.Context, principal string, forwarded []string) ([]string, error) {
	rows, err := dbtx.On(ctx, x.s.pool).Query(ctx, up+" SELECT DISTINCT principal FROM up", append([]string{principal}, api.ForwardedGroups(forwarded)...), principal)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return api.PrincipalSet(principal, found), nil
}

func (x groups) IsAdmin(ctx context.Context, principal string, forwarded []string) (bool, error) {
	ps, err := x.PrincipalsOf(ctx, principal, forwarded)
	return slices.Contains(ps, "group:"+api.AdminsGroup), err
}
