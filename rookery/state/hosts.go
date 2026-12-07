package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/internal/signal"
	"github.com/aiviarium/rookery/rookery/rk"
)

type hosts struct{ s *Store }

const hostCols = "id, name, type, labels, profile_revision, created_at, last_seen_at"

// DefaultPageLimit and MaxPageLimit bound a page of hosts.
const (
	DefaultPageLimit = 100
	MaxPageLimit     = 1000
)

type scanner interface{ Scan(dest ...any) error }

func scanHost(row scanner) (rk.Host, error) {
	var h rk.Host
	var id, labels []byte
	var typ string
	var rev, created int64
	var seen sql.NullInt64
	if err := row.Scan(&id, &h.Name, &typ, &labels, &rev, &created, &seen); err != nil {
		return h, err
	}
	var err error
	if h.ID, err = readID(id); err != nil {
		return h, err
	}
	h.Type = rk.HostType(typ)
	h.ProfileRevision = uint64(rev)
	h.CreatedAt, h.LastSeenAt = fromDB(created), timePtr(seen)
	h.Labels = map[string]string{}
	if err := json.Unmarshal(labels, &h.Labels); err != nil {
		return h, fmt.Errorf("host %s: labels: %w", h.Name, err)
	}
	return h, nil
}

func (x hosts) List(ctx context.Context, q rk.HostQuery) (rk.HostPage, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	limit = min(limit, MaxPageLimit)
	var where []string
	var args []any
	if q.Text != "" {
		where = append(where, "instr(lower(name), lower(?)) > 0")
		args = append(args, q.Text)
	}
	if len(q.Types) > 0 {
		where = append(where, "type IN ("+placeholders(len(q.Types))+")")
		for _, t := range q.Types {
			args = append(args, string(t))
		}
	}
	for k, v := range q.Labels {
		where = append(where, "EXISTS (SELECT 1 FROM json_each(labels) WHERE key = ? AND value = ?)")
		args = append(args, k, v)
	}
	if q.After != "" {
		where = append(where, "name > ?")
		args = append(args, q.After)
	}
	query := "SELECT " + hostCols + " FROM hosts"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY name LIMIT ?"
	args = append(args, limit+1)
	rows, err := x.s.r.QueryContext(ctx, query, args...)
	if err != nil {
		return rk.HostPage{}, err
	}
	defer rows.Close()
	var hs []rk.Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return rk.HostPage{}, err
		}
		hs = append(hs, h)
	}
	if err := rows.Err(); err != nil {
		return rk.HostPage{}, err
	}
	var p rk.HostPage
	if len(hs) > limit {
		hs = hs[:limit]
		p.Next = hs[limit-1].Name
	}
	p.Hosts = hs
	return p, nil
}

func (x hosts) Get(ctx context.Context, id [16]byte) (rk.Host, error) {
	h, err := scanHost(x.s.r.QueryRowContext(ctx, "SELECT "+hostCols+" FROM hosts WHERE id = ?", idArg(id)))
	return h, notFound(err, "host")
}

func (x hosts) GetByName(ctx context.Context, name string) (rk.Host, error) {
	h, err := scanHost(x.s.r.QueryRowContext(ctx, "SELECT "+hostCols+" FROM hosts WHERE name = ?", name))
	return h, notFound(err, "host "+name)
}

func (x hosts) Create(ctx context.Context, h rk.Host) (rk.Host, error) {
	if h.Name == "" || !h.Type.Valid() {
		return h, fmt.Errorf("a host needs a name and a type of managed, nest or workstation: %w", rk.ErrInvalid)
	}
	if h.ID == ([16]byte{}) {
		h.ID = newID()
	}
	if h.CreatedAt.IsZero() {
		h.CreatedAt = time.Now()
	}
	h.CreatedAt = h.CreatedAt.UTC().Truncate(time.Microsecond)
	if h.Labels == nil {
		h.Labels = map[string]string{}
	}
	labels, _ := json.Marshal(h.Labels)
	err := x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO hosts ("+hostCols+") VALUES (?, ?, ?, ?, ?, ?, ?)",
			idArg(h.ID), h.Name, string(h.Type), string(labels), int64(h.ProfileRevision), toDB(h.CreatedAt), timeArg(h.LastSeenAt))
		if err == nil {
			n.add(signal.Changes)
		}
		return err
	})
	if isUnique(err) {
		return h, fmt.Errorf("host %s: %w", h.Name, rk.ErrExists)
	}
	return h, err
}

func (x hosts) Update(ctx context.Context, h rk.Host) (rk.Host, error) {
	if h.Name == "" {
		return h, fmt.Errorf("a host needs a name: %w", rk.ErrInvalid)
	}
	if h.Labels == nil {
		h.Labels = map[string]string{}
	}
	labels, _ := json.Marshal(h.Labels)
	var out rk.Host
	err := x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		var err error
		out, err = scanHost(tx.QueryRowContext(ctx, "UPDATE hosts SET name = ?, labels = ? WHERE id = ? RETURNING "+hostCols,
			h.Name, string(labels), idArg(h.ID)))
		if err == nil {
			n.add(signal.Changes)
		}
		return err
	})
	if isUnique(err) {
		return h, fmt.Errorf("host %s: %w", h.Name, rk.ErrExists)
	}
	return out, notFound(err, "host")
}

func (x hosts) Remove(ctx context.Context, id [16]byte) error {
	return x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM hosts WHERE id = ?", idArg(id))
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return fmt.Errorf("host: %w", rk.ErrNotFound)
		}
		n.add(signal.Changes)
		return nil
	})
}

func (x hosts) Seen(ctx context.Context, seen map[[16]byte]time.Time) (int, error) {
	if len(seen) == 0 {
		return 0, nil
	}
	var changed int
	err := x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		changed = 0
		for id, at := range seen {
			res, err := tx.ExecContext(ctx, "UPDATE hosts SET last_seen_at = ? WHERE id = ? AND (last_seen_at IS NULL OR last_seen_at < ?)",
				toDB(at), idArg(id), toDB(at))
			if err != nil {
				return err
			}
			c, _ := res.RowsAffected()
			changed += int(c)
		}
		// A time that moves nothing is no change of the desired state.
		if changed > 0 {
			n.add(signal.Changes)
		}
		return nil
	})
	return changed, err
}

// ---- hub links

type hubLinks struct{ s *Store }

func linkContext(node string) string { return "hub_links/" + node }

func (x hubLinks) scan(row scanner) (rk.HubLink, error) {
	var l rk.HubLink
	var sealed []byte
	var created int64
	if err := row.Scan(&l.Node, &l.SecretName, &sealed, &created); err != nil {
		return l, err
	}
	l.CreatedAt = fromDB(created)
	v, err := x.s.o.Key.Open(sealed, linkContext(l.Node))
	if err != nil {
		return l, fmt.Errorf("hub link of %s: %w", l.Node, err)
	}
	l.Credential = v
	return l, nil
}

func (x hubLinks) List(ctx context.Context) ([]rk.HubLink, error) {
	rows, err := x.s.r.QueryContext(ctx, "SELECT node, secret_name, credential, created_at FROM hub_links ORDER BY node")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.HubLink
	for rows.Next() {
		l, err := x.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (x hubLinks) Get(ctx context.Context, node string) (rk.HubLink, error) {
	l, err := x.scan(x.s.r.QueryRowContext(ctx, "SELECT node, secret_name, credential, created_at FROM hub_links WHERE node = ?", node))
	return l, notFound(err, "hub link of "+node)
}

func (x hubLinks) Put(ctx context.Context, l rk.HubLink) error {
	// A node the hub's enrolment adopted has its credential in the hub's
	// secrets (enr-…), which Rookery keeps when it can read it.
	if l.Node == "" || l.SecretName == "" || len(l.Credential) == 0 && !strings.HasPrefix(l.SecretName, "enr-") {
		return fmt.Errorf("a hub link needs a node, a secret name and a credential: %w", rk.ErrInvalid)
	}
	err := x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO hub_links (node, secret_name, credential, created_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (node) DO UPDATE SET secret_name = excluded.secret_name, credential = excluded.credential, created_at = excluded.created_at`,
			l.Node, l.SecretName, x.s.o.Key.Seal(l.Credential, linkContext(l.Node)), toDB(now()))
		if err == nil {
			n.add(signal.Changes)
		}
		return err
	})
	if isUnique(err) {
		return fmt.Errorf("secret name %s is taken: %w", l.SecretName, rk.ErrExists)
	}
	return err
}

func (x hubLinks) Remove(ctx context.Context, node string) error {
	return x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM hub_links WHERE node = ?", node)
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return fmt.Errorf("hub link of %s: %w", node, rk.ErrNotFound)
		}
		n.add(signal.Changes)
		return nil
	})
}

// ---- hub grants

type hubGrants struct{ s *Store }

func (x hubGrants) List(ctx context.Context) ([]rk.Grant, error) {
	rows, err := x.s.r.QueryContext(ctx, "SELECT principal, facet, level FROM hub_grants ORDER BY principal, facet")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.Grant
	for rows.Next() {
		var g rk.Grant
		if err := rows.Scan(&g.Principal, &g.Facet, &g.Level); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (x hubGrants) Put(ctx context.Context, g rk.Grant) error {
	if g.Principal == "" || g.Facet == "" {
		return fmt.Errorf("a grant needs a principal and a facet: %w", rk.ErrInvalid)
	}
	err := x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO hub_grants (principal, facet, level) VALUES (?, ?, ?)
			ON CONFLICT (principal, facet) DO UPDATE SET level = excluded.level`, g.Principal, g.Facet, g.Level)
		if err == nil {
			n.add(signal.Changes)
		}
		return err
	})
	if isCheck(err) {
		return fmt.Errorf("level %q is not view, use or manage: %w", g.Level, rk.ErrInvalid)
	}
	return err
}

func (x hubGrants) Remove(ctx context.Context, g rk.Grant) error {
	return x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM hub_grants WHERE principal = ? AND facet = ?", g.Principal, g.Facet)
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return fmt.Errorf("grant of %s on %s: %w", g.Principal, g.Facet, rk.ErrNotFound)
		}
		n.add(signal.Changes)
		return nil
	})
}
