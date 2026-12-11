package data

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

// manageSpace finds a space the actor may manage: one they may not view is
// not found.
func (d *Data) manageSpace(ctx context.Context, a api.Actor, id [16]byte) error {
	s, err := d.Space(ctx, a, data.SpaceRef{ID: &id})
	if err != nil {
		return err
	}
	if s.Level < api.LevelManage {
		return fmt.Errorf("linking to or from a space needs manage on %s: %w", SpaceURI(id), api.ErrDenied)
	}
	return nil
}

// LinkSpace links a resource to a space, or changes the label of its link;
// it needs manage on the space.
func (d *Data) LinkSpace(ctx context.Context, a api.Actor, n data.NewLink) (data.Link, error) {
	n, err := data.CheckLink(n)
	if err != nil {
		return data.Link{}, err
	}
	if err := d.manageSpace(ctx, a, n.Space); err != nil {
		return data.Link{}, err
	}
	w, err := d.resolve(ctx, a, "")
	if err != nil {
		return data.Link{}, err
	}
	rows, err := dbtx.On(ctx, d.o.Pool).QueryContext(ctx, `INSERT INTO space_links (space_id, uri, label, created_by) VALUES ($1, $2, $3, $4)
		ON CONFLICT (space_id, uri) DO UPDATE SET label = EXCLUDED.label
		RETURNING space_id, uri, label, created_by, created_at`, n.Space, n.URI, n.Label, w.by())
	if err != nil {
		return data.Link{}, err
	}
	ls, err := scanLinks(rows)
	if err != nil {
		return data.Link{}, err
	}
	return ls[0], nil
}

// UnlinkSpace takes a link away; one that is not there is done. It needs
// manage on the space.
func (d *Data) UnlinkSpace(ctx context.Context, a api.Actor, space [16]byte, uri string) error {
	if _, err := data.CheckLink(data.NewLink{Space: space, URI: uri}); err != nil {
		return err
	}
	if err := d.manageSpace(ctx, a, space); err != nil {
		return err
	}
	_, err := dbtx.On(ctx, d.o.Pool).ExecContext(ctx, "DELETE FROM space_links WHERE space_id = $1 AND uri = $2", space, uri)
	return err
}

// ForgetLinks drops the links to a resource that is gone, in every space.
func (d *Data) ForgetLinks(ctx context.Context, uri string) error {
	_, err := dbtx.On(ctx, d.o.Pool).ExecContext(ctx, "DELETE FROM space_links WHERE uri = $1", uri)
	return err
}

// SpaceLinks answers the links of a space the actor may view, or of a
// resource in the spaces they may view.
func (d *Data) SpaceLinks(ctx context.Context, a api.Actor, q data.LinkQuery) (data.LinkPage, error) {
	q, err := data.CheckLinkQuery(q)
	if err != nil {
		return data.LinkPage{}, err
	}
	w, err := d.resolve(ctx, a, "")
	if err != nil {
		return data.LinkPage{}, err
	}
	var visible func([]data.Link) ([]data.Link, error)
	if q.Space != nil {
		// A space the actor may not view is not found.
		if _, err := d.Space(ctx, a, data.SpaceRef{ID: q.Space}); err != nil {
			return data.LinkPage{}, err
		}
	} else {
		visible = func(ls []data.Link) ([]data.Link, error) {
			ids := make([][16]byte, len(ls))
			for i, l := range ls {
				ids[i] = l.Space
			}
			ok, err := d.spacesAt(ctx, w, ids, api.LevelView)
			if err != nil {
				return nil, err
			}
			seen := map[[16]byte]bool{}
			for _, id := range ok {
				seen[id] = true
			}
			var out []data.Link
			for _, l := range ls {
				if seen[l.Space] {
					out = append(out, l)
				}
			}
			return out, nil
		}
	}
	return data.PageLinks(q, func(after *data.LinkPos, n int) ([]data.Link, error) {
		var where []string
		var args []any
		arg := func(v any) string {
			args = append(args, v)
			return "$" + strconv.Itoa(len(args))
		}
		if q.Space != nil {
			where = append(where, "space_id = "+arg(*q.Space))
		}
		if q.URI != "" {
			where = append(where, "uri = "+arg(q.URI))
		}
		if q.Scheme != "" {
			prefix := q.Scheme + "://"
			where = append(where, "substr(uri, 1, "+strconv.Itoa(len(prefix))+") = "+arg(prefix))
		}
		if after != nil {
			where = append(where, "(space_id, uri) > ("+arg(after.Space)+", "+arg(after.URI)+")")
		}
		rows, err := dbtx.On(ctx, d.o.Pool).QueryContext(ctx, "SELECT "+linkCols+" FROM space_links WHERE "+strings.Join(where, " AND ")+
			" ORDER BY space_id, uri LIMIT "+strconv.Itoa(n), args...)
		if err != nil {
			return nil, err
		}
		return scanLinks(rows)
	}, visible)
}

const linkCols = "space_id, uri, label, created_by, created_at"

func scanLinks(rows *sql.Rows) ([]data.Link, error) {
	defer rows.Close()
	var out []data.Link
	for rows.Next() {
		var l data.Link
		var space []byte
		var created int64
		if err := rows.Scan(&space, &l.URI, &l.Label, &l.CreatedBy, &created); err != nil {
			return nil, err
		}
		l.Space, l.CreatedAt = idOf(space), time.UnixMicro(created).UTC()
		out = append(out, l)
	}
	return out, rows.Err()
}
