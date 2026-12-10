// Package sources is sources.Storage on SQLite: repositories, their spaces'
// source lists, statuses, actions and runs, the timeline, and change
// requests. It mirrors pg/sources; one writer and BEGIN IMMEDIATE replace
// Postgres's row and advisory locks, and the in-process signal broker
// replaces LISTEN/NOTIFY.
package sources

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/internal/signal"
	"github.com/aiviarium/rookery/rookery/platform/sources"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
	sqlitestore "github.com/aiviarium/rookery/rookery/platform/sqlite/store"
)

// spaceURI is a space's resource.
func spaceURI(id [16]byte) string { return "space://" + ids.Hex(id) }

// Options configure New.
type Options struct {
	DB       *sql.DB
	Platform api.Facilities
	// Entities indexes repositories and change requests; nil leaves them
	// out of search.
	Entities *entities.Entities
	Log      *slog.Logger
}

var _ sources.Storage = (*Sources)(nil)

// Sources is sources.Storage on SQLite.
type Sources struct {
	o   Options
	log *slog.Logger
	sig *signal.Broker
}

// New makes the sources. It starts nothing.
func New(o Options) (*Sources, error) {
	if o.DB == nil || o.Platform == nil {
		return nil, errors.New("sources: a database and the facilities are required")
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Sources{o: o, log: log, sig: signal.New()}, nil
}

func (s *Sources) q(ctx context.Context) dbtx.Querier { return dbtx.On(ctx, s.o.DB) }

func isUnique(err error) bool { return sqlitestore.IsUnique(err) }

func isForeignKey(err error) bool { return sqlitestore.IsForeignKey(err) }

type scanner interface{ Scan(...any) error }

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ---- repositories

const repoColumns = "id, name, space_id, provider, locator, description, created_at, created_by"

func scanRepo(row scanner) (sources.Repository, error) {
	var r sources.Repository
	var id, space []byte
	var created int64
	if err := row.Scan(&id, &r.Name, &space, &r.Provider, &r.Locator, &r.Description, &created, &r.CreatedBy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return r, fmt.Errorf("no such repository: %w", api.ErrNotFound)
		}
		return r, err
	}
	r.ID, r.CreatedAt = dbtx.IDOf(id), dbtx.At(created)
	if space != nil {
		s := dbtx.IDOf(space)
		r.Space = &s
	}
	return r, nil
}

// Register registers a repository. Without a space it is its registrar's.
func (s *Sources) Register(ctx context.Context, n sources.NewRepository) (sources.Repository, error) {
	name, err := sources.Line("name", n.Name, sources.MaxName, true)
	if err != nil {
		return sources.Repository{}, err
	}
	if !sources.FacetName.MatchString(n.Provider) || len(n.Provider) > 200 {
		return sources.Repository{}, fmt.Errorf("the provider %q is not a facet's name: %w", n.Provider, api.ErrInvalid)
	}
	locator, err := sources.Line("locator", n.Locator, sources.MaxLocator, true)
	if err != nil {
		return sources.Repository{}, err
	}
	desc, err := sources.Text("description", n.Description)
	if err != nil {
		return sources.Repository{}, err
	}
	if n.Space != nil {
		var one int
		err := s.q(ctx).QueryRowContext(ctx, "SELECT 1 FROM spaces WHERE id = ?", n.Space[:]).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return sources.Repository{}, fmt.Errorf("no such space: %w", api.ErrNotFound)
		}
		if err != nil {
			return sources.Repository{}, err
		}
	}
	id := ids.New()
	uri := sources.RepositoryURI(id)
	acc := s.o.Platform.Access()
	if n.Space != nil {
		err = acc.SetParent(ctx, uri, spaceURI(*n.Space))
	} else {
		err = acc.SetOwner(ctx, uri, n.By)
	}
	if err != nil {
		return sources.Repository{}, err
	}
	created := dbtx.Now()
	if _, err := s.q(ctx).ExecContext(ctx, `INSERT INTO repositories (id, name, space_id, provider, locator, description, created_at, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id[:], name, spaceArg(n.Space), n.Provider, locator, desc, created, n.By); err != nil {
		_ = acc.Forget(context.WithoutCancel(ctx), uri)
		if isUnique(err) {
			return sources.Repository{}, fmt.Errorf("%s already holds a registered repository at %q: %w", n.Provider, locator, api.ErrExists)
		}
		return sources.Repository{}, err
	}
	r, err := s.Repository(ctx, id)
	if err != nil {
		return sources.Repository{}, err
	}
	s.indexRepo(ctx, r)
	if n.Space != nil {
		if _, err := s.AddSource(ctx, sources.NewSource{Space: *n.Space, Kind: sources.KindRepository, Repository: &id, By: n.By}); err != nil &&
			!errors.Is(err, api.ErrExists) {
			s.log.Warn("a registered repository is not among its space's sources", "repository", ids.Hex(id), "err", err)
		}
	}
	return r, nil
}

func spaceArg(space *[16]byte) any {
	if space == nil {
		return nil
	}
	return space[:]
}

func idArg(id *[16]byte) any {
	if id == nil {
		return nil
	}
	return id[:]
}

// Repository is a registered repository.
func (s *Sources) Repository(ctx context.Context, id [16]byte) (sources.Repository, error) {
	return scanRepo(s.q(ctx).QueryRowContext(ctx, "SELECT "+repoColumns+" FROM repositories WHERE id = ?", id[:]))
}

// Repositories are the registered repositories, by name.
func (s *Sources) Repositories(ctx context.Context, spaces [][16]byte) ([]sources.Repository, error) {
	query := "SELECT " + repoColumns + " FROM repositories"
	args := []any{}
	if len(spaces) > 0 {
		query += " WHERE space_id IN (" + dbtx.In(len(spaces)) + ")"
		for _, space := range spaces {
			args = append(args, space[:])
		}
	}
	query += " ORDER BY lower(name), id LIMIT ?"
	args = append(args, sources.MaxRepoListing)
	rows, err := s.q(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sources.Repository{}
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateRepository changes a repository's name, description or locator.
func (s *Sources) UpdateRepository(ctx context.Context, id [16]byte, ch sources.RepoChange) (sources.Repository, error) {
	r, err := s.Repository(ctx, id)
	if err != nil {
		return r, err
	}
	if ch.Name != nil {
		if r.Name, err = sources.Line("name", *ch.Name, sources.MaxName, true); err != nil {
			return r, err
		}
	}
	if ch.Description != nil {
		if r.Description, err = sources.Text("description", *ch.Description); err != nil {
			return r, err
		}
	}
	if ch.Locator != nil {
		if r.Locator, err = sources.Line("locator", *ch.Locator, sources.MaxLocator, true); err != nil {
			return r, err
		}
	}
	if _, err := s.q(ctx).ExecContext(ctx, "UPDATE repositories SET name = ?, description = ?, locator = ? WHERE id = ?",
		r.Name, r.Description, r.Locator, id[:]); err != nil {
		if isUnique(err) {
			return r, fmt.Errorf("%s already holds a registered repository at %q: %w", r.Provider, r.Locator, api.ErrExists)
		}
		return r, err
	}
	s.indexRepo(ctx, r)
	return r, nil
}

// RemoveRepository forgets a repository with everything kept about it.
func (s *Sources) RemoveRepository(ctx context.Context, id [16]byte) error {
	rows, err := s.q(ctx).QueryContext(ctx, "SELECT id FROM change_requests WHERE repository = ?", id[:])
	if err != nil {
		return err
	}
	var changes [][16]byte
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			rows.Close()
			return err
		}
		changes = append(changes, dbtx.IDOf(b))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	tag, err := s.q(ctx).ExecContext(ctx, "DELETE FROM repositories WHERE id = ?", id[:])
	if err != nil {
		return err
	}
	if n, _ := tag.RowsAffected(); n == 0 {
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	for _, c := range changes {
		s.unindex(ctx, sources.ChangeURI(c))
	}
	s.unindex(ctx, sources.RepositoryURI(id))
	return s.o.Platform.Access().Forget(ctx, sources.RepositoryURI(id))
}

// ---- the index

func (s *Sources) indexRepo(ctx context.Context, r sources.Repository) {
	if s.o.Entities == nil {
		return
	}
	rec := entities.Record{URI: r.URI(), Title: r.Name, Subtitle: r.Description, Icon: "repository", Space: r.Space,
		SearchText: r.Description}
	if r.Space == nil {
		rec.Owner = r.CreatedBy
	}
	if _, err := s.o.Entities.Register(context.WithoutCancel(ctx), "", rec); err != nil {
		s.log.Warn("cannot index a repository", "repository", r.URI(), "err", err)
	}
}

func (s *Sources) unindex(ctx context.Context, uri string) {
	if s.o.Entities == nil {
		return
	}
	if _, err := s.o.Entities.Remove(ctx, "", uri); err != nil {
		s.log.Warn("cannot take an entity out of the index", "uri", uri, "err", err)
	}
}

// ---- spaces' sources

const sourceColumns = "id, space_id, kind, coalesce(label, ''), repository_id, coalesce(facet, ''), coalesce(path, ''), coalesce(uri, ''), position, created_at, created_by"

func scanSource(row scanner) (sources.Source, error) {
	var x sources.Source
	var id, space, repo []byte
	var created int64
	if err := row.Scan(&id, &space, &x.Kind, &x.Label, &repo, &x.Facet, &x.Path, &x.URI, &x.Position, &created, &x.CreatedBy); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return x, fmt.Errorf("no such source: %w", api.ErrNotFound)
		}
		return x, err
	}
	x.ID, x.Space, x.CreatedAt = dbtx.IDOf(id), dbtx.IDOf(space), dbtx.At(created)
	if repo != nil {
		r := dbtx.IDOf(repo)
		x.Repository = &r
	}
	return x, nil
}

// AddSource adds a source at the end of its space's list.
func (s *Sources) AddSource(ctx context.Context, n sources.NewSource) (sources.Source, error) {
	n, err := n.Check()
	if err != nil {
		return sources.Source{}, err
	}
	id := ids.New()
	err = dbtx.Begin(ctx, s.o.DB, func(ctx context.Context, tx *sql.Tx) error {
		var one int
		err := tx.QueryRowContext(ctx, "SELECT 1 FROM spaces WHERE id = ?", n.Space[:]).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("no such space: %w", api.ErrNotFound)
		}
		if err != nil {
			return err
		}
		var count, next int
		if err := tx.QueryRowContext(ctx, "SELECT count(*), coalesce(max(position) + 1, 0) FROM space_sources WHERE space_id = ?",
			n.Space[:]).Scan(&count, &next); err != nil {
			return err
		}
		if count >= sources.MaxSources {
			return fmt.Errorf("a space holds at most %d sources: %w", sources.MaxSources, api.ErrInvalid)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO space_sources (id, space_id, kind, label, repository_id, facet, path, uri, position, created_at, created_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id[:], n.Space[:], n.Kind, nullable(n.Label), idArg(n.Repository), nullable(n.Facet),
			nullable(n.Path), nullable(n.URI), next, dbtx.Now(), n.By)
		switch {
		case isUnique(err):
			return fmt.Errorf("the space holds this %s already: %w", n.Kind, api.ErrExists)
		case isForeignKey(err):
			return fmt.Errorf("the %s is gone: %w", n.Kind, api.ErrNotFound)
		}
		return err
	})
	if err != nil {
		return sources.Source{}, err
	}
	return s.SpaceSource(ctx, id)
}

// SpaceSource is one source.
func (s *Sources) SpaceSource(ctx context.Context, id [16]byte) (sources.Source, error) {
	return scanSource(s.q(ctx).QueryRowContext(ctx, "SELECT "+sourceColumns+" FROM space_sources WHERE id = ?", id[:]))
}

// SpaceSources are a space's sources, in its order.
func (s *Sources) SpaceSources(ctx context.Context, space [16]byte) ([]sources.Source, error) {
	rows, err := s.q(ctx).QueryContext(ctx, "SELECT "+sourceColumns+` FROM space_sources WHERE space_id = ?
		ORDER BY position, created_at, id`, space[:])
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sources.Source{}
	for rows.Next() {
		x, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// UpdateSource relabels a source or moves it to a place in its space's list.
func (s *Sources) UpdateSource(ctx context.Context, id [16]byte, label *string, position *int) (sources.Source, error) {
	if label != nil {
		l, err := sources.Line("label", *label, sources.MaxName, false)
		if err != nil {
			return sources.Source{}, err
		}
		label = &l
	}
	err := dbtx.Begin(ctx, s.o.DB, func(ctx context.Context, tx *sql.Tx) error {
		x, err := scanSource(tx.QueryRowContext(ctx, "SELECT "+sourceColumns+" FROM space_sources WHERE id = ?", id[:]))
		if err != nil {
			return err
		}
		if label != nil {
			if _, err := tx.ExecContext(ctx, "UPDATE space_sources SET label = nullif(?, '') WHERE id = ?", *label, id[:]); err != nil {
				return err
			}
		}
		if position == nil {
			return nil
		}
		rows, err := tx.QueryContext(ctx, "SELECT id FROM space_sources WHERE space_id = ? ORDER BY position, created_at, id", x.Space[:])
		if err != nil {
			return err
		}
		var order [][16]byte
		for rows.Next() {
			var b []byte
			if err := rows.Scan(&b); err != nil {
				rows.Close()
				return err
			}
			order = append(order, dbtx.IDOf(b))
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		order = slices.DeleteFunc(order, func(o [16]byte) bool { return o == id })
		at := min(max(*position, 0), len(order))
		order = slices.Insert(order, at, id)
		for i, o := range order {
			if _, err := tx.ExecContext(ctx, "UPDATE space_sources SET position = ? WHERE id = ?", i, o[:]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return sources.Source{}, err
	}
	return s.SpaceSource(ctx, id)
}

// RemoveSource takes a source out of its space; one that is gone is fine.
func (s *Sources) RemoveSource(ctx context.Context, id [16]byte) error {
	_, err := s.q(ctx).ExecContext(ctx, "DELETE FROM space_sources WHERE id = ?", id[:])
	return err
}
