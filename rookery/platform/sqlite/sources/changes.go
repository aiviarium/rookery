package sources

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/sources"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

const changeColumns = `c.id, c.repository, c.number, c.title, c.description, c.author, c.source, c.target, c.source_revision, c.state,
	c.category, c.draft, c.external_system, c.external_id, c.external_url, c.merged_revision, c.created_at, c.updated_at, c.closed_at`

func scanChange(row scanner) (sources.Change, error) {
	var c sources.Change
	var id, repo []byte
	var srcRev, sys, ext, url, merged sql.NullString
	var draft int64
	var created, updated int64
	var closed sql.NullInt64
	err := row.Scan(&id, &repo, &c.Number, &c.Title, &c.Description, &c.Author, &c.Source, &c.Target, &srcRev, &c.State,
		&c.Category, &draft, &sys, &ext, &url, &merged, &created, &updated, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return c, fmt.Errorf("no such change request: %w", api.ErrNotFound)
	}
	if err != nil {
		return c, err
	}
	c.ID, c.Repository, c.Draft = dbtx.IDOf(id), dbtx.IDOf(repo), draft != 0
	c.SourceRevision, c.MergedRevision = srcRev.String, merged.String
	c.CreatedAt, c.UpdatedAt, c.ClosedAt = dbtx.At(created), dbtx.At(updated), dbtx.AtP(closed)
	if sys.Valid && ext.Valid {
		c.External = &sources.External{System: sys.String, ID: ext.String, URL: url.String}
	}
	return c, nil
}

// loadReviewers fills the reviewers of changes.
func (s *Sources) loadReviewers(ctx context.Context, list []sources.Change) error {
	if len(list) == 0 {
		return nil
	}
	at := map[[16]byte]int{}
	idl := make([][16]byte, len(list))
	args := make([]any, len(list))
	for n, c := range list {
		at[c.ID], idl[n], args[n] = n, c.ID, c.ID[:]
		list[n].Reviewers = []sources.Reviewer{}
	}
	rows, err := s.q(ctx).QueryContext(ctx, `SELECT change, principal, requested, verdict, at FROM change_reviewers
		WHERE change IN (`+dbtx.In(len(idl))+`) ORDER BY change, coalesce(at, 9223372036854775807), principal`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id []byte
		var r sources.Reviewer
		var requested int64
		var verdict sql.NullString
		var atv sql.NullInt64
		if err := rows.Scan(&id, &r.Principal, &requested, &verdict, &atv); err != nil {
			return err
		}
		r.Requested, r.Verdict, r.At = requested != 0, verdict.String, dbtx.AtP(atv)
		list[at[dbtx.IDOf(id)]].Reviewers = append(list[at[dbtx.IDOf(id)]].Reviewers, r)
	}
	return rows.Err()
}

// Change is a change request.
func (s *Sources) Change(ctx context.Context, id [16]byte) (sources.Change, error) {
	c, err := scanChange(s.q(ctx).QueryRowContext(ctx, "SELECT "+changeColumns+" FROM change_requests c WHERE c.id = ?", id[:]))
	if err != nil {
		return c, err
	}
	list := []sources.Change{c}
	err = s.loadReviewers(ctx, list)
	return list[0], err
}

func ns(namespace string) string {
	if namespace == "" {
		return "rookery"
	}
	return namespace
}

// CreateChange proposes a change, or updates the mirrored one with the
// same external place. It answers whether it made a new one.
func (s *Sources) CreateChange(ctx context.Context, n sources.NewChange) (sources.Change, bool, error) {
	if err := n.Check(); err != nil {
		return sources.Change{}, false, err
	}
	repo, err := s.Repository(ctx, n.Repository)
	if err != nil {
		return sources.Change{}, false, err
	}
	var id [16]byte
	created := false
	var asked []string
	err = dbtx.Begin(ctx, s.o.DB, func(ctx context.Context, tx *sql.Tx) error {
		var last int64
		if err := tx.QueryRowContext(ctx, "SELECT last_change FROM repositories WHERE id = ?", n.Repository[:]).Scan(&last); err != nil {
			return err
		}
		if n.External != nil {
			var b []byte
			err := tx.QueryRowContext(ctx, "SELECT id FROM change_requests WHERE repository = ? AND external_system = ? AND external_id = ?",
				n.Repository[:], n.External.System, n.External.ID).Scan(&b)
			if err == nil {
				id = dbtx.IDOf(b)
				up := sources.Update{Title: &n.Title, Description: &n.Description, Source: &n.Source, Target: &n.Target, State: &n.State,
					Category: &n.Category, Draft: &n.Draft, Reviewers: &n.Reviewers}
				if n.SourceRevision != "" {
					up.SourceRevision = &n.SourceRevision
				}
				asked, err = s.update(ctx, tx, id, up, n.By, n.Namespace)
				return err
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		id, created = ids.New(), true
		var sys, ext, url any
		if n.External != nil {
			sys, ext, url = n.External.System, n.External.ID, nullable(n.External.URL)
		}
		now := dbtx.Now()
		var closed any
		if n.Category != sources.CategoryOpen {
			closed = now
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO change_requests (id, repository, number, title, description, author, source, target,
			source_revision, state, category, draft, external_system, external_id, external_url, closed_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id[:], n.Repository[:], last+1, n.Title, n.Description, n.By, n.Source, n.Target, nullable(n.SourceRevision), n.State,
			n.Category, dbtx.Bool(n.Draft), sys, ext, url, closed, now, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE repositories SET last_change = ? WHERE id = ?", last+1, n.Repository[:]); err != nil {
			return err
		}
		if err := setReviewers(ctx, tx, id, n.Reviewers); err != nil {
			return err
		}
		asked = n.Reviewers
		cid := id
		_, err := s.record(ctx, sources.Event{Target: sources.Target{Repository: n.Repository, Kind: sources.TargetChange, Change: &cid},
			Kind: "rookery.change.opened", Namespace: ns(n.Namespace), Actor: n.By,
			Summary: fmt.Sprintf("#%d %s", last+1, n.Title)})
		return err
	})
	if err != nil {
		return sources.Change{}, false, err
	}
	c, err := s.Change(ctx, id)
	if err != nil {
		return c, created, err
	}
	s.indexChange(ctx, repo, c)
	s.tellReviewers(ctx, repo, c, n.By, asked)
	return c, created, nil
}

// setReviewers makes people the asked reviewers. Anyone who gave a verdict
// stays, asked or not.
func setReviewers(ctx context.Context, tx *sql.Tx, id [16]byte, people []string) error {
	if len(people) == 0 {
		if _, err := tx.ExecContext(ctx, "DELETE FROM change_reviewers WHERE change = ? AND verdict IS NULL", id[:]); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE change_reviewers SET requested = 0 WHERE change = ?", id[:])
		return err
	}
	del := []any{id[:]}
	for _, p := range people {
		del = append(del, p)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM change_reviewers WHERE change = ? AND verdict IS NULL
		AND principal NOT IN (`+dbtx.In(len(people))+`)`, del...); err != nil {
		return err
	}
	args := make([]any, 0, len(people)+1)
	for _, p := range people {
		args = append(args, p)
	}
	args = append(args, id[:])
	if _, err := tx.ExecContext(ctx, `UPDATE change_reviewers SET requested = CASE WHEN principal IN (`+dbtx.In(len(people))+`) THEN 1 ELSE 0 END
		WHERE change = ?`, args...); err != nil {
		return err
	}
	for _, p := range people {
		if _, err := tx.ExecContext(ctx, `INSERT INTO change_reviewers (change, principal, requested) VALUES (?, ?, 1)
			ON CONFLICT (change, principal) DO UPDATE SET requested = 1`, id[:], p); err != nil {
			return err
		}
	}
	return nil
}

// UpdateChange changes a change request; namespace is whose event it is.
func (s *Sources) UpdateChange(ctx context.Context, id [16]byte, u sources.Update, by, namespace string) (sources.Change, error) {
	var asked []string
	err := dbtx.Begin(ctx, s.o.DB, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		asked, err = s.update(ctx, tx, id, u, by, namespace)
		return err
	})
	if err != nil {
		return sources.Change{}, err
	}
	c, err := s.Change(ctx, id)
	if err != nil {
		return c, err
	}
	if repo, err := s.Repository(ctx, c.Repository); err == nil {
		s.indexChange(ctx, repo, c)
		s.tellReviewers(ctx, repo, c, by, asked)
	}
	return c, nil
}

// update changes a change request in tx and records what changed.
func (s *Sources) update(ctx context.Context, tx *sql.Tx, id [16]byte, u sources.Update, by, namespace string) ([]string, error) {
	c, err := scanChange(tx.QueryRowContext(ctx, "SELECT "+changeColumns+" FROM change_requests c WHERE c.id = ?", id[:]))
	if err != nil {
		return nil, err
	}
	changed := api.Values{}
	set := func(field string, p *string, have *string, check func(string) (string, error)) error {
		if p == nil {
			return nil
		}
		v, err := check(*p)
		if err != nil {
			return err
		}
		if v != *have {
			changed[field] = v
			*have = v
		}
		return nil
	}
	oneLine := func(what string, limit int, required bool) func(string) (string, error) {
		return func(v string) (string, error) { return sources.Line(what, v, limit, required) }
	}
	steps := []error{
		set("title", u.Title, &c.Title, oneLine("title", sources.MaxTitle, true)),
		set("description", u.Description, &c.Description, func(v string) (string, error) { return sources.Text("description", v) }),
		set("source", u.Source, &c.Source, oneLine("source", sources.MaxRef, true)),
		set("target", u.Target, &c.Target, oneLine("target", sources.MaxRef, true)),
		set("sourceRevision", u.SourceRevision, &c.SourceRevision, oneLine("source revision", sources.MaxRef, false)),
		set("state", u.State, &c.State, oneLine("state", 100, true)),
		set("category", u.Category, &c.Category, func(v string) (string, error) { return v, sources.CheckCategory(v) }),
		set("mergedRevision", u.MergedRevision, &c.MergedRevision, oneLine("merged revision", sources.MaxRef, false)),
	}
	if err := errors.Join(steps...); err != nil {
		return nil, err
	}
	if u.Draft != nil && *u.Draft != c.Draft {
		c.Draft = *u.Draft
		changed["draft"] = c.Draft
	}
	var asked []string
	if u.Reviewers != nil {
		people, err := sources.CheckPeople(*u.Reviewers)
		if err != nil {
			return nil, err
		}
		rows, err := tx.QueryContext(ctx, "SELECT principal FROM change_reviewers WHERE change = ? AND requested", id[:])
		if err != nil {
			return nil, err
		}
		var before []string
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return nil, err
			}
			before = append(before, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for _, p := range people {
			if !slices.Contains(before, p) {
				asked = append(asked, p)
			}
		}
		if len(asked) > 0 || len(people) != len(before) {
			changed["reviewers"] = anys(people)
		}
		if err := setReviewers(ctx, tx, id, people); err != nil {
			return nil, err
		}
	}
	if len(changed) == 0 {
		return nil, nil
	}
	now := dbtx.Now()
	var closed any = c.ClosedAt
	if _, ok := changed["category"]; ok {
		closed = nil
		if c.Category != sources.CategoryOpen {
			closed = now
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE change_requests SET title = ?, description = ?, source = ?, target = ?, source_revision = ?,
		state = ?, category = ?, draft = ?, merged_revision = ?, closed_at = ?, updated_at = ? WHERE id = ?`,
		c.Title, c.Description, c.Source, c.Target, nullable(c.SourceRevision), c.State, c.Category, dbtx.Bool(c.Draft),
		nullable(c.MergedRevision), closed, now, id[:]); err != nil {
		return nil, err
	}
	summary := fmt.Sprintf("#%d changed", c.Number)
	if _, ok := changed["state"]; ok {
		summary = fmt.Sprintf("#%d is %s", c.Number, c.State)
	}
	cid := id
	_, err = s.record(ctx, sources.Event{Target: sources.Target{Repository: c.Repository, Kind: sources.TargetChange, Change: &cid},
		Kind: "rookery.change.updated", Namespace: ns(namespace), Actor: by, Summary: summary, Data: changed})
	return asked, err
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for n, s := range ss {
		out[n] = s
	}
	return out
}

func cursorOf(c sources.Change) string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.UpdatedAt.UTC().Format(time.RFC3339Nano) + " " + ids.Hex(c.ID)))
}

func parseCursor(s string) (*time.Time, *[16]byte, error) {
	if s == "" {
		return nil, nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		at, hex, ok := strings.Cut(string(b), " ")
		t, terr := time.Parse(time.RFC3339Nano, at)
		id, iok := ids.Parse(hex)
		if ok && terr == nil && iok {
			return &t, &id, nil
		}
	}
	return nil, nil, fmt.Errorf("the cursor is not one a page answered: %w", api.ErrInvalid)
}

// Changes are a page of change requests, and where the next starts.
func (s *Sources) Changes(ctx context.Context, q sources.ChangeQuery) ([]sources.Change, string, error) {
	for _, c := range q.Categories {
		if err := sources.CheckCategory(c); err != nil {
			return nil, "", err
		}
	}
	at, after, err := parseCursor(q.After)
	if err != nil {
		return nil, "", err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = sources.DefaultPage
	}
	limit = min(limit, sources.MaxPage)
	query := "SELECT " + changeColumns + " FROM change_requests c WHERE c.repository = ?"
	args := []any{q.Repository[:]}
	if len(q.Categories) > 0 {
		query += " AND c.category IN (" + dbtx.In(len(q.Categories)) + ")"
		for _, c := range q.Categories {
			args = append(args, c)
		}
	}
	if q.Author != "" {
		query += " AND c.author = ?"
		args = append(args, q.Author)
	}
	if q.Reviewer != "" {
		query += " AND EXISTS (SELECT 1 FROM change_reviewers r WHERE r.change = c.id AND r.principal = ? AND r.requested)"
		args = append(args, q.Reviewer)
	}
	if at != nil {
		query += " AND (c.updated_at < ? OR (c.updated_at = ? AND c.id < ?))"
		micros := dbtx.Micros(*at)
		args = append(args, micros, micros, after[:])
	}
	query += " ORDER BY c.updated_at DESC, c.id DESC LIMIT ?"
	args = append(args, limit+1)
	rows, err := s.q(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	out := []sources.Change{}
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			rows.Close()
			return nil, "", err
		}
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = cursorOf(out[limit-1])
	}
	return out, next, s.loadReviewers(ctx, out)
}

// PostComment comments on a change request.
func (s *Sources) PostComment(ctx context.Context, n sources.NewComment) (sources.Comment, error) {
	body, err := sources.Text("comment", n.Body)
	if err != nil {
		return sources.Comment{}, err
	}
	if body == "" {
		return sources.Comment{}, fmt.Errorf("a comment says something: %w", api.ErrInvalid)
	}
	if n.Path, err = sources.Line("path", n.Path, sources.MaxRef, false); err != nil {
		return sources.Comment{}, err
	}
	if n.Revision, err = sources.Line("revision", n.Revision, sources.MaxRef, false); err != nil {
		return sources.Comment{}, err
	}
	n.Body = body
	return s.comment(ctx, n, "")
}

func (s *Sources) comment(ctx context.Context, n sources.NewComment, verdict string) (sources.Comment, error) {
	id := ids.New()
	err := dbtx.Begin(ctx, s.o.DB, func(ctx context.Context, tx *sql.Tx) error {
		c, err := scanChange(tx.QueryRowContext(ctx, "SELECT "+changeColumns+" FROM change_requests c WHERE c.id = ?", n.Change[:]))
		if err != nil {
			return err
		}
		var line any
		if n.Line > 0 {
			line = n.Line
		}
		now := dbtx.Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO change_comments (id, change, author, body, path, line, revision, verdict, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, id[:], n.Change[:], n.By, n.Body, nullable(n.Path), line, nullable(n.Revision),
			nullable(verdict), now); err != nil {
			return err
		}
		kind, summary := "rookery.change.commented", fmt.Sprintf("#%d: a comment", c.Number)
		if verdict != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO change_reviewers (change, principal, verdict, at) VALUES (?, ?, ?, ?)
				ON CONFLICT (change, principal) DO UPDATE SET verdict = excluded.verdict, at = excluded.at`, n.Change[:], n.By, verdict, now); err != nil {
				return err
			}
			kind, summary = "rookery.change.reviewed", fmt.Sprintf("#%d: %s", c.Number, verdict)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE change_requests SET updated_at = ? WHERE id = ?", now, n.Change[:]); err != nil {
			return err
		}
		cid := n.Change
		_, err = s.record(ctx, sources.Event{Target: sources.Target{Repository: c.Repository, Kind: sources.TargetChange, Change: &cid}, Kind: kind,
			Namespace: "rookery", Actor: n.By, Summary: summary, Data: api.Values{"comment": ids.Hex(id)}})
		return err
	})
	if err != nil {
		return sources.Comment{}, err
	}
	return scanComment(s.q(ctx).QueryRowContext(ctx, "SELECT "+commentColumns+" FROM change_comments WHERE id = ?", id[:]))
}

// Review records a verdict, with its comment.
func (s *Sources) Review(ctx context.Context, change [16]byte, verdict, body, by string) (sources.Change, error) {
	if verdict != sources.VerdictApproved && verdict != sources.VerdictChangesRequested && verdict != sources.VerdictCommented {
		return sources.Change{}, fmt.Errorf("no such verdict as %q: %w", verdict, api.ErrInvalid)
	}
	body, err := sources.Text("review", body)
	if err != nil {
		return sources.Change{}, err
	}
	if _, err := s.comment(ctx, sources.NewComment{Change: change, Body: body, By: by}, verdict); err != nil {
		return sources.Change{}, err
	}
	return s.Change(ctx, change)
}

const commentColumns = "id, change, author, body, path, line, revision, verdict, created_at"

func scanComment(row scanner) (sources.Comment, error) {
	var c sources.Comment
	var id, change []byte
	var path, rev, verdict sql.NullString
	var line sql.NullInt64
	var created int64
	if err := row.Scan(&id, &change, &c.Author, &c.Body, &path, &line, &rev, &verdict, &created); err != nil {
		return c, err
	}
	c.ID, c.Change, c.CreatedAt = dbtx.IDOf(id), dbtx.IDOf(change), dbtx.At(created)
	c.Path, c.Revision, c.Verdict = path.String, rev.String, verdict.String
	if line.Valid {
		c.Line = line.Int64
	}
	return c, nil
}

// Comments are a change request's comments and reviews, oldest first.
func (s *Sources) Comments(ctx context.Context, change [16]byte) ([]sources.Comment, error) {
	rows, err := s.q(ctx).QueryContext(ctx, "SELECT "+commentColumns+" FROM change_comments WHERE change = ? ORDER BY created_at, id", change[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sources.Comment{}
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Sources) indexChange(ctx context.Context, r sources.Repository, c sources.Change) {
	if s.o.Entities == nil {
		return
	}
	if _, err := s.o.Entities.Register(context.WithoutCancel(ctx), "", entities.Record{URI: c.URI(),
		Title: fmt.Sprintf("#%d %s", c.Number, c.Title), Subtitle: r.Name, Icon: "change", Space: r.Space,
		Parent: r.URI(), SearchText: c.Description}); err != nil {
		s.log.Warn("cannot index a change request", "change", c.URI(), "err", err)
	}
}

func (s *Sources) tellReviewers(ctx context.Context, r sources.Repository, c sources.Change, by string, people []string) {
	acc := s.o.Platform.Access()
	for _, p := range people {
		if p == by || !strings.HasPrefix(p, "user:") {
			continue
		}
		if l, err := acc.Level(ctx, p, r.URI()); err != nil || l < api.LevelView {
			continue
		}
		if _, err := s.o.Platform.Notify().Send(ctx, api.Notification{To: p, Kind: sources.TellReview,
			Title: fmt.Sprintf("Review %s #%d", r.Name, c.Number), Body: c.Title, Link: c.URI(), From: by,
			Data: api.Values{"repository": r.URI(), "change": c.URI()}}); err != nil {
			s.log.Warn("cannot tell a reviewer", "change", c.URI(), "to", p, "err", err)
		}
	}
}
