package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/internal/dyn"
	"github.com/aiviarium/rookery/rookery/internal/signal"
	"github.com/aiviarium/rookery/rookery/jobs"
	"github.com/aiviarium/rookery/rookery/rk"
)

// queue is the jobs.Queue on SQLite. Every write is one transaction on the
// writer, so a claim takes a job no other worker takes.
type queue struct{ s *Store }

var _ jobs.Queue = queue{}

const jobCols = `id, kind, coalesce(subject, ''), params, state, attempt, max_attempts, run_after, cancel_requested,
	progress, result, failure, log_size, created_by, parent, created_at, started_at, finished_at`

type failureJSON struct {
	Code      uint64 `json:"code"`
	Message   string `json:"message"`
	Reason    string `json:"reason,omitempty"`
	Fix       string `json:"fix,omitempty"`
	Retryable bool   `json:"retryable,omitempty"`
}

func failureArg(f *rk.Failure) any {
	if f == nil {
		return nil
	}
	b, _ := json.Marshal(failureJSON{f.Code, f.Message, f.Reason, f.Fix, f.Retryable})
	return string(b)
}

func parseFailure(b []byte) *rk.Failure {
	if len(b) == 0 {
		return nil
	}
	var f failureJSON
	if json.Unmarshal(b, &f) != nil {
		return &rk.Failure{Code: 13, Message: "an unreadable failure"}
	}
	return &rk.Failure{Code: f.Code, Message: f.Message, Reason: f.Reason, Fix: f.Fix, Retryable: f.Retryable}
}

type progressJSON struct {
	Done  uint64 `json:"done"`
	Total uint64 `json:"total,omitempty"`
	Note  string `json:"note,omitempty"`
}

func scanJob(row scanner) (rk.Job, error) {
	var j rk.Job
	var id, parent, params, progress, result, failure []byte
	var state string
	var runAfter, created, attempt, maxAttempts, logSize int64
	var cancel bool
	var started, finished sql.NullInt64
	if err := row.Scan(&id, &j.Kind, &j.Subject, &params, &state, &attempt, &maxAttempts, &runAfter, &cancel,
		&progress, &result, &failure, &logSize, &j.CreatedBy, &parent, &created, &started, &finished); err != nil {
		return j, err
	}
	var err error
	if j.ID, err = readID(id); err != nil {
		return j, err
	}
	if parent != nil {
		p, err := readID(parent)
		if err != nil {
			return j, err
		}
		j.Parent = &p
	}
	j.State, j.Attempt, j.MaxAttempts, j.LogSize = rk.JobState(state), int(attempt), int(maxAttempts), uint64(logSize)
	j.CancelRequested = cancel
	j.CreatedAt, j.StartedAt, j.FinishedAt = fromDB(created), timePtr(started), timePtr(finished)
	if j.Params, err = dyn.UnmarshalValues(params); err != nil {
		return j, err
	}
	if j.Params == nil {
		j.Params = rk.Values{}
	}
	if len(result) > 0 {
		if j.Result, err = dyn.Unmarshal(result); err != nil {
			return j, err
		}
	}
	j.Failure = parseFailure(failure)
	if len(progress) > 0 {
		var p progressJSON
		if json.Unmarshal(progress, &p) == nil {
			j.Progress = &rk.Progress{Done: p.Done, Total: p.Total, Note: p.Note}
		}
	}
	if j.State == rk.JobQueued {
		at := fromDB(runAfter)
		j.RunAt = &at
	}
	return j, nil
}

func collectJobs(rows *sql.Rows, err error) ([]rk.Job, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// job notes a job that changed: itself, and whoever
// waits for a job that may be ready when it is queued.
func (n *notes) job(j rk.Job) {
	n.add(signal.Job(j.ID))
	if j.State == rk.JobQueued {
		n.add(signal.Queued)
	}
}

func getJob(ctx context.Context, q querier, id [16]byte) (rk.Job, error) {
	j, err := scanJob(q.QueryRowContext(ctx, "SELECT "+jobCols+" FROM jobs WHERE id = ?", idArg(id)))
	if err != nil {
		return j, notFound(err, "job "+hexID(id))
	}
	if j.Steps, err = stepsOf(ctx, q, id); err != nil {
		return j, err
	}
	return j, nil
}

// stepsOf reads a job's steps, in the order they were first reported.
func stepsOf(ctx context.Context, q querier, id [16]byte) ([]rk.Step, error) {
	rows, err := q.QueryContext(ctx, `SELECT step_id, ordinal, name, state, summary, started_at, ended_at
		FROM job_steps WHERE job_id = ? ORDER BY ordinal`, idArg(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.Step
	for rows.Next() {
		var s rk.Step
		var ordinal int64
		var state string
		var started, ended sql.NullInt64
		if err := rows.Scan(&s.ID, &ordinal, &s.Name, &state, &s.Summary, &started, &ended); err != nil {
			return nil, err
		}
		s.Ordinal, s.State = uint64(ordinal), rk.StepState(state)
		s.StartedAt, s.EndedAt = timePtr(started), timePtr(ended)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (q queue) Insert(ctx context.Context, n rk.NewJob) (rk.Job, error) {
	params, err := dyn.MarshalValues(n.Params)
	if err != nil {
		return rk.Job{}, err
	}
	var out rk.Job
	err = q.s.write(ctx, func(tx *sql.Tx, ns *notes) error {
		if n.IdempotencyKey != "" {
			j, err := scanJob(tx.QueryRowContext(ctx, "SELECT "+jobCols+" FROM jobs WHERE kind = ? AND idempotency_key = ?", n.Kind, n.IdempotencyKey))
			if err == nil {
				out = j
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		at := now()
		runAt := at
		if !n.RunAt.IsZero() {
			runAt = n.RunAt
		}
		var subject, key any
		if n.Subject != "" {
			subject = n.Subject
		}
		if n.IdempotencyKey != "" {
			key = n.IdempotencyKey
		}
		id := newID()
		if _, err := tx.ExecContext(ctx, `INSERT INTO jobs (id, kind, subject, params, state, max_attempts, run_after, idempotency_key, created_by, parent, created_at)
			VALUES (?, ?, ?, ?, 'queued', ?, ?, ?, ?, ?, ?)`,
			idArg(id), n.Kind, subject, string(params), n.MaxAttempts, toDB(runAt), key, n.CreatedBy, idPtrArg(n.Parent), toDB(at)); err != nil {
			return err
		}
		j, err := getJob(ctx, tx, id)
		if err != nil {
			return err
		}
		out = j
		ns.job(j)
		return nil
	})
	if isCheck(err) {
		return out, fmt.Errorf("a job: %v: %w", err, rk.ErrInvalid)
	}
	return out, err
}

func (q queue) Get(ctx context.Context, id [16]byte) (rk.Job, error) {
	return getJob(ctx, q.s.r, id)
}

func (q queue) List(ctx context.Context, jq rk.JobQuery) (rk.JobPage, error) {
	var where []string
	var args []any
	if len(jq.Kinds) > 0 {
		where = append(where, "kind IN ("+placeholders(len(jq.Kinds))+")")
		for _, k := range jq.Kinds {
			args = append(args, k)
		}
	}
	if jq.Subject != "" {
		where = append(where, "subject = ?")
		args = append(args, jq.Subject)
	}
	if len(jq.States) > 0 {
		where = append(where, "state IN ("+placeholders(len(jq.States))+")")
		for _, s := range jq.States {
			args = append(args, string(s))
		}
	}
	if jq.CreatedBy != "" {
		where = append(where, "created_by = ?")
		args = append(args, jq.CreatedBy)
	}
	if jq.Parent != nil {
		where = append(where, "parent = ?")
		args = append(args, idArg(*jq.Parent))
	}
	if jq.After != "" {
		a, ok := parseID(jq.After)
		if !ok {
			return rk.JobPage{}, fmt.Errorf("a bad cursor: %w", rk.ErrInvalid)
		}
		where = append(where, "id < ?")
		args = append(args, idArg(a))
	}
	query := "SELECT " + jobCols + " FROM jobs"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, jq.Limit+1)
	js, err := collectJobs(q.s.r.QueryContext(ctx, query, args...))
	if err != nil {
		return rk.JobPage{}, err
	}
	var p rk.JobPage
	if len(js) > jq.Limit {
		js = js[:jq.Limit]
		p.Next = hexID(js[jq.Limit-1].ID)
	}
	p.Jobs = js
	return p, nil
}

func (q queue) Cancel(ctx context.Context, id [16]byte) (rk.Job, error) {
	var out rk.Job
	err := q.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		j, err := scanJob(tx.QueryRowContext(ctx, `UPDATE jobs SET
				cancel_requested = cancel_requested OR state IN ('queued', 'running'),
				state = CASE WHEN state = 'queued' THEN 'cancelled' ELSE state END,
				finished_at = CASE WHEN state = 'queued' THEN ? ELSE finished_at END
			WHERE id = ? RETURNING `+jobCols, toDB(now()), idArg(id)))
		if err != nil {
			return err
		}
		out = j
		n.job(j)
		return nil
	})
	return out, notFound(err, "job "+hexID(id))
}

func (q queue) Log(ctx context.Context, id [16]byte, after uint64, limit int) ([]rk.LogItem, error) {
	if _, err := q.Get(ctx, id); err != nil {
		return nil, err
	}
	rows, err := q.s.r.QueryContext(ctx, `SELECT seq, at, attempt, level, text, fields, step FROM job_log
		WHERE job_id = ? AND seq > ? ORDER BY seq LIMIT ?`, idArg(id), int64(after), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rk.LogItem
	for rows.Next() {
		var it rk.LogItem
		var seq, at, attempt int64
		var fields []byte
		var step sql.NullString
		if err := rows.Scan(&seq, &at, &attempt, &it.Level, &it.Text, &fields, &step); err != nil {
			return nil, err
		}
		it.Seq, it.At, it.Attempt, it.Step = uint64(seq), fromDB(at), int(attempt), step.String
		if it.Fields, err = dyn.UnmarshalValues(fields); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (q queue) Claim(ctx context.Context, kinds []string, worker string, lease time.Duration) (*rk.Claimed, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	var out *rk.Claimed
	err := q.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		out = nil
		at := now()
		args := []any{toDB(at)}
		for _, k := range kinds {
			args = append(args, k)
		}
		var id []byte
		err := tx.QueryRowContext(ctx, `SELECT id FROM jobs WHERE state = 'queued' AND run_after <= ? AND kind IN (`+placeholders(len(kinds))+`)
			ORDER BY run_after, id LIMIT 1`, args...).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		until := at.Add(lease)
		var fence int64
		if err := tx.QueryRowContext(ctx, `UPDATE jobs SET state = 'running', attempt = attempt + 1, fence = fence + 1,
				claimed_by = ?, claimed_until = ?, started_at = coalesce(started_at, ?)
			WHERE id = ? RETURNING fence`, worker, toDB(until), toDB(at), id).Scan(&fence); err != nil {
			return err
		}
		jid, err := readID(id)
		if err != nil {
			return err
		}
		// A new attempt starts with no steps: what the last one reported
		// is kept no longer.
		if _, err := tx.ExecContext(ctx, `DELETE FROM job_steps WHERE job_id = ?`, idArg(jid)); err != nil {
			return err
		}
		j, err := getJob(ctx, tx, jid)
		if err != nil {
			return err
		}
		out = &rk.Claimed{Job: j, Fence: uint64(fence), LeaseUntil: until}
		n.job(j)
		return nil
	})
	return out, err
}

func lostClaim(id [16]byte, fence uint64) error {
	return fmt.Errorf("the claim of job %s at fence %d is gone: %w", hexID(id), fence, rk.ErrConflict)
}

// Heartbeat renews a claim. It tells no one: nothing a waiter reads changed.
func (q queue) Heartbeat(ctx context.Context, id [16]byte, fence uint64, lease time.Duration) (rk.Reported, error) {
	var r rk.Reported
	err := q.s.write(ctx, func(tx *sql.Tx, _ *notes) error {
		var until int64
		err := tx.QueryRowContext(ctx, `UPDATE jobs SET claimed_until = ? WHERE id = ? AND fence = ? AND state = 'running'
			RETURNING claimed_until, cancel_requested`, toDB(now().Add(lease)), idArg(id), int64(fence)).Scan(&until, &r.CancelRequested)
		if errors.Is(err, sql.ErrNoRows) {
			return lostClaim(id, fence)
		}
		r.LeaseUntil = fromDB(until)
		return err
	})
	return r, err
}

func (q queue) Append(ctx context.Context, id [16]byte, fence uint64, lines []rk.LogLine) error {
	return q.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		// The UPDATE takes the next seqs of the job's log and holds its row
		// until the lines are in.
		var attempt, size int64
		err := tx.QueryRowContext(ctx, `UPDATE jobs SET log_size = log_size + ? WHERE id = ? AND fence = ? AND state = 'running'
			RETURNING attempt, log_size`, len(lines), idArg(id), int64(fence)).Scan(&attempt, &size)
		if errors.Is(err, sql.ErrNoRows) {
			return lostClaim(id, fence)
		}
		if err != nil {
			return err
		}
		at := toDB(now())
		base := size - int64(len(lines))
		for i, l := range lines {
			var fields any
			if l.Fields != nil {
				b, err := dyn.Marshal(l.Fields)
				if err != nil {
					return err
				}
				fields = string(b)
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO job_log (job_id, seq, at, attempt, level, text, fields, step) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
				idArg(id), base+int64(i)+1, at, attempt, l.Level, l.Text, fields, nullIfEmpty(l.Step)); err != nil {
				if isCheck(err) {
					return fmt.Errorf("a log line: %v: %w", err, rk.ErrInvalid)
				}
				return err
			}
		}
		n.add(signal.Job(id))
		return nil
	})
}

func (q queue) SetProgress(ctx context.Context, id [16]byte, fence uint64, p rk.Progress) error {
	b, _ := json.Marshal(progressJSON{p.Done, p.Total, p.Note})
	return q.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		res, err := tx.ExecContext(ctx, `UPDATE jobs SET progress = ? WHERE id = ? AND fence = ? AND state = 'running'`, string(b), idArg(id), int64(fence))
		if err != nil {
			return err
		}
		if c, _ := res.RowsAffected(); c == 0 {
			return lostClaim(id, fence)
		}
		n.add(signal.Job(id))
		return nil
	})
}

func (q queue) SetStep(ctx context.Context, id [16]byte, fence uint64, s rk.Step) error {
	if err := checkStep(s); err != nil {
		return err
	}
	return q.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		var held int64
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM jobs WHERE id = ? AND fence = ? AND state = 'running'`,
			idArg(id), int64(fence)).Scan(&held)
		if errors.Is(err, sql.ErrNoRows) {
			return lostClaim(id, fence)
		}
		if err != nil {
			return err
		}
		var ord int64
		err = tx.QueryRowContext(ctx, `SELECT ordinal FROM job_steps WHERE job_id = ? AND step_id = ?`, idArg(id), s.ID).Scan(&ord)
		switch {
		case err == nil:
			_, err = tx.ExecContext(ctx, `UPDATE job_steps SET name = ?, state = ?, summary = ?, started_at = ?, ended_at = ?
				WHERE job_id = ? AND step_id = ?`,
				s.Name, string(s.State), s.Summary, timeArg(s.StartedAt), timeArg(s.EndedAt), idArg(id), s.ID)
			if err != nil {
				return err
			}
		case errors.Is(err, sql.ErrNoRows):
			// The step is new: it goes after the ones the attempt reported
			// before it.
			if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(ordinal), 0) + 1 FROM job_steps WHERE job_id = ?`,
				idArg(id)).Scan(&ord); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO job_steps (job_id, step_id, ordinal, name, state, summary, started_at, ended_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				idArg(id), s.ID, ord, s.Name, string(s.State), s.Summary, timeArg(s.StartedAt), timeArg(s.EndedAt)); err != nil {
				return err
			}
		default:
			return err
		}
		n.add(signal.Job(id))
		return nil
	})
}

// checkStep refuses a step the store cannot keep, with the invalid code
// callers of progress get for bad input.
func checkStep(s rk.Step) error {
	invalid := func(what string) error {
		return rk.Fail(3, "jobs.step_invalid", "a step's "+what)
	}
	if s.ID == "" || len(s.ID) > 100 {
		return invalid("id is 1 to 100 bytes")
	}
	if s.Name == "" || len(s.Name) > 200 {
		return invalid("name is 1 to 200 bytes")
	}
	switch s.State {
	case rk.StepPending, rk.StepRunning, rk.StepSucceeded, rk.StepFailed, rk.StepSkipped:
	default:
		return invalid("state is pending, running, succeeded, failed or skipped")
	}
	if len(s.Summary) > 500 {
		return invalid("summary is at most 500 bytes")
	}
	return nil
}

func (q queue) Finish(ctx context.Context, id [16]byte, fence uint64, result rk.Value, failure *rk.Failure, retryIn time.Duration) (rk.Job, error) {
	var res any
	if failure == nil {
		b, err := dyn.Marshal(result)
		if err != nil {
			return rk.Job{}, err
		}
		res = string(b)
	}
	var out rk.Job
	err := q.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		var attempt, maxAttempts int64
		var cancel bool
		err := tx.QueryRowContext(ctx, "SELECT attempt, max_attempts, cancel_requested FROM jobs WHERE id = ? AND fence = ? AND state = 'running'",
			idArg(id), int64(fence)).Scan(&attempt, &maxAttempts, &cancel)
		if errors.Is(err, sql.ErrNoRows) {
			return lostClaim(id, fence)
		}
		if err != nil {
			return err
		}
		at := now()
		retry := failure != nil && retryIn >= 0 && attempt < maxAttempts
		switch {
		case cancel:
			_, err = tx.ExecContext(ctx, `UPDATE jobs SET state = 'cancelled', result = NULL, failure = NULL, finished_at = ?,
				claimed_by = NULL, claimed_until = NULL WHERE id = ?`, toDB(at), idArg(id))
		case failure == nil:
			_, err = tx.ExecContext(ctx, `UPDATE jobs SET state = 'succeeded', result = ?, failure = NULL, finished_at = ?,
				claimed_by = NULL, claimed_until = NULL WHERE id = ?`, res, toDB(at), idArg(id))
		case retry:
			_, err = tx.ExecContext(ctx, `UPDATE jobs SET state = 'queued', result = NULL, failure = ?, run_after = ?, finished_at = NULL,
				claimed_by = NULL, claimed_until = NULL WHERE id = ?`, failureArg(failure), toDB(at.Add(retryIn)), idArg(id))
		default:
			_, err = tx.ExecContext(ctx, `UPDATE jobs SET state = 'failed', result = NULL, failure = ?, finished_at = ?,
				claimed_by = NULL, claimed_until = NULL WHERE id = ?`, failureArg(failure), toDB(at), idArg(id))
		}
		if err != nil {
			return err
		}
		if out, err = getJob(ctx, tx, id); err != nil {
			return err
		}
		n.job(out)
		return nil
	})
	return out, err
}

// endClaims is Recover and Reclaim: it ends the running attempts that match
// cond (a SQL condition over args), and answers them.
func (q queue) endClaims(ctx context.Context, once []string, why rk.Failure, cond string, args ...any) ([]rk.Job, error) {
	var out []rk.Job
	err := q.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		out = nil
		rows, err := tx.QueryContext(ctx, "SELECT id, kind, attempt, max_attempts, cancel_requested FROM jobs WHERE state = 'running' AND "+cond, args...)
		if err != nil {
			return err
		}
		type held struct {
			id          []byte
			kind        string
			attempt     int64
			maxAttempts int64
			cancel      bool
		}
		var hs []held
		for rows.Next() {
			var h held
			if err := rows.Scan(&h.id, &h.kind, &h.attempt, &h.maxAttempts, &h.cancel); err != nil {
				_ = rows.Close()
				return err
			}
			hs = append(hs, h)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		at := now()
		for _, h := range hs {
			ends := h.cancel || h.attempt >= h.maxAttempts
			for _, o := range once {
				ends = ends || o == h.kind
			}
			state := "queued"
			switch {
			case h.cancel:
				state = "cancelled"
			case ends:
				state = "failed"
			}
			var finished any
			if ends {
				finished = toDB(at)
			}
			// A cancelled job keeps the failure it has.
			if _, err := tx.ExecContext(ctx, `UPDATE jobs SET state = ?, failure = CASE WHEN cancel_requested THEN failure ELSE ? END,
					finished_at = ?, run_after = min(run_after, ?), claimed_by = NULL, claimed_until = NULL WHERE id = ?`,
				state, failureArg(&why), finished, toDB(at), h.id); err != nil {
				return err
			}
			id, err := readID(h.id)
			if err != nil {
				return err
			}
			j, err := getJob(ctx, tx, id)
			if err != nil {
				return err
			}
			out = append(out, j)
			n.job(j)
		}
		return nil
	})
	return out, err
}

func (q queue) Recover(ctx context.Context, kinds, once []string, keep string, why rk.Failure) ([]rk.Job, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(kinds)+2)
	for _, k := range kinds {
		args = append(args, k)
	}
	args = append(args, keep, keep)
	return q.endClaims(ctx, once, why,
		"kind IN ("+placeholders(len(kinds))+") AND substr(coalesce(claimed_by, ''), 1, length(?)) <> ?", args...)
}

func (q queue) Reclaim(ctx context.Context, once []string, except [][16]byte, why rk.Failure) ([]rk.Job, error) {
	args := []any{toDB(now())}
	cond := "claimed_until < ?"
	if len(except) > 0 {
		cond += " AND id NOT IN (" + placeholders(len(except)) + ")"
		for _, id := range except {
			args = append(args, idArg(id))
		}
	}
	return q.endClaims(ctx, once, why, cond, args...)
}

func (q queue) FailQueued(ctx context.Context, prefix string, why rk.Failure) ([]rk.Job, error) {
	var out []rk.Job
	err := q.s.write(ctx, func(tx *sql.Tx, n *notes) error {
		var err error
		out, err = collectJobs(tx.QueryContext(ctx, `UPDATE jobs SET state = 'failed', failure = ?, finished_at = ?
			WHERE state = 'queued' AND substr(kind, 1, length(?)) = ? RETURNING `+jobCols, failureArg(&why), toDB(now()), prefix, prefix))
		for _, j := range out {
			n.job(j)
		}
		return err
	})
	return out, err
}

func (q queue) NextReady(ctx context.Context, kinds []string) (time.Time, bool, error) {
	if len(kinds) == 0 {
		return time.Time{}, false, nil
	}
	args := make([]any, len(kinds))
	for i, k := range kinds {
		args[i] = k
	}
	var at sql.NullInt64
	err := q.s.r.QueryRowContext(ctx, "SELECT min(run_after) FROM jobs WHERE state = 'queued' AND kind IN ("+placeholders(len(kinds))+")", args...).Scan(&at)
	if err != nil || !at.Valid {
		return time.Time{}, false, err
	}
	return fromDB(at.Int64), true, nil
}

func (q queue) Changed(ctx context.Context, id [16]byte) <-chan struct{} {
	return q.s.sig.Subscribe(ctx, signal.Job(id))
}

func (q queue) Queued(ctx context.Context) <-chan struct{} {
	return q.s.sig.Subscribe(ctx, signal.Queued)
}
