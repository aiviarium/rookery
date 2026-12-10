package sources

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/internal/dyn"
	"github.com/aiviarium/rookery/rookery/platform/sources"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

// CheckTarget checks that a target is well formed and that its change
// request is of its repository.
func (s *Sources) CheckTarget(ctx context.Context, t sources.Target) (sources.Target, error) {
	switch t.Kind {
	case sources.TargetRepository:
		t.Ref, t.Change = "", nil
	case sources.TargetRevision, sources.TargetBranch:
		ref, err := sources.Line(t.Kind, t.Ref, sources.MaxRef, true)
		if err != nil {
			return t, err
		}
		t.Ref, t.Change = ref, nil
	case sources.TargetChange:
		if t.Change == nil {
			return t, fmt.Errorf("a change request's target names it: %w", api.ErrInvalid)
		}
		var repo []byte
		err := s.q(ctx).QueryRowContext(ctx, "SELECT repository FROM change_requests WHERE id = ?", t.Change[:]).Scan(&repo)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && dbtx.IDOf(repo) != t.Repository) {
			return t, fmt.Errorf("the repository has no such change request: %w", api.ErrNotFound)
		}
		if err != nil {
			return t, err
		}
		t.Ref = ""
	default:
		return t, fmt.Errorf("no such kind of target as %q: %w", t.Kind, api.ErrInvalid)
	}
	return t, nil
}

// eventKind is an event's kind: dot-separated lowercase words.
var eventKind = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z0-9][a-z0-9_-]*)*$`)

// record adds an event in ctx's transaction and wakes its watchers after
// the commit (storage.backend.signal_after_commit).
func (s *Sources) record(ctx context.Context, e sources.Event) (sources.Event, error) {
	data, err := jsonOf(e.Data)
	if err != nil {
		return e, err
	}
	now := dbtx.Now()
	e.At = dbtx.At(now)
	err = dbtx.On(ctx, s.o.DB).QueryRowContext(ctx, `INSERT INTO source_events
		(repository, kind, ref, change, event, namespace, actor, summary, link, data, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING seq`,
		e.Target.Repository[:], e.Target.Kind, nullable(e.Target.Ref), idArg(e.Target.Change), e.Kind, e.Namespace, e.Actor,
		e.Summary, nullable(e.Link), jsonValue(data), now).Scan(&e.Seq)
	if err != nil {
		return e, err
	}
	dbtx.AfterCommit(ctx, func() { s.sig.Notify(sources.SignalEvents) })
	return e, nil
}

func jsonOf(v api.Value) (*string, error) {
	if v == nil {
		return nil, nil
	}
	b, err := dyn.Marshal(v)
	if err != nil {
		return nil, err
	}
	str := string(b)
	return &str, nil
}

func jsonValue(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func valueOf(b []byte) (api.Value, error) {
	if b == nil {
		return nil, nil
	}
	return dyn.Unmarshal(b)
}

// AppendEvent adds an event of a namespace to a target's timeline.
func (s *Sources) AppendEvent(ctx context.Context, e sources.Event) (sources.Event, error) {
	t, err := s.CheckTarget(ctx, e.Target)
	if err != nil {
		return e, err
	}
	e.Target = t
	if !eventKind.MatchString(e.Kind) || len(e.Kind) > 100 {
		return e, fmt.Errorf("an event's kind is dot-separated lowercase words: %w", api.ErrInvalid)
	}
	if strings.HasPrefix(e.Kind, "rookery.") || e.Kind == "rookery" {
		return e, fmt.Errorf("the events of kind rookery.* are Rookery's own: %w", api.ErrInvalid)
	}
	if e.Summary, err = sources.Line("summary", e.Summary, sources.MaxTitle, true); err != nil {
		return e, err
	}
	if e.Link, err = sources.Line("link", e.Link, sources.MaxLocator, false); err != nil {
		return e, err
	}
	err = dbtx.Begin(ctx, s.o.DB, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		e, err = s.record(ctx, e)
		return err
	})
	return e, err
}

const eventColumns = "seq, repository, kind, ref, change, event, namespace, actor, summary, link, data, at"

func scanEvent(row scanner) (sources.Event, error) {
	var e sources.Event
	var repo, change []byte
	var ref, link, data sql.NullString
	var at int64
	if err := row.Scan(&e.Seq, &repo, &e.Target.Kind, &ref, &change, &e.Kind, &e.Namespace, &e.Actor,
		&e.Summary, &link, &data, &at); err != nil {
		return e, err
	}
	e.Target.Repository = dbtx.IDOf(repo)
	if change != nil {
		c := dbtx.IDOf(change)
		e.Target.Change = &c
	}
	e.Target.Ref, e.Link, e.At = ref.String, link.String, dbtx.At(at)
	if !data.Valid {
		return e, nil
	}
	var err error
	e.Data, err = valueOf([]byte(data.String))
	return e, err
}

// Events are a page of a timeline, and whether more follow.
func (s *Sources) Events(ctx context.Context, q sources.EventQuery) ([]sources.Event, bool, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = sources.DefaultEvents
	}
	limit = min(limit, sources.MaxEvents)
	query := "SELECT " + eventColumns + " FROM source_events WHERE repository = ?"
	args := []any{q.Repository[:]}
	if q.Change != nil {
		query += " AND change = ?"
		args = append(args, q.Change[:])
	}
	query += " AND seq > ? ORDER BY seq LIMIT ?"
	args = append(args, q.After, limit+1)
	rows, err := s.q(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []sources.Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

// WatchEvents sends a timeline's events after q.After, then each new one,
// until ctx ends or check or send fails. It subscribes to the in-process
// broker before its first read, so no write between them is missed.
func (s *Sources) WatchEvents(ctx context.Context, q sources.EventQuery, check func(ctx context.Context) error, send func(sources.Event) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	wake := s.sig.Subscribe(ctx, sources.SignalEvents)
	for {
		if err := check(ctx); err != nil {
			return err
		}
		for {
			list, more, err := s.Events(ctx, sources.EventQuery{Repository: q.Repository, Change: q.Change, After: q.After, Limit: sources.MaxEvents})
			if err != nil {
				return err
			}
			for _, e := range list {
				if err := send(e); err != nil {
					return err
				}
				q.After = e.Seq
			}
			if !more {
				break
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
		}
	}
}
