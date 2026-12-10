package issues

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// Label is a label of a space's issues.
type Label struct {
	ID          [16]byte
	Space       [16]byte
	Name        string
	Color       string
	Description string
}

func labelOf(r data.Row) Label {
	l := Label{ID: r.ID, Name: str(r.Values["name"]), Color: str(r.Values["color"]), Description: str(r.Values["description"])}
	if r.Space != nil {
		l.Space = *r.Space
	}
	return l
}

func labelErr(err error) error {
	if errors.Is(err, api.ErrExists) {
		return fmt.Errorf("the space has a label of that name: %w", api.ErrExists)
	}
	return err
}

func checkName(what, n string) (string, error) {
	n = strings.TrimSpace(n)
	if n == "" || len(n) > 100 {
		return "", fmt.Errorf("a %s's name is 1 to 100 bytes: %w", what, api.ErrInvalid)
	}
	return n, nil
}

// Labels are a space's labels, by name.
func (s *Issues) Labels(ctx context.Context, space [16]byte) ([]Label, error) {
	p, err := s.o.Data.Find(ctx, actor, data.Query{Collection: labelsRef, Spaces: [][16]byte{space}})
	if err != nil {
		return nil, err
	}
	out := make([]Label, len(p.Rows))
	for i, r := range p.Rows {
		out[i] = labelOf(r)
	}
	slices.SortFunc(out, func(a, b Label) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(string(a.ID[:]), string(b.ID[:]))
	})
	return out, nil
}

// GetLabel is one label.
func (s *Issues) GetLabel(ctx context.Context, id [16]byte) (Label, error) {
	rows, err := s.o.Data.Get(ctx, actor, labelsRef, [][16]byte{id}, false)
	if err != nil {
		return Label{}, err
	}
	if len(rows) == 0 {
		return Label{}, fmt.Errorf("no such label: %w", api.ErrNotFound)
	}
	return labelOf(rows[0]), nil
}

// CreateLabel makes a label in a space with a key.
func (s *Issues) CreateLabel(ctx context.Context, l Label) (Label, error) {
	name, err := checkName("label", l.Name)
	if err != nil {
		return Label{}, err
	}
	if _, err := s.SpaceOf(ctx, l.Space); err != nil {
		return Label{}, err
	}
	space := l.Space
	r, err := s.o.Data.Insert(ctx, actor, data.Insert{Collection: labelsRef, Space: &space, Values: api.Values{
		"name": name, "color": l.Color, "description": l.Description}}, "")
	if err != nil {
		return Label{}, labelErr(err)
	}
	return labelOf(r), nil
}

// LabelChange is changes to a label; nil fields stay.
type LabelChange struct {
	Name, Color, Description *string
}

// UpdateLabel changes a label.
func (s *Issues) UpdateLabel(ctx context.Context, id [16]byte, ch LabelChange) (Label, error) {
	patch := api.Values{}
	if ch.Name != nil {
		n, err := checkName("label", *ch.Name)
		if err != nil {
			return Label{}, err
		}
		patch["name"] = n
	}
	if ch.Color != nil {
		patch["color"] = *ch.Color
	}
	if ch.Description != nil {
		patch["description"] = *ch.Description
	}
	if len(patch) == 0 {
		return s.GetLabel(ctx, id)
	}
	r, err := s.o.Data.Update(ctx, actor, data.Update{Collection: labelsRef, ID: id, Patch: patch}, "")
	if err != nil {
		return Label{}, labelErr(err)
	}
	return labelOf(r), nil
}

// DeleteLabel deletes a label and takes it off its issues. It reports
// whether there was one.
func (s *Issues) DeleteLabel(ctx context.Context, id [16]byte, by string) (bool, error) {
	l, err := s.GetLabel(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var touched [][16]byte
	if err := s.all(ctx, data.Query{Collection: issuesRef, Spaces: [][16]byte{l.Space},
		Where: map[string]any{"labels": map[string]any{"contains": LabelURI(id)}}}, func(r data.Row) error {
		touched = append(touched, r.ID)
		return nil
	}); err != nil {
		return false, err
	}
	for start := 0; start < len(touched); start += 400 {
		end := min(start+400, len(touched))
		ops := make([]data.Op, 0, (end-start)*2)
		for _, issue := range touched[start:end] {
			up := data.Update{Collection: issuesRef, ID: issue,
				Ops: []data.FieldOp{{Field: "labels", Op: "removeValue", Value: LabelURI(id)}}}
			ops = append(ops, data.Op{Update: &up}, activityOp(l.Space, issue, by, "labels", idsValue([][16]byte{id}), nil))
		}
		if _, err := s.o.Data.Batch(ctx, actorFor(by), ops, ""); err != nil {
			return false, err
		}
	}
	del := data.Delete{Collection: labelsRef, ID: id}
	if _, err := s.o.Data.Batch(ctx, actorFor(by), []data.Op{{Delete: &del}}, ""); err != nil {
		return false, err
	}
	return true, nil
}

// ---- cycles

// Cycle is a span of time a space plans issues for, from Starts to the
// day before Ends.
type Cycle struct {
	ID        [16]byte
	Space     [16]byte
	Number    int
	Name      string
	Starts    string
	Ends      string
	Issues    int
	Completed int
}

func cycleOf(r data.Row) Cycle {
	c := Cycle{ID: r.ID, Number: intOf(r.Values["number"]), Name: str(r.Values["name"]),
		Starts: str(r.Values["starts"]), Ends: str(r.Values["ends"])}
	if r.Space != nil {
		c.Space = *r.Space
	}
	return c
}

func checkSpan(starts, ends string) error {
	if err := CheckDate("the first day", starts); err != nil {
		return err
	}
	if err := CheckDate("the end", ends); err != nil {
		return err
	}
	if ends <= starts {
		return fmt.Errorf("a cycle ends after it starts: %w", api.ErrInvalid)
	}
	return nil
}

// cycleCounts are the issues in each cycle, and how many are completed.
func (s *Issues) cycleCounts(ctx context.Context, space [16]byte, ids [][16]byte) (map[[16]byte][2]int, error) {
	out := map[[16]byte][2]int{}
	if len(ids) == 0 {
		return out, nil
	}
	groups, err := s.o.Data.Aggregate(ctx, actor, data.Aggregate{Collection: issuesRef, Spaces: [][16]byte{space},
		Where:    map[string]any{"cycle": map[string]any{"in": refIDs(ids, "cycle")}},
		GroupBy:  []string{"cycle", "category"},
		Measures: []data.Measure{{Op: "count", As: "n"}}})
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		id := refID("cycle", str(g.Group["cycle"]))
		if id == nil {
			continue
		}
		n := intOf(g.Values["n"])
		counts := out[*id]
		counts[0] += n
		if str(g.Group["category"]) == CategoryCompleted {
			counts[1] += n
		}
		out[*id] = counts
	}
	return out, nil
}

// Cycles are a space's cycles, by number.
func (s *Issues) Cycles(ctx context.Context, space [16]byte) ([]Cycle, error) {
	p, err := s.o.Data.Find(ctx, actor, data.Query{Collection: cyclesRef, Spaces: [][16]byte{space},
		OrderBy: []data.Order{{Field: "number"}}})
	if err != nil {
		return nil, err
	}
	out := make([]Cycle, len(p.Rows))
	ids := make([][16]byte, len(p.Rows))
	for i, r := range p.Rows {
		out[i], ids[i] = cycleOf(r), r.ID
	}
	counts, err := s.cycleCounts(ctx, space, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Issues, out[i].Completed = counts[out[i].ID][0], counts[out[i].ID][1]
	}
	return out, nil
}

// GetCycle is one cycle.
func (s *Issues) GetCycle(ctx context.Context, id [16]byte) (Cycle, error) {
	rows, err := s.o.Data.Get(ctx, actor, cyclesRef, [][16]byte{id}, false)
	if err != nil {
		return Cycle{}, err
	}
	if len(rows) == 0 {
		return Cycle{}, fmt.Errorf("no such cycle: %w", api.ErrNotFound)
	}
	c := cycleOf(rows[0])
	counts, err := s.cycleCounts(ctx, c.Space, [][16]byte{id})
	if err != nil {
		return c, err
	}
	c.Issues, c.Completed = counts[id][0], counts[id][1]
	return c, nil
}

// CreateCycle makes a cycle, numbered in its space.
func (s *Issues) CreateCycle(ctx context.Context, c Cycle) (Cycle, error) {
	if err := checkSpan(c.Starts, c.Ends); err != nil {
		return Cycle{}, err
	}
	if _, err := s.SpaceOf(ctx, c.Space); err != nil {
		return Cycle{}, err
	}
	space := c.Space
	r, err := s.o.Data.Insert(ctx, actor, data.Insert{Collection: cyclesRef, Space: &space, Values: api.Values{
		"name": strings.TrimSpace(c.Name), "starts": c.Starts, "ends": c.Ends}}, "")
	if err != nil {
		return Cycle{}, err
	}
	return s.GetCycle(ctx, r.ID)
}

// CycleChange is changes to a cycle; nil fields stay.
type CycleChange struct {
	Name, Starts, Ends *string
}

// UpdateCycle changes a cycle.
func (s *Issues) UpdateCycle(ctx context.Context, id [16]byte, ch CycleChange) (Cycle, error) {
	c, err := s.GetCycle(ctx, id)
	if err != nil {
		return c, err
	}
	if ch.Starts != nil {
		c.Starts = *ch.Starts
	}
	if ch.Ends != nil {
		c.Ends = *ch.Ends
	}
	if ch.Name != nil {
		c.Name = strings.TrimSpace(*ch.Name)
	}
	if err := checkSpan(c.Starts, c.Ends); err != nil {
		return Cycle{}, err
	}
	if _, err := s.o.Data.Update(ctx, actor, data.Update{Collection: cyclesRef, ID: id, Patch: api.Values{
		"name": c.Name, "starts": c.Starts, "ends": c.Ends}}, ""); err != nil {
		return Cycle{}, err
	}
	return s.GetCycle(ctx, id)
}

// DeleteCycle deletes a cycle; its issues keep going without one. It
// reports whether there was one.
func (s *Issues) DeleteCycle(ctx context.Context, id [16]byte, by string) (bool, error) {
	c, err := s.GetCycle(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var touched [][16]byte
	if err := s.all(ctx, data.Query{Collection: issuesRef, Spaces: [][16]byte{c.Space},
		Where: map[string]any{"cycle": CycleURI(id)}}, func(r data.Row) error {
		touched = append(touched, r.ID)
		return nil
	}); err != nil {
		return false, err
	}
	for start := 0; start < len(touched); start += 450 {
		end := min(start+450, len(touched))
		ops := make([]data.Op, 0, end-start)
		for _, issue := range touched[start:end] {
			ops = append(ops, activityOp(c.Space, issue, by, "cycle", ids.Hex(id), nil))
		}
		if _, err := s.o.Data.Batch(ctx, actorFor(by), ops, ""); err != nil {
			return false, err
		}
	}
	del := data.Delete{Collection: cyclesRef, ID: id}
	if _, err := s.o.Data.Batch(ctx, actorFor(by), []data.Op{{Delete: &del}}, ""); err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
