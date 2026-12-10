package issues

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
)

// SignalKey is the store's signal a write to issues sends, at commit.
const SignalKey = "issues"

// Activity is one thing that happened to an issue.
type Activity struct {
	Seq   uint64
	Issue [16]byte
	Space [16]byte
	At    time.Time
	By    string
	Kind  string
	Old   api.Value
	New   api.Value
}

func activityOf(r data.Row) Activity {
	a := Activity{Seq: uint64(int64Of(r.Values["n"])), At: r.CreatedAt.UTC(), By: str(r.Values["by"]),
		Kind: str(r.Values["kind"]), Old: r.Values["old"], New: r.Values["new"]}
	if id := refID("issue", str(r.Values["issue"])); id != nil {
		a.Issue = *id
	}
	if r.Space != nil {
		a.Space = *r.Space
	}
	return a
}

// Hidden are the kinds of activity History leaves out: a move in the
// manual order says nothing to a reader.
var Hidden = []string{"moved"}

// History is an issue's activity, oldest first, after a seq, at most
// limit entries; next is the seq to go on after, or 0 at the end.
func (s *Issues) History(ctx context.Context, issue [16]byte, after uint64, limit int) ([]Activity, uint64, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	where := map[string]any{"issue": URI(issue), "n": map[string]any{"gt": int64(after)},
		"kind": map[string]any{"nin": stringsOf(Hidden)}}
	p, err := s.o.Data.Find(ctx, actor, data.Query{Collection: activityRef, Where: where,
		OrderBy: []data.Order{{Field: "n"}}, Limit: limit + 1})
	if err != nil {
		return nil, 0, err
	}
	out := make([]Activity, len(p.Rows))
	for i, r := range p.Rows {
		out[i] = activityOf(r)
	}
	var next uint64
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].Seq
	}
	return out, next, nil
}

// WatchLimit is the most issues a watch's snapshot holds.
const WatchLimit = 2000

// Event is what a watch sends: a snapshot, an issue that matches now, or
// the id of one that no longer does.
type Event struct {
	Snapshot []Issue
	Changed  *Issue
	Removed  *[16]byte
}

// watchRefs are the collections a watch follows.
var watchRefs = []data.Ref{issuesRef, commentsRef, relationsRef, labelsRef, cyclesRef}

// Watch sends the issues that match f, then each change to them, until
// ctx ends. spaces says which spaces the watcher may view now: when that
// changes, the watch starts over with a new snapshot. f.Spaces are
// ignored; f is matched in those spaces.
func (s *Issues) Watch(ctx context.Context, f Filter, spaces func(ctx context.Context) ([][16]byte, error), send func(Event) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan data.FeedEvent, 256)
	errc := make(chan error, 1)
	go func() {
		errc <- s.o.Data.Changes(ctx, actor, watchRefs, nil, func(e data.FeedEvent) error {
			select {
			case events <- e:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	sent := map[[16]byte]Issue{}
	reach := ""
	start := func() error {
		sp, err := spaces(ctx)
		if err != nil {
			return err
		}
		reach = fmt.Sprint(sp)
		f.Spaces = sp
		list := []Issue{}
		if len(sp) > 0 {
			if list, _, err = s.List(ctx, Query{Filter: f, Sort: SortManual, Limit: WatchLimit}); err != nil {
				return err
			}
		}
		clear(sent)
		for _, i := range list {
			sent[i.ID] = i
		}
		return send(Event{Snapshot: list})
	}
	if err := start(); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-errc:
			if errors.Is(err, context.Canceled) && ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		case ev := <-events:
			sp, err := spaces(ctx)
			if err != nil {
				return err
			}
			if fmt.Sprint(sp) != reach {
				if err := start(); err != nil {
					return err
				}
				continue
			}
			ids := watchIDs(ev)
			if ev.Collection == relationsRef && ev.Row == nil {
				ids = make([][16]byte, 0, len(sent))
				for id := range sent {
					ids = append(ids, id)
				}
			}
			if len(ids) == 0 {
				continue
			}
			g := f
			g.Spaces = sp
			now := []Issue{}
			for start := 0; start < len(ids); start += 1000 {
				end := min(start+1000, len(ids))
				g.IDs = ids[start:end]
				part, _, err := s.List(ctx, Query{Filter: g, Sort: SortManual, Limit: end - start})
				if err != nil {
					return err
				}
				now = append(now, part...)
			}
			matched := map[[16]byte]bool{}
			for n := range now {
				matched[now[n].ID] = true
				last, known := sent[now[n].ID]
				if known && sameWatchIssue(last, now[n]) {
					continue
				}
				sent[now[n].ID] = now[n]
				if err := send(Event{Changed: &now[n]}); err != nil {
					return err
				}
			}
			for _, id := range ids {
				if _, known := sent[id]; known && !matched[id] {
					delete(sent, id)
					if err := send(Event{Removed: &id}); err != nil {
						return err
					}
				}
			}
		}
	}
}

// watchIDs are the issues a feed event changes.
func watchIDs(ev data.FeedEvent) [][16]byte {
	switch ev.Collection {
	case issuesRef:
		return [][16]byte{ev.ID}
	case relationsRef:
		if ev.Row == nil {
			return nil
		}
		out := [][16]byte{}
		for _, field := range []string{"issue", "other"} {
			if id := refID("issue", str(ev.Row.Values[field])); id != nil {
				out = append(out, *id)
			}
		}
		return out
	}
	return nil
}

// sameWatchIssue reports whether two readings differ only in fields a
// watch does not tell of: the description, which its document carries,
// and the update time that write moved.
func sameWatchIssue(a, b Issue) bool {
	a.Description, b.Description = nil, nil
	a.UpdatedAt, b.UpdatedAt = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

// SeqCursor is a position in an issue's activity, as a cursor.
func SeqCursor(seq uint64) string { return strconv.FormatUint(seq, 10) }

// SeqAfter reads a cursor History gave.
func SeqAfter(c string) (uint64, error) {
	if c == "" {
		return 0, nil
	}
	// Seqs are bigserials: a cursor past the largest int64 is none History gave.
	n, err := strconv.ParseUint(c, 10, 64)
	if err != nil || n > math.MaxInt64 {
		return 0, fmt.Errorf("not a cursor of this list: %w", api.ErrInvalid)
	}
	return n, nil
}
