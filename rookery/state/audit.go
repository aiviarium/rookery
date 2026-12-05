package state

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/aiviarium/rookery/rookery/internal/dyn"
	"github.com/aiviarium/rookery/rookery/internal/signal"
	"github.com/aiviarium/rookery/rookery/rk"
)

type audit struct{ s *Store }

const auditCols = "seq, at, actor, coalesce(via, ''), action, coalesce(subject, ''), details, outcome"

func scanAudit(row scanner) (rk.AuditEntry, error) {
	var e rk.AuditEntry
	var seq, at int64
	var details, outcome []byte
	if err := row.Scan(&seq, &at, &e.Actor, &e.Via, &e.Action, &e.Subject, &details, &outcome); err != nil {
		return e, err
	}
	e.Seq, e.At, e.Outcome = uint64(seq), fromDB(at), parseFailure(outcome)
	var err error
	if e.Details, err = dyn.UnmarshalValues(details); e.Details == nil {
		e.Details = rk.Values{}
	}
	return e, err
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (x audit) Record(ctx context.Context, e rk.AuditEntry) (uint64, error) {
	if e.Actor == "" || e.Action == "" {
		return 0, fmt.Errorf("an entry has an actor and an action: %w", rk.ErrInvalid)
	}
	details, err := dyn.MarshalValues(e.Details)
	if err != nil {
		return 0, err
	}
	var seq int64
	err = x.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		err := tx.QueryRowContext(ctx, `INSERT INTO audit (at, actor, via, action, subject, details, outcome)
			VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING seq`,
			toDB(now()), e.Actor, nullIfEmpty(e.Via), e.Action, nullIfEmpty(e.Subject), string(details), failureArg(e.Outcome)).Scan(&seq)
		if err == nil {
			n.add(signal.Audit)
		}
		return err
	})
	return uint64(seq), err
}

// actionsSQL matches action against names and prefixes ending in *.
func actionsSQL(args *[]any, actions []string) string {
	if len(actions) == 0 {
		return "true"
	}
	var conds []string
	for _, a := range actions {
		if p, ok := strings.CutSuffix(a, "*"); ok {
			conds = append(conds, "substr(action, 1, length(?)) = ?")
			*args = append(*args, p, p)
		} else {
			conds = append(conds, "action = ?")
			*args = append(*args, a)
		}
	}
	return "(" + strings.Join(conds, " OR ") + ")"
}

func (x audit) List(ctx context.Context, q rk.AuditQuery) (rk.AuditPage, error) {
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	var args []any
	where := []string{actionsSQL(&args, q.Actions)}
	if q.After != "" {
		n, err := strconv.ParseUint(q.After, 10, 63)
		if err != nil {
			return rk.AuditPage{}, fmt.Errorf("a bad cursor: %w", rk.ErrInvalid)
		}
		where = append(where, "seq < ?")
		args = append(args, int64(n))
	}
	if q.Actor != "" {
		where = append(where, "actor = ?")
		args = append(args, q.Actor)
	}
	if q.Subject != "" {
		where = append(where, "subject = ?")
		args = append(args, q.Subject)
	}
	if !q.Since.IsZero() {
		where = append(where, "at >= ?")
		args = append(args, toDB(q.Since))
	}
	if !q.Until.IsZero() {
		where = append(where, "at < ?")
		args = append(args, toDB(q.Until))
	}
	if q.FailedOnly {
		where = append(where, "outcome IS NOT NULL")
	}
	args = append(args, limit+1)
	es, err := collectAudit(x.s.r.QueryContext(ctx, "SELECT "+auditCols+" FROM audit WHERE "+strings.Join(where, " AND ")+
		" ORDER BY seq DESC LIMIT ?", args...))
	if err != nil {
		return rk.AuditPage{}, err
	}
	page := rk.AuditPage{Entries: es}
	if page.Entries == nil {
		page.Entries = []rk.AuditEntry{}
	}
	if len(es) > limit {
		page.Entries = es[:limit]
		page.Next = strconv.FormatUint(es[limit-1].Seq, 10)
	}
	return page, nil
}

func collectAudit(rows *sql.Rows, err error) ([]rk.AuditEntry, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.AuditEntry
	for rows.Next() {
		e, err := scanAudit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (x audit) Since(ctx context.Context, after uint64, actions []string, limit int) ([]rk.AuditEntry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	args := []any{int64(after)}
	cond := actionsSQL(&args, actions)
	args = append(args, limit)
	return collectAudit(x.s.r.QueryContext(ctx, "SELECT "+auditCols+" FROM audit WHERE seq > ? AND "+cond+" ORDER BY seq LIMIT ?", args...))
}

func (x audit) Head(ctx context.Context) (uint64, error) {
	var h int64
	err := x.s.r.QueryRowContext(ctx, "SELECT coalesce(max(seq), 0) FROM audit").Scan(&h)
	return uint64(h), err
}

func (x audit) Changed(ctx context.Context) <-chan struct{} {
	return x.s.sig.Subscribe(ctx, signal.Audit)
}
