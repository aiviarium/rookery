// Package documentsmove moves the documents app's rows from the tables it
// had into its collections, once, and drops the tables. It is Postgres
// backend code: no app sees the database.
package documentsmove

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/internal/rank"
	"github.com/aiviarium/rookery/rookery/platform/pg/dbtx"
)

// Move moves rookery's document tables into the documents collections and
// drops them, in one transaction. It does nothing once they are gone, so
// every start may call it.
//
// The rows keep their ids and their created and updated times. Each
// parent's documents get fresh ranks in their old order, and their state
// is the old snapshot with the updates after it kept until the first
// store.
func Move(ctx context.Context, pool *pgxpool.Pool, _ data.Storage) error {
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('rookery.documents') IS NOT NULL").Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	return dbtx.Begin(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT to_regclass('rookery.documents') IS NOT NULL").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return nil
		}
		if err := tx.QueryRow(ctx, "SELECT to_regclass('p_documents.documents') IS NOT NULL").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("documentsmove: the documents collections are not installed")
		}
		if err := copyDocuments(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO p_documents.updates (id, created_at, created_by, rev, "document", "position", "data")
SELECT gen_random_uuid(), u.created_at, coalesce(u.actor, ''), 1,
  'document://' || replace(u.document_id::text, '-', ''), u.seq, u.data
FROM rookery.document_updates u JOIN rookery.documents d ON d.id = u.document_id
WHERE u.seq > d.snapshot_seq`); err != nil {
			return fmt.Errorf("documentsmove: updates: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO p_documents.versions (id, created_at, created_by, rev, "document", "kind", "name", "state", "madeBy")
SELECT id, created_at, coalesce(created_by, ''), 1,
  'document://' || replace(document_id::text, '-', ''), kind, name, data, coalesce(created_by, '')
FROM rookery.document_versions`); err != nil {
			return fmt.Errorf("documentsmove: versions: %w", err)
		}
		if _, err := tx.Exec(ctx, `DROP TABLE rookery.document_versions, rookery.document_updates, rookery.documents`); err != nil {
			return fmt.Errorf("documentsmove: dropping the old tables: %w", err)
		}
		return nil
	})
}

type oldDocument struct {
	id           [16]byte
	parent       string
	space        *string
	title        string
	contentTitle string
	searchText   string
	mentions     []string
	createdAt    any
	createdBy    string
	updatedAt    any
	editedBy     *string
	snapshot     []byte
}

func copyDocuments(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `SELECT id, parent, replace(space_id::text, '-', ''), title, content_title, search_text,
  mentions, created_at, created_by, updated_at, updated_by, snapshot
FROM rookery.documents ORDER BY parent, rank, id`)
	if err != nil {
		return fmt.Errorf("documentsmove: documents: %w", err)
	}
	docs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (oldDocument, error) {
		var d oldDocument
		return d, r.Scan(&d.id, &d.parent, &d.space, &d.title, &d.contentTitle, &d.searchText, &d.mentions,
			&d.createdAt, &d.createdBy, &d.updatedAt, &d.editedBy, &d.snapshot)
	})
	if err != nil {
		return fmt.Errorf("documentsmove: documents: %w", err)
	}
	// A fresh rank per parent, in the order the documents had.
	ranks := map[string][]string{}
	for _, d := range docs {
		ranks[d.parent] = append(ranks[d.parent], "")
	}
	at := map[string]int{}
	for parent, list := range ranks {
		spread := rank.Spread(len(list))
		for i := range list {
			list[i] = spread[i]
		}
		ranks[parent] = list
		at[parent] = 0
	}
	for _, d := range docs {
		mentions := d.mentions
		if mentions == nil {
			mentions = []string{}
		}
		mb, err := json.Marshal(mentions)
		if err != nil {
			return err
		}
		var editedBy any
		if d.editedBy != nil {
			editedBy = *d.editedBy
		}
		r := ranks[d.parent][at[d.parent]]
		at[d.parent]++
		if _, err := tx.Exec(ctx, `INSERT INTO p_documents.documents
  (id, created_at, updated_at, created_by, updated_by, rev,
   "space", "parent", "title", "contentTitle", "searchText", "mentions", "rank", "state", "indexedAt", "madeBy", "editedBy")
VALUES ($1, $2, $3, $4, $5, 1, $6, $7, $8, $9, $10, $11::jsonb, $12, $13, NULL, $4, $14)`,
			d.id, d.createdAt, d.updatedAt, d.createdBy, editedBy, d.space, d.parent, d.title, d.contentTitle,
			d.searchText, string(mb), r, d.snapshot, editedBy); err != nil {
			return fmt.Errorf("documentsmove: document %s: %w", ids.Hex(d.id), err)
		}
	}
	return nil
}
