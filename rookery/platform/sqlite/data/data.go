// Package data is data.Storage on Postgres, the platform's data layer: spaces, the collections
// apps declare (tables in the schema p_<app>), their rows with the
// structured filter, search, history, the trash, batches in one
// transaction, the change feed and live queries.
//
// Every read and write acts for an api.Actor and is checked here:
//
//   - Rows of a space-scoped collection by the actor's level on the space
//     (space://<hex>), against the collection's access levels (read view,
//     write use and delete as write by default).
//   - Rows of a user-scoped collection belong to one person, who alone
//     sees them.
//   - Rows of a global collection by the actor's level on the app
//     (app://<id>) or on the row itself (row://<app>/<collection>/<hex>),
//     whose owner its creator is.
//   - the platform itself and the local socket hold every level. An app's
//     host half serving no one holds every level on its own collections;
//     acting for a person, it holds what the person holds. A collection
//     with access.admin is for administrators and the app alone.
//
// The table layout: id uuid, space_id,
// user_id, created_at, updated_at, created_by and updated_by (principals,
// as text), rev, deleted_at, _search (tsvector), then one column per field
// named as the field. A log has seq, id, space_id, user_id, created_at,
// created_by and its fields. Unlike the Rust store, a log is not
// partitioned: retention deletes old rows.
package data

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/data"

	"database/sql"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/internal/rank"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

// Options configure New.
type Options struct {
	Pool     *sql.DB
	Platform api.Facilities
	// Signals wakes live queries and the change feed; nil polls.
	Signals data.Signals
	// Poll is how often live queries and the feed look for changes
	// without a signal (default 2 s; 200 ms without Signals).
	Poll time.Duration
	Log  *slog.Logger
}

// Collection is a declared collection.
type Collection struct {
	App    string
	Def    data.CollectionDef
	schema string
	Table  string // schema.table, quoted
}

// Data is the data layer.
type Data struct {
	o   Options
	log *slog.Logger

	mu    sync.RWMutex
	colls map[string]*Collection // app/name
}

func newCollection(app string, d data.CollectionDef) *Collection {
	s := data.Schema(app)
	return &Collection{App: app, Def: d, schema: s, Table: quote(s) + "." + quote(d.Name)}
}

// New makes the data layer.
func New(o Options) (*Data, error) {
	if o.Pool == nil || o.Platform == nil {
		return nil, errors.New("data: a pool and the facilities are required")
	}
	if o.Poll <= 0 {
		o.Poll = 2 * time.Second
		if o.Signals == nil {
			o.Poll = 200 * time.Millisecond
		}
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Data{o: o, log: o.Log, colls: map[string]*Collection{}}, nil
}

// reload reads every declared collection.
func (d *Data) reload(ctx context.Context) error {
	rows, err := dbtx.On(ctx, d.o.Pool).QueryContext(ctx, "SELECT app, collections FROM app_schemas WHERE installed")
	if err != nil {
		return err
	}
	defer rows.Close()
	m := map[string]*Collection{}
	for rows.Next() {
		var app string
		var raw []byte
		if err := rows.Scan(&app, &raw); err != nil {
			return err
		}
		defs, err := data.ParseCollections(raw)
		if err != nil {
			d.log.Error("a stored collection does not parse", "app", app, "err", err)
			continue
		}
		for _, def := range defs {
			m[app+"/"+def.Name] = newCollection(app, def)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	d.mu.Lock()
	d.colls = m
	d.mu.Unlock()
	return nil
}

// Collection returns a declared collection.
func (d *Data) Collection(ctx context.Context, app, name string) (*Collection, error) {
	d.mu.RLock()
	c := d.colls[app+"/"+name]
	d.mu.RUnlock()
	if c != nil {
		return c, nil
	}
	if err := d.reload(ctx); err != nil {
		return nil, err
	}
	d.mu.RLock()
	c = d.colls[app+"/"+name]
	d.mu.RUnlock()
	if c == nil {
		return nil, fmt.Errorf("no collection %s.%s: %w", app, name, api.ErrNotFound)
	}
	return c, nil
}

// Collections returns the declared collections, of one app or of all
// (""), by app and name.
func (d *Data) collections(ctx context.Context, app string) ([]*Collection, error) {
	if err := d.reload(ctx); err != nil {
		return nil, err
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	var out []*Collection
	for _, c := range d.colls {
		if app == "" || c.App == app {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].App != out[j].App {
			return out[i].App < out[j].App
		}
		return out[i].Def.Name < out[j].Def.Name
	})
	return out, nil
}

// byScheme finds the entity collection of a URI scheme.
func (d *Data) byScheme(scheme string) *Collection {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, c := range d.colls {
		if c.Def.Entity != nil && c.Def.Entity.Scheme == scheme {
			return c
		}
	}
	return nil
}

// ---- installing an app's data

// lockApp serializes changes to one app's collections.
func lockApp(ctx context.Context, tx *sql.Tx, app string) error { return nil }

// Install applies an app's declared collections, which may only grow
// (new collections, fields, indexes, enum values); any other change needs
// a step (Alter) first, and Install says which. It also records the kinds of space the app contributes.
// Running it again changes nothing.
func (d *Data) Install(ctx context.Context, app string, decl data.Declarations) error {
	if err := data.ValidApp(app); err != nil {
		return err
	}
	if app == data.Own {
		return fmt.Errorf("rookery is data.Own's own namespace: %w", api.ErrInvalid)
	}
	defs := decl.Collections
	if err := data.CheckCollections(defs); err != nil {
		return err
	}
	var known int
	if err := dbtx.On(ctx, d.o.Pool).QueryRowContext(ctx, "SELECT count(*) FROM app_schemas WHERE app = $1", app).Scan(&known); err != nil {
		return err
	}
	err := dbtx.Begin(ctx, d.o.Pool, func(ctx context.Context, tx *sql.Tx) error {
		if err := lockApp(ctx, tx, app); err != nil {
			return err
		}
		if err := d.apply(ctx, tx, app, defs); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE app_schemas SET installed = true WHERE app = $1", app); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM space_kinds WHERE app = $1", app); err != nil {
			return err
		}
		for _, k := range decl.SpaceKinds {
			if k.ID == "" || k.Title == "" {
				return fmt.Errorf("a space kind of %s has an id and a title: %w", app, api.ErrInvalid)
			}
			var desc *string
			if k.Description != "" {
				desc = &k.Description
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO space_kinds (app, kind, label, description) VALUES ($1, $2, $3, $4)
				ON CONFLICT DO NOTHING`, app, k.ID, k.Title, desc); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := d.reload(ctx); err != nil {
		return err
	}
	if known == 0 {
		// app://<id> holds the global rows: everyone signed in may use
		// them, until an administrator narrows that.
		for i := range defs {
			if defs[i].ScopeOf() == data.ScopeGlobal {
				if _, err := d.o.Platform.Access().Grant(ctx, api.ResourceGrant{Resource: data.AppURI(app), Principal: "*",
					Level: api.LevelUse, CreatedBy: "system:rookery"}); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

// apply makes the declared collections, in a transaction holding the
// app's lock.
func (d *Data) apply(ctx context.Context, tx *sql.Tx, app string, defs []data.CollectionDef) error {
	// Entity schemes are unique across apps.
	rows, err := tx.QueryContext(ctx, `SELECT app, collections FROM app_schemas WHERE app <> $1`, app)
	if err != nil {
		return err
	}
	taken := map[string]string{}
	for rows.Next() {
		var p string
		var raw []byte
		if err := rows.Scan(&p, &raw); err != nil {
			rows.Close()
			return err
		}
		defs, _ := data.ParseCollections(raw)
		for _, def := range defs {
			if def.Entity != nil {
				taken[def.Entity.Scheme] = p
			}
		}
	}
	rows.Close()
	for _, def := range defs {
		if def.Entity != nil {
			if other, ok := taken[def.Entity.Scheme]; ok {
				return fmt.Errorf("scheme %s is already used by app %s: %w", def.Entity.Scheme, other, api.ErrExists)
			}
		}
	}
	stored, err := loadStored(ctx, tx, app)
	if err != nil {
		return err
	}
	var diffs []data.Difference
	for _, s := range stored {
		found := false
		for _, n := range defs {
			found = found || n.Name == s.Name
		}
		if !found {
			diffs = append(diffs, data.Difference{Collection: s.Name, Field: "", Description: "was removed; declare it again, or prune it once it holds no rows"})
		}
	}
	type step struct {
		c    *Collection
		plan *alterPlan
	}
	var steps []step
	for _, def := range defs {
		nc := newCollection(app, def)
		var old *data.CollectionDef
		for i := range stored {
			if stored[i].Name == def.Name {
				old = &stored[i]
			}
		}
		if old == nil {
			steps = append(steps, step{nc, nil})
			continue
		}
		plan, ds := diff(newCollection(app, *old), nc)
		diffs = append(diffs, ds...)
		steps = append(steps, step{nc, &plan})
	}
	if len(diffs) > 0 {
		msgs := make([]string, len(diffs))
		for i, x := range diffs {
			msgs[i] = x.String()
		}
		return &data.SchemaError{Differences: diffs, Message: fmt.Sprintf("the collections of %s changed in ways a declaration cannot make: %s",
			app, strings.Join(msgs, "; "))}
	}
	if stored != nil && data.SameDefs(stored, defs) {
		return nil
	}
	for _, s := range steps {
		if s.plan == nil {
			for _, q := range s.c.createSQL() {
				if _, err := tx.ExecContext(ctx, q); err != nil {
					return fmt.Errorf("collection %s: %w", s.c.Def.Name, err)
				}
			}
			continue
		}
		for i := range s.plan.addFields {
			if _, err := tx.ExecContext(ctx, "ALTER TABLE "+s.c.Table+" ADD COLUMN "+columnSQL(&s.plan.addFields[i])); err != nil {
				return err
			}
		}
		for i := range s.plan.addFields {
			if s.plan.addFields[i].Type == "order" {
				if err := backfillOrder(ctx, tx, s.c, &s.plan.addFields[i]); err != nil {
					return err
				}
			}
		}
		for _, n := range s.plan.dropIndexes {
			if _, err := tx.ExecContext(ctx, "DROP INDEX IF EXISTS "+quote(n)); err != nil {
				return err
			}
		}
		for _, ix := range s.plan.createIndexes {
			if _, err := tx.ExecContext(ctx, ix.create); err != nil {
				if isUnique(err) {
					return fmt.Errorf("%s: existing rows break a new unique index: %w", s.c.Def.Name, api.ErrConflict)
				}
				return err
			}
		}
		if s.plan.reindexSearch {
			if err := reindexSearch(ctx, tx, s.c); err != nil {
				return err
			}
		}
	}
	return saveStored(ctx, tx, app, defs)
}

func loadStored(ctx context.Context, q *sql.Tx, app string) ([]data.CollectionDef, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, "SELECT collections FROM app_schemas WHERE app = $1", app).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defs, err := data.ParseCollections(raw)
	if defs == nil && err == nil {
		defs = []data.CollectionDef{}
	}
	return defs, err
}

func saveStored(ctx context.Context, tx *sql.Tx, app string, defs []data.CollectionDef) error {
	if defs == nil {
		defs = []data.CollectionDef{}
	}
	raw, err := json.Marshal(defs)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO app_schemas (app, collections, updated_at) VALUES ($1, $2, (CAST(unixepoch('subsec') * 1000000 AS INTEGER)))
		ON CONFLICT (app) DO UPDATE SET collections = EXCLUDED.collections, updated_at = (CAST(unixepoch('subsec') * 1000000 AS INTEGER))`, app, string(raw))
	return err
}

func reindexSearch(ctx context.Context, tx *sql.Tx, c *Collection) error {
	if c.Def.IsLog() {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM "+c.ftsTable()); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+c.columns("")+" FROM "+c.Table)
	if err != nil {
		return err
	}
	all, err := c.scan(rows)
	if err != nil {
		return err
	}
	for i := range all {
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+c.ftsTable()+" (id, text) VALUES (?, ?)", all[i].ID[:], c.searchText(all[i].Values)); err != nil {
			return err
		}
	}
	return nil
}

// Uninstall forgets an app's collections and space kinds. Its data
// stays unless purge is set, which drops its schema with every table in
// it.
func (d *Data) Uninstall(ctx context.Context, app string, purge bool) error {
	if err := data.ValidApp(app); err != nil {
		return err
	}
	err := dbtx.Begin(ctx, d.o.Pool, func(ctx context.Context, tx *sql.Tx) error {
		if err := lockApp(ctx, tx, app); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM space_kinds WHERE app = $1", app); err != nil {
			return err
		}
		if !purge {
			_, err := tx.ExecContext(ctx, "UPDATE app_schemas SET installed = false WHERE app = $1", app)
			return err
		}
		if defs, err := loadStored(ctx, tx, app); err == nil {
			for _, def := range defs {
				c := newCollection(app, def)
				_, _ = tx.ExecContext(ctx, "DROP TABLE IF EXISTS "+c.Table)
				_, _ = tx.ExecContext(ctx, "DROP TABLE IF EXISTS "+c.ftsTable())
			}
		}
		for _, q := range []string{
			"DELETE FROM app_schemas WHERE app = $1",
			"DELETE FROM sequences WHERE app = $1",
			"DELETE FROM history WHERE app = $1",
			"DELETE FROM changes WHERE app = $1",
		} {
			var err error
			if strings.Contains(q, "$1") {
				_, err = tx.ExecContext(ctx, q, app)
			} else {
				_, err = tx.ExecContext(ctx, q)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return d.reload(ctx)
}

// Run does the data layer's upkeep while this server leads: it drops
// rows of logs past their retention, the change feed older than a week,
// and expired idempotency keys, every few minutes.
func (d *Data) Run(ctx context.Context) error {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		if err := d.upkeep(ctx); err != nil && ctx.Err() == nil {
			d.log.Warn("data upkeep failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

func (d *Data) upkeep(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if _, err := dbtx.On(cctx, d.o.Pool).ExecContext(cctx, "DELETE FROM idempotency WHERE expires_at < (CAST(unixepoch('subsec') * 1000000 AS INTEGER))"); err != nil {
		return err
	}
	return d.sweep(cctx, time.Now())
}

// sweep drops the change feed older than a week and rows of logs past their
// retention, as if the clock read now.
func (d *Data) sweep(ctx context.Context, now time.Time) error {
	err := dbtx.Begin(ctx, d.o.Pool, func(ctx context.Context, tx *sql.Tx) error {
		var through *int64
		if err := tx.QueryRowContext(ctx, "SELECT max(seq) FROM changes WHERE at < $1", now.Add(-data.FeedRetention)).Scan(&through); err != nil || through == nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM changes WHERE seq <= $1", *through); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE change_counter SET trimmed_through = max(trimmed_through, $1)", *through)
		return err
	})
	if err != nil {
		return err
	}
	cs, err := d.collections(ctx, "")
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.Def.IsLog() && c.Def.Retention != nil {
			if _, err := dbtx.On(ctx, d.o.Pool).ExecContext(ctx, "DELETE FROM "+c.Table+" WHERE created_at < $1",
				now.Add(-time.Duration(c.Def.Retention.Days)*24*time.Hour)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Declared returns the collections an app declared, installed or not: nil
// when it declared none.
func (d *Data) Declared(ctx context.Context, app string) ([]data.CollectionDef, error) {
	var out []data.CollectionDef
	err := dbtx.Begin(ctx, d.o.Pool, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		out, err = loadStored(ctx, tx, app)
		return err
	})
	return out, err
}

// DropEmpty drops a collection an app declared, when it holds no rows; a
// SchemaError (ErrPrecondition) when it holds some. One it never declared
// is no change.
func (d *Data) DropEmpty(ctx context.Context, app, name string) error {
	err := dbtx.Begin(ctx, d.o.Pool, func(ctx context.Context, tx *sql.Tx) error {
		if err := lockApp(ctx, tx, app); err != nil {
			return err
		}
		defs, err := loadStored(ctx, tx, app)
		if err != nil {
			return err
		}
		i := findDef(defs, name)
		if i < 0 {
			return nil
		}
		var rows bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM "+newCollection(app, defs[i]).Table+")").Scan(&rows); err != nil {
			return err
		}
		if rows {
			return &data.SchemaError{Differences: []data.Difference{{Collection: name, Description: "holds rows, so it is not dropped"}},
				Message: fmt.Sprintf("collection %s of %s holds rows; remove the app with purge to drop them", name, app)}
		}
		if defs, err = applyStep(ctx, tx, app, defs, data.Step{Op: "dropCollection", Collection: name}); err != nil {
			return err
		}
		return saveStored(ctx, tx, app, defs)
	})
	if err != nil {
		return err
	}
	return d.reload(ctx)
}

// Holds reports whether a collection an app declared holds rows, in its
// trash or out; false for one it never declared.
func (d *Data) Holds(ctx context.Context, app, name string) (bool, error) {
	defs, err := d.Declared(ctx, app)
	if err != nil {
		return false, err
	}
	i := findDef(defs, name)
	if i < 0 {
		return false, nil
	}
	var rows bool
	err = dbtx.On(ctx, d.o.Pool).QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM "+newCollection(app, defs[i]).Table+")").Scan(&rows)
	return rows, err
}

// Collections describes the declared collections of an app, or of every
// app for "".
func (d *Data) Collections(ctx context.Context, app string) ([]data.Info, error) {
	cs, err := d.collections(ctx, app)
	if err != nil {
		return nil, err
	}
	out := make([]data.Info, len(cs))
	for i, c := range cs {
		out[i] = c.Info()
	}
	return out, nil
}

var _ data.Storage = (*Data)(nil)

// backfillOrder gives a new order field keys for the rows it already has,
// in created_at, id order within each group.
func backfillOrder(ctx context.Context, tx *sql.Tx, c *Collection, f *data.FieldDef) error {
	group := "''"
	switch f.Group {
	case "":
	case "space":
		group = "coalesce(CAST(space_id AS TEXT), '')"
	default:
		group = "coalesce(CAST(" + quote(f.Group) + " AS TEXT), '')"
	}
	rows, err := tx.QueryContext(ctx, "SELECT id, "+group+" FROM "+c.Table+" ORDER BY 2, created_at, id")
	if err != nil {
		return err
	}
	defer rows.Close()
	var groups [][][16]byte
	var last string
	for rows.Next() {
		var b []byte
		var g string
		if err := rows.Scan(&b, &g); err != nil {
			return err
		}
		if len(groups) == 0 || g != last {
			groups = append(groups, nil)
			last = g
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], idOf(b))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, ids := range groups {
		keys := rank.Spread(len(ids))
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, "UPDATE "+c.Table+" SET "+quote(f.Name)+" = $1 WHERE id = $2", keys[i], id); err != nil {
				return err
			}
		}
	}
	return nil
}
