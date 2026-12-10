package issues

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
)

// NoOne in a filter's assignees matches issues assigned to no one.
const NoOne = "none"

// Filter selects issues. Each list that is not empty must match; an
// empty one matches all.
type Filter struct {
	// Spaces are where to look; the caller has narrowed them to those the
	// actor may view. Empty matches nothing.
	Spaces     [][16]byte
	States     []string
	Categories []string
	Priorities []int
	Assignees  []string // people, or NoOne
	Labels     [][16]byte
	Cycles     [][16]byte
	Parent     *[16]byte
	Text       string
	// IDs, when set, are the only issues that may match.
	IDs [][16]byte
}

// Sorts.
const (
	SortManual   = "manual"
	SortCreated  = "created"
	SortUpdated  = "updated"
	SortPriority = "priority"
	SortDue      = "due"
)

// Sorts are the orders a list takes.
var Sorts = []string{SortManual, SortCreated, SortUpdated, SortPriority, SortDue}

// Query is a page of issues to list.
type Query struct {
	Filter Filter
	Sort   string
	Limit  int
	After  string // a cursor of the page before
}

// DefaultLimit and MaxLimit bound a page.
const (
	DefaultLimit = 50
	MaxLimit     = WatchLimit
)

// cursor is a position in a list: the sort, and the store's next cursor.
type cursor struct {
	Sort string `json:"s"`
	Next string `json:"n"`
}

func (c cursor) String() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func parseCursor(s, sort string) (cursor, error) {
	c := cursor{Sort: sort}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil || c.Sort != sort {
		return c, fmt.Errorf("not a cursor of this list: %w", api.ErrInvalid)
	}
	return c, nil
}

// where is the data filter of a filter, without its text, which search
// carries.
func (f Filter) where() any {
	conds := []any{}
	if len(f.IDs) > 0 {
		ids := make([]any, len(f.IDs))
		for i, id := range f.IDs {
			ids[i] = idText(id)
		}
		conds = append(conds, map[string]any{"id": map[string]any{"in": ids}})
	}
	if len(f.States) > 0 {
		conds = append(conds, map[string]any{"state": map[string]any{"in": stringsOf(f.States)}})
	}
	if len(f.Categories) > 0 {
		conds = append(conds, map[string]any{"category": map[string]any{"in": stringsOf(f.Categories)}})
	}
	if len(f.Priorities) > 0 {
		prios := make([]any, len(f.Priorities))
		for i, p := range f.Priorities {
			prios[i] = int64(p)
		}
		conds = append(conds, map[string]any{"priority": map[string]any{"in": prios}})
	}
	if len(f.Assignees) > 0 {
		or := []any{}
		none := false
		for _, p := range f.Assignees {
			if p == NoOne {
				none = true
				continue
			}
			or = append(or, map[string]any{"assignees": map[string]any{"contains": userRef(p)}})
		}
		if none {
			or = append(or, map[string]any{"hasAssignee": false})
		}
		conds = append(conds, map[string]any{"or": or})
	}
	if len(f.Labels) > 0 {
		or := []any{}
		for _, id := range f.Labels {
			or = append(or, map[string]any{"labels": map[string]any{"contains": LabelURI(id)}})
		}
		conds = append(conds, map[string]any{"or": or})
	}
	if len(f.Cycles) > 0 {
		conds = append(conds, map[string]any{"cycle": map[string]any{"in": refIDs(f.Cycles, "cycle")}})
	}
	if f.Parent != nil {
		conds = append(conds, map[string]any{"parent": URI(*f.Parent)})
	}
	switch len(conds) {
	case 0:
		return nil
	case 1:
		return conds[0]
	}
	return map[string]any{"and": conds}
}

func stringsOf(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

// Check checks what a filter names.
func (f Filter) Check() error {
	for _, c := range f.Categories {
		if !slices.Contains(Categories, c) {
			return fmt.Errorf("no such category %q: %w", c, api.ErrInvalid)
		}
	}
	for _, p := range f.Priorities {
		if p < 0 || p >= len(Priorities) {
			return fmt.Errorf("no such priority: %w", api.ErrInvalid)
		}
	}
	for _, p := range f.Assignees {
		if p != NoOne && !strings.HasPrefix(p, "user:") {
			return fmt.Errorf("an assignee to filter by is a person or none, not %q: %w", p, api.ErrInvalid)
		}
	}
	if len(f.Text) > 200 {
		return fmt.Errorf("the words to match are at most 200 bytes: %w", api.ErrInvalid)
	}
	return nil
}

// List is a page of the issues that match, in an order; next is the
// cursor of the next page, or "" on the last.
func (s *Issues) List(ctx context.Context, q Query) ([]Issue, string, error) {
	if err := q.Filter.Check(); err != nil {
		return nil, "", err
	}
	if q.Sort == "" {
		q.Sort = SortManual
	}
	if !slices.Contains(Sorts, q.Sort) {
		return nil, "", fmt.Errorf("no such order %q: %w", q.Sort, api.ErrInvalid)
	}
	if q.Limit <= 0 {
		q.Limit = DefaultLimit
	}
	q.Limit = min(q.Limit, MaxLimit)
	if len(q.Filter.Spaces) == 0 {
		return []Issue{}, "", nil
	}
	after := ""
	if q.After != "" {
		c, err := parseCursor(q.After, q.Sort)
		if err != nil {
			return nil, "", err
		}
		after = c.Next
	}
	base := data.Query{Collection: issuesRef, Spaces: q.Filter.Spaces, Where: q.Filter.where(), Search: q.Filter.Text,
		After: after, Limit: q.Limit}
	switch q.Sort {
	case SortManual:
		base.OrderBy = []data.Order{{Field: "rank"}}
	case SortCreated:
		base.OrderBy = []data.Order{{Field: "createdAt", Descending: true}}
	case SortUpdated:
		base.OrderBy = []data.Order{{Field: "updatedAt", Descending: true}}
	case SortPriority:
		base.OrderBy = []data.Order{{Field: "prioritySort"}, {Field: "rank"}}
	case SortDue:
		base.OrderBy = []data.Order{{Field: "dueSort"}, {Field: "rank"}}
	}
	p, err := s.o.Data.Find(ctx, actor, base)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if p.Next != "" {
		next = cursor{Sort: q.Sort, Next: p.Next}.String()
	}
	list, err := s.rowsIssues(ctx, p.Rows)
	if err != nil {
		return nil, "", err
	}
	if err := s.fill(ctx, list); err != nil {
		return nil, "", err
	}
	return list, next, nil
}

// idText is an id as a filter names a row.
func idText(id [16]byte) string {
	const hexd = "0123456789abcdef"
	b := make([]byte, 0, 36)
	for n, x := range id {
		if n == 4 || n == 6 || n == 8 || n == 10 {
			b = append(b, '-')
		}
		b = append(b, hexd[x>>4], hexd[x&15])
	}
	return string(b)
}

// uuidText is an id as Postgres writes a uuid as text.
func uuidText(id [16]byte) string { return idText(id) }
