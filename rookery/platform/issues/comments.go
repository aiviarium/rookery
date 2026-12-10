package issues

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// Comment is a comment on an issue.
type Comment struct {
	ID        [16]byte
	Issue     [16]byte
	Parent    *[16]byte
	Body      string
	CreatedBy string
	CreatedAt time.Time
	EditedAt  *time.Time
}

func commentOf(r data.Row) Comment {
	c := Comment{ID: r.ID, Body: str(r.Values["body"]), CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.UTC(),
		EditedAt: timePtr(r.Values["editedAt"])}
	if id := refID("issue", str(r.Values["issue"])); id != nil {
		c.Issue = *id
	}
	c.Parent = refID("comment", str(r.Values["parent"]))
	return c
}

func checkBody(b string) (string, error) {
	b = strings.TrimSpace(b)
	if b == "" || len(b) > MaxComment {
		return "", fmt.Errorf("a comment is 1 to %d bytes: %w", MaxComment, api.ErrInvalid)
	}
	return b, nil
}

// mention is a link to a person in Markdown: user://<32 hex>.
var mention = regexp.MustCompile(`user://([0-9a-f]{32})`)

// Mentions are the people a text links to, as user:// URIs, in order.
func Mentions(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range mention.FindAllString(text, -1) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// GetComment is one comment.
func (s *Issues) GetComment(ctx context.Context, id [16]byte) (Comment, error) {
	rows, err := s.o.Data.Get(ctx, actor, commentsRef, [][16]byte{id}, false)
	if err != nil {
		return Comment{}, err
	}
	if len(rows) == 0 {
		return Comment{}, fmt.Errorf("no such comment: %w", api.ErrNotFound)
	}
	return commentOf(rows[0]), nil
}

// AddComment writes a comment, subscribes its writer and those it
// mentions, and tells those subscribed.
func (s *Issues) AddComment(ctx context.Context, issue [16]byte, parent *[16]byte, body, by string) (Comment, error) {
	body, err := checkBody(body)
	if err != nil {
		return Comment{}, err
	}
	people := s.people(ctx, Mentions(body))
	i, err := s.Get(ctx, issue)
	if err != nil {
		return Comment{}, err
	}
	if parent != nil {
		// Threads are one level deep: an answer to an answer joins
		// the thread of the comment it answers.
		c, err := s.GetComment(ctx, *parent)
		if err != nil || c.Issue != issue {
			return Comment{}, fmt.Errorf("the comment to answer is not one of this issue's: %w", api.ErrInvalid)
		}
		if c.Parent != nil {
			parent = c.Parent
		}
	}
	values := api.Values{"issue": URI(issue), "body": body}
	if parent != nil {
		values["parent"] = "comment://" + ids.Hex(*parent)
	}
	space := i.Space
	r, err := s.o.Data.Insert(ctx, actorFor(by), data.Insert{Collection: commentsRef, Space: &space, Values: values}, "")
	if err != nil {
		return Comment{}, err
	}
	ops := []data.Op{}
	subs := append([]string{by}, people...)
	for _, p := range subs {
		if strings.HasPrefix(p, "user:") && !slices.Contains(i.Subscribers, p) {
			up := data.Update{Collection: issuesRef, ID: issue,
				Ops: []data.FieldOp{{Field: "subscribers", Op: "append", Value: userRef(p)}}}
			ops = append(ops, data.Op{Update: &up})
		}
	}
	ops = append(ops, activityOp(i.Space, issue, by, "comment", nil, api.Values{"comment": ids.Hex(r.ID)}))
	if _, err := s.o.Data.Batch(ctx, actorFor(by), ops, ""); err != nil {
		return Comment{}, err
	}
	c := commentOf(r)
	s.tellComment(ctx, i, c, people)
	return c, nil
}

// EditComment changes a comment's text; the caller checked it is the
// writer's. People it newly mentions are told.
func (s *Issues) EditComment(ctx context.Context, id [16]byte, body, by string) (Comment, error) {
	body, err := checkBody(body)
	if err != nil {
		return Comment{}, err
	}
	before, err := s.GetComment(ctx, id)
	if err != nil {
		return Comment{}, err
	}
	i, err := s.Get(ctx, before.Issue)
	if err != nil {
		return Comment{}, err
	}
	now := time.Now()
	up := data.Update{Collection: commentsRef, ID: id, Patch: api.Values{"body": body, "editedAt": now}}
	ops := []data.Op{{Update: &up}, activityOp(i.Space, i.ID, by, "comment", api.Values{"comment": ids.Hex(id)}, api.Values{"comment": ids.Hex(id)})}
	if _, err := s.o.Data.Batch(ctx, actorFor(by), ops, ""); err != nil {
		return Comment{}, err
	}
	c := before
	c.Body, c.EditedAt = body, &now
	had := map[string]bool{}
	for _, m := range Mentions(before.Body) {
		had[m] = true
	}
	var fresh []string
	for _, m := range Mentions(body) {
		if !had[m] {
			fresh = append(fresh, m)
		}
	}
	if people := s.people(ctx, fresh); len(people) > 0 {
		ops := []data.Op{}
		for _, p := range people {
			if !slices.Contains(i.Subscribers, p) {
				up := data.Update{Collection: issuesRef, ID: i.ID,
					Ops: []data.FieldOp{{Field: "subscribers", Op: "append", Value: userRef(p)}}}
				ops = append(ops, data.Op{Update: &up})
			}
		}
		if len(ops) > 0 {
			if _, err := s.o.Data.Batch(ctx, actorFor(by), ops, ""); err != nil {
				return Comment{}, err
			}
		}
		s.tellMentioned(ctx, i, c, people)
	}
	return c, nil
}

// DeleteComment deletes a comment and its answers. It reports whether
// there was one.
func (s *Issues) DeleteComment(ctx context.Context, id [16]byte, by string) (bool, error) {
	c, err := s.GetComment(ctx, id)
	if errors.Is(err, api.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	i, err := s.Get(ctx, c.Issue)
	if err != nil {
		return false, err
	}
	del := data.Delete{Collection: commentsRef, ID: id}
	ops := []data.Op{{Delete: &del}, activityOp(i.Space, i.ID, by, "comment", api.Values{"comment": ids.Hex(id)}, nil)}
	if _, err := s.o.Data.Batch(ctx, actorFor(by), ops, ""); err != nil {
		if errors.Is(err, api.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Comments are an issue's comments, oldest first.
func (s *Issues) Comments(ctx context.Context, issue [16]byte) ([]Comment, error) {
	p, err := s.o.Data.Find(ctx, actor, data.Query{Collection: commentsRef, Where: map[string]any{"issue": URI(issue)},
		OrderBy: []data.Order{{Field: "createdAt"}}})
	if err != nil {
		return nil, err
	}
	out := make([]Comment, len(p.Rows))
	for i, r := range p.Rows {
		out[i] = commentOf(r)
	}
	return out, nil
}

// people are the principals of the people user:// URIs name, leaving out
// those the platform doesn't know or who are disabled.
func (s *Issues) people(ctx context.Context, uris []string) []string {
	var out []string
	for _, u := range uris {
		id, ok := ids.Parse(strings.TrimPrefix(u, "user://"))
		if !ok {
			continue
		}
		p, err := s.o.Platform.Users().Get(ctx, id)
		if err != nil || p.Disabled {
			continue
		}
		out = append(out, p.Principal)
	}
	return out
}
