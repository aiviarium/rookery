// Package issues keeps the issues of spaces with a key, such as projects
// and teams (rookery.issues): numbered by the key (ROOK-12), in workflow
// states from the space's settings, ordered by hand for boards, with
// comments, relations, labels, cycles, saved views and their activity.
//
// It is an app on the platform's collections: issues, labels, cycles, comments,
// relations, views and activity, declared admin so only this app's facet
// reaches them. The app acts as the platform's own trusted work.
//
// The caller (the facet) has checked the actor's level on the space; this
// package keeps the records and their side effects in step: each issue's
// resource issue://<32 hex> sits in its space's, so the space's grants
// reach it and its description document; it is an entity, so it shows in
// search and mentions, with issue://<key> as an alias; and people are
// told of what concerns them through Notify.
package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/settings"
)

// Scheme is the URI scheme of issues.
const Scheme = "issue"

// URI is an issue's resource and entity URI.
func URI(id [16]byte) string { return Scheme + "://" + ids.Hex(id) }

// KeyURI is the alias of an issue's entity by its key.
func KeyURI(key string) string { return Scheme + "://" + key }

// SpaceURI is a space's resource.
func SpaceURI(id [16]byte) string { return "space://" + ids.Hex(id) }

// CycleURI is a cycle's reference.
func CycleURI(id [16]byte) string { return "cycle://" + ids.Hex(id) }

// LabelURI is a label's reference.
func LabelURI(id [16]byte) string { return "label://" + ids.Hex(id) }

// Limits.
const (
	MaxTitle     = 1024
	MaxAssignees = 20
	MaxLabels    = 50
	MaxComment   = 64 << 10
)

// Signals tells of changes by key, as the store's listener hears them.
type Signals interface {
	Signal(ctx context.Context, key string) <-chan struct{}
}

// Options configure New.
type Options struct {
	Data     data.Storage
	Platform api.Facilities
	// Settings resolves a space's workflow; nil gives every space the
	// default workflow.
	Settings *settings.Settings
	// Entities indexes issues; nil leaves them out of search.
	Entities *entities.Entities
	// Documents holds descriptions; nil makes issues without one.
	Documents *documents.Documents
	// Signals wakes watches; nil polls.
	Signals Signals
	// Poll is how often a watch looks for changes without a signal
	// (default 2 s; 200 ms without Signals).
	Poll time.Duration
	Log  *slog.Logger
}

// Issues are the issues on the platform's collections.
type Issues struct {
	o   Options
	log *slog.Logger
}

// New makes the issues and declares the app's collections. It starts
// nothing.
func New(o Options) (*Issues, error) {
	if o.Data == nil || o.Platform == nil {
		return nil, errors.New("issues: the data and the platform are required")
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if err := o.Data.Install(context.Background(), App, Declarations); err != nil {
		return nil, err
	}
	return &Issues{o: o, log: log}, nil
}

// Priorities, as stored: 0 is none, then urgent to low.
var Priorities = []string{"none", "urgent", "high", "medium", "low"}

// prioritySort orders priorities as today's lists did: urgent first, none
// last.
func prioritySort(p int) int64 {
	if p == 0 {
		return int64(len(Priorities))
	}
	return int64(p)
}

// dueSort orders due dates with none last.
func dueSort(d string) string {
	if d == "" {
		return "9999-12-31"
	}
	return d
}

// Issue is an issue's record.
type Issue struct {
	ID          [16]byte
	Space       [16]byte
	SpaceKey    string
	Number      int64
	Title       string
	State       string
	Category    string
	Priority    int
	Estimate    *float64
	Due         string // YYYY-MM-DD, or ""
	Cycle       *[16]byte
	Parent      *[16]byte
	Rank        string
	Description *[16]byte
	Assignees   []string
	Labels      [][16]byte
	Relations   []Relation
	Subscribers []string
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	StartedAt   *time.Time
	CompletedAt *time.Time
	CanceledAt  *time.Time
}

// Key is the issue's key, such as ROOK-12.
func (i Issue) Key() string { return i.SpaceKey + "-" + strconv.FormatInt(i.Number, 10) }

// URI is the issue's URI.
func (i Issue) URI() string { return URI(i.ID) }

// Subscribed reports whether a person is told of the issue's changes.
func (i Issue) Subscribed(principal string) bool { return slices.Contains(i.Subscribers, principal) }

// Get is an issue, with its assignees, labels, relations and subscribers.
func (s *Issues) Get(ctx context.Context, id [16]byte) (Issue, error) {
	rows, err := s.o.Data.Get(ctx, actor, issuesRef, [][16]byte{id}, false)
	if err != nil {
		return Issue{}, err
	}
	if len(rows) == 0 {
		return Issue{}, fmt.Errorf("no such issue: %w", api.ErrNotFound)
	}
	list, err := s.rowsIssues(ctx, rows)
	if err != nil {
		return Issue{}, err
	}
	if err := s.fill(ctx, list); err != nil {
		return Issue{}, err
	}
	return list[0], nil
}

var keyForm = regexp.MustCompile(`^([A-Z][A-Z0-9]{1,9})-([1-9][0-9]{0,17})$`)

// ParseKey splits a key such as ROOK-12.
func ParseKey(key string) (spaceKey string, number int64, ok bool) {
	m := keyForm.FindStringSubmatch(key)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.ParseInt(m[2], 10, 64)
	return m[1], n, err == nil
}

// ByKey is an issue by its key.
func (s *Issues) ByKey(ctx context.Context, key string) (Issue, error) {
	sk, n, ok := ParseKey(key)
	if !ok {
		return Issue{}, fmt.Errorf("%q is not an issue's key, such as ROOK-12: %w", key, api.ErrInvalid)
	}
	spaces, err := s.o.Data.Spaces(ctx, actor)
	if err != nil {
		return Issue{}, err
	}
	var space *[16]byte
	for _, sp := range spaces {
		if sp.Key == sk {
			id := sp.ID
			space = &id
			break
		}
	}
	if space == nil {
		return Issue{}, fmt.Errorf("no issue %s: %w", key, api.ErrNotFound)
	}
	p, err := s.o.Data.Find(ctx, actor, data.Query{Collection: issuesRef, Spaces: [][16]byte{*space},
		Where: map[string]any{"number": n}, Limit: 1})
	if err != nil {
		return Issue{}, err
	}
	if len(p.Rows) == 0 {
		return Issue{}, fmt.Errorf("no issue %s: %w", key, api.ErrNotFound)
	}
	return s.Get(ctx, p.Rows[0].ID)
}

// fill loads the lists of issues: labels in order of their names, and
// relations.
func (s *Issues) fill(ctx context.Context, list []Issue) error {
	if len(list) == 0 {
		return nil
	}
	labels := [][16]byte{}
	for _, i := range list {
		slices.Sort(i.Assignees)
		slices.Sort(i.Subscribers)
		labels = append(labels, i.Labels...)
	}
	labels = uniqueIDs(labels)
	names := map[[16]byte]string{}
	if len(labels) > 0 {
		rows, err := s.o.Data.Get(ctx, actor, labelsRef, labels, false)
		if err != nil {
			return err
		}
		for _, r := range rows {
			names[r.ID] = str(r.Values["name"])
		}
	}
	for n := range list {
		kept := list[n].Labels[:0]
		for _, id := range list[n].Labels {
			if _, ok := names[id]; ok {
				kept = append(kept, id)
			}
		}
		list[n].Labels = kept
		slices.SortFunc(list[n].Labels, func(a, b [16]byte) int {
			if c := strings.Compare(strings.ToLower(names[a]), strings.ToLower(names[b])); c != 0 {
				return c
			}
			return strings.Compare(string(a[:]), string(b[:]))
		})
	}
	return s.fillRelations(ctx, list)
}

// ---- workflow

// Categories of workflow states.
const (
	CategoryBacklog   = "backlog"
	CategoryUnstarted = "unstarted"
	CategoryStarted   = "started"
	CategoryCompleted = "completed"
	CategoryCanceled  = "canceled"
)

// Categories are the categories, in their order.
var Categories = []string{CategoryBacklog, CategoryUnstarted, CategoryStarted, CategoryCompleted, CategoryCanceled}

// State is a state of a space's workflow.
type State struct {
	ID       string
	Name     string
	Category string
	Color    string
}

// StatesKey is the setting, in namespace rookery, that holds a space's
// workflow: a list of {id, name, category, color}.
const StatesKey = "rookery.issues.states"

// DefaultStates is the workflow of a space that sets none.
var DefaultStates = []State{
	{ID: "backlog", Name: "Backlog", Category: CategoryBacklog, Color: "#95a2b3"},
	{ID: "todo", Name: "Todo", Category: CategoryUnstarted, Color: "#e2e2e2"},
	{ID: "in-progress", Name: "In Progress", Category: CategoryStarted, Color: "#f2c94c"},
	{ID: "in-review", Name: "In Review", Category: CategoryStarted, Color: "#5e6ad2"},
	{ID: "done", Name: "Done", Category: CategoryCompleted, Color: "#4cb782"},
	{ID: "canceled", Name: "Canceled", Category: CategoryCanceled, Color: "#95a2b3"},
}

// Setting declares StatesKey: a JSON list of states, at global and space
// scope, so a team's workflow reaches its projects.
var Setting = settings.Declaration{Namespace: "rookery", Key: StatesKey, Title: "Workflow states", Type: "json",
	Category: "Issues", Scopes: []settings.Scope{settings.ScopeGlobal, settings.ScopeSpace}, Default: StatesValue(DefaultStates),
	Description: "The states of a space's issues, in order: each {id, name, category, color}, with category one of backlog, unstarted, started, completed or canceled. New issues take the first."}

// StatesValue is a workflow as the setting holds it.
func StatesValue(states []State) api.Value {
	out := make([]any, len(states))
	for n, st := range states {
		m := api.Values{"id": st.ID, "name": st.Name, "category": st.Category}
		if st.Color != "" {
			m["color"] = st.Color
		}
		out[n] = m
	}
	return out
}

var stateID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// StatesOf reads a workflow from the setting's value.
func StatesOf(v api.Value) ([]State, error) {
	list, ok := v.([]any)
	if !ok || len(list) == 0 || len(list) > 50 {
		return nil, fmt.Errorf("%s is a list of 1 to 50 states: %w", StatesKey, api.ErrInvalid)
	}
	out := make([]State, 0, len(list))
	seen := map[string]bool{}
	for _, x := range list {
		m, ok := x.(api.Values)
		if !ok {
			return nil, fmt.Errorf("%s: each state is {id, name, category}: %w", StatesKey, api.ErrInvalid)
		}
		st := State{}
		st.ID, _ = m["id"].(string)
		st.Name, _ = m["name"].(string)
		st.Category, _ = m["category"].(string)
		st.Color, _ = m["color"].(string)
		switch {
		case !stateID.MatchString(st.ID):
			return nil, fmt.Errorf("%s: the state id %q is not lowercase letters, digits, - and _: %w", StatesKey, st.ID, api.ErrInvalid)
		case seen[st.ID]:
			return nil, fmt.Errorf("%s: the state %s is there twice: %w", StatesKey, st.ID, api.ErrInvalid)
		case st.Name == "":
			return nil, fmt.Errorf("%s: the state %s has no name: %w", StatesKey, st.ID, api.ErrInvalid)
		case !slices.Contains(Categories, st.Category):
			return nil, fmt.Errorf("%s: the state %s's category is not one of %s: %w", StatesKey, st.ID, strings.Join(Categories, ", "), api.ErrInvalid)
		}
		seen[st.ID] = true
		out = append(out, st)
	}
	return out, nil
}

// States is a space's workflow, from its settings (through its parents).
// A value that is not a workflow gives the default, and is logged.
func (s *Issues) States(ctx context.Context, space [16]byte) ([]State, error) {
	if s.o.Settings == nil {
		return DefaultStates, nil
	}
	r, err := s.o.Settings.Get(ctx, "rookery", StatesKey, settings.Target{Space: &space})
	if err != nil {
		return nil, err
	}
	states, err := StatesOf(r.Value)
	if err != nil {
		s.log.Warn("a space's workflow is not a list of states; it has the default", "space", ids.Hex(space), "err", err)
		return DefaultStates, nil
	}
	return states, nil
}

func stateIn(states []State, id string) (State, bool) {
	for _, st := range states {
		if st.ID == id {
			return st, true
		}
	}
	return State{}, false
}

// ---- spaces

// Space is what issues need of a space.
type Space struct {
	ID       [16]byte
	Key      string
	Archived bool
}

// SpaceOf is a space's key and whether it is archived. A space without a
// key, such as a personal one, holds no issues.
func (s *Issues) SpaceOf(ctx context.Context, id [16]byte) (Space, error) {
	sp, err := s.o.Data.Space(ctx, actor, data.SpaceRef{ID: &id})
	if err != nil {
		return Space{ID: id}, err
	}
	out := Space{ID: sp.ID, Key: sp.Key, Archived: sp.Archived}
	if sp.Key == "" {
		return out, fmt.Errorf("the space has no key, so it holds no issues: %w", api.ErrPrecondition)
	}
	return out, nil
}

// KeyedSpaces are the spaces with a key: those that hold issues.
func (s *Issues) KeyedSpaces(ctx context.Context) ([][16]byte, error) {
	spaces, err := s.o.Data.Spaces(ctx, actor)
	if err != nil {
		return nil, err
	}
	out := [][16]byte{}
	for _, sp := range spaces {
		if sp.Key != "" {
			out = append(out, sp.ID)
		}
	}
	slices.SortFunc(out, func(a, b [16]byte) int { return strings.Compare(string(a[:]), string(b[:])) })
	return out, nil
}

// ---- writing

// NewIssue is an issue to make.
type NewIssue struct {
	Space       [16]byte
	Title       string
	Description string // Markdown, or ""
	State       string // "": the workflow's first
	Priority    int
	Estimate    *float64
	Due         string
	Cycle       *[16]byte
	Parent      *[16]byte
	Assignees   []string
	Labels      [][16]byte
	By          string
}

func checkTitle(t string) (string, error) {
	t = strings.TrimSpace(t)
	if t == "" || len(t) > MaxTitle {
		return "", fmt.Errorf("an issue's title is 1 to %d bytes: %w", MaxTitle, api.ErrInvalid)
	}
	return t, nil
}

// CheckDate checks a date of the form YYYY-MM-DD.
func CheckDate(what, d string) error {
	if _, err := time.Parse(time.DateOnly, d); err != nil {
		return fmt.Errorf("%s %q is not a date YYYY-MM-DD: %w", what, d, api.ErrInvalid)
	}
	return nil
}

func checkPeople(ps []string) ([]string, error) {
	if len(ps) > MaxAssignees {
		return nil, fmt.Errorf("an issue has at most %d assignees: %w", MaxAssignees, api.ErrInvalid)
	}
	out := []string{}
	for _, p := range ps {
		if !strings.HasPrefix(p, "user:") || len(p) <= len("user:") {
			return nil, fmt.Errorf("an assignee is a person, user:<sub>, not %q: %w", p, api.ErrInvalid)
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out, nil
}

func uniqueIDs(list [][16]byte) [][16]byte {
	out := [][16]byte{}
	for _, id := range list {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b [16]byte) int { return strings.Compare(string(a[:]), string(b[:])) })
	return out
}

// checkLabels checks that labels name rows of the issue's space.
func (s *Issues) checkLabels(ctx context.Context, space [16]byte, labels [][16]byte) error {
	if len(labels) == 0 {
		return nil
	}
	rows, err := s.o.Data.Get(ctx, actor, labelsRef, labels, false)
	if err != nil {
		return err
	}
	if len(rows) != len(labels) {
		return fmt.Errorf("a label is not one of the issue's space: %w", api.ErrInvalid)
	}
	for _, r := range rows {
		if r.Space == nil || *r.Space != space {
			return fmt.Errorf("a label is not one of the issue's space: %w", api.ErrInvalid)
		}
	}
	return nil
}

// checkCycle checks that a cycle is one of the space's.
func (s *Issues) checkCycle(ctx context.Context, space [16]byte, id [16]byte) error {
	rows, err := s.o.Data.Get(ctx, actor, cyclesRef, [][16]byte{id}, false)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].Space == nil || *rows[0].Space != space {
		return fmt.Errorf("a cycle is not one of the issue's space: %w", api.ErrInvalid)
	}
	return nil
}

// checkParent checks that a parent is one of the space's and is not the
// issue itself. A tree that would loop is refused by the collection.
func (s *Issues) checkParent(ctx context.Context, space, self, parent [16]byte) error {
	if parent == self {
		return fmt.Errorf("an issue is not its own sub-issue: %w", api.ErrInvalid)
	}
	rows, err := s.o.Data.Get(ctx, actor, issuesRef, [][16]byte{parent}, false)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].Space == nil || *rows[0].Space != space {
		return fmt.Errorf("a parent issue is not one of the issue's space: %w", api.ErrInvalid)
	}
	return nil
}

// topPlace is the place at the top of a space's manual order.
func (s *Issues) topPlace(ctx context.Context, space [16]byte) (data.Place, error) {
	p, err := s.o.Data.Find(ctx, actor, data.Query{Collection: issuesRef, Spaces: [][16]byte{space},
		OrderBy: []data.Order{{Field: "rank"}}, Limit: 1})
	if err != nil {
		return data.Place{}, err
	}
	if len(p.Rows) == 0 {
		return data.Place{}, nil
	}
	id := p.Rows[0].ID
	return data.Place{Before: &id}, nil
}

// Create makes an issue at the top of its space's manual order.
func (s *Issues) Create(ctx context.Context, n NewIssue) (Issue, error) {
	title, err := checkTitle(n.Title)
	if err != nil {
		return Issue{}, err
	}
	sp, err := s.SpaceOf(ctx, n.Space)
	if err != nil {
		return Issue{}, err
	}
	if sp.Archived {
		return Issue{}, fmt.Errorf("the space is archived: %w", api.ErrPrecondition)
	}
	states, err := s.States(ctx, n.Space)
	if err != nil {
		return Issue{}, err
	}
	st := states[0]
	if n.State != "" {
		var ok bool
		if st, ok = stateIn(states, n.State); !ok {
			return Issue{}, fmt.Errorf("the space's workflow has no state %q: %w", n.State, api.ErrInvalid)
		}
	}
	if n.Priority < 0 || n.Priority >= len(Priorities) {
		return Issue{}, fmt.Errorf("no such priority: %w", api.ErrInvalid)
	}
	if n.Due != "" {
		if err := CheckDate("the due date", n.Due); err != nil {
			return Issue{}, err
		}
	}
	assignees, err := checkPeople(n.Assignees)
	if err != nil {
		return Issue{}, err
	}
	labels := uniqueIDs(n.Labels)
	if len(labels) > MaxLabels {
		return Issue{}, fmt.Errorf("an issue has at most %d labels: %w", MaxLabels, api.ErrInvalid)
	}
	if err := s.checkLabels(ctx, n.Space, labels); err != nil {
		return Issue{}, err
	}
	if n.Cycle != nil {
		if err := s.checkCycle(ctx, n.Space, *n.Cycle); err != nil {
			return Issue{}, err
		}
	}
	if n.Parent != nil {
		if err := s.checkParent(ctx, n.Space, [16]byte{}, *n.Parent); err != nil {
			return Issue{}, err
		}
	}
	// The description's first state is made before anything is written:
	// Markdown needs the replica, and without it nothing is made.
	var initial []byte
	if s.o.Documents != nil {
		if n.Description != "" {
			c, _ := markdown(n.Description)
			if initial, err = s.o.Documents.Initial(ctx, c); err != nil {
				return Issue{}, fmt.Errorf("the description: %w", err)
			}
		} else if initial, err = s.o.Documents.Initial(ctx, nil); err != nil {
			initial = nil // the first editor adds the first paragraph
		}
	}
	now := time.Now()
	values := api.Values{"title": title, "state": st.ID, "category": st.Category, "priority": int64(n.Priority),
		"prioritySort": prioritySort(n.Priority), "dueSort": dueSort(n.Due)}
	switch st.Category {
	case CategoryStarted:
		values["startedAt"] = now
	case CategoryCompleted:
		values["startedAt"], values["completedAt"] = now, now
	case CategoryCanceled:
		values["canceledAt"] = now
	}
	if n.Estimate != nil {
		values["estimate"] = *n.Estimate
	}
	if n.Due != "" {
		values["due"] = n.Due
	}
	if n.Cycle != nil {
		values["cycle"] = CycleURI(*n.Cycle)
	}
	if n.Parent != nil {
		values["parent"] = URI(*n.Parent)
	}
	if len(assignees) > 0 {
		values["assignees"] = userRefs(assignees)
	}
	values["hasAssignee"] = len(assignees) > 0
	if len(labels) > 0 {
		values["labels"] = refIDs(labels, "label")
	}
	subscribers := append([]string{n.By}, assignees...)
	if subs := userRefs(subscribers); len(subs) > 0 {
		values["subscribers"] = subs
	}
	place, err := s.topPlace(ctx, n.Space)
	if err != nil {
		return Issue{}, err
	}
	r, err := s.o.Data.Insert(ctx, actorFor(n.By), data.Insert{Collection: issuesRef, Space: &n.Space, Values: values,
		Ops: []data.FieldOp{{Field: "rank", Op: "place", Value: place}}}, "")
	if err != nil {
		return Issue{}, err
	}
	uri := URI(r.ID)
	acc := s.o.Platform.Access()
	if err := acc.SetParent(ctx, uri, SpaceURI(n.Space)); err != nil {
		_, _ = s.o.Data.Delete(context.WithoutCancel(ctx), actorFor(n.By), data.Delete{Collection: issuesRef, ID: r.ID})
		return Issue{}, err
	}
	number := int64Of(r.Values["number"])
	patch := api.Values{"key": sp.Key + "-" + strconv.FormatInt(number, 10)}
	if s.o.Documents != nil {
		doc, err := s.o.Documents.Create(ctx, documents.NewDocument{Parent: uri, Space: &n.Space, Title: title, CreatedBy: n.By, Initial: initial})
		if err != nil {
			s.log.Warn("an issue is made without its description", "issue", uri, "err", err)
		} else {
			patch["description"] = ids.Hex(doc.ID)
		}
	}
	up := data.Update{Collection: issuesRef, ID: r.ID, Patch: patch}
	if _, err := s.o.Data.Batch(ctx, actorFor(n.By), []data.Op{{Update: &up},
		activityOp(n.Space, r.ID, n.By, "created", nil, api.Values{"title": title})}, ""); err != nil {
		return Issue{}, err
	}
	i, err := s.Get(ctx, r.ID)
	if err != nil {
		return Issue{}, err
	}
	s.index(ctx, i, states)
	s.tellAssigned(ctx, i, n.By, assignees)
	return i, nil
}

// markdown is Markdown as content for the documents' replica.
func markdown(md string) (documents.Content, error) {
	return json.Marshal(map[string]string{documents.FormatMarkdown: md})
}

// Change is changes to an issue; nil fields stay.
type Change struct {
	Title     *string
	State     *string
	Priority  *int
	Estimate  *float64
	Due       *string
	Cycle     *[16]byte
	Parent    *[16]byte
	Assignees *[]string
	Labels    *[][16]byte
	// Clear empties fields: estimate, due, cycle or parent.
	Clear []string
	By    string
}

// Clearable are the fields Change.Clear may name.
var Clearable = []string{"estimate", "due", "cycle", "parent"}

// Update changes an issue, recording each field that changed.
func (s *Issues) Update(ctx context.Context, id [16]byte, ch Change) (Issue, error) {
	for _, f := range ch.Clear {
		if !slices.Contains(Clearable, f) {
			return Issue{}, fmt.Errorf("%q is not a field to clear: %w", f, api.ErrInvalid)
		}
	}
	clear := func(f string) bool { return slices.Contains(ch.Clear, f) }
	before, err := s.Get(ctx, id)
	if err != nil {
		return Issue{}, err
	}
	states, err := s.States(ctx, before.Space)
	if err != nil {
		return Issue{}, err
	}
	patch := api.Values{}
	ops := []data.Op{}
	changed := false
	rec := func(kind string, old, new any) {
		changed = true
		ops = append(ops, activityOp(before.Space, id, ch.By, kind, old, new))
	}
	if ch.Title != nil {
		t, err := checkTitle(*ch.Title)
		if err != nil {
			return Issue{}, err
		}
		if t != before.Title {
			patch["title"] = t
			rec("title", before.Title, t)
		}
	}
	if ch.State != nil && *ch.State != before.State {
		st, ok := stateIn(states, *ch.State)
		if !ok {
			return Issue{}, fmt.Errorf("the space's workflow has no state %q: %w", *ch.State, api.ErrInvalid)
		}
		for col, v := range stateDates(before, st.Category) {
			patch[col] = v
		}
		patch["state"], patch["category"] = st.ID, st.Category
		rec("state", before.State, st.ID)
	}
	if ch.Priority != nil && *ch.Priority != before.Priority {
		if *ch.Priority < 0 || *ch.Priority >= len(Priorities) {
			return Issue{}, fmt.Errorf("no such priority: %w", api.ErrInvalid)
		}
		patch["priority"] = int64(*ch.Priority)
		patch["prioritySort"] = prioritySort(*ch.Priority)
		rec("priority", Priorities[before.Priority], Priorities[*ch.Priority])
	}
	if clear("estimate") || ch.Estimate != nil {
		var v *float64
		if !clear("estimate") {
			v = ch.Estimate
		}
		if !sameFloat(before.Estimate, v) {
			if v == nil {
				patch["estimate"] = nil
			} else {
				patch["estimate"] = *v
			}
			rec("estimate", floatValue(before.Estimate), floatValue(v))
		}
	}
	if clear("due") || ch.Due != nil {
		v := ""
		if !clear("due") {
			v = *ch.Due
			if err := CheckDate("the due date", v); err != nil {
				return Issue{}, err
			}
		}
		if v != before.Due {
			if v == "" {
				patch["due"] = nil
			} else {
				patch["due"] = v
			}
			patch["dueSort"] = dueSort(v)
			rec("due", strValue(before.Due), strValue(v))
		}
	}
	if clear("cycle") || ch.Cycle != nil {
		var v *[16]byte
		if !clear("cycle") {
			v = ch.Cycle
			if err := s.checkCycle(ctx, before.Space, *v); err != nil {
				return Issue{}, err
			}
		}
		if !sameID(before.Cycle, v) {
			if v == nil {
				patch["cycle"] = nil
			} else {
				patch["cycle"] = CycleURI(*v)
			}
			rec("cycle", idValue(before.Cycle), idValue(v))
		}
	}
	if clear("parent") || ch.Parent != nil {
		var v *[16]byte
		if !clear("parent") {
			v = ch.Parent
			if err := s.checkParent(ctx, before.Space, id, *v); err != nil {
				return Issue{}, err
			}
		}
		if !sameID(before.Parent, v) {
			if v == nil {
				patch["parent"] = nil
			} else {
				patch["parent"] = URI(*v)
			}
			rec("parent", idValue(before.Parent), idValue(v))
		}
	}
	newAssignees := []string{}
	if ch.Assignees != nil {
		people, err := checkPeople(*ch.Assignees)
		if err != nil {
			return Issue{}, err
		}
		if !slices.Equal(people, before.Assignees) {
			if len(people) == 0 {
				patch["assignees"] = nil
			} else {
				patch["assignees"] = userRefs(people)
			}
			patch["hasAssignee"] = len(people) > 0
			subs := append([]string{}, before.Subscribers...)
			subs = append(subs, people...)
			if u := userRefs(uniquePeople(subs)); len(u) > 0 {
				patch["subscribers"] = u
			}
			for _, p := range people {
				if !slices.Contains(before.Assignees, p) {
					newAssignees = append(newAssignees, p)
				}
			}
			rec("assignees", strsValue(before.Assignees), strsValue(people))
		}
	}
	if ch.Labels != nil {
		labels := uniqueIDs(*ch.Labels)
		if len(labels) > MaxLabels {
			return Issue{}, fmt.Errorf("an issue has at most %d labels: %w", MaxLabels, api.ErrInvalid)
		}
		if err := s.checkLabels(ctx, before.Space, labels); err != nil {
			return Issue{}, err
		}
		if !slices.Equal(labels, uniqueIDs(before.Labels)) {
			if len(labels) == 0 {
				patch["labels"] = nil
			} else {
				patch["labels"] = refIDs(labels, "label")
			}
			rec("labels", idsValue(before.Labels), idsValue(labels))
		}
	}
	if changed {
		up := data.Update{Collection: issuesRef, ID: id, Patch: patch}
		ops = append([]data.Op{{Update: &up}}, ops...)
		if _, err := s.o.Data.Batch(ctx, actorFor(ch.By), ops, ""); err != nil {
			return Issue{}, err
		}
	}
	after, err := s.Get(ctx, id)
	if err != nil {
		return Issue{}, err
	}
	if after.Title != before.Title || after.State != before.State {
		s.index(ctx, after, states)
	}
	if after.Title != before.Title {
		s.retitle(ctx, after)
	}
	s.tellAssigned(ctx, after, ch.By, newAssignees)
	if after.State != before.State {
		s.tellState(ctx, after, ch.By, states)
	}
	return after, nil
}

func uniquePeople(list []string) []string {
	slices.Sort(list)
	return slices.Compact(list)
}

// stateDates are the fields of dates a move to a category sets: the
// first start is kept, and completed and canceled hold only while the
// issue is in such a state.
func stateDates(i Issue, category string) map[string]any {
	now := time.Now()
	out := map[string]any{"completedAt": nil, "canceledAt": nil}
	switch category {
	case CategoryStarted:
		if i.StartedAt == nil {
			out["startedAt"] = now
		}
	case CategoryCompleted:
		if i.StartedAt == nil {
			out["startedAt"] = now
		}
		out["completedAt"] = now
		if i.CompletedAt != nil {
			out["completedAt"] = *i.CompletedAt
		}
	case CategoryCanceled:
		out["canceledAt"] = now
		if i.CanceledAt != nil {
			out["canceledAt"] = *i.CanceledAt
		}
	}
	return out
}

// Move puts an issue in its space's manual order: right after after,
// right before before, between the two, or at the top with neither; and
// to a state, when one is given. A pure move writes no activity.
func (s *Issues) Move(ctx context.Context, id [16]byte, after, before *[16]byte, state *string, by string) (Issue, error) {
	old, err := s.Get(ctx, id)
	if err != nil {
		return Issue{}, err
	}
	place := data.Place{After: after, Before: before}
	var places []data.FieldOp
	switch {
	case after != nil || before != nil:
		places = []data.FieldOp{{Field: "rank", Op: "place", Value: place}}
	default:
		p, err := s.topPlace(ctx, old.Space)
		if err != nil {
			return Issue{}, err
		}
		switch {
		case p.Before == nil:
			places = []data.FieldOp{{Field: "rank", Op: "place", Value: place}}
		case *p.Before != id:
			place.Before = p.Before
			places = []data.FieldOp{{Field: "rank", Op: "place", Value: place}}
		}
	}
	patch := api.Values{}
	ops := []data.Op{}
	var states []State
	if state != nil && *state != old.State {
		if states, err = s.States(ctx, old.Space); err != nil {
			return Issue{}, err
		}
		st, ok := stateIn(states, *state)
		if !ok {
			return Issue{}, fmt.Errorf("the space's workflow has no state %q: %w", *state, api.ErrInvalid)
		}
		patch["state"], patch["category"] = st.ID, st.Category
		for col, v := range stateDates(old, st.Category) {
			patch[col] = v
		}
		ops = append(ops, activityOp(old.Space, id, by, "state", old.State, st.ID))
	}
	up := data.Update{Collection: issuesRef, ID: id, Patch: patch, Ops: places}
	if _, err := s.o.Data.Batch(ctx, actorFor(by), append([]data.Op{{Update: &up}}, ops...), ""); err != nil {
		return Issue{}, err
	}
	i, err := s.Get(ctx, id)
	if err != nil {
		return Issue{}, err
	}
	if i.State != old.State {
		s.index(ctx, i, states)
		s.tellState(ctx, i, by, states)
	}
	return i, nil
}

// Delete removes an issue with its comments, relations, activity and
// description, and takes it out of the index. It reports whether there
// was one.
func (s *Issues) Delete(ctx context.Context, id [16]byte, by string) (bool, error) {
	i, err := s.Get(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := s.o.Data.Delete(ctx, actorFor(by), data.Delete{Collection: issuesRef, ID: id}); err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if i.Description != nil && s.o.Documents != nil {
		if _, err := s.o.Documents.Delete(ctx, *i.Description); err != nil {
			s.log.Warn("cannot delete an issue's description", "issue", i.URI(), "err", err)
		}
	}
	if s.o.Entities != nil {
		for _, u := range []string{i.URI(), KeyURI(i.Key())} {
			if _, err := s.o.Entities.Remove(ctx, "", u); err != nil {
				s.log.Warn("cannot take an issue out of the index", "issue", u, "err", err)
			}
		}
	}
	return true, s.o.Platform.Access().Forget(ctx, i.URI())
}

// index registers the issue as an entity, with its key as an alias.
func (s *Issues) index(ctx context.Context, i Issue, states []State) {
	if s.o.Entities == nil {
		return
	}
	sub := i.Key()
	if st, ok := stateIn(states, i.State); ok {
		sub += " · " + st.Name
	}
	refs := []string{}
	if i.Parent != nil {
		refs = append(refs, URI(*i.Parent))
	}
	space := i.Space
	if _, err := s.o.Entities.Register(ctx, "", entities.Record{URI: i.URI(), Title: i.Title, Subtitle: sub, Icon: "issue",
		Space: &space, Refs: refs, SearchText: i.Key()}); err != nil {
		s.log.Warn("cannot index an issue", "issue", i.URI(), "err", err)
		return
	}
	if err := s.o.Entities.Alias(ctx, "", KeyURI(i.Key()), i.URI()); err != nil {
		s.log.Warn("cannot index an issue's key", "issue", i.URI(), "err", err)
	}
}

// retitle gives the description document the issue's title.
func (s *Issues) retitle(ctx context.Context, i Issue) {
	if i.Description == nil || s.o.Documents == nil {
		return
	}
	if _, err := s.o.Documents.Rename(ctx, *i.Description, i.Title, api.System.Principal); err != nil {
		s.log.Warn("cannot rename an issue's description", "issue", i.URI(), "err", err)
	}
}

// ---- values for activity

func strValue(s string) api.Value {
	if s == "" {
		return nil
	}
	return s
}

func floatValue(f *float64) api.Value {
	if f == nil {
		return nil
	}
	return *f
}

func idValue(id *[16]byte) api.Value {
	if id == nil {
		return nil
	}
	return ids.Hex(*id)
}

func strsValue(ss []string) api.Value {
	out := make([]any, len(ss))
	for n, s := range ss {
		out[n] = s
	}
	return out
}

func idsValue(list [][16]byte) api.Value {
	out := make([]any, len(list))
	for n, id := range list {
		out[n] = ids.Hex(id)
	}
	return out
}

func sameFloat(a, b *float64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
func sameID(a, b *[16]byte) bool   { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
