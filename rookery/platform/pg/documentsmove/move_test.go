package documentsmove_test

import (
	"context"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	pgdata "github.com/aiviarium/rookery/rookery/platform/pg/data"
	"github.com/aiviarium/rookery/rookery/platform/pg/documentsmove"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
)

func TestMove(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	st := pgtest.Store(t, pgtest.URL(t))
	d, err := pgdata.New(pgdata.Options{Pool: st.Pool(), Platform: st})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Install(ctx, "documents", documents.Declarations); err != nil {
		t.Fatal(err)
	}
	a, b, c := ids.New(), ids.New(), ids.New()
	parent := "space://0123456789abcdef0123456789abcdef"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO rookery.documents (id, parent, title, rank, created_by, updated_by, snapshot, snapshot_seq)
		  VALUES ($1, $3, 'A', 'B', 'user:ann', 'user:ann', 'sA', 1),
		         ($2, $3, 'B', 'C', 'user:ann', 'user:ann', 'sB', 3)`, []any{a, b, parent}},
		{`INSERT INTO rookery.documents (id, parent, title, rank, created_by, updated_by, snapshot, snapshot_seq)
		  VALUES ($1, 'space://ffffffffffffffffffffffffffffffff', 'C', 'B', 'user:kit', 'user:kit', NULL, 0)`, []any{c}},
		{`INSERT INTO rookery.document_updates (document_id, seq, data, actor)
		  VALUES ($1, 1, 'u1', 'user:ann'), ($1, 2, 'u2', 'user:ann'), ($2, 3, 'u3', 'user:ann')`, []any{a, b}},
		{`INSERT INTO rookery.document_versions (id, document_id, kind, name, data, created_by)
		  VALUES ($1, $2, 'named', 'v1', 'vs', 'user:ann')`, []any{ids.New(), a}},
	} {
		if _, err := st.Pool().Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	if err := documentsmove.Move(ctx, st.Pool(), d); err != nil {
		t.Fatal(err)
	}
	if err := documentsmove.Move(ctx, st.Pool(), d); err != nil {
		t.Fatalf("a second start: %v", err)
	}

	var n int
	if err := st.Pool().QueryRow(ctx, "SELECT count(*) FROM p_documents.documents").Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d documents, %v", n, err)
	}
	// The ids are kept and each parent's ranks are in the old order.
	rows, err := st.Pool().Query(ctx, `SELECT id, title, "rank", "state" FROM p_documents.documents ORDER BY "parent", "rank"`)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	var ranks []string
	for rows.Next() {
		var id [16]byte
		var title, rank string
		var state []byte
		if err := rows.Scan(&id, &title, &rank, &state); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, title)
		ranks = append(ranks, rank)
	}
	rows.Close()
	if len(titles) != 3 || titles[0] != "A" || titles[1] != "B" || titles[2] != "C" || ranks[0] >= ranks[1] {
		t.Fatalf("documents: %v %v", titles, ranks)
	}
	var state []byte
	if err := st.Pool().QueryRow(ctx, `SELECT "state" FROM p_documents.documents WHERE id = $1`, b).Scan(&state); err != nil || string(state) != "sB" {
		t.Fatalf("state: %q %v", state, err)
	}
	// Only the updates after the snapshot move.
	var seqs []int64
	rows, err = st.Pool().Query(ctx, `SELECT "position" FROM p_documents.updates ORDER BY "position"`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var seq int64
		if err := rows.Scan(&seq); err != nil {
			t.Fatal(err)
		}
		seqs = append(seqs, seq)
	}
	rows.Close()
	if len(seqs) != 1 || seqs[0] != 2 {
		t.Fatalf("updates: %v", seqs)
	}
	var versions int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM p_documents.versions`).Scan(&versions); err != nil || versions != 1 {
		t.Fatalf("%d versions, %v", versions, err)
	}
	var gone bool
	if err := st.Pool().QueryRow(ctx, `SELECT to_regclass('rookery.documents') IS NULL`).Scan(&gone); err != nil || !gone {
		t.Fatalf("old tables: %v %v", gone, err)
	}
}
