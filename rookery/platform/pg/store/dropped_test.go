package store_test

import (
	"context"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/pg/migrations"
	"github.com/aiviarium/rookery/rookery/platform/pg/pgtest"
)

// The migration that dropped issues and code sources removes their tables
// and what they registered in tables that stay, and leaves what other
// things registered there.
func TestMigrationDropsIssuesAndSources(t *testing.T) {
	ctx := context.Background()
	pool := pgtest.Pool(t, pgtest.Empty(t))
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	ms, err := migrations.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	exec("CREATE SCHEMA rookery")
	var dropping migrations.Migration
	for _, m := range ms {
		if m.Name == "drop_issues_sources" {
			dropping = m
			break
		}
		exec(m.SQL)
	}
	// The database as it was: a repository, one collection of the issues
	// app, and rows of both kinds in the tables that stay.
	exec("CREATE SCHEMA p_issues")
	exec("CREATE TABLE p_issues.issues (id uuid)")
	for _, q := range []string{
		"INSERT INTO rookery.repositories (id, name, provider, locator, created_by) VALUES (gen_random_uuid(), 'tool', 'git', '/srv/tool', 'user:ada')",
		"INSERT INTO rookery.app_schemas (app) VALUES ('issues'), ('notes')",
		"INSERT INTO rookery.sequences (app, collection, field, value) VALUES ('issues', 'issues', 'number', 1), ('notes', 'notes', 'number', 1)",
		"INSERT INTO rookery.history (app, collection, row_id, rev, op, changes, principal) VALUES ('issues', 'issues', gen_random_uuid(), 1, 'insert', '{}', 'user:ada'), ('notes', 'notes', gen_random_uuid(), 1, 'insert', '{}', 'user:ada')",
		"INSERT INTO rookery.changes (seq, app, collection, id, op, rev, by) VALUES (1, 'issues', 'issues', gen_random_uuid(), 'insert', 1, 'user:ada'), (2, 'notes', 'notes', gen_random_uuid(), 'insert', 1, 'user:ada')",
		`INSERT INTO rookery.entities (scheme, id, namespace) VALUES ('issue', 'ROOK-1', 'issues'), ('repository', 'r1', 'sources'),
			('change', 'c1', 'sources'), ('note', 'n1', 'notes')`,
		"INSERT INTO rookery.entity_aliases (uri, target, namespace) VALUES ('issue://ROOK-1', 'issue://a1', 'issues'), ('note://short', 'note://n1', 'notes')",
		"INSERT INTO rookery.refs (src, dst) VALUES ('issue://a1', 'note://n1'), ('note://n1', 'change://c1'), ('note://n1', 'note://n2')",
		"INSERT INTO rookery.parents (resource, parent) VALUES ('issue://a1', 'space://s1'), ('repository://r1', 'space://s1'), ('note://n1', 'space://s1')",
		"INSERT INTO rookery.grants (resource, principal, level) VALUES ('repository://r1', 'user:ada', 1), ('note://n1', 'user:ada', 1)",
		"INSERT INTO rookery.owners (resource, principal) VALUES ('change://c1', 'user:ada'), ('note://n1', 'user:ada')",
		"INSERT INTO rookery.users (id, principal, name) VALUES (gen_random_uuid(), 'user:ada', 'Ada')",
		`INSERT INTO rookery.notifications (id, recipient, kind, title, sender) VALUES (gen_random_uuid(), 'user:ada', 'rookery.issues.mention', 'a', 'user:ada'),
			(gen_random_uuid(), 'user:ada', 'rookery.sources.review', 'b', 'user:ada'), (gen_random_uuid(), 'user:ada', 'rookery.messages.mention', 'c', 'user:ada')`,
		"INSERT INTO rookery.notification_prefs (recipient, kind, muted, native) VALUES ('user:ada', 'rookery.issues.state', false, false), ('user:ada', 'rookery.messages.reply', false, false)",
		"INSERT INTO rookery.setting_decls (namespace, key, decl) VALUES ('rookery', 'rookery.issues.states', '{}'), ('rookery', 'rookery.motd', '{}')",
		`INSERT INTO rookery.setting_values (namespace, key, scope, value, updated_by) VALUES ('rookery', 'rookery.issues.states', 'global', '[]', 'user:ada'),
			('rookery', 'rookery.motd', 'global', '"a"', 'user:ada')`,
	} {
		exec(q)
	}

	exec(dropping.SQL)

	if n := count(`SELECT (SELECT count(*) FROM pg_namespace WHERE nspname = 'p_issues') + count(*) FROM pg_tables WHERE schemaname = 'rookery'
		AND (tablename LIKE 'issue%' OR tablename LIKE 'source_%' OR tablename LIKE 'change_re%' OR tablename IN ('repositories', 'change_comments', 'space_sources'))`); n != 0 {
		t.Fatalf("%d tables or schemas of the issues and sources remain", n)
	}
	for _, c := range []struct {
		name string
		q    string
		want int
	}{
		{"the issues app's records", "SELECT (SELECT count(*) FROM rookery.app_schemas WHERE app = 'issues') + (SELECT count(*) FROM rookery.sequences WHERE app = 'issues') + (SELECT count(*) FROM rookery.history WHERE app = 'issues') + (SELECT count(*) FROM rookery.changes WHERE app = 'issues')", 0},
		{"another app's records", "SELECT (SELECT count(*) FROM rookery.app_schemas WHERE app = 'notes') + (SELECT count(*) FROM rookery.sequences WHERE app = 'notes') + (SELECT count(*) FROM rookery.history WHERE app = 'notes') + (SELECT count(*) FROM rookery.changes WHERE app = 'notes')", 4},
		{"their entities", "SELECT count(*) FROM rookery.entities WHERE scheme IN ('issue', 'repository', 'change')", 0},
		{"other entities", "SELECT count(*) FROM rookery.entities WHERE uri = 'note://n1'", 1},
		{"their aliases", "SELECT count(*) FROM rookery.entity_aliases WHERE uri LIKE 'issue://%'", 0},
		{"other aliases", "SELECT count(*) FROM rookery.entity_aliases WHERE uri = 'note://short'", 1},
		{"their references", "SELECT count(*) FROM rookery.refs WHERE src LIKE 'issue://%' OR dst LIKE 'change://%'", 0},
		{"other references", "SELECT count(*) FROM rookery.refs WHERE dst = 'note://n2'", 1},
		{"their access", "SELECT (SELECT count(*) FROM rookery.parents WHERE resource IN ('issue://a1', 'repository://r1')) + (SELECT count(*) FROM rookery.grants WHERE resource = 'repository://r1') + (SELECT count(*) FROM rookery.owners WHERE resource = 'change://c1')", 0},
		{"other access", "SELECT (SELECT count(*) FROM rookery.parents WHERE resource = 'note://n1') + (SELECT count(*) FROM rookery.grants WHERE resource = 'note://n1') + (SELECT count(*) FROM rookery.owners WHERE resource = 'note://n1')", 3},
		{"their notifications", "SELECT count(*) FROM rookery.notifications WHERE kind IN ('rookery.issues.mention', 'rookery.sources.review')", 0},
		{"other notifications", "SELECT count(*) FROM rookery.notifications WHERE kind = 'rookery.messages.mention'", 1},
		{"their notification preferences", "SELECT count(*) FROM rookery.notification_prefs WHERE kind = 'rookery.issues.state'", 0},
		{"other notification preferences", "SELECT count(*) FROM rookery.notification_prefs WHERE kind = 'rookery.messages.reply'", 1},
		{"their setting", "SELECT (SELECT count(*) FROM rookery.setting_decls WHERE key = 'rookery.issues.states') + (SELECT count(*) FROM rookery.setting_values WHERE key = 'rookery.issues.states')", 0},
		{"another setting", "SELECT (SELECT count(*) FROM rookery.setting_decls WHERE key = 'rookery.motd') + (SELECT count(*) FROM rookery.setting_values WHERE key = 'rookery.motd')", 2},
	} {
		if got := count(c.q); got != c.want {
			t.Errorf("%s: %d rows, want %d", c.name, got, c.want)
		}
	}
}
