package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// View is a saved filter of a space's issues.
type View struct {
	ID        [16]byte
	Space     [16]byte
	Owner     string
	Shared    bool
	Name      string
	Filter    Filter // its Spaces are left empty
	Sort      string
	Display   api.Values
	UpdatedAt time.Time
}

// storedFilter is a filter as a view keeps it, in JSON.
type storedFilter struct {
	States     []string `json:"states,omitempty"`
	Categories []string `json:"categories,omitempty"`
	Priorities []int    `json:"priorities,omitempty"`
	Assignees  []string `json:"assignees,omitempty"`
	Labels     []string `json:"labels,omitempty"`
	Cycles     []string `json:"cycles,omitempty"`
	Parent     string   `json:"parent,omitempty"`
	Text       string   `json:"text,omitempty"`
}

func hexes(list [][16]byte) []string {
	out := make([]string, len(list))
	for n, id := range list {
		out[n] = ids.Hex(id)
	}
	return out
}

func unhex(list []string) [][16]byte {
	out := make([][16]byte, 0, len(list))
	for _, h := range list {
		if id, ok := ids.Parse(h); ok {
			out = append(out, id)
		}
	}
	return out
}

func filterJSON(f Filter) (any, error) {
	sf := storedFilter{States: f.States, Categories: f.Categories, Priorities: f.Priorities, Assignees: f.Assignees,
		Labels: hexes(f.Labels), Cycles: hexes(f.Cycles), Text: f.Text}
	if f.Parent != nil {
		sf.Parent = ids.Hex(*f.Parent)
	}
	b, err := json.Marshal(sf)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func filterOf(v any) (Filter, error) {
	var sf storedFilter
	b, err := json.Marshal(v)
	if err != nil {
		return Filter{}, err
	}
	if err := json.Unmarshal(b, &sf); err != nil {
		return Filter{}, err
	}
	f := Filter{States: sf.States, Categories: sf.Categories, Priorities: sf.Priorities, Assignees: sf.Assignees,
		Labels: unhex(sf.Labels), Cycles: unhex(sf.Cycles), Text: sf.Text}
	if p, ok := ids.Parse(sf.Parent); ok {
		f.Parent = &p
	}
	return f, nil
}

func viewOf(r data.Row) (View, error) {
	v := View{ID: r.ID, Owner: str(r.Values["owner"]), Shared: boolOf(r.Values["shared"]), Name: str(r.Values["name"]),
		Sort: str(r.Values["sort"]), Display: api.Values{}, UpdatedAt: r.CreatedAt.UTC()}
	if r.Space != nil {
		v.Space = *r.Space
	}
	if r.UpdatedAt != nil {
		v.UpdatedAt = r.UpdatedAt.UTC()
	}
	f, err := filterOf(r.Values["filter"])
	if err != nil {
		return v, err
	}
	v.Filter = f
	if d, ok := r.Values["display"].(api.Values); ok && d != nil {
		v.Display = d
	}
	return v, nil
}

func boolOf(v any) bool {
	b, _ := v.(bool)
	return b
}

// Views are a space's shared views and a person's own, by name.
func (s *Issues) Views(ctx context.Context, space [16]byte, owner string) ([]View, error) {
	p, err := s.o.Data.Find(ctx, actor, data.Query{Collection: viewsRef, Spaces: [][16]byte{space},
		Where: map[string]any{"or": []any{map[string]any{"shared": true}, map[string]any{"owner": owner}}}})
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(p.Rows))
	for _, r := range p.Rows {
		v, err := viewOf(r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b View) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(string(a.ID[:]), string(b.ID[:]))
	})
	return out, nil
}

// GetView is one view.
func (s *Issues) GetView(ctx context.Context, id [16]byte) (View, error) {
	rows, err := s.o.Data.Get(ctx, actor, viewsRef, [][16]byte{id}, false)
	if err != nil {
		return View{}, err
	}
	if len(rows) == 0 {
		return View{}, fmt.Errorf("no such view: %w", api.ErrNotFound)
	}
	return viewOf(rows[0])
}

// SaveView saves a view: a new one when its id is zero. The caller checked
// who may.
func (s *Issues) SaveView(ctx context.Context, v View) (View, error) {
	name, err := checkName("view", v.Name)
	if err != nil {
		return View{}, err
	}
	if err := v.Filter.Check(); err != nil {
		return View{}, err
	}
	if v.Sort != "" && !slices.Contains(Sorts, v.Sort) {
		return View{}, fmt.Errorf("no such order %q: %w", v.Sort, api.ErrInvalid)
	}
	filter, err := filterJSON(v.Filter)
	if err != nil {
		return View{}, err
	}
	if v.Display == nil {
		v.Display = api.Values{}
	}
	if _, err := s.SpaceOf(ctx, v.Space); err != nil {
		return View{}, err
	}
	if v.ID == ([16]byte{}) {
		space := v.Space
		r, err := s.o.Data.Insert(ctx, actor, data.Insert{Collection: viewsRef, Space: &space, Values: api.Values{
			"owner": v.Owner, "shared": v.Shared, "name": name, "filter": filter, "sort": v.Sort, "display": v.Display}}, "")
		if err != nil {
			return View{}, err
		}
		return viewOf(r)
	}
	r, err := s.o.Data.Update(ctx, actor, data.Update{Collection: viewsRef, ID: v.ID, Patch: api.Values{
		"shared": v.Shared, "name": name, "filter": filter, "sort": v.Sort, "display": v.Display}}, "")
	if err != nil {
		return View{}, err
	}
	return viewOf(r)
}

// DeleteView deletes a view. It reports whether there was one.
func (s *Issues) DeleteView(ctx context.Context, id [16]byte) (bool, error) {
	if _, err := s.o.Data.Delete(ctx, actor, data.Delete{Collection: viewsRef, ID: id}); err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
