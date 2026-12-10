package store_test

import (
	"context"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/sqlite/migrations"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/store"
)

// The migration that dropped issues and code sources removes their tables
// and what they registered in tables that stay, and leaves what other
// things registered there.
func TestMigrationDropsIssuesAndSources(t *testing.T) {
	ctx := context.Background()
	o := &opening{key: newKey(t), dir: t.TempDir()}
	db := o.open(t).Writer()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	ms, err := migrations.All()
	if err != nil {
		t.Fatal(err)
	}
	// The database as it was: the tables of the sources, one collection of
	// the issues app with its search table, and rows of both kinds.
	for _, m := range ms {
		if m.Name == "sources" {
			exec(m.SQL)
		}
	}
	exec("CREATE TABLE p_issues__issues (id BLOB)")
	exec("CREATE VIRTUAL TABLE p_issues__issues__fts USING fts5(id UNINDEXED, text)")
	for _, q := range []string{
		"INSERT INTO app_schemas (app, collections, updated_at) VALUES ('issues', '[]', 0), ('notes', '[]', 0)",
		"INSERT INTO sequences (app, collection, field, value) VALUES ('issues', 'issues', 'number', 1), ('notes', 'notes', 'number', 1)",
		"INSERT INTO history (app, collection, row_id, rev, op, changes, principal) VALUES ('issues', 'issues', x'01', 1, 'insert', '{}', 'user:ada'), ('notes', 'notes', x'01', 1, 'insert', '{}', 'user:ada')",
		"INSERT INTO changes (app, collection, id, op, rev, by) VALUES ('issues', 'issues', x'01', 'insert', 1, 'user:ada'), ('notes', 'notes', x'01', 'insert', 1, 'user:ada')",
		`INSERT INTO entities (scheme, id, uri, namespace, updated_at) VALUES ('issue', 'ROOK-1', 'issue://ROOK-1', 'issues', 0),
			('repository', 'r1', 'repository://r1', 'sources', 0), ('change', 'c1', 'change://c1', 'sources', 0), ('note', 'n1', 'note://n1', 'notes', 0)`,
		`INSERT INTO entities_fts (uri, title, subtitle, text) VALUES ('issue://ROOK-1', 'a', '', ''), ('note://n1', 'b', '', '')`,
		"INSERT INTO entity_aliases (uri, target, namespace) VALUES ('issue://ROOK-1', 'issue://a1', 'issues'), ('note://short', 'note://n1', 'notes')",
		"INSERT INTO refs (src, field, dst) VALUES ('issue://a1', '', 'note://n1'), ('note://n1', '', 'change://c1'), ('note://n1', '', 'note://n2')",
		"INSERT INTO parents (resource, parent) VALUES ('issue://a1', 'space://s1'), ('repository://r1', 'space://s1'), ('note://n1', 'space://s1')",
		"INSERT INTO grants (resource, principal, level, created_at) VALUES ('repository://r1', 'user:ada', 1, 0), ('note://n1', 'user:ada', 1, 0)",
		"INSERT INTO owners (resource, principal) VALUES ('change://c1', 'user:ada'), ('note://n1', 'user:ada')",
		"INSERT INTO users (id, principal, name, created_at) VALUES (x'01', 'user:ada', 'Ada', 0)",
	} {
		exec(q)
	}
	// The driver strips "rookery." from a statement's text, so these names go in as arguments.
	for _, kind := range []string{"rookery.issues.mention", "rookery.sources.review", "rookery.messages.mention"} {
		exec("INSERT INTO notifications (id, recipient, kind, title, sender, created_at) VALUES (randomblob(16), 'user:ada', ?, 'a', 'user:ada', 0)", kind)
	}
	for _, kind := range []string{"rookery.issues.state", "rookery.messages.reply"} {
		exec("INSERT INTO notification_prefs (recipient, kind, muted, native) VALUES ('user:ada', ?, 0, 0)", kind)
	}
	for _, key := range []string{"rookery.issues.states", "rookery.motd"} {
		exec("INSERT INTO setting_decls (namespace, key, decl) VALUES ('rookery', ?, x'7b7d')", key)
		exec("INSERT INTO setting_values (namespace, key, scope, value, updated_by, updated_at) VALUES ('rookery', ?, 'global', x'5b5d', 'user:ada', 0)", key)
	}
	exec("DELETE FROM schema_migrations WHERE version = ?", ms[len(ms)-1].Version)

	if n, err := store.Migrate(ctx, db); err != nil || n != 1 {
		t.Fatalf("migrating: %d %v", n, err)
	}

	if n := count(`SELECT count(*) FROM sqlite_master WHERE name IN ('p_issues__issues', 'p_issues__issues__fts', 'repositories', 'change_requests',
		'change_reviewers', 'change_comments', 'space_sources', 'source_statuses', 'source_actions', 'source_invocations', 'source_events')`); n != 0 {
		t.Fatalf("%d tables of the issues and sources remain", n)
	}
	for _, c := range []struct {
		name string
		q    string
		args []any
		want int
	}{
		{"the issues app's records", "SELECT (SELECT count(*) FROM app_schemas WHERE app = 'issues') + (SELECT count(*) FROM sequences WHERE app = 'issues') + (SELECT count(*) FROM history WHERE app = 'issues') + (SELECT count(*) FROM changes WHERE app = 'issues')", nil, 0},
		{"another app's records", "SELECT (SELECT count(*) FROM app_schemas WHERE app = 'notes') + (SELECT count(*) FROM sequences WHERE app = 'notes') + (SELECT count(*) FROM history WHERE app = 'notes') + (SELECT count(*) FROM changes WHERE app = 'notes')", nil, 4},
		{"their entities", "SELECT count(*) FROM entities WHERE scheme IN ('issue', 'repository', 'change')", nil, 0},
		{"their search rows", "SELECT count(*) FROM entities_fts WHERE uri LIKE 'issue://%'", nil, 0},
		{"other entities", "SELECT count(*) FROM entities WHERE uri = 'note://n1'", nil, 1},
		{"other search rows", "SELECT count(*) FROM entities_fts WHERE uri = 'note://n1'", nil, 1},
		{"their aliases", "SELECT count(*) FROM entity_aliases WHERE uri LIKE 'issue://%'", nil, 0},
		{"other aliases", "SELECT count(*) FROM entity_aliases WHERE uri = 'note://short'", nil, 1},
		{"their references", "SELECT count(*) FROM refs WHERE src LIKE 'issue://%' OR dst LIKE 'change://%'", nil, 0},
		{"other references", "SELECT count(*) FROM refs WHERE dst = 'note://n2'", nil, 1},
		{"their access", "SELECT (SELECT count(*) FROM parents WHERE resource IN ('issue://a1', 'repository://r1')) + (SELECT count(*) FROM grants WHERE resource = 'repository://r1') + (SELECT count(*) FROM owners WHERE resource = 'change://c1')", nil, 0},
		{"other access", "SELECT (SELECT count(*) FROM parents WHERE resource = 'note://n1') + (SELECT count(*) FROM grants WHERE resource = 'note://n1') + (SELECT count(*) FROM owners WHERE resource = 'note://n1')", nil, 3},
		{"their notifications", "SELECT count(*) FROM notifications WHERE kind IN (?, ?)", []any{"rookery.issues.mention", "rookery.sources.review"}, 0},
		{"other notifications", "SELECT count(*) FROM notifications WHERE kind = ?", []any{"rookery.messages.mention"}, 1},
		{"their notification preferences", "SELECT count(*) FROM notification_prefs WHERE kind = ?", []any{"rookery.issues.state"}, 0},
		{"other notification preferences", "SELECT count(*) FROM notification_prefs WHERE kind = ?", []any{"rookery.messages.reply"}, 1},
		{"their setting", "SELECT (SELECT count(*) FROM setting_decls WHERE key = ?1) + (SELECT count(*) FROM setting_values WHERE key = ?1)", []any{"rookery.issues.states"}, 0},
		{"another setting", "SELECT (SELECT count(*) FROM setting_decls WHERE key = ?1) + (SELECT count(*) FROM setting_values WHERE key = ?1)", []any{"rookery.motd"}, 2},
	} {
		if got := count(c.q, c.args...); got != c.want {
			t.Errorf("%s: %d rows, want %d", c.name, got, c.want)
		}
	}
}
