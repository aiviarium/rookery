package datatest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
)

// The checks below name the rules of the collections contract individually,
// where the broader checks above exercise them together
// (storage.conformance.check_per_rule). Each takes a fresh backend of its
// own, as storage.conformance.fresh_backend asks.

func writeRules(t *testing.T, backing Backing) {
	t.Run("storage.collections.writes.insert_place", func(t *testing.T) {
		e := setup(t, backing(t))
		c := e.ctx
		_, err := e.d.Insert(c, e.ann, data.Insert{Collection: e.tasksRef, Values: api.Values{"title": "x"}}, "")
		is(t, err, api.ErrInvalid, "a space row with no space")
		notes := data.Ref{Namespace: "tasks", Name: "notes"}
		_, err = e.d.Insert(c, e.alone, data.Insert{Collection: notes, Values: api.Values{"text": "x"}}, "")
		is(t, err, api.ErrDenied, "an app serving no one writes a user row")
		docs := data.Ref{Namespace: "tasks", Name: "docs"}
		_, err = e.d.Insert(c, e.ann, data.Insert{Collection: docs, Space: &e.space, Values: api.Values{"title": "x"}}, "")
		is(t, err, api.ErrInvalid, "a global row with a space")
	})
	t.Run("storage.collections.writes.global_row_owner", func(t *testing.T) {
		e := setup(t, backing(t))
		docs := data.Ref{Namespace: "tasks", Name: "docs"}
		doc := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: docs, Values: api.Values{"title": "handbook"}}, ""))
		if lv := must[api.Level](t)(e.st.Access().Level(e.ctx, "user:ann", nil, rowURI("tasks", "docs", doc.ID))); lv != api.LevelManage {
			t.Fatalf("the writer of a global row is not its owner: %v", lv)
		}
	})
	t.Run("storage.collections.writes.values_checked", func(t *testing.T) {
		e := setup(t, backing(t))
		c := e.ctx
		for _, v := range []api.Values{{}, {"nosuch": 1}, {"title": "x", "points": int64(-1)}, {"title": "x", "status": "nope"}} {
			_, err := e.d.Insert(c, e.ann, data.Insert{Collection: e.tasksRef, Space: &e.space, Values: v}, "")
			is(t, err, api.ErrInvalid, "a bad value")
		}
		r := e.insert(t, e.ann, api.Values{"title": "default"})
		if r.Values["status"] != "todo" {
			t.Fatalf("a default was not filled: %+v", r.Values)
		}
	})
	t.Run("storage.collections.writes.sequence_numbers", func(t *testing.T) {
		e := setup(t, backing(t))
		first := e.insert(t, e.ann, api.Values{"title": "one"})
		second := e.insert(t, e.ann, api.Values{"title": "two"})
		if first.Values["n"] != int64(1) || second.Values["n"] != int64(2) {
			t.Fatalf("the numbers: %v %v", first.Values["n"], second.Values["n"])
		}
		if _, err := e.d.Insert(e.ctx, e.ann, data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{}}, ""); err == nil {
			t.Fatal("a failed insert was accepted")
		}
		third := e.insert(t, e.ann, api.Values{"title": "three"})
		if third.Values["n"] != int64(3) {
			t.Fatalf("a failed insert took a number: %v", third.Values["n"])
		}
	})
	t.Run("storage.collections.writes.log_numbers", func(t *testing.T) {
		e := setup(t, backing(t))
		log := data.Ref{Namespace: "tasks", Name: "events"}
		a := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: log, Space: &e.space, Values: api.Values{"name": "a"}}, ""))
		b := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: log, Space: &e.space, Values: api.Values{"name": "b"}}, ""))
		if a.Seq == 0 || b.Seq <= a.Seq {
			t.Fatalf("the log's numbers: %d then %d", a.Seq, b.Seq)
		}
	})
	t.Run("storage.collections.writes.log_appends_only", func(t *testing.T) {
		e := setup(t, backing(t))
		log := data.Ref{Namespace: "tasks", Name: "events"}
		r := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: log, Space: &e.space, Values: api.Values{"name": "a"}}, ""))
		_, err := e.d.Update(e.ctx, e.ann, data.Update{Collection: log, ID: r.ID, Patch: api.Values{"name": "b"}}, "")
		is(t, err, api.ErrInvalid, "updating a log row")
		_, err = e.d.Upsert(e.ctx, e.ann, data.Upsert{Collection: log, Space: &e.space, On: []string{"name"}, Values: api.Values{"name": "a"}}, "")
		is(t, err, api.ErrInvalid, "upserting a log row")
	})
	t.Run("storage.collections.writes.update_changes_given", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a", "points": int64(1)})
		u := must[data.Row](t)(e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID,
			Ops: []data.FieldOp{{Field: "points", Op: "increment", Value: int64(2)}}}, ""))
		if u.Values["title"] != "a" || u.Values["points"] != int64(3) {
			t.Fatalf("the update changed more than it was given: %+v", u.Values)
		}
		_, err := e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"points": int64(1)},
			Ops: []data.FieldOp{{Field: "points", Op: "increment", Value: int64(1)}}}, "")
		is(t, err, api.ErrInvalid, "a field given both ways")
	})
	t.Run("storage.collections.writes.no_change_no_revision", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "same"})
		u := must[data.Row](t)(e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"title": "same"}}, ""))
		if u.Rev != r.Rev {
			t.Fatalf("an unchanged update raised the revision: %d to %d", r.Rev, u.Rev)
		}
	})
	t.Run("storage.collections.writes.change_bumps_revision", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		u := must[data.Row](t)(e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"title": "b"}}, ""))
		if u.Rev != r.Rev+1 || u.UpdatedBy != "user:ann" || !u.UpdatedAt.After(*r.UpdatedAt) {
			t.Fatalf("the revision and writer: %+v", u)
		}
	})
	t.Run("storage.collections.writes.revision_check", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		must[data.Row](t)(e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"title": "b"}}, ""))
		one := uint64(1)
		_, err := e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"title": "c"}, IfRev: &one}, "")
		is(t, err, api.ErrConflict, "a stale revision")
	})
	t.Run("storage.collections.writes.enum_transitions", func(t *testing.T) {
		e := setup(t, backing(t))
		r := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "a", "status": "done"}}, ""))
		_, err := e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"status": "todo"}}, "")
		is(t, err, api.ErrInvalid, "a transition out of a terminal value")
		r = must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "b", "status": "doing"}}, ""))
		_, err = e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"status": nil}}, "")
		is(t, err, api.ErrInvalid, "clearing an enum")
	})
	t.Run("storage.collections.writes.trashed_not_updated", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		must[data.Row](t)(e.d.Delete(e.ctx, e.ann, data.Delete{Collection: e.tasksRef, ID: r.ID}))
		_, err := e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"title": "b"}}, "")
		is(t, err, api.ErrNotFound, "updating a trashed row")
	})
	t.Run("storage.collections.writes.upsert_on_unique", func(t *testing.T) {
		e := setup(t, backing(t))
		_, err := e.d.Upsert(e.ctx, e.ann, data.Upsert{Collection: e.tasksRef, Space: &e.space, On: []string{"title"}, Values: api.Values{"title": "x"}}, "")
		is(t, err, api.ErrInvalid, "upserting on no unique field")
		_, err = e.d.Upsert(e.ctx, e.ann, data.Upsert{Collection: e.tasksRef, Space: &e.space, On: []string{"key"}, Values: api.Values{"title": "x"}}, "")
		is(t, err, api.ErrInvalid, "upserting with no value for the key")
	})
	t.Run("storage.collections.writes.upsert_matches", func(t *testing.T) {
		e := setup(t, backing(t))
		e.insert(t, e.ann, api.Values{"title": "first", "key": "K"})
		u := must[data.Row](t)(e.d.Upsert(e.ctx, e.ann, data.Upsert{Collection: e.tasksRef, Space: &e.space, On: []string{"key"}, Values: api.Values{"key": "K", "title": "second"}}, ""))
		if u.Values["title"] != "second" || u.Rev != 2 {
			t.Fatalf("the matched row: %+v", u)
		}
		n := must[data.Row](t)(e.d.Upsert(e.ctx, e.ann, data.Upsert{Collection: e.tasksRef, Space: &e.space, On: []string{"key"}, Values: api.Values{"key": "L", "title": "new"}}, ""))
		if n.ID == u.ID || n.Rev != 1 {
			t.Fatalf("the inserted row: %+v", n)
		}
	})
	t.Run("storage.collections.writes.delete_to_trash", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		d := must[data.Row](t)(e.d.Delete(e.ctx, e.ann, data.Delete{Collection: e.tasksRef, ID: r.ID}))
		if d.DeletedAt == nil || d.Rev != r.Rev+1 {
			t.Fatalf("the trashed row: %+v", d)
		}
		again := must[data.Row](t)(e.d.Delete(e.ctx, e.ann, data.Delete{Collection: e.tasksRef, ID: r.ID}))
		if again.Rev != d.Rev || !again.DeletedAt.Equal(*d.DeletedAt) {
			t.Fatalf("deleting again changed the row: %+v", again)
		}
	})
	t.Run("storage.collections.writes.delete_for_good", func(t *testing.T) {
		e := setup(t, backing(t))
		docs := data.Ref{Namespace: "tasks", Name: "docs"}
		r := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: docs, Values: api.Values{"title": "a"}}, ""))
		if _, err := e.d.Delete(e.ctx, e.ann, data.Delete{Collection: docs, ID: r.ID}); err != nil {
			t.Fatal(err)
		}
		if got := must[[]data.Row](t)(e.d.Get(e.ctx, e.ann, docs, [][16]byte{r.ID}, true)); len(got) != 0 {
			t.Fatalf("a collection without a trash kept the row: %+v", got)
		}
	})
	t.Run("storage.collections.writes.purge_forgets_access", func(t *testing.T) {
		e := setup(t, backing(t))
		docs := data.Ref{Namespace: "tasks", Name: "docs"}
		r := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: docs, Values: api.Values{"title": "a"}}, ""))
		uri := rowURI("tasks", "docs", r.ID)
		if _, err := e.st.Access().Grant(e.ctx, api.ResourceGrant{Resource: uri, Principal: "user:bob", Level: api.LevelView}); err != nil {
			t.Fatal(err)
		}
		must[data.Row](t)(e.d.Delete(e.ctx, e.ann, data.Delete{Collection: docs, ID: r.ID, Purge: true}))
		if l := must[api.Level](t)(e.st.Access().Level(e.ctx, "user:bob", nil, uri)); l != api.LevelNone {
			t.Fatalf("a purged row kept its grant: %v", l)
		}
	})
	t.Run("storage.collections.writes.restore", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		d := must[data.Row](t)(e.d.Delete(e.ctx, e.ann, data.Delete{Collection: e.tasksRef, ID: r.ID}))
		res := must[data.Row](t)(e.d.Restore(e.ctx, e.ann, data.Restore{Collection: e.tasksRef, ID: r.ID}))
		if res.DeletedAt != nil || res.Rev != d.Rev+1 {
			t.Fatalf("the restored row: %+v", res)
		}
		again := must[data.Row](t)(e.d.Restore(e.ctx, e.ann, data.Restore{Collection: e.tasksRef, ID: r.ID}))
		if again.Rev != res.Rev || again.DeletedAt != nil {
			t.Fatalf("restoring again changed the row: %+v", again)
		}
	})
	t.Run("storage.collections.writes.history_kept", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a", "points": int64(1)})
		must[data.Row](t)(e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"title": "b"}}, ""))
		h, _, err := e.d.History(e.ctx, e.ann, e.tasksRef, r.ID, 0, "")
		if err != nil || len(h) != 2 || h[0].Rev != 2 || h[0].By != "user:ann" {
			t.Fatalf("the history: %+v %v", h, err)
		}
		c := h[0].Changes["title"]
		if c.Before != "a" || c.After != "b" {
			t.Fatalf("the field's change: %+v", c)
		}
		absent := h[0].Changes["due"]
		if absent.HasBefore || absent.HasAfter {
			t.Fatalf("an absent value: %+v", absent)
		}
	})
	t.Run("storage.collections.writes.history_listed", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		for i := 0; i < 3; i++ {
			must[data.Row](t)(e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"title": fmt.Sprintf("v%d", i)}}, ""))
		}
		h, next, err := e.d.History(e.ctx, e.ann, e.tasksRef, r.ID, 2, "")
		if err != nil || len(h) != 2 || h[0].Rev != 4 || next == "" {
			t.Fatalf("a page: %+v %v %q", h, err, next)
		}
	})
	t.Run("storage.collections.writes.batch_enqueues", func(t *testing.T) {
		e := setup(t, backing(t))
		rs, err := e.d.Batch(e.ctx, e.alone, []data.Op{{Enqueue: &data.Enqueue{Kind: "tasks.index"}}}, "")
		if err != nil || len(rs) != 1 || rs[0].Job == nil {
			t.Fatalf("the app's enqueue: %+v %v", rs, err)
		}
		_, err = e.d.Batch(e.ctx, e.ann, []data.Op{{Enqueue: &data.Enqueue{Kind: "tasks.index"}}}, "")
		is(t, err, api.ErrDenied, "a person enqueues in a batch")
	})
	t.Run("storage.collections.writes.import_each_row", func(t *testing.T) {
		e := setup(t, backing(t))
		ir := must[data.ImportResult](t)(e.d.Import(e.ctx, e.ann, data.Import{Collection: e.tasksRef, Space: &e.space,
			Rows: []api.Values{{"title": "a"}, {"points": int64(1)}, {"title": "b"}}}))
		if ir.Inserted != 2 || len(ir.Failed) != 1 || ir.Failed[0].Index != 1 {
			t.Fatalf("the import: %+v", ir)
		}
	})
	t.Run("storage.collections.writes.idempotent_writes", func(t *testing.T) {
		e := setup(t, backing(t))
		in := data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "a"}}
		a := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, in, "k"))
		b := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, in, "k"))
		if a.ID != b.ID {
			t.Fatal("a repeated key wrote again")
		}
		in.Values = api.Values{"title": "b"}
		_, err := e.d.Insert(e.ctx, e.ann, in, "k")
		is(t, err, api.ErrInvalid, "another request with the key")
	})
	t.Run("storage.collections.writes.row_resource", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		if l := must[api.Level](t)(e.st.Access().Level(e.ctx, "user:ann", nil, spaceURI(e.space))); l != api.LevelManage {
			t.Fatalf("ann's level on her space: %v", l)
		}
		notes := data.Ref{Namespace: "tasks", Name: "notes"}
		must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: notes, Values: api.Values{"text": "x"}}, ""))
		if got := must[data.Page](t)(e.d.Find(e.ctx, e.bob, data.Query{Collection: notes})); len(got.Rows) != 0 {
			t.Fatalf("bob read ann's user row: %+v", got.Rows)
		}
		docs := data.Ref{Namespace: "tasks", Name: "docs"}
		doc := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: docs, Values: api.Values{"title": "x"}}, ""))
		if l := must[api.Level](t)(e.st.Access().Level(e.ctx, "user:ann", nil, rowURI("tasks", "docs", doc.ID))); l != api.LevelManage {
			t.Fatalf("the global row's owner: %v", l)
		}
		_ = r
	})
	t.Run("storage.collections.writes.place_between", func(t *testing.T) {
		e := setup(t, backing(t))
		before := map[[16]byte]string{}
		a := card(t, e, api.Values{"title": "a", "state": "todo"})
		b := card(t, e, api.Values{"title": "b", "state": "todo"})
		c := card(t, e, api.Values{"title": "c", "state": "todo"})
		for _, r := range []data.Row{a, b, c} {
			before[r.ID] = cardKey(r)
		}
		d := card(t, e, api.Values{"title": "d", "state": "todo"}, placeAfter(a.ID))
		e1 := card(t, e, api.Values{"title": "e", "state": "todo"}, placeBefore(a.ID))
		card(t, e, api.Values{"title": "f", "state": "todo"}, data.FieldOp{Field: "rank", Op: "place",
			Value: data.Place{After: &d.ID, Before: &b.ID}})
		if got := cardTitles(t, e, "todo"); !slices.Equal(got, []string{"e", "a", "d", "f", "b", "c"}) {
			t.Fatalf("the order: %v", got)
		}
		for _, r := range []data.Row{a, b, c} {
			if got := cardKey(oneRow(t, e, r.ID)); got != before[r.ID] {
				t.Fatalf("%s moved with a neighbour: %q to %q", r.Values["title"], before[r.ID], got)
			}
		}
		if _, err := e.d.Update(e.ctx, e.ann, data.Update{Collection: cardsRef, ID: b.ID,
			Ops: []data.FieldOp{placeBefore(e1.ID)}}, ""); err != nil {
			t.Fatal(err)
		}
		if got := cardTitles(t, e, "todo"); !slices.Equal(got, []string{"b", "e", "a", "d", "f", "c"}) {
			t.Fatalf("the order after moving b: %v", got)
		}
		other := card(t, e, api.Values{"title": "x", "state": "doing"})
		_, err := e.d.Insert(e.ctx, e.ann, data.Insert{Collection: cardsRef, Space: &e.space,
			Values: api.Values{"title": "y", "state": "todo"}, Ops: []data.FieldOp{placeAfter(other.ID)}}, "")
		is(t, err, api.ErrInvalid, "a neighbour in another state")
		_, err = e.d.Insert(e.ctx, e.ann, data.Insert{Collection: cardsRef, Space: &e.space,
			Values: api.Values{"title": "z", "state": "todo", "rank": "V"}}, "")
		is(t, err, api.ErrInvalid, "an order field set by value")
	})
	t.Run("storage.collections.writes.order_rekey", func(t *testing.T) {
		e := setup(t, backing(t))
		first := card(t, e, api.Values{"title": "first", "state": "todo"})
		second := card(t, e, api.Values{"title": "second", "state": "todo"})
		var inserted []string
		for i := 0; i < 500; i++ {
			title := fmt.Sprintf("n%d", i)
			card(t, e, api.Values{"title": title, "state": "todo"}, placeAfter(first.ID))
			inserted = append(inserted, title)
		}
		slices.Reverse(inserted)
		want := append([]string{"first"}, inserted...)
		want = append(want, "second")
		if got := cardTitles(t, e, "todo"); !slices.Equal(got, want) {
			t.Fatalf("the order after 500 places: %d rows, first %v last %v", len(got), got[:3], got[len(got)-3:])
		}
		rows := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: cardsRef,
			Where: map[string]any{"state": "todo"}}))
		for _, r := range rows.Rows {
			if n := len(cardKey(r)); n > data.MaxOrderKey {
				t.Fatalf("%s's key is %d bytes", r.Values["title"], n)
			}
		}
		_ = second
	})
	t.Run("storage.collections.writes.tree_acyclic", func(t *testing.T) {
		e := setup(t, backing(t))
		a := card(t, e, api.Values{"title": "a", "state": "todo", "area": "x"})
		b := card(t, e, api.Values{"title": "b", "state": "todo", "area": "x", "parent": cardURI(a.ID)})
		c := card(t, e, api.Values{"title": "c", "state": "todo", "area": "x", "parent": cardURI(b.ID)})
		_, err := e.d.Update(e.ctx, e.ann, data.Update{Collection: cardsRef, ID: a.ID, Patch: api.Values{"parent": cardURI(c.ID)}}, "")
		is(t, err, api.ErrInvalid, "a move under its own descendant")
		_, err = e.d.Update(e.ctx, e.ann, data.Update{Collection: cardsRef, ID: a.ID, Patch: api.Values{"parent": cardURI(a.ID)}}, "")
		is(t, err, api.ErrInvalid, "a move under itself")
		var wg sync.WaitGroup
		errs := make([]error, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, errs[0] = e.d.Update(e.ctx, e.ann, data.Update{Collection: cardsRef, ID: a.ID, Patch: api.Values{"parent": cardURI(c.ID)}}, "")
		}()
		go func() {
			defer wg.Done()
			_, errs[1] = e.d.Update(e.ctx, e.ann, data.Update{Collection: cardsRef, ID: c.ID, Patch: api.Values{"parent": cardURI(a.ID)}}, "")
		}()
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
			} else {
				is(t, err, api.ErrInvalid, "a concurrent move")
			}
		}
		if ok > 1 {
			t.Fatalf("%d concurrent moves both landed", ok)
		}
		assertNoCycle(t, e)
		_ = b
	})
	t.Run("storage.collections.writes.tree_moves_with", func(t *testing.T) {
		e := setup(t, backing(t))
		a := card(t, e, api.Values{"title": "a", "state": "todo", "area": "x"})
		b := card(t, e, api.Values{"title": "b", "state": "todo", "area": "x", "parent": cardURI(a.ID)})
		c := card(t, e, api.Values{"title": "c", "state": "todo", "area": "x", "parent": cardURI(b.ID)})
		r := card(t, e, api.Values{"title": "r", "state": "todo", "area": "y"})
		_, err := e.d.Update(e.ctx, e.ann, data.Update{Collection: cardsRef, ID: a.ID,
			Patch: api.Values{"parent": cardURI(r.ID), "area": "y"}}, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range [][16]byte{b.ID, c.ID} {
			if got := oneRow(t, e, id).Values["area"]; got != "y" {
				t.Fatalf("a row under the moved one kept area %v", got)
			}
		}
		if _, err := data.ParseCollections([]byte(`[{"name":"x","fields":[
			{"name":"state","type":"enum","values":["a"]},
			{"name":"rank","type":"order","group":"state"},
			{"name":"parent","type":"ref","collection":"x","to":"x","tree":true,"movesWith":"state"}]}]`)); !errors.Is(err, api.ErrInvalid) {
			t.Fatalf("movesWith a group field: %v", err)
		}
	})
}

// readableThroughSet checks that a caller reads what any principal of its set
// is granted: a group the hub forwards with the call, and a group of
// Rookery's that holds it, however deep, for the rows of a space and for a
// global row alike.
func readableThroughSet(t *testing.T, e *env) {
	t.Helper()
	const idp, eng = "login.example.test", "group:eng@login.example.test"
	zed := api.Actor{Principal: "user:zed@" + idp, Groups: []string{eng}}
	notForwarded := api.Actor{Principal: zed.Principal}
	otherGroup := api.Actor{Principal: zed.Principal, Groups: []string{"group:ops@" + idp}}
	docs := data.Ref{Namespace: "tasks", Name: "docs"}
	doc := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: docs, Values: api.Values{"title": "a"}}, ""))
	e.insert(t, e.ann, api.Values{"title": "a"})
	// Once an administrator narrows the container, record grants count.
	if err := e.st.Access().Revoke(e.ctx, data.AppURI("tasks"), "*"); err != nil {
		t.Fatal(err)
	}
	crew, err := e.st.Groups().Create(e.ctx, "crew", "")
	if err != nil {
		t.Fatal(err)
	}
	outer, err := e.st.Groups().Create(e.ctx, "outer", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range [][2]string{{crew.Principal, eng}, {outer.Principal, crew.Principal}} {
		if err := e.st.Groups().AddMember(e.ctx, m[0], m[1]); err != nil {
			t.Fatal(err)
		}
	}
	reads := func(a api.Actor, ref data.Ref) bool {
		p, err := e.d.Find(e.ctx, a, data.Query{Collection: ref})
		if errors.Is(err, api.ErrDenied) {
			return false
		}
		return len(must[data.Page](t)(p, err).Rows) > 0
	}
	for _, x := range []struct {
		what     string
		ref      data.Ref
		resource string
	}{
		{"the rows of a space", e.tasksRef, spaceURI(e.space)},
		{"a global row", docs, rowURI("tasks", "docs", doc.ID)},
	} {
		if reads(zed, x.ref) {
			t.Fatalf("%s: read before any grant", x.what)
		}
		for _, grantee := range []string{eng, crew.Principal, outer.Principal} {
			if _, err := e.st.Access().Grant(e.ctx, api.ResourceGrant{Resource: x.resource, Principal: grantee, Level: api.LevelView}); err != nil {
				t.Fatal(err)
			}
			if !reads(zed, x.ref) {
				t.Fatalf("%s: not read through a grant to %s", x.what, grantee)
			}
			if reads(notForwarded, x.ref) || reads(otherGroup, x.ref) {
				t.Fatalf("%s: read through a grant to %s without the group forwarded", x.what, grantee)
			}
			if err := e.st.Access().Revoke(e.ctx, x.resource, grantee); err != nil {
				t.Fatal(err)
			}
			if reads(zed, x.ref) {
				t.Fatalf("%s: read after the grant to %s was revoked", x.what, grantee)
			}
		}
	}
}

func readRules(t *testing.T, backing Backing) {
	t.Run("storage.collections.reads.readable_rows", func(t *testing.T) {
		e := setup(t, backing(t))
		e.insert(t, e.ann, api.Values{"title": "a"})
		if p := must[data.Page](t)(e.d.Find(e.ctx, e.bob, data.Query{Collection: e.tasksRef})); len(p.Rows) != 0 {
			t.Fatalf("bob read ann's rows: %+v", p.Rows)
		}
		readableThroughSet(t, e)
	})
	t.Run("storage.collections.reads.trash_apart", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		must[data.Row](t)(e.d.Delete(e.ctx, e.ann, data.Delete{Collection: e.tasksRef, ID: r.ID}))
		if p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef})); len(p.Rows) != 0 {
			t.Fatalf("the trash is in every read: %+v", p.Rows)
		}
		if p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Trashed: true})); len(p.Rows) != 1 {
			t.Fatalf("the trash: %+v", p.Rows)
		}
		docs := data.Ref{Namespace: "tasks", Name: "docs"}
		_, err := e.d.Find(e.ctx, e.ann, data.Query{Collection: docs, Trashed: true})
		is(t, err, api.ErrInvalid, "the trash of a collection without one")
	})
	t.Run("storage.collections.reads.filter_two_valued", func(t *testing.T) {
		e := setup(t, backing(t))
		a := e.insert(t, e.ann, api.Values{"title": "a", "points": int64(1)})
		e.insert(t, e.ann, api.Values{"title": "b"})
		for _, c := range []struct {
			where  map[string]any
			rows   int
			reason string
		}{
			{map[string]any{"points": nil}, 1, "eq null"},
			{map[string]any{"points": map[string]any{"ne": nil}}, 1, "ne null"},
			{map[string]any{"and": []any{}}, 2, "an empty and"},
			{map[string]any{"or": []any{}}, 0, "an empty or"},
		} {
			p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Where: c.where}))
			if len(p.Rows) != c.rows {
				t.Fatalf("%s: %+v", c.reason, p.Rows)
			}
		}
		_ = a
	})
	t.Run("storage.collections.reads.filter_types", func(t *testing.T) {
		e := setup(t, backing(t))
		e.insert(t, e.ann, api.Values{"title": "Alpha", "points": int64(2), "at": "2026-11-29T10:00:00Z", "meta": map[string]any{"a": int64(1), "b": int64(2)}})
		if p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Where: map[string]any{"title": "Alpha"}})); len(p.Rows) != 1 {
			t.Fatalf("text: %+v", p.Rows)
		}
		if p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Where: map[string]any{"at": "2026-11-29T11:00:00+01:00"}})); len(p.Rows) != 1 {
			t.Fatalf("an instant with an offset: %+v", p.Rows)
		}
		if p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Where: map[string]any{"meta": map[string]any{"eq": map[string]any{"b": int64(2), "a": int64(1)}}}})); len(p.Rows) != 1 {
			t.Fatalf("a map whatever the order: %+v", p.Rows)
		}
	})
	t.Run("storage.collections.reads.filter_operators_by_type", func(t *testing.T) {
		e := setup(t, backing(t))
		_, err := e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Where: map[string]any{"meta": map[string]any{"gt": 1}}})
		is(t, err, api.ErrInvalid, "a comparison on json")
		_, err = e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Where: map[string]any{"title": map[string]any{"contains": "x"}}})
		is(t, err, api.ErrInvalid, "contains on text")
	})
	t.Run("storage.collections.reads.filter_limits", func(t *testing.T) {
		e := setup(t, backing(t))
		deep := map[string]any{"title": "x"}
		for i := 0; i < 18; i++ {
			deep = map[string]any{"not": deep}
		}
		_, err := e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Where: deep})
		is(t, err, api.ErrInvalid, "a filter nested too deep")
		many := make([]any, 1001)
		for i := range many {
			many[i] = int64(i)
		}
		_, err = e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Where: map[string]any{"points": map[string]any{"in": many}}})
		is(t, err, api.ErrInvalid, "too many in values")
	})
	t.Run("storage.collections.reads.search_matches", func(t *testing.T) {
		e := setup(t, backing(t))
		a := e.insert(t, e.ann, api.Values{"title": "alpha beta"})
		e.insert(t, e.ann, api.Values{"title": "alpha gamma"})
		for _, q := range []struct {
			text   string
			rows   int
			reason string
		}{
			{"alpha beta", 1, "every word"},
			{`"alpha beta"`, 1, "a phrase"},
			{"gamma or beta", 2, "an or"},
			{"alpha -gamma", 1, "a word not"},
		} {
			p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Search: q.text}))
			if len(p.Rows) != q.rows {
				t.Fatalf("%s: %+v", q.reason, p.Rows)
			}
		}
		_ = a
	})
	t.Run("storage.collections.reads.no_search_in_logs", func(t *testing.T) {
		e := setup(t, backing(t))
		_, err := e.d.Find(e.ctx, e.ann, data.Query{Collection: data.Ref{Namespace: "tasks", Name: "events"}, Search: "x"})
		is(t, err, api.ErrInvalid, "a search of a log")
	})
	t.Run("storage.collections.reads.order_fields", func(t *testing.T) {
		e := setup(t, backing(t))
		for _, title := range []string{"Delta", "alpha", "Ägypten"} {
			e.insert(t, e.ann, api.Values{"title": title})
		}
		p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, OrderBy: []data.Order{{Field: "title"}}}))
		if len(p.Rows) != 3 || p.Rows[0].Values["title"] != "Delta" || p.Rows[1].Values["title"] != "alpha" || p.Rows[2].Values["title"] != "Ägypten" {
			t.Fatalf("the code point order: %+v", p.Rows)
		}
		_, err := e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, OrderBy: []data.Order{{Field: "meta"}}})
		is(t, err, api.ErrInvalid, "ordering by json")
	})
	t.Run("storage.collections.reads.order_by_relevance", func(t *testing.T) {
		e := setup(t, backing(t))
		doc := func(text string) map[string]any {
			return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "text", "text": text}}}
		}
		a := e.insert(t, e.ann, api.Values{"title": "plan", "body": doc("long text")})
		e.insert(t, e.ann, api.Values{"title": "other", "body": doc("the plan is here")})
		p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Search: "plan"}))
		if len(p.Rows) != 2 || p.Rows[0].ID != a.ID {
			t.Fatalf("the best match is not first: %+v", p.Rows)
		}
	})
	t.Run("storage.collections.reads.page_limits", func(t *testing.T) {
		e := setup(t, backing(t))
		for i := 0; i < 3; i++ {
			e.insert(t, e.ann, api.Values{"title": fmt.Sprintf("t%d", i), "points": int64(i)})
		}
		p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, OrderBy: []data.Order{{Field: "points"}}, Limit: 2}))
		if len(p.Rows) != 2 || p.Next == "" {
			t.Fatalf("a page: %+v", p)
		}
	})
	t.Run("storage.collections.reads.cursor_continues", func(t *testing.T) {
		e := setup(t, backing(t))
		for i := 0; i < 3; i++ {
			e.insert(t, e.ann, api.Values{"title": fmt.Sprintf("t%d", i), "points": int64(i)})
		}
		q := data.Query{Collection: e.tasksRef, OrderBy: []data.Order{{Field: "points"}}, Limit: 2}
		p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, q))
		q.After = p.Next
		p2 := must[data.Page](t)(e.d.Find(e.ctx, e.ann, q))
		if len(p2.Rows) != 1 || p2.Rows[0].Values["points"] != int64(2) || p2.Next != "" {
			t.Fatalf("the next page: %+v", p2)
		}
	})
	t.Run("storage.collections.reads.get_by_ids", func(t *testing.T) {
		e := setup(t, backing(t))
		a := e.insert(t, e.ann, api.Values{"title": "a"})
		got := must[[]data.Row](t)(e.d.Get(e.ctx, e.ann, e.tasksRef, [][16]byte{a.ID, {1}}, false))
		if len(got) != 1 || got[0].ID != a.ID {
			t.Fatalf("by ids: %+v", got)
		}
		many := make([][16]byte, 1001)
		_, err := e.d.Get(e.ctx, e.ann, e.tasksRef, many, false)
		is(t, err, api.ErrInvalid, "more than 1000 ids")
	})
	t.Run("storage.collections.reads.include_references", func(t *testing.T) {
		e := setup(t, backing(t))
		parent := e.insert(t, e.ann, api.Values{"title": "parent"})
		e.insert(t, e.ann, api.Values{"title": "child", "parent": "task://" + filterID(parent.ID)})
		p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Include: []string{"parent"}}))
		if len(p.Included) != 1 || p.Included[0].Row.ID != parent.ID {
			t.Fatalf("the included rows: %+v", p.Included)
		}
	})
	t.Run("storage.collections.reads.select_fields", func(t *testing.T) {
		e := setup(t, backing(t))
		e.insert(t, e.ann, api.Values{"title": "a", "points": int64(1)})
		p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Select: []string{"title"}}))
		if len(p.Rows) != 1 || len(p.Rows[0].Values) != 1 || p.Rows[0].Values["title"] != "a" {
			t.Fatalf("the selected fields: %+v", p.Rows[0].Values)
		}
		_, err := e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Select: []string{"nosuch"}})
		is(t, err, api.ErrInvalid, "an unknown selected field")
	})
	t.Run("storage.collections.reads.count_matches", func(t *testing.T) {
		e := setup(t, backing(t))
		e.insert(t, e.ann, api.Values{"title": "a", "status": "doing"})
		e.insert(t, e.ann, api.Values{"title": "b"})
		if n := must[uint64](t)(e.d.Count(e.ctx, e.ann, data.Query{Collection: e.tasksRef, Where: map[string]any{"status": "doing"}})); n != 1 {
			t.Fatalf("the count: %d", n)
		}
	})
	t.Run("storage.collections.reads.aggregates", func(t *testing.T) {
		e := setup(t, backing(t))
		e.insert(t, e.ann, api.Values{"title": "a", "status": "doing", "points": int64(2)})
		e.insert(t, e.ann, api.Values{"title": "b", "status": "doing", "points": int64(3)})
		e.insert(t, e.ann, api.Values{"title": "c"})
		g := must[[]data.Group](t)(e.d.Aggregate(e.ctx, e.ann, data.Aggregate{Collection: e.tasksRef, GroupBy: []string{"status"},
			Measures: []data.Measure{{Op: "count", As: "n"}, {Op: "sum", Field: "points", As: "s"}, {Op: "min", Field: "points", As: "lo"}, {Op: "max", Field: "points", As: "hi"}}}))
		if len(g) != 2 {
			t.Fatalf("the groups: %+v", g)
		}
		for _, x := range g {
			if x.Group["status"] == "doing" && (x.Values["n"] != int64(2) || x.Values["s"] != int64(5) || x.Values["lo"] != int64(2) || x.Values["hi"] != int64(3)) {
				t.Fatalf("the doing group: %+v", x)
			}
		}
	})
	t.Run("storage.collections.reads.tree_walk", func(t *testing.T) {
		e := setup(t, backing(t))
		a := card(t, e, api.Values{"title": "a", "state": "todo"})
		b := card(t, e, api.Values{"title": "b", "state": "todo", "parent": cardURI(a.ID)})
		c := card(t, e, api.Values{"title": "c", "state": "todo", "parent": cardURI(a.ID)}, placeAfter(b.ID))
		d := card(t, e, api.Values{"title": "d", "state": "todo", "parent": cardURI(b.ID)})
		up := must[[]data.Row](t)(e.d.Ancestors(e.ctx, e.ann, cardsRef, d.ID))
		if titles(up) != "a,b" {
			t.Fatalf("the ancestors: %v", titles(up))
		}
		p := must[data.Page](t)(e.d.Descendants(e.ctx, e.ann, cardsRef, a.ID, 1, ""))
		if titles(p.Rows) != "b,c" || p.Next != "" {
			t.Fatalf("one level down: %v %q", titles(p.Rows), p.Next)
		}
		p = must[data.Page](t)(e.d.Descendants(e.ctx, e.ann, cardsRef, a.ID, 2, ""))
		if titles(p.Rows) != "b,d,c" {
			t.Fatalf("two levels down: %v", titles(p.Rows))
		}
		_, err := e.d.Descendants(e.ctx, e.ann, cardsRef, a.ID, 0, "")
		is(t, err, api.ErrInvalid, "a walk of depth 0")
		_, err = e.d.Descendants(e.ctx, e.ann, cardsRef, a.ID, 101, "")
		is(t, err, api.ErrInvalid, "a walk of depth 101")

		root := card(t, e, api.Values{"title": "root", "state": "doing"})
		for i := 0; i < 501; i++ {
			card(t, e, api.Values{"title": fmt.Sprintf("k%d", i), "state": "doing", "parent": cardURI(root.ID)})
		}
		p = must[data.Page](t)(e.d.Descendants(e.ctx, e.ann, cardsRef, root.ID, 1, ""))
		if len(p.Rows) != 500 || p.Next == "" {
			t.Fatalf("a page of 500: %d rows, next %q", len(p.Rows), p.Next)
		}
		p2 := must[data.Page](t)(e.d.Descendants(e.ctx, e.ann, cardsRef, root.ID, 1, p.Next))
		if len(p2.Rows) != 1 || p2.Next != "" {
			t.Fatalf("the page after it: %d rows, next %q", len(p2.Rows), p2.Next)
		}
		_ = c
	})
}

func schemaRules(t *testing.T, backing Backing) {
	t.Run("storage.collections.schema.field_options", func(t *testing.T) {
		bad := []string{
			`[{"name":"a","fields":[{"name":"s","type":"sequence","required":true}]}]`,
			`[{"name":"a","fields":[{"name":"o","type":"order","default":"V"}]}]`,
			`[{"name":"a","fields":[{"name":"t","type":"text","min":1}]}]`,
			`[{"name":"a","fields":[{"name":"b","type":"boolean","max":1}]}]`,
			`[{"name":"a","fields":[{"name":"n","type":"integer","minLength":1}]}]`,
			`[{"name":"a","fields":[{"name":"n","type":"integer","maxLength":1}]}]`,
			`[{"name":"a","fields":[{"name":"n","type":"integer","pattern":"^a$"}]}]`,
			`[{"name":"a","fields":[{"name":"t","type":"text","pattern":"("}]}]`,
			`[{"name":"a","fields":[{"name":"e","type":"enum"}]}]`,
			`[{"name":"a","fields":[{"name":"e","type":"enum","values":[1]}]}]`,
			`[{"name":"a","fields":[{"name":"t","type":"text","values":["x"]}]}]`,
			`[{"name":"a","fields":[{"name":"t","type":"text","maxBytes":1}]}]`,
			`[{"name":"a","fields":[{"name":"v","type":"vector"}]}]`,
			`[{"name":"a","fields":[{"name":"v","type":"vector","dimensions":16001}]}]`,
			`[{"name":"a","fields":[{"name":"t","type":"text","to":"thing"}]}]`,
			`[{"name":"a","fields":[{"name":"r","type":"ref","to":"Not A Scheme"}]}]`,
			`[{"name":"a","fields":[{"name":"r","type":"refs","collection":"a"}]}]`,
			`[{"name":"a","fields":[{"name":"r","type":"ref","onDelete":"cascade"}]}]`,
			`[{"name":"a","fields":[{"name":"r","type":"ref","collection":"nosuch","to":"x"}]}]`,
			`[{"name":"a","fields":[{"name":"t","type":"text","group":"x"}]}]`,
			`[{"name":"a","fields":[{"name":"o","type":"order","group":"x"}]}]`,
			`[{"name":"a","fields":[{"name":"o","type":"order","group":"v"},{"name":"v","type":"vector","dimensions":1}]}]`,
			`[{"name":"a","scope":"global","fields":[{"name":"o","type":"order","group":"space"}]}]`,
			`[{"name":"a","fields":[{"name":"p","type":"text","tree":true}]}]`,
			`[{"name":"a","fields":[{"name":"p","type":"ref","collection":"b","to":"b","tree":true}]},{"name":"b","fields":[]}]`,
			`[{"name":"a","fields":[{"name":"p","type":"ref","collection":"a","to":"a","tree":true},
				{"name":"q","type":"ref","collection":"a","to":"a","tree":true}]}]`,
			`[{"name":"a","fields":[{"name":"p","type":"ref","collection":"a","to":"a","movesWith":"x"}]}]`,
			`[{"name":"a","fields":[{"name":"p","type":"ref","collection":"a","to":"a","tree":true,"movesWith":"nosuch"}]}]`,
			`[{"name":"a","fields":[{"name":"s","type":"sequence"},{"name":"p","type":"ref","collection":"a","to":"a","tree":true,"movesWith":"s"}]}]`,
			`[{"name":"a","fields":[{"name":"r","type":"order"},{"name":"p","type":"ref","collection":"a","to":"a","tree":true,"movesWith":"r"}]}]`,
		}
		for _, raw := range bad {
			if _, err := data.ParseCollections([]byte(raw)); !errors.Is(err, api.ErrInvalid) {
				t.Errorf("%s: %v", raw, err)
			}
		}
		e := setup(t, backing(t))
		good := `[{"name":"items","fields":[
			{"name":"title","type":"text","required":true,"minLength":2,"maxLength":8,"pattern":"^[a-z]+$"},
			{"name":"n","type":"integer","min":1,"max":10,"default":1},
			{"name":"s","type":"sequence","group":"title"},
			{"name":"rank","type":"order","group":"title"},
			{"name":"raw","type":"bytes","maxBytes":16},
			{"name":"v","type":"vector","dimensions":2},
			{"name":"link","type":"ref","collection":"items","to":"item"},
			{"name":"links","type":"refs","to":"item"}]}]`
		if err := e.d.Install(e.ctx, "opts", mustDecl(good)); err != nil {
			t.Fatal(err)
		}
		ref := data.Ref{Namespace: "opts", Name: "items"}
		ins := func(v api.Values) error {
			_, err := e.d.Insert(e.ctx, e.ann, data.Insert{Collection: ref, Space: &e.space, Values: v}, "")
			return err
		}
		is(t, ins(api.Values{"n": int64(2)}), api.ErrInvalid, "a missing required field")
		is(t, ins(api.Values{"title": "ok", "n": int64(0)}), api.ErrInvalid, "under min")
		is(t, ins(api.Values{"title": "toolonger", "n": int64(2)}), api.ErrInvalid, "over maxLength")
		is(t, ins(api.Values{"title": "NOPE", "n": int64(2)}), api.ErrInvalid, "against pattern")
		if err := ins(api.Values{"title": "ok", "n": int64(2)}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("storage.collections.schema.log_limits", func(t *testing.T) {
		for _, raw := range []string{
			`[{"name":"a","kind":"log","history":true,"fields":[]}]`,
			`[{"name":"a","kind":"log","trash":true,"fields":[]}]`,
			`[{"name":"a","kind":"log","entity":{"scheme":"a","title":"t"},"fields":[{"name":"t","type":"text"}]}]`,
			`[{"name":"a","kind":"log","fields":[{"name":"n","type":"sequence"}]}]`,
			`[{"name":"a","retention":{"days":7},"fields":[]}]`,
			`[{"name":"a","kind":"log","retention":{"days":0},"fields":[]}]`,
		} {
			if _, err := data.ParseCollections([]byte(raw)); !errors.Is(err, api.ErrInvalid) {
				t.Errorf("%s: %v", raw, err)
			}
		}
	})
	t.Run("storage.collections.schema.unique_per_place", func(t *testing.T) {
		e := setup(t, backing(t))
		e.insert(t, e.ann, api.Values{"title": "a", "key": "K"})
		other := must[data.Space](t)(e.d.CreateSpace(e.ctx, e.bob, data.NewSpace{Name: "Other", Kind: "board"}))
		must[data.Row](t)(e.d.Insert(e.ctx, e.bob, data.Insert{Collection: e.tasksRef, Space: &other.ID, Values: api.Values{"title": "b", "key": "K"}}, ""))
		_, err := e.d.Insert(e.ctx, e.ann, data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "c", "key": "K"}}, "")
		is(t, err, api.ErrExists, "a unique value in one space")
	})
	t.Run("storage.collections.schema.case_insensitive_unique", func(t *testing.T) {
		e := setup(t, backing(t))
		raw := `[{"name":"a","fields":[{"name":"slug","type":"text","unique":true,"caseInsensitive":true}]}]`
		if err := e.d.Install(e.ctx, "ci", mustDecl(raw)); err != nil {
			t.Fatal(err)
		}
		ref := data.Ref{Namespace: "ci", Name: "a"}
		must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: ref, Space: &e.space, Values: api.Values{"slug": "Intro"}}, ""))
		_, err := e.d.Insert(e.ctx, e.ann, data.Insert{Collection: ref, Space: &e.space, Values: api.Values{"slug": "intro"}}, "")
		is(t, err, api.ErrExists, "a case-insensitive unique")
	})
	t.Run("storage.collections.schema.schemes_unique", func(t *testing.T) {
		e := setup(t, backing(t))
		raw := `[{"name":"a","entity":{"scheme":"thing","title":"t"},"fields":[{"name":"t","type":"text"}]}]`
		if err := e.d.Install(e.ctx, "one", mustDecl(raw)); err != nil {
			t.Fatal(err)
		}
		if err := e.d.Install(e.ctx, "two", mustDecl(raw)); !errors.Is(err, api.ErrExists) {
			t.Fatalf("a scheme taken twice: %v", err)
		}
		if _, err := data.ParseCollections([]byte(`[{"name":"a","entity":{"scheme":"space","title":"t"},"fields":[{"name":"t","type":"text"}]}]`)); !errors.Is(err, api.ErrInvalid) {
			t.Fatalf("a reserved scheme: %v", err)
		}
	})
	t.Run("storage.collections.schema.search_on_text", func(t *testing.T) {
		if _, err := data.ParseCollections([]byte(`[{"name":"a","fields":[{"name":"n","type":"integer","search":true}]}]`)); !errors.Is(err, api.ErrInvalid) {
			t.Fatalf("search on an integer: %v", err)
		}
		for _, typ := range []string{"text", "longtext", "richtext", "enum", "path"} {
			f := `{"name":"v","type":"` + typ + `","search":true`
			if typ == "enum" {
				f += `,"values":["a"]`
			}
			f += `}`
			if _, err := data.ParseCollections([]byte(`[{"name":"a","fields":[` + f + `]}]`)); err != nil {
				t.Errorf("%s: %v", typ, err)
			}
		}
	})
	t.Run("storage.collections.schema.other_changes_need_steps", func(t *testing.T) {
		e := setup(t, backing(t))
		v1 := `[{"name":"items","fields":[{"name":"title","type":"text"},{"name":"old","type":"text"}]}]`
		if err := e.d.Install(e.ctx, "shop", mustDecl(v1)); err != nil {
			t.Fatal(err)
		}
		v2 := `[{"name":"items","fields":[{"name":"title","type":"text"}]}]`
		err := e.d.Install(e.ctx, "shop", mustDecl(v2))
		var se *data.SchemaError
		if !errors.As(err, &se) || !errors.Is(err, api.ErrPrecondition) || !strings.Contains(err.Error(), "old") {
			t.Fatalf("a breaking change without steps: %v", err)
		}
	})
	t.Run("storage.collections.schema.unique_against_rows", func(t *testing.T) {
		e := setup(t, backing(t))
		v1 := `[{"name":"items","fields":[{"name":"title","type":"text"}]}]`
		if err := e.d.Install(e.ctx, "shop", mustDecl(v1)); err != nil {
			t.Fatal(err)
		}
		ref := data.Ref{Namespace: "shop", Name: "items"}
		must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: ref, Space: &e.space, Values: api.Values{"title": "same"}}, ""))
		must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: ref, Space: &e.space, Values: api.Values{"title": "same"}}, ""))
		v2 := `[{"name":"items","unique":[["title"]],"fields":[{"name":"title","type":"text"}]}]`
		if err := e.d.Install(e.ctx, "shop", mustDecl(v2)); !errors.Is(err, api.ErrConflict) {
			t.Fatalf("a unique set rows break: %v", err)
		}
	})
	t.Run("storage.collections.schema.uninstall_keeps", func(t *testing.T) {
		e := setup(t, backing(t))
		v1 := `[{"name":"items","fields":[{"name":"title","type":"text"}]}]`
		if err := e.d.Install(e.ctx, "shop", mustDecl(v1)); err != nil {
			t.Fatal(err)
		}
		ref := data.Ref{Namespace: "shop", Name: "items"}
		r := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: ref, Space: &e.space, Values: api.Values{"title": "kept"}}, ""))
		if err := e.d.Uninstall(e.ctx, "shop", false); err != nil {
			t.Fatal(err)
		}
		if err := e.d.Install(e.ctx, "shop", mustDecl(v1)); err != nil {
			t.Fatal(err)
		}
		got := must[[]data.Row](t)(e.d.Get(e.ctx, e.ann, ref, [][16]byte{r.ID}, false))
		if len(got) != 1 {
			t.Fatalf("the kept row: %+v", got)
		}
	})
	t.Run("storage.collections.schema.purge_removes", func(t *testing.T) {
		e := setup(t, backing(t))
		v1 := `[{"name":"items","history":true,"fields":[{"name":"title","type":"text"}]}]`
		if err := e.d.Install(e.ctx, "shop", mustDecl(v1)); err != nil {
			t.Fatal(err)
		}
		ref := data.Ref{Namespace: "shop", Name: "items"}
		r := must[data.Row](t)(e.d.Insert(e.ctx, e.ann, data.Insert{Collection: ref, Space: &e.space, Values: api.Values{"title": "a"}}, ""))
		must[data.Row](t)(e.d.Update(e.ctx, e.ann, data.Update{Collection: ref, ID: r.ID, Patch: api.Values{"title": "b"}}, ""))
		if err := e.d.Uninstall(e.ctx, "shop", true); err != nil {
			t.Fatal(err)
		}
		if err := e.d.Install(e.ctx, "shop", mustDecl(v1)); err != nil {
			t.Fatal(err)
		}
		if got := must[[]data.Row](t)(e.d.Get(e.ctx, e.ann, ref, [][16]byte{r.ID}, true)); len(got) != 0 {
			t.Fatalf("a purged row stayed: %+v", got)
		}
		if h, _, err := e.d.History(e.ctx, e.ann, ref, r.ID, 0, ""); err == nil && len(h) != 0 {
			t.Fatalf("purged history: %+v %v", h, err)
		}
	})
}

func feedRules(t *testing.T, backing Backing) {
	t.Run("storage.collections.feed.change_per_write", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		must[data.Row](t)(e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID, Patch: api.Values{"title": "b"}}, ""))
		must[data.Row](t)(e.d.Delete(e.ctx, e.ann, data.Delete{Collection: e.tasksRef, ID: r.ID}))
		must[data.Row](t)(e.d.Restore(e.ctx, e.ann, data.Restore{Collection: e.tasksRef, ID: r.ID}))
		must[data.Row](t)(e.d.Delete(e.ctx, e.ann, data.Delete{Collection: e.tasksRef, ID: r.ID, Purge: true}))
		var got []data.FeedEvent
		zero := uint64(0)
		fctx, cancel := context.WithCancel(e.ctx)
		err := e.d.Changes(fctx, e.alone, []data.Ref{e.tasksRef}, &zero, func(ev data.FeedEvent) error {
			got = append(got, ev)
			if len(got) == 5 {
				cancel()
			}
			return nil
		})
		if !errors.Is(err, context.Canceled) || len(got) != 5 {
			t.Fatalf("the changes: %v %d", err, len(got))
		}
		ops := []string{"insert", "update", "delete", "restore", "purge"}
		for i, ev := range got {
			if ev.Op != ops[i] {
				t.Fatalf("change %d: %+v", i, ev)
			}
		}
	})
	t.Run("storage.collections.feed.no_late_positions", func(t *testing.T) {
		e := setup(t, backing(t))
		for i := 0; i < 5; i++ {
			e.insert(t, e.ann, api.Values{"title": fmt.Sprintf("t%d", i)})
		}
		var last uint64
		zero := uint64(0)
		fctx, cancel := context.WithCancel(e.ctx)
		err := e.d.Changes(fctx, e.alone, []data.Ref{e.tasksRef}, &zero, func(ev data.FeedEvent) error {
			if ev.Seq <= last {
				t.Fatalf("the feed went back: %d then %d", last, ev.Seq)
			}
			last = ev.Seq
			if last == 5 {
				cancel()
			}
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the feed: %v", err)
		}
	})
	t.Run("storage.collections.feed.feed_trimmed", func(t *testing.T) {
		e := setup(t, backing(t))
		if e.b.TrimFeed == nil {
			t.Skip("the backend gives no way to trim the feed")
		}
		e.insert(t, e.ann, api.Values{"title": "a"})
		if err := e.b.TrimFeed(e.ctx, 3); err != nil {
			t.Fatal(err)
		}
		zero := uint64(0)
		err := e.d.Changes(e.ctx, e.alone, []data.Ref{e.tasksRef}, &zero, func(data.FeedEvent) error { return nil })
		var fe *api.FailureError
		if !errors.As(err, &fe) || fe.Failure.Reason != "data.feed.trimmed" {
			t.Fatalf("a trimmed feed: %v", err)
		}
	})
	t.Run("storage.collections.feed.follow_own", func(t *testing.T) {
		e := setup(t, backing(t))
		err := e.d.Changes(e.ctx, e.ann, []data.Ref{e.tasksRef}, nil, func(data.FeedEvent) error { return nil })
		is(t, err, api.ErrDenied, "a person follows the feed")
		err = e.d.Changes(e.ctx, api.Actor{Principal: "node:other"}, []data.Ref{e.tasksRef}, nil, func(data.FeedEvent) error { return nil })
		is(t, err, api.ErrDenied, "another app follows it")
		e.insert(t, e.ann, api.Values{"title": "a"})
		ctx, cancel := context.WithCancel(e.ctx)
		defer cancel()
		zero := uint64(0)
		n := 0
		err = e.d.Changes(ctx, e.alone, []data.Ref{e.tasksRef}, &zero, func(data.FeedEvent) error {
			n++
			cancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) || n != 1 {
			t.Fatalf("the app's own feed: %v %d", err, n)
		}
	})
	t.Run("storage.collections.feed.follow_with_rows", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		_ = r
		ctx, cancel := context.WithCancel(e.ctx)
		defer cancel()
		zero := uint64(0)
		seen := 0
		err := e.d.Changes(ctx, e.alone, []data.Ref{e.tasksRef}, &zero, func(ev data.FeedEvent) error {
			seen++
			if ev.Op == "insert" && (ev.Row == nil || ev.Row.Values["title"] != "a") {
				t.Fatalf("an insert without its row: %+v", ev)
			}
			cancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the feed: %v", err)
		}
	})
	t.Run("storage.collections.feed.feed_signal", func(t *testing.T) {
		e := setup(t, backing(t))
		if e.b.Signals == nil {
			t.Skip("the backend gives no signals")
		}
		ch := e.b.Signals.Signal(e.ctx, "data:tasks/tasks")
		e.insert(t, e.ann, api.Values{"title": "a"})
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal("no signal after a write")
		}
	})
	t.Run("storage.collections.feed.live_reset", func(t *testing.T) {
		e := setup(t, backing(t))
		e.attachLiveRevocation(t)
	})
	t.Run("storage.collections.feed.live_without_signal", func(t *testing.T) {
		e := setup(t, backing(t))
		if e.b.MuteSignals == nil {
			t.Skip("the backing gives no MuteSignals hook")
		}
		ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
		defer cancel()
		events := make(chan data.LiveEvent, 16)
		go func() {
			_ = e.d.Live(ctx, e.ann, data.Query{Collection: e.tasksRef, Where: map[string]any{"status": "doing"}}, func(ev data.LiveEvent) error {
				events <- ev
				return nil
			})
		}()
		next := func() data.LiveEvent {
			t.Helper()
			select {
			case ev := <-events:
				return ev
			case <-ctx.Done():
				t.Fatal("no live event")
			}
			return data.LiveEvent{}
		}
		if ev := next(); ev.Page == nil {
			t.Fatalf("the first page %+v", ev)
		}
		e.b.MuteSignals()
		r := e.insert(t, e.ann, api.Values{"title": "polled", "status": "doing"})
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-events:
				if ev.Change != nil && ev.Change.Op == "added" && ev.Change.ID == r.ID {
					return
				}
			case <-deadline:
				t.Fatal("the live query did not find the row without signals")
			}
		}
	})
	t.Run("storage.collections.feed.feed_kept_a_week", func(t *testing.T) {
		e := setup(t, backing(t))
		if e.b.Sweep == nil {
			t.Skip("the backing gives no Sweep hook")
		}
		now := time.Now()
		a := e.insert(t, e.ann, api.Values{"title": "kept a"})
		b := e.insert(t, e.ann, api.Values{"title": "kept b"})
		read := func(after *uint64, want int) []data.FeedEvent {
			t.Helper()
			ctx, cancel := context.WithCancel(e.ctx)
			defer cancel()
			var got []data.FeedEvent
			_ = e.d.Changes(ctx, e.alone, []data.Ref{e.tasksRef}, after, func(ev data.FeedEvent) error {
				got = append(got, ev)
				if len(got) == want {
					cancel()
				}
				return nil
			})
			cancel()
			if len(got) != want {
				t.Fatalf("the feed gave %d events, want %d", len(got), want)
			}
			return got
		}
		zero := uint64(0)
		first := read(&zero, 2)
		pA, pB := first[0].Seq, first[1].Seq
		if first[0].ID != a.ID || first[1].ID != b.ID || pA >= pB {
			t.Fatalf("the positions: %+v", first)
		}
		// Inside the week, the whole feed is there.
		if err := e.b.Sweep(e.ctx, now.Add(6*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if got := read(&zero, 2); got[0].ID != a.ID || got[1].ID != b.ID {
			t.Fatalf("the feed inside the week: %+v", got)
		}
		// Past it, the feed is trimmed through the last old change.
		if err := e.b.Sweep(e.ctx, now.Add(8*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		err := e.d.Changes(e.ctx, e.alone, []data.Ref{e.tasksRef}, &zero, func(data.FeedEvent) error { return nil })
		var fe *api.FailureError
		if !errors.As(err, &fe) || fe.Failure.Reason != "data.feed.trimmed" {
			t.Fatalf("a trimmed feed: %v", err)
		}
		// A subscriber at the position the feed dropped through is caught
		// up, not out of range.
		kept, cancel := context.WithTimeout(e.ctx, 300*time.Millisecond)
		n := 0
		err = e.d.Changes(kept, e.alone, []data.Ref{e.tasksRef}, &pB, func(data.FeedEvent) error {
			n++
			return nil
		})
		cancel()
		if n != 0 || errors.As(err, &fe) {
			t.Fatalf("reading from the dropped-through position: %v, %d events", err, n)
		}
		// New changes start after it.
		c := e.insert(t, e.ann, api.Values{"title": "kept c"})
		if got := read(&pB, 1); got[0].ID != c.ID {
			t.Fatalf("the change after the trim: %+v", got)
		}
	})
}

func acrossRules(t *testing.T, backing Backing) {
	t.Run("storage.across.one_transaction_for_all", func(t *testing.T) {
		e := setup(t, backing(t))
		ops := []data.Op{
			{Insert: &data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "one"}}},
			{Insert: &data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{}}},
		}
		_, err := e.d.Batch(e.ctx, e.tasks, ops, "")
		var oe *data.OpError
		if !errors.As(err, &oe) || oe.Index != 1 {
			t.Fatalf("the failed op: %v", err)
		}
		if n := must[uint64](t)(e.d.Count(e.ctx, e.ann, data.Query{Collection: e.tasksRef})); n != 0 {
			t.Fatalf("a failed batch wrote %d rows", n)
		}
	})
	t.Run("storage.across.row_write_bundle", func(t *testing.T) {
		e := setup(t, backing(t))
		rs, err := e.d.Batch(e.ctx, e.alone, []data.Op{
			{Insert: &data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "one"}}},
		}, "")
		if err != nil || rs[0].Row == nil {
			t.Fatalf("the bundle: %+v %v", rs, err)
		}
	})
	t.Run("storage.across.row_enqueues_job", func(t *testing.T) {
		e := setup(t, backing(t))
		rs, err := e.d.Batch(e.ctx, e.alone, []data.Op{
			{Insert: &data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "one"}}},
			{Enqueue: &data.Enqueue{Kind: "tasks.index"}},
		}, "")
		if err != nil || rs[1].Job == nil {
			t.Fatalf("the enqueued job: %+v %v", rs, err)
		}
	})
}

func backendRules(t *testing.T, backing Backing) {
	t.Run("storage.backend.atomic_writes", func(t *testing.T) {
		e := setup(t, backing(t))
		_, err := e.d.Insert(e.ctx, e.ann, data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "x", "key": "K"}}, "")
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.d.Insert(e.ctx, e.ann, data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "y", "key": "K"}}, "")
		if err == nil {
			t.Fatal("a conflicting insert was accepted")
		}
		if n := must[uint64](t)(e.d.Count(e.ctx, e.ann, data.Query{Collection: e.tasksRef})); n != 1 {
			t.Fatalf("a failed write left %d rows", n)
		}
	})
	t.Run("storage.backend.visible_after_commit", func(t *testing.T) {
		open := backing(t)
		e := setup(t, open)
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		got := must[[]data.Row](t)(open().Storage.Get(e.ctx, e.ann, e.tasksRef, [][16]byte{r.ID}, false))
		if len(got) != 1 {
			t.Fatalf("another handle does not see the commit: %+v", got)
		}
	})
	t.Run("storage.backend.own_writes", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		if got := must[[]data.Row](t)(e.d.Get(e.ctx, e.ann, e.tasksRef, [][16]byte{r.ID}, false)); len(got) != 1 {
			t.Fatalf("the writer does not read its own write: %+v", got)
		}
	})
	t.Run("storage.backend.no_lost_updates", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a", "points": int64(0)})
		var wg sync.WaitGroup
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := e.d.Update(e.ctx, e.ann, data.Update{Collection: e.tasksRef, ID: r.ID,
					Ops: []data.FieldOp{{Field: "points", Op: "increment", Value: int64(1)}}}, ""); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		got := must[[]data.Row](t)(e.d.Get(e.ctx, e.ann, e.tasksRef, [][16]byte{r.ID}, false))
		if got[0].Values["points"] != int64(10) {
			t.Fatalf("lost updates: %+v", got[0])
		}
	})
	t.Run("storage.backend.serial_counters", func(t *testing.T) {
		e := setup(t, backing(t))
		var wg sync.WaitGroup
		seen := make(chan int64, 10)
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, err := e.d.Insert(e.ctx, e.ann, data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "x"}}, "")
				if err != nil {
					t.Error(err)
					return
				}
				seen <- r.Values["n"].(int64)
			}()
		}
		wg.Wait()
		close(seen)
		got := map[int64]bool{}
		for n := range seen {
			if got[n] {
				t.Fatalf("a number was given twice: %d", n)
			}
			got[n] = true
		}
		if len(got) != 10 {
			t.Fatalf("the numbers: %v", got)
		}
	})
	t.Run("storage.backend.signal_after_commit", func(t *testing.T) {
		e := setup(t, backing(t))
		if e.b.Signals == nil {
			t.Skip("the backend gives no signals")
		}
		ch := e.b.Signals.Signal(e.ctx, "data:tasks/tasks")
		r := e.insert(t, e.ann, api.Values{"title": "a"})
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal("no signal after the commit")
		}
		got := must[[]data.Row](t)(e.d.Get(e.ctx, e.ann, e.tasksRef, [][16]byte{r.ID}, false))
		if len(got) != 1 {
			t.Fatalf("the signalled row is not there: %+v", got)
		}
	})
	t.Run("storage.backend.signal_coalesced", func(t *testing.T) {
		e := setup(t, backing(t))
		if e.b.Signals == nil {
			t.Skip("the backend gives no signals")
		}
		ch := e.b.Signals.Signal(e.ctx, "data:tasks/tasks")
		for i := 0; i < 5; i++ {
			e.insert(t, e.ann, api.Values{"title": fmt.Sprintf("t%d", i)})
		}
		time.Sleep(300 * time.Millisecond) // the slow subscriber lets the notices coalesce
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal("no signal")
		}
		select {
		case <-ch:
			t.Fatal("a second signal was not coalesced")
		case <-time.After(100 * time.Millisecond):
		}
	})
	t.Run("storage.backend.signal_after_gap", func(t *testing.T) {
		e := setup(t, backing(t))
		if e.b.Signals == nil {
			t.Skip("the backend gives no signals")
		}
		if e.b.Gap == nil {
			t.Skip("the backing gives no Gap hook")
		}
		one := e.b.Signals.Signal(e.ctx, "data:tasks/tasks")
		two := e.b.Signals.Signal(e.ctx, "data:chat/rooms")
		e.b.Gap()
		for _, ch := range []<-chan struct{}{one, two} {
			select {
			case <-ch:
			case <-time.After(time.Second):
				t.Fatal("no signal after the gap")
			}
			select {
			case <-ch:
				t.Fatal("a second signal was not coalesced")
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
	t.Run("storage.backend.values_keep_types", func(t *testing.T) {
		e := setup(t, backing(t))
		r := e.insert(t, e.ann, api.Values{"title": "a", "meta": map[string]any{"i": int64(1), "f": 1.5, "s": "x", "l": []any{int64(1), "two"}, "m": map[string]any{"k": true}}})
		m := r.Values["meta"].(map[string]any)
		if m["i"] != int64(1) || m["f"] != 1.5 || m["s"] != "x" || m["m"].(map[string]any)["k"] != true {
			t.Fatalf("the structured values: %#v", m)
		}
		if l := m["l"].([]any); l[0] != int64(1) || l[1] != "two" {
			t.Fatalf("the list: %#v", l)
		}
	})
	t.Run("storage.backend.times_to_the_microsecond", func(t *testing.T) {
		e := setup(t, backing(t))
		at := time.Date(2026, 11, 29, 10, 0, 0, 123456000, time.FixedZone("x", 3600))
		r := e.insert(t, e.ann, api.Values{"title": "a", "at": at})
		got := r.Values["at"].(time.Time)
		if got.Location() != time.UTC || !got.Equal(at) || got.Nanosecond() != 123456000 {
			t.Fatalf("the time: %v", got)
		}
	})
	t.Run("storage.backend.text_by_code_point", func(t *testing.T) {
		e := setup(t, backing(t))
		for _, title := range []string{"alpha", "Delta", "Ägypten"} {
			e.insert(t, e.ann, api.Values{"title": title})
		}
		p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: e.tasksRef, OrderBy: []data.Order{{Field: "title"}}}))
		if len(p.Rows) != 3 || p.Rows[0].Values["title"] != "Delta" || p.Rows[1].Values["title"] != "alpha" || p.Rows[2].Values["title"] != "Ägypten" {
			t.Fatalf("the code point order: %+v", p.Rows)
		}
	})
	t.Run("storage.backend.no_nul_in_text", func(t *testing.T) {
		e := setup(t, backing(t))
		_, err := e.d.Insert(e.ctx, e.ann, data.Insert{Collection: e.tasksRef, Space: &e.space, Values: api.Values{"title": "a\x00b"}}, "")
		is(t, err, api.ErrInvalid, "a NUL in text")
	})
	t.Run("storage.access.spaces_kept", func(t *testing.T) {
		e := setup(t, backing(t))
		archived := true
		s := must[data.Space](t)(e.d.UpdateSpace(e.ctx, e.ann, e.space, data.SpaceChange{Archived: &archived}))
		if !s.Archived {
			t.Fatalf("the space was not archived: %+v", s)
		}
		if got := must[data.Space](t)(e.d.Space(e.ctx, e.ann, data.SpaceRef{ID: &e.space})); got.ID != e.space {
			t.Fatalf("the archived space: %+v", got)
		}
	})
	t.Run("storage.conformance.one_suite", func(t *testing.T) {
		// The suite is the same Run for every backend, called with its own
		// backing; two fresh backends from it hold the same empty state.
		a, b := backing(t)(), backing(t)()
		if a.Storage == nil || b.Storage == nil {
			t.Fatal("the backing gives no storage")
		}
	})
}

// filterID is a row id as a filter's ref text.
func filterID(id [16]byte) string {
	const hex = "0123456789abcdef"
	var b strings.Builder
	for _, x := range id {
		b.WriteByte(hex[x>>4])
		b.WriteByte(hex[x&15])
	}
	return b.String()
}

var cardsRef = data.Ref{Namespace: "tasks", Name: "cards"}

// card inserts a row of the suite's order and tree collection.
func card(t *testing.T, e *env, vals api.Values, ops ...data.FieldOp) data.Row {
	t.Helper()
	r, err := e.d.Insert(e.ctx, e.ann, data.Insert{Collection: cardsRef, Space: &e.space, Values: vals, Ops: ops}, "")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func cardURI(id [16]byte) string { return "card://" + filterID(id) }

func cardKey(r data.Row) string {
	s, _ := r.Values["rank"].(string)
	return s
}

func placeAfter(id [16]byte) data.FieldOp {
	return data.FieldOp{Field: "rank", Op: "place", Value: data.Place{After: &id}}
}

func placeBefore(id [16]byte) data.FieldOp {
	return data.FieldOp{Field: "rank", Op: "place", Value: data.Place{Before: &id}}
}

// cardTitles lists rows of one state in their order.
func cardTitles(t *testing.T, e *env, state string) []string {
	t.Helper()
	p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: cardsRef,
		Where: map[string]any{"state": state}, OrderBy: []data.Order{{Field: "rank"}}, Limit: data.MaxLimit}))
	out := make([]string, len(p.Rows))
	for i, r := range p.Rows {
		out[i], _ = r.Values["title"].(string)
	}
	return out
}

func oneRow(t *testing.T, e *env, id [16]byte) data.Row {
	t.Helper()
	got := must[[]data.Row](t)(e.d.Get(e.ctx, e.ann, cardsRef, [][16]byte{id}, false))
	if len(got) != 1 {
		t.Fatalf("no row %s", filterID(id))
	}
	return got[0]
}

func titles(rows []data.Row) string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i], _ = r.Values["title"].(string)
	}
	return strings.Join(out, ",")
}

// assertNoCycle walks every card's tree field and fails on a loop.
func assertNoCycle(t *testing.T, e *env) {
	t.Helper()
	p := must[data.Page](t)(e.d.Find(e.ctx, e.ann, data.Query{Collection: cardsRef, Limit: data.MaxLimit}))
	byURI := map[string]data.Row{}
	for _, r := range p.Rows {
		byURI[cardURI(r.ID)] = r
	}
	for _, r := range p.Rows {
		seen := map[[16]byte]bool{}
		cur := r
		for {
			if seen[cur.ID] {
				t.Fatalf("a cycle through %v", cur.Values["title"])
			}
			seen[cur.ID] = true
			parent, _ := cur.Values["parent"].(string)
			if parent == "" {
				break
			}
			next, ok := byURI[parent]
			if !ok {
				break
			}
			cur = next
		}
	}
}
