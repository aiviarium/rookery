package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/rk"
)

type meshStore struct{ s *Store }

func addrArg(a netip.Addr) []byte { return a.AsSlice() }

func readAddr(b []byte) (netip.Addr, error) {
	a, ok := netip.AddrFromSlice(b)
	if !ok {
		return netip.Addr{}, fmt.Errorf("state: an address of %d bytes", len(b))
	}
	return a, nil
}

const addrCols = "address, owner_kind, owner_id, created_at"

func scanAddr(row scanner) (rk.MeshAddress, error) {
	var a rk.MeshAddress
	var raw []byte
	var kind string
	var created int64
	if err := row.Scan(&raw, &kind, &a.Owner.ID, &created); err != nil {
		return a, err
	}
	var err error
	if a.Address, err = readAddr(raw); err != nil {
		return a, err
	}
	a.Owner.Kind, a.CreatedAt = rk.MeshOwnerKind(kind), fromDB(created)
	return a, nil
}

func (x meshStore) Address(ctx context.Context, owner rk.MeshOwner) (rk.MeshAddress, error) {
	return addressOf(ctx, x.s.r, owner)
}

func addressOf(ctx context.Context, q querier, owner rk.MeshOwner) (rk.MeshAddress, error) {
	a, err := scanAddr(q.QueryRowContext(ctx, "SELECT "+addrCols+" FROM mesh_addresses WHERE owner_kind = ? AND owner_id = ?",
		string(owner.Kind), owner.ID))
	return a, notFound(err, "the address of "+string(owner.Kind)+" "+owner.ID)
}

// Allocate gives the owner the lowest free address of the range, looking
// at the addresses taken in it in order, inside one write transaction, so
// two owners never get the same one.
func (x meshStore) Allocate(ctx context.Context, owner rk.MeshOwner, r rk.MeshRange) (rk.MeshAddress, error) {
	var out rk.MeshAddress
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		if a, err := addressOf(ctx, tx, owner); err == nil {
			out = a
			return nil
		} else if !errors.Is(err, rk.ErrNotFound) {
			return err
		}
		if !r.First.IsValid() || !r.Last.IsValid() || r.Last.Less(r.First) || r.First.Is4() != r.Last.Is4() {
			return fmt.Errorf("the range %v-%v: %w", r.First, r.Last, rk.ErrInvalid)
		}
		first, last := addrArg(r.First), addrArg(r.Last)
		rows, err := tx.QueryContext(ctx, "SELECT address FROM mesh_addresses WHERE length(address) = ? AND address BETWEEN ? AND ? ORDER BY address",
			len(first), first, last)
		if err != nil {
			return err
		}
		free := r.First
		for rows.Next() {
			var raw []byte
			if err := rows.Scan(&raw); err != nil {
				_ = rows.Close()
				return err
			}
			taken, err := readAddr(raw)
			if err != nil {
				_ = rows.Close()
				return err
			}
			if taken != free {
				break
			}
			free = free.Next()
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if !free.IsValid() || r.Last.Less(free) {
			return fmt.Errorf("%v-%v: %w", r.First, r.Last, rk.ErrFull)
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO mesh_addresses ("+addrCols+") VALUES (?, ?, ?, ?)",
			addrArg(free), string(owner.Kind), owner.ID, toDB(now()))
		if isCheck(err) {
			return fmt.Errorf("owner %s %s: %w", owner.Kind, owner.ID, rk.ErrInvalid)
		}
		if err != nil {
			return err
		}
		out, err = addressOf(ctx, tx, owner)
		return err
	})
	return out, err
}

func (x meshStore) Release(ctx context.Context, owner rk.MeshOwner) error {
	return x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM mesh_addresses WHERE owner_kind = ? AND owner_id = ?", string(owner.Kind), owner.ID)
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return fmt.Errorf("the address of %s %s: %w", owner.Kind, owner.ID, rk.ErrNotFound)
		}
		return nil
	})
}

func (x meshStore) Addresses(ctx context.Context) ([]rk.MeshAddress, error) {
	rows, err := x.s.r.QueryContext(ctx, "SELECT "+addrCols+" FROM mesh_addresses ORDER BY length(address), address")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.MeshAddress
	for rows.Next() {
		a, err := scanAddr(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

const certCols = "fingerprint, owner_kind, owner_id, principal, name, address, groups, ca, not_before, not_after, revoked_at, revoked_by, reason"

func scanCert(row scanner) (rk.MeshCertificate, error) {
	var c rk.MeshCertificate
	var kind string
	var raw, groups []byte
	var before, after int64
	var revoked sql.NullInt64
	if err := row.Scan(&c.Fingerprint, &kind, &c.Owner.ID, &c.Principal, &c.Name, &raw, &groups, &c.CA,
		&before, &after, &revoked, &c.RevokedBy, &c.Reason); err != nil {
		return c, err
	}
	var err error
	if c.Address, err = readAddr(raw); err != nil {
		return c, err
	}
	c.Owner.Kind = rk.MeshOwnerKind(kind)
	c.NotBefore, c.NotAfter, c.RevokedAt = fromDB(before), fromDB(after), timePtr(revoked)
	c.Groups = []string{}
	if err := json.Unmarshal(groups, &c.Groups); err != nil {
		return c, fmt.Errorf("certificate %s: groups: %w", c.Fingerprint, err)
	}
	return c, nil
}

func collectCerts(rows *sql.Rows, err error) ([]rk.MeshCertificate, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.MeshCertificate
	for rows.Next() {
		c, err := scanCert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (x meshStore) PutCertificate(ctx context.Context, c rk.MeshCertificate) error {
	if c.Fingerprint == "" || c.Owner.Kind == "" || !c.Address.IsValid() {
		return fmt.Errorf("a certificate needs a fingerprint, an owner and an address: %w", rk.ErrInvalid)
	}
	groups := c.Groups
	if groups == nil {
		groups = []string{}
	}
	gb, _ := json.Marshal(groups)
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO mesh_certificates ("+certCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			c.Fingerprint, string(c.Owner.Kind), c.Owner.ID, c.Principal, c.Name, addrArg(c.Address), string(gb), c.CA,
			toDB(c.NotBefore), toDB(c.NotAfter), timeArg(c.RevokedAt), c.RevokedBy, c.Reason)
		return err
	})
	switch {
	case isUnique(err):
		return fmt.Errorf("certificate %s: %w", c.Fingerprint, rk.ErrExists)
	case isCheck(err):
		return fmt.Errorf("certificate %s: %w", c.Fingerprint, rk.ErrInvalid)
	}
	return err
}

func (x meshStore) Certificate(ctx context.Context, fp string) (rk.MeshCertificate, error) {
	return certificate(ctx, x.s.r, fp)
}

func certificate(ctx context.Context, q querier, fp string) (rk.MeshCertificate, error) {
	c, err := scanCert(q.QueryRowContext(ctx, "SELECT "+certCols+" FROM mesh_certificates WHERE fingerprint = ?", fp))
	return c, notFound(err, "certificate "+fp)
}

func (x meshStore) Certificates(ctx context.Context, q rk.MeshCertQuery) (rk.MeshCertPage, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	limit = min(limit, MaxPageLimit)
	at := q.Now
	if at.IsZero() {
		at = time.Now()
	}
	var where []string
	var args []any
	if q.Owner != nil {
		where = append(where, "owner_kind = ? AND owner_id = ?")
		args = append(args, string(q.Owner.Kind), q.Owner.ID)
	}
	if q.Principal != "" {
		where = append(where, "principal = ?")
		args = append(args, q.Principal)
	}
	if !q.Since.IsZero() {
		where = append(where, "not_before >= ?")
		args = append(args, toDB(q.Since))
	}
	if !q.Expired {
		where = append(where, "not_after > ?")
		args = append(args, toDB(at))
	}
	if q.After != "" {
		ns, fp, ok := strings.Cut(q.After, "/")
		n, err := strconv.ParseInt(ns, 10, 64)
		if !ok || err != nil {
			return rk.MeshCertPage{}, fmt.Errorf("the cursor %q: %w", q.After, rk.ErrInvalid)
		}
		where = append(where, "(not_before < ? OR (not_before = ? AND fingerprint < ?))")
		args = append(args, n, n, fp)
	}
	query := "SELECT " + certCols + " FROM mesh_certificates"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY not_before DESC, fingerprint DESC LIMIT ?"
	args = append(args, limit+1)
	cs, err := collectCerts(x.s.r.QueryContext(ctx, query, args...))
	if err != nil {
		return rk.MeshCertPage{}, err
	}
	var pg rk.MeshCertPage
	if len(cs) > limit {
		cs = cs[:limit]
		last := cs[limit-1]
		pg.Next = strconv.FormatInt(toDB(last.NotBefore), 10) + "/" + last.Fingerprint
	}
	pg.Certificates = cs
	return pg, nil
}

func (x meshStore) Claim(ctx context.Context, fp, principal string) (rk.MeshCertificate, error) {
	var out rk.MeshCertificate
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		c, err := scanCert(tx.QueryRowContext(ctx, `UPDATE mesh_certificates SET principal = ?
			WHERE fingerprint = ? AND principal IN ('', ?) RETURNING `+certCols, principal, fp, principal))
		if errors.Is(err, sql.ErrNoRows) {
			if _, gerr := certificate(ctx, tx, fp); gerr != nil {
				return gerr
			}
			return fmt.Errorf("certificate %s is another's: %w", fp, rk.ErrExists)
		}
		out = c
		return err
	})
	return out, err
}

func (x meshStore) Revoke(ctx context.Context, fps []string, at time.Time, by, reason string) ([]rk.MeshCertificate, error) {
	if len(fps) == 0 {
		return nil, nil
	}
	args := []any{toDB(at), by, reason}
	for _, f := range fps {
		args = append(args, f)
	}
	var out []rk.MeshCertificate
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		var err error
		out, err = collectCerts(tx.QueryContext(ctx, `UPDATE mesh_certificates SET revoked_at = ?, revoked_by = ?, reason = ?
			WHERE fingerprint IN (`+placeholders(len(fps))+`) AND revoked_at IS NULL RETURNING `+certCols, args...))
		return err
	})
	return out, err
}

func (x meshStore) PruneCertificates(ctx context.Context, before time.Time) (int, error) {
	var n int64
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM mesh_certificates WHERE not_after < ?", toDB(before))
		if err == nil {
			n, _ = res.RowsAffected()
		}
		return err
	})
	return int(n), err
}

func (x meshStore) Blocklist(ctx context.Context, at time.Time) ([]rk.MeshCertificate, error) {
	return collectCerts(x.s.r.QueryContext(ctx, "SELECT "+certCols+" FROM mesh_certificates WHERE revoked_at IS NOT NULL AND not_after > ? ORDER BY fingerprint", toDB(at)))
}

const inviteCols = "id, token_hash, kind, label, host, created_at, created_by, expires_at, uses, fingerprint"

func scanInvite(row scanner) (rk.MeshInvite, error) {
	var i rk.MeshInvite
	var id, host []byte
	var created, expires int64
	if err := row.Scan(&id, &i.TokenHash, &i.Kind, &i.Label, &host, &created, &i.CreatedBy, &expires, &i.Uses, &i.Fingerprint); err != nil {
		return i, err
	}
	var err error
	if i.ID, err = readID(id); err != nil {
		return i, err
	}
	if host != nil {
		h, err := readID(host)
		if err != nil {
			return i, err
		}
		i.Host = &h
	}
	i.CreatedAt, i.ExpiresAt = fromDB(created), fromDB(expires)
	return i, nil
}

func (x meshStore) PutInvite(ctx context.Context, inv rk.MeshInvite) error {
	if len(inv.TokenHash) == 0 || inv.Uses < 0 {
		return fmt.Errorf("an invite needs a token hash and uses: %w", rk.ErrInvalid)
	}
	if inv.CreatedAt.IsZero() {
		inv.CreatedAt = time.Now()
	}
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO mesh_invites ("+inviteCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			idArg(inv.ID), inv.TokenHash, inv.Kind, inv.Label, idPtrArg(inv.Host), toDB(inv.CreatedAt), inv.CreatedBy,
			toDB(inv.ExpiresAt), inv.Uses, inv.Fingerprint)
		return err
	})
	switch {
	case isUnique(err):
		return fmt.Errorf("invite: %w", rk.ErrExists)
	case isCheck(err):
		return fmt.Errorf("an invite's kind is person or host: %w", rk.ErrInvalid)
	}
	return err
}

func (x meshStore) Invite(ctx context.Context, id [16]byte) (rk.MeshInvite, error) {
	i, err := scanInvite(x.s.r.QueryRowContext(ctx, "SELECT "+inviteCols+" FROM mesh_invites WHERE id = ?", idArg(id)))
	return i, notFound(err, "invite")
}

func (x meshStore) InviteByToken(ctx context.Context, h []byte) (rk.MeshInvite, error) {
	i, err := scanInvite(x.s.r.QueryRowContext(ctx, "SELECT "+inviteCols+" FROM mesh_invites WHERE token_hash = ?", h))
	return i, notFound(err, "invite")
}

func (x meshStore) UseInvite(ctx context.Context, id [16]byte, at time.Time) (rk.MeshInvite, error) {
	var out rk.MeshInvite
	err := x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		var err error
		out, err = scanInvite(tx.QueryRowContext(ctx, `UPDATE mesh_invites SET uses = uses - 1
			WHERE id = ? AND uses > 0 AND expires_at > ? RETURNING `+inviteCols, idArg(id), toDB(at)))
		return err
	})
	return out, notFound(err, "invite")
}

func (x meshStore) Invites(ctx context.Context, at time.Time) ([]rk.MeshInvite, error) {
	rows, err := x.s.r.QueryContext(ctx, "SELECT "+inviteCols+" FROM mesh_invites WHERE uses > 0 AND expires_at > ? ORDER BY created_at DESC", toDB(at))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.MeshInvite
	for rows.Next() {
		i, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (x meshStore) RemoveInvite(ctx context.Context, id [16]byte) error {
	return x.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		res, err := tx.ExecContext(ctx, "DELETE FROM mesh_invites WHERE id = ?", idArg(id))
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return fmt.Errorf("invite: %w", rk.ErrNotFound)
		}
		return nil
	})
}
