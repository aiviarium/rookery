package issues

import (
	"context"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// App is the namespace of the issues app's collections.
const App = "issues"

// Ref names one of the app's collections.
func Ref(name string) data.Ref { return data.Ref{Namespace: App, Name: name} }

var (
	issuesRef    = Ref("issues")
	labelsRef    = Ref("labels")
	cyclesRef    = Ref("cycles")
	commentsRef  = Ref("comments")
	relationsRef = Ref("relations")
	viewsRef     = Ref("views")
	activityRef  = Ref("activity")
)

// actor is the platform's own work. It is trusted, which the collections'
// admin access needs; the facet checks the caller's level on the space.
var actor = api.System

// actorFor is a trusted actor whose principal is who asked for a write,
// so the row records who made it. The collections are admin, so only a
// trusted actor reaches them either way.
func actorFor(by string) api.Actor {
	if by == "" {
		return actor
	}
	return api.Actor{Principal: by, Local: true}
}

// Declarations are the collections of the issues app.
var Declarations = mustDeclarations(`{"collections": [
  {"name": "issues", "scope": "space", "access": {"admin": true},
   "indexes": [["state"], ["category"], ["cycle"], ["parent"], ["prioritySort"], ["dueSort"]],
   "fields": [
    {"name": "number", "type": "sequence", "per": "space"},
    {"name": "title", "type": "text", "required": true, "maxLength": 1024, "search": true},
    {"name": "state", "type": "text", "required": true},
    {"name": "category", "type": "enum", "values": ["backlog", "unstarted", "started", "completed", "canceled"], "required": true},
    {"name": "priority", "type": "integer", "min": 0, "max": 4, "default": 0},
    {"name": "prioritySort", "type": "integer", "default": 0},
    {"name": "estimate", "type": "number"},
    {"name": "due", "type": "date"},
    {"name": "dueSort", "type": "date"},
    {"name": "cycle", "type": "ref", "collection": "cycles", "to": "cycle", "onDelete": "setNull"},
    {"name": "parent", "type": "ref", "collection": "issues", "to": "issue", "onDelete": "setNull", "tree": true},
    {"name": "rank", "type": "order", "group": "space"},
    {"name": "description", "type": "text"},
    {"name": "assignees", "type": "refs", "to": "user"},
    {"name": "hasAssignee", "type": "boolean", "default": false},
    {"name": "labels", "type": "refs", "to": "label"},
    {"name": "subscribers", "type": "refs", "to": "user"},
    {"name": "key", "type": "text", "search": true},
    {"name": "startedAt", "type": "datetime"},
    {"name": "completedAt", "type": "datetime"},
    {"name": "canceledAt", "type": "datetime"}]},
  {"name": "labels", "scope": "space", "access": {"admin": true},
   "fields": [
    {"name": "name", "type": "text", "required": true, "unique": true, "caseInsensitive": true},
    {"name": "color", "type": "text", "default": ""},
    {"name": "description", "type": "text", "default": ""}]},
  {"name": "cycles", "scope": "space", "access": {"admin": true},
   "fields": [
    {"name": "number", "type": "sequence", "per": "space"},
    {"name": "name", "type": "text", "default": ""},
    {"name": "starts", "type": "date", "required": true},
    {"name": "ends", "type": "date", "required": true}]},
  {"name": "comments", "scope": "space", "access": {"admin": true},
   "fields": [
    {"name": "issue", "type": "ref", "collection": "issues", "to": "issue", "onDelete": "cascade", "required": true},
    {"name": "parent", "type": "ref", "collection": "comments", "to": "comment", "onDelete": "cascade"},
    {"name": "body", "type": "longtext", "required": true, "maxLength": 65536},
    {"name": "editedAt", "type": "datetime"}]},
  {"name": "relations", "scope": "space", "access": {"admin": true},
   "unique": [["issue", "other", "kind"]],
   "fields": [
    {"name": "issue", "type": "ref", "collection": "issues", "to": "issue", "onDelete": "cascade", "required": true},
    {"name": "other", "type": "ref", "collection": "issues", "to": "issue", "onDelete": "cascade", "required": true},
    {"name": "kind", "type": "enum", "values": ["blocks", "related", "duplicates"], "required": true}]},
  {"name": "views", "scope": "space", "access": {"admin": true},
   "fields": [
    {"name": "owner", "type": "text", "required": true},
    {"name": "shared", "type": "boolean", "default": false},
    {"name": "name", "type": "text", "required": true},
    {"name": "filter", "type": "json"},
    {"name": "sort", "type": "text", "default": ""},
    {"name": "display", "type": "json"}]},
  {"name": "activity", "scope": "space", "access": {"admin": true},
   "indexes": [["issue", "n"]],
   "fields": [
    {"name": "issue", "type": "ref", "collection": "issues", "to": "issue", "onDelete": "cascade", "required": true},
    {"name": "n", "type": "sequence", "group": "issue"},
    {"name": "by", "type": "text"},
    {"name": "kind", "type": "text"},
    {"name": "old", "type": "json"},
    {"name": "new", "type": "json"}]}
]}`)

func mustDeclarations(s string) data.Declarations {
	d, err := data.ParseDeclarations([]byte(s))
	if err != nil {
		panic("issues: " + err.Error())
	}
	return d
}

// ---- values

func str(v any) string {
	s, _ := v.(string)
	return s
}

func intOf(v any) int {
	switch n := v.(type) {
	case int64:
		return int(n)
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}

func int64Of(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}

func floatPtr(v any) *float64 {
	switch n := v.(type) {
	case float64:
		return &n
	case int64:
		f := float64(n)
		return &f
	}
	return nil
}

func timePtr(v any) *time.Time {
	if t, ok := v.(time.Time); ok {
		t = t.UTC()
		return &t
	}
	return nil
}

func listOf(v any) []any {
	l, _ := v.([]any)
	return l
}

// userRef is a principal as assignees and subscribers keep it:
// user:<sub> is user://<sub>.
func userRef(principal string) string {
	return "user://" + strings.TrimPrefix(principal, "user:")
}

// userPrincipal is a stored user reference as the app names people.
func userPrincipal(ref string) string {
	return "user:" + strings.TrimPrefix(ref, "user://")
}

func userRefs(people []string) []any {
	out := make([]any, 0, len(people))
	for _, p := range people {
		if strings.HasPrefix(p, "user:") {
			out = append(out, userRef(p))
		}
	}
	return out
}

func peopleOf(v any) []string {
	out := []string{}
	for _, x := range listOf(v) {
		if s, ok := x.(string); ok {
			out = append(out, userPrincipal(s))
		}
	}
	return out
}

func refIDsOf(prefix string, v any) [][16]byte {
	out := [][16]byte{}
	for _, x := range listOf(v) {
		if id, ok := ids.Parse(strings.TrimPrefix(str(x), prefix+"://")); ok {
			out = append(out, id)
		}
	}
	return out
}

func refIDs(list [][16]byte, prefix string) []any {
	out := make([]any, len(list))
	for i, id := range list {
		out[i] = prefix + "://" + ids.Hex(id)
	}
	return out
}

func refID(prefix, v string) *[16]byte {
	s := v
	if prefix != "" {
		var ok bool
		if s, ok = strings.CutPrefix(v, prefix+"://"); !ok {
			return nil
		}
	}
	id, ok := ids.Parse(s)
	if !ok {
		return nil
	}
	return &id
}

// issueOf is a stored issue row.
func issueOf(r data.Row) Issue {
	i := Issue{ID: r.ID, CreatedAt: r.CreatedAt.UTC(), CreatedBy: r.CreatedBy,
		Assignees: peopleOf(r.Values["assignees"]), Labels: refIDsOf("label", r.Values["labels"]),
		Subscribers: peopleOf(r.Values["subscribers"]), Relations: []Relation{}}
	if r.Space != nil {
		i.Space = *r.Space
	}
	if r.UpdatedAt != nil {
		i.UpdatedAt = r.UpdatedAt.UTC()
	} else {
		i.UpdatedAt = i.CreatedAt
	}
	i.Number = int64Of(r.Values["number"])
	i.Title = str(r.Values["title"])
	i.State = str(r.Values["state"])
	i.Category = str(r.Values["category"])
	i.Priority = intOf(r.Values["priority"])
	i.Estimate = floatPtr(r.Values["estimate"])
	i.Due = str(r.Values["due"])
	i.Cycle = refID("cycle", str(r.Values["cycle"]))
	i.Parent = refID("issue", str(r.Values["parent"]))
	i.Rank = str(r.Values["rank"])
	i.Description = refID("", str(r.Values["description"]))
	i.StartedAt = timePtr(r.Values["startedAt"])
	i.CompletedAt = timePtr(r.Values["completedAt"])
	i.CanceledAt = timePtr(r.Values["canceledAt"])
	return i
}

// spaceKeys are the keys of the spaces the issues are in.
func (s *Issues) spaceKeys(ctx context.Context, spaces [][16]byte) (map[[16]byte]string, error) {
	out := map[[16]byte]string{}
	all, err := s.o.Data.Spaces(ctx, actor)
	if err != nil {
		return nil, err
	}
	want := map[[16]byte]bool{}
	for _, id := range spaces {
		want[id] = true
	}
	for _, sp := range all {
		if want[sp.ID] {
			out[sp.ID] = sp.Key
		}
	}
	return out, nil
}

// rowsIssues turns rows into issues with their spaces' keys.
func (s *Issues) rowsIssues(ctx context.Context, rows []data.Row) ([]Issue, error) {
	if len(rows) == 0 {
		return []Issue{}, nil
	}
	spaces := make([][16]byte, 0, len(rows))
	for _, r := range rows {
		if r.Space != nil {
			spaces = append(spaces, *r.Space)
		}
	}
	keys, err := s.spaceKeys(ctx, spaces)
	if err != nil {
		return nil, err
	}
	out := make([]Issue, len(rows))
	for i, r := range rows {
		out[i] = issueOf(r)
		out[i].SpaceKey = keys[out[i].Space]
	}
	return out, nil
}

// all runs a find to its end, a page at a time.
func (s *Issues) all(ctx context.Context, q data.Query, fn func(data.Row) error) error {
	q.Limit = data.MaxLimit
	for {
		p, err := s.o.Data.Find(ctx, actor, q)
		if err != nil {
			return err
		}
		for _, r := range p.Rows {
			if err := fn(r); err != nil {
				return err
			}
		}
		if p.Next == "" {
			return nil
		}
		q.After = p.Next
	}
}

// activityOp is an activity row to write in a batch.
func activityOp(space, issue [16]byte, by, kind string, old, new api.Value) data.Op {
	in := data.Insert{Collection: activityRef, Space: &space, Values: api.Values{
		"issue": URI(issue), "by": by, "kind": kind, "old": old, "new": new}}
	return data.Op{Insert: &in}
}
