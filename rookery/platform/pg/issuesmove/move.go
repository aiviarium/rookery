// Package issuesmove moves the issues app's rows from the tables it had
// into its collections, once, and drops the tables. It is Postgres
// backend code: no app sees the database.
package issuesmove

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/rank"
	"github.com/aiviarium/rookery/rookery/platform/pg/dbtx"
)

// Move moves rookery's issue tables into the issues collections and drops
// them, in one transaction. It does nothing once they are gone, so every
// start may call it.
//
// The rows keep their ids, their created times and their numbers; the
// issues take fresh ranks in their old order, and their activity is
// renumbered within each issue. data.Import keeps none of those, which is
// why this writes the collection tables directly, as backend code may.
func Move(ctx context.Context, pool *pgxpool.Pool, _ data.Storage) error {
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('rookery.issues') IS NOT NULL").Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	return dbtx.Begin(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT to_regclass('rookery.issues') IS NOT NULL").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return nil
		}
		if err := tx.QueryRow(ctx, "SELECT to_regclass('p_issues.issues') IS NOT NULL").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("issuesmove: the issues collections are not installed")
		}
		for i, q := range statements {
			if _, err := tx.Exec(ctx, q); err != nil {
				return fmt.Errorf("issuesmove: statement %d: %w", i, err)
			}
		}
		if err := spreadRanks(ctx, tx); err != nil {
			return err
		}
		for i, q := range drops {
			if _, err := tx.Exec(ctx, q); err != nil {
				return fmt.Errorf("issuesmove: drop %d: %w", i, err)
			}
		}
		return nil
	})
}

// spreadRanks gives each space's issues fresh, evenly spaced ranks in the
// order their old ranks held.
func spreadRanks(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, "SELECT id, space_id FROM rookery.issues ORDER BY space_id, rank, id")
	if err != nil {
		return err
	}
	type issue struct {
		id    [16]byte
		space [16]byte
	}
	var all []issue
	for rows.Next() {
		var x issue
		if err := rows.Scan(&x.id, &x.space); err != nil {
			rows.Close()
			return err
		}
		all = append(all, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for start := 0; start < len(all); {
		end := start
		for end < len(all) && all[end].space == all[start].space {
			end++
		}
		ranks := rank.Spread(end - start)
		for i, x := range all[start:end] {
			if _, err := tx.Exec(ctx, "UPDATE p_issues.issues SET rank = $2 WHERE id = $1", x.id, ranks[i]); err != nil {
				return err
			}
		}
		start = end
	}
	return nil
}

var statements = []string{
	// Labels.
	`INSERT INTO p_issues.labels
  (id, space_id, created_at, updated_at, created_by, updated_by, rev, "name", "color", "description")
SELECT id, space_id, created_at, created_at, '', '', 1, "name", "color", "description"
FROM rookery.issue_labels`,

	// Cycles: they had no created time, so the first issue in one dates it.
	`INSERT INTO p_issues.cycles
  (id, space_id, created_at, updated_at, created_by, updated_by, rev, "number", "name", "starts", "ends")
SELECT c.id, c.space_id,
  coalesce((SELECT min(i.created_at) FROM rookery.issues i WHERE i.cycle = c.id), now()),
  coalesce((SELECT min(i.created_at) FROM rookery.issues i WHERE i.cycle = c.id), now()),
  '', '', 1, c.number, c.name, c.starts, c.ends
FROM rookery.issue_cycles c`,

	// Issues: refs as URIs, people and labels folded into the refs fields,
	// a placeholder rank in the old order that spreadRanks replaces, and
	// the key kept in the search text.
	`INSERT INTO p_issues.issues
  (id, space_id, created_at, updated_at, created_by, updated_by, rev,
   "number", "title", "state", "category", "priority", "prioritySort", "estimate", "due", "dueSort",
   "cycle", "parent", "rank", "description", "assignees", "hasAssignee", "labels", "subscribers", "key",
   "startedAt", "completedAt", "canceledAt", _search)
SELECT i.id, i.space_id, i.created_at, i.updated_at, i.created_by, i.created_by, 1,
  i.number, i.title, i.state, i.category, i.priority,
  CASE WHEN i.priority = 0 THEN 5 ELSE i.priority END,
  i.estimate, i.due, coalesce(i.due, '9999-12-31'),
  CASE WHEN i.cycle IS NULL THEN NULL ELSE 'cycle://' || replace(i.cycle::text, '-', '') END,
  CASE WHEN i.parent IS NULL THEN NULL ELSE 'issue://' || replace(i.parent::text, '-', '') END,
  lpad((row_number() OVER (PARTITION BY i.space_id ORDER BY i.rank, i.id))::text, 12, '0'),
  CASE WHEN i.description IS NULL THEN NULL ELSE replace(i.description::text, '-', '') END,
  (SELECT coalesce(array_agg('user://' || substr(a.principal, 6) ORDER BY a.principal), '{}')
     FROM rookery.issue_assignees a WHERE a.issue = i.id),
  EXISTS (SELECT 1 FROM rookery.issue_assignees a WHERE a.issue = i.id),
  (SELECT coalesce(array_agg('label://' || replace(k.label::text, '-', '') ORDER BY k.label), '{}')
     FROM rookery.issue_label_links k WHERE k.issue = i.id),
  (SELECT coalesce(array_agg('user://' || substr(s.principal, 6) ORDER BY s.principal), '{}')
     FROM rookery.issue_subscribers s WHERE s.issue = i.id),
  sp.key || '-' || i.number,
  i.started_at, i.completed_at, i.canceled_at,
  to_tsvector('simple', i.title || ' ' || sp.key || '-' || i.number)
FROM rookery.issues i JOIN rookery.spaces sp ON sp.id = i.space_id`,

	// Comments.
	`INSERT INTO p_issues.comments
  (id, space_id, created_at, updated_at, created_by, updated_by, rev, "issue", "parent", "body", "editedAt")
SELECT c.id, i.space_id, c.created_at, coalesce(c.edited_at, c.created_at), c.created_by, c.created_by, 1,
  'issue://' || replace(c.issue::text, '-', ''),
  CASE WHEN c.parent IS NULL THEN NULL ELSE 'comment://' || replace(c.parent::text, '-', '') END,
  c.body, c.edited_at
FROM rookery.issue_comments c JOIN rookery.issues i ON i.id = c.issue`,

	// Relations.
	`INSERT INTO p_issues.relations
  (id, space_id, created_at, updated_at, created_by, updated_by, rev, "issue", "other", "kind")
SELECT gen_random_uuid(), i.space_id, r.created_at, r.created_at, r.created_by, r.created_by, 1,
  'issue://' || replace(r.issue::text, '-', ''),
  'issue://' || replace(r.other::text, '-', ''),
  r.kind
FROM rookery.issue_relations r JOIN rookery.issues i ON i.id = r.issue`,

	// Views.
	`INSERT INTO p_issues.views
  (id, space_id, created_at, updated_at, created_by, updated_by, rev, "owner", "shared", "name", "filter", "sort", "display")
SELECT id, space_id, updated_at, updated_at, owner, owner, 1, owner, shared, name, filter, sort, display
FROM rookery.issue_views`,

	// Activity: renumbered within each issue in its old order.
	`INSERT INTO p_issues.activity
  (id, space_id, created_at, updated_at, created_by, updated_by, rev, "issue", "n", "by", "kind", "old", "new")
SELECT gen_random_uuid(), a.space_id, a.at, a.at, a.by, a.by, 1,
  'issue://' || replace(a.issue::text, '-', ''),
  row_number() OVER (PARTITION BY a.issue ORDER BY a.seq),
  a.by, a.kind, a.old, a.new
FROM rookery.issue_activity a`,

	// Each space's issue and cycle counters.
	`INSERT INTO rookery.sequences (app, collection, field, scope_key, value)
SELECT 'issues', 'issues', 'number', replace(space_id::text, '-', ''), max(number)
FROM rookery.issues GROUP BY space_id
ON CONFLICT (app, collection, field, scope_key)
DO UPDATE SET value = greatest(rookery.sequences.value, EXCLUDED.value)`,
	`INSERT INTO rookery.sequences (app, collection, field, scope_key, value)
SELECT 'issues', 'cycles', 'number', replace(space_id::text, '-', ''), max(number)
FROM rookery.issue_cycles GROUP BY space_id
ON CONFLICT (app, collection, field, scope_key)
DO UPDATE SET value = greatest(rookery.sequences.value, EXCLUDED.value)`,
	`INSERT INTO rookery.sequences (app, collection, field, scope_key, value)
SELECT 'issues', 'activity', 'n', 'g:issue://' || replace(issue::text, '-', ''), max(n)
FROM (SELECT issue, row_number() OVER (PARTITION BY issue ORDER BY seq) AS n FROM rookery.issue_activity) x
GROUP BY issue
ON CONFLICT (app, collection, field, scope_key)
DO UPDATE SET value = greatest(rookery.sequences.value, EXCLUDED.value)`,
}

var drops = []string{
	// The eleven tables, and the sequence activity took its positions from.
	`DROP TABLE rookery.issue_activity, rookery.issue_assignees, rookery.issue_comments,
  rookery.issue_counters, rookery.issue_cycles, rookery.issue_label_links, rookery.issue_labels,
  rookery.issue_relations, rookery.issue_subscribers, rookery.issue_views, rookery.issues`,
	`DROP SEQUENCE IF EXISTS rookery.issue_activity_seq_seq`,
}
