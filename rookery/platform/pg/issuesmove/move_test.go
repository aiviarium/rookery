package issuesmove_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/issues"
	pgdata "github.com/aiviarium/rookery/rookery/platform/pg/data"
	"github.com/aiviarium/rookery/rookery/platform/pg/issuesmove"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
)

// oldTables is the issues tables as migration 0001 made them (its lines
// 312-444), which the move reads.
var dropOld = `DROP TABLE IF EXISTS rookery.issue_activity, rookery.issue_assignees, rookery.issue_comments,
  rookery.issue_counters, rookery.issue_cycles, rookery.issue_label_links, rookery.issue_labels,
  rookery.issue_relations, rookery.issue_subscribers, rookery.issue_views, rookery.issues CASCADE`

var oldTables = []string{
	`CREATE TABLE rookery.issue_activity (
    seq bigint NOT NULL PRIMARY KEY,
    issue uuid NOT NULL,
    space_id uuid NOT NULL,
    at timestamp with time zone DEFAULT now() NOT NULL,
    by text NOT NULL,
    kind text NOT NULL,
    old jsonb,
    new jsonb)`,
	`CREATE TABLE rookery.issue_assignees (issue uuid NOT NULL, principal text NOT NULL)`,
	`CREATE TABLE rookery.issue_comments (
    id uuid NOT NULL PRIMARY KEY,
    issue uuid NOT NULL,
    parent uuid,
    body text NOT NULL,
    created_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    edited_at timestamp with time zone)`,
	`CREATE TABLE rookery.issue_counters (space_id uuid NOT NULL PRIMARY KEY, last bigint DEFAULT 0 NOT NULL)`,
	`CREATE TABLE rookery.issue_cycles (
    id uuid NOT NULL PRIMARY KEY,
    space_id uuid NOT NULL,
    number integer NOT NULL,
    name text DEFAULT ''::text NOT NULL,
    starts date NOT NULL,
    ends date NOT NULL)`,
	`CREATE TABLE rookery.issue_label_links (issue uuid NOT NULL, label uuid NOT NULL)`,
	`CREATE TABLE rookery.issue_labels (
    id uuid NOT NULL PRIMARY KEY,
    space_id uuid NOT NULL,
    name text NOT NULL,
    color text DEFAULT ''::text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL)`,
	`CREATE TABLE rookery.issue_relations (
    issue uuid NOT NULL,
    other uuid NOT NULL,
    kind text NOT NULL,
    created_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    PRIMARY KEY (issue, other, kind))`,
	`CREATE TABLE rookery.issue_subscribers (issue uuid NOT NULL, principal text NOT NULL)`,
	`CREATE TABLE rookery.issue_views (
    id uuid NOT NULL PRIMARY KEY,
    space_id uuid NOT NULL,
    owner text NOT NULL,
    shared boolean DEFAULT false NOT NULL,
    name text NOT NULL,
    filter jsonb DEFAULT '{}'::jsonb NOT NULL,
    sort text DEFAULT ''::text NOT NULL,
    display jsonb DEFAULT '{}'::jsonb NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL)`,
	`CREATE TABLE rookery.issues (
    id uuid NOT NULL PRIMARY KEY,
    space_id uuid NOT NULL,
    number bigint NOT NULL,
    title text NOT NULL,
    state text NOT NULL,
    category text NOT NULL,
    priority smallint DEFAULT 0 NOT NULL,
    estimate double precision,
    due date,
    cycle uuid,
    parent uuid,
    rank text NOT NULL COLLATE "C",
    description uuid,
    created_by text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    completed_at timestamp with time zone,
    canceled_at timestamp with time zone)`,
}

func TestMove(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	url, key := pgtest.URL(t), pgtest.Key(t)
	st := pgtest.StoreKey(t, url, key)
	d, err := pgdata.New(pgdata.Options{Pool: st.Pool(), Platform: st})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Install(ctx, issues.App, issues.Declarations); err != nil {
		t.Fatal(err)
	}
	space, err := d.CreateSpace(ctx, api.System, data.NewSpace{Name: "Rook", Kind: "project", Key: "ROOK"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, dropOld); err != nil {
		t.Fatal(err)
	}
	for _, q := range oldTables {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	one, two, comment := ids.New(), ids.New(), ids.New()
	cycle, label := ids.New(), ids.New()
	view := ids.New()
	doc := ids.New()
	created := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO rookery.issue_cycles (id, space_id, number, name, starts, ends)
		  VALUES ($1, $2, 1, 'Launch', '2026-12-01', '2026-12-15')`, []any{cycle, space.ID}},
		{`INSERT INTO rookery.issue_labels (id, space_id, name, color) VALUES ($1, $2, 'Bug', '#e5484d')`, []any{label, space.ID}},
		{`INSERT INTO rookery.issues (id, space_id, number, title, state, category, priority, due, cycle, rank, description, created_by, created_at, updated_at)
		  VALUES ($1, $3, 1, 'Fix the login', 'todo', 'unstarted', 2, '2026-12-24', $4, 'b', $5, 'user:ann', $6, $6),
		         ($2, $3, 2, 'Rate limit the API', 'done', 'completed', 1, NULL, NULL, 'a', NULL, 'user:kit', $6, $6)`,
			[]any{one, two, space.ID, cycle, doc, created}},
		{`INSERT INTO rookery.issue_assignees (issue, principal) VALUES ($1, 'user:ann')`, []any{one}},
		{`INSERT INTO rookery.issue_subscribers (issue, principal) VALUES ($1, 'user:ann'), ($1, 'user:kit')`, []any{one}},
		{`INSERT INTO rookery.issue_label_links (issue, label) VALUES ($1, $2)`, []any{one, label}},
		{`INSERT INTO rookery.issue_comments (id, issue, body, created_by, created_at) VALUES ($1, $2, 'On it', 'user:ann', $3)`,
			[]any{comment, one, created}},
		{`INSERT INTO rookery.issue_relations (issue, other, kind, created_by) VALUES ($1, $2, 'related', 'user:ann')`, []any{one, two}},
		{`INSERT INTO rookery.issue_views (id, space_id, owner, shared, name, filter, sort, display, updated_at)
		  VALUES ($1, $2, 'user:ann', true, 'Mine', '{"states":["todo"]}', 'created', '{}', $3)`, []any{view, space.ID, created}},
		{`INSERT INTO rookery.issue_activity (seq, issue, space_id, at, by, kind, old, new)
		  VALUES (2, $1, $3, $4, 'user:ann', 'state', '{"s":"todo"}', '{"s":"done"}'),
		         (1, $1, $3, $4, 'user:ann', 'created', NULL, '{"title":"Fix the login"}'),
		         (3, $2, $3, $4, 'user:kit', 'created', NULL, '{"title":"Rate limit the API"}')`,
			[]any{one, two, space.ID, created}},
	} {
		if _, err := st.Pool().Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	if err := issuesmove.Move(ctx, st.Pool(), d); err != nil {
		t.Fatal(err)
	}

	// The issues keep their ids, numbers, people, labels and cycle.
	rows, err := d.Find(ctx, api.System, data.Query{Collection: issues.Ref("issues"), OrderBy: []data.Order{{Field: "number"}}})
	if err != nil || len(rows.Rows) != 2 {
		t.Fatalf("the issues: %+v %v", rows.Rows, err)
	}
	fixed := rows.Rows[0]
	if fixed.ID != one || fixed.Values["number"] != int64(1) || fixed.Values["title"] != "Fix the login" ||
		fixed.Values["due"] != "2026-12-24" || fixed.Values["cycle"] != issues.CycleURI(cycle) ||
		fixed.Values["description"] != ids.Hex(doc) || fixed.Values["key"] != "ROOK-1" {
		t.Fatalf("the first issue: %+v", fixed)
	}
	if people := fixed.Values["assignees"].([]any); !slices.Equal(people, []any{"user://ann"}) {
		t.Fatalf("the assignees: %v", people)
	}
	if subs := fixed.Values["subscribers"].([]any); !slices.Contains(subs, any("user://kit")) {
		t.Fatalf("the subscribers: %v", subs)
	}
	if labels := fixed.Values["labels"].([]any); !slices.Equal(labels, []any{issues.LabelURI(label)}) {
		t.Fatalf("the labels: %v", labels)
	}
	if fixed.Values["hasAssignee"] != true || rows.Rows[1].Values["hasAssignee"] != false {
		t.Fatalf("the assignee flags: %v %v", fixed.Values["hasAssignee"], rows.Rows[1].Values["hasAssignee"])
	}
	byRank, err := d.Find(ctx, api.System, data.Query{Collection: issues.Ref("issues"), OrderBy: []data.Order{{Field: "rank"}}})
	if err != nil || len(byRank.Rows) != 2 {
		t.Fatalf("the issues by rank: %+v %v", byRank.Rows, err)
	}
	if byRank.Rows[0].ID != two || byRank.Rows[1].ID != one {
		t.Fatalf("the old order was not kept: %+v", byRank.Rows)
	}
	for _, r := range byRank.Rows {
		if r.Values["rank"] == "a" || r.Values["rank"] == "b" {
			t.Fatal("the old ranks were copied")
		}
	}

	// Comments, relations, views and activity.
	cs, err := d.Find(ctx, api.System, data.Query{Collection: issues.Ref("comments"), Where: map[string]any{"issue": issues.URI(one)}})
	if err != nil || len(cs.Rows) != 1 || cs.Rows[0].ID != comment || cs.Rows[0].Values["body"] != "On it" ||
		cs.Rows[0].CreatedBy != "user:ann" {
		t.Fatalf("the comments: %+v %v", cs.Rows, err)
	}
	rs, err := d.Find(ctx, api.System, data.Query{Collection: issues.Ref("relations")})
	if err != nil || len(rs.Rows) != 1 || rs.Rows[0].Values["issue"] != issues.URI(one) || rs.Rows[0].Values["other"] != issues.URI(two) {
		t.Fatalf("the relations: %+v %v", rs.Rows, err)
	}
	vs, err := d.Find(ctx, api.System, data.Query{Collection: issues.Ref("views")})
	if err != nil || len(vs.Rows) != 1 || vs.Rows[0].ID != view || vs.Rows[0].Values["name"] != "Mine" ||
		vs.Rows[0].Values["shared"] != true {
		t.Fatalf("the views: %+v %v", vs.Rows, err)
	}
	as, err := d.Find(ctx, api.System, data.Query{Collection: issues.Ref("activity"), Where: map[string]any{"issue": issues.URI(one)},
		OrderBy: []data.Order{{Field: "n"}}})
	if err != nil || len(as.Rows) != 2 || as.Rows[0].Values["n"] != int64(1) || as.Rows[1].Values["n"] != int64(2) ||
		as.Rows[0].Values["kind"] != "created" || as.Rows[1].Values["kind"] != "state" {
		t.Fatalf("the activity: %+v %v", as.Rows, err)
	}

	// The tables are gone, and a second run does nothing.
	var name *string
	if err := st.Pool().QueryRow(ctx, "SELECT to_regclass('rookery.issues')::text").Scan(&name); err != nil || name != nil {
		t.Fatalf("the table is still there: %v %v", name, err)
	}
	if err := issuesmove.Move(ctx, st.Pool(), d); err != nil {
		t.Fatal(err)
	}

	// A new issue goes on from the old numbers, at the top of the order.
	app, err := issues.New(issues.Options{Data: d, Platform: st})
	if err != nil {
		t.Fatal(err)
	}
	x, err := app.Create(ctx, issues.NewIssue{Space: space.ID, Title: "Ship it", By: "user:ann"})
	if err != nil {
		t.Fatal(err)
	}
	if x.Number != 3 || x.Key() != "ROOK-3" {
		t.Fatalf("the next issue: %+v", x)
	}
	top, _, err := app.List(ctx, issues.Query{Filter: issues.Filter{Spaces: [][16]byte{space.ID}}})
	if err != nil || len(top) != 3 || top[0].ID != x.ID {
		t.Fatalf("the order: %+v %v", top, err)
	}
}
