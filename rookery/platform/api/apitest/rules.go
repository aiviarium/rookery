package apitest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
)

// RunFacilities covers every rule of the spec whose subject is the backend
// and that a store's facilities answer, each named by its rule path.
func runFacilityRules(t *testing.T, f api.Facilities) {
	// The Fake stands in for apps' unit tests, not a backend.
	fakeRules := map[string]bool{}
	if _, ok := f.(*Fake); ok {
		for _, r := range []string{"storage.jobs.claim_oldest_ready", "storage.jobs.claim_once", "storage.jobs.heartbeat_renews",
			"storage.jobs.fenced_changes", "storage.jobs.reclaim_lapsed", "storage.jobs.recover_interrupted"} {
			fakeRules[r] = true
		}
	}
	run := func(name string, fn func(*testing.T)) {
		t.Run(name, func(t *testing.T) {
			if fakeRules[name] {
				t.Skip("by design: the in-memory Fake models no job claims; the backends run these checks")
			}
			fn(t)
		})
	}
	t.Run("storage.access.grant_checked", func(t *testing.T) { accessGrantChecked(t, f) })
	t.Run("storage.access.grant_replaces", func(t *testing.T) { accessGrantReplaces(t, f) })
	t.Run("storage.access.revoke_missing", func(t *testing.T) { accessRevokeMissing(t, f) })
	t.Run("storage.access.level_of_set", func(t *testing.T) { accessLevel(t, f); accessLevelOfForwarded(t, f) })
	t.Run("storage.access.sixteen_levels_up", func(t *testing.T) { accessSixteen(t, f) })
	t.Run("storage.access.administrators_manage", func(t *testing.T) { accessAdministrators(t, f) })
	t.Run("storage.access.one_owner", func(t *testing.T) { accessOneOwner(t, f) })
	t.Run("storage.access.one_parent", func(t *testing.T) { accessOneParent(t, f) })
	t.Run("storage.access.no_cycles", func(t *testing.T) { accessNoCycles(t, f) })
	t.Run("storage.access.forget_resource", func(t *testing.T) { accessForget(t, f) })
	t.Run("storage.access.filter_in_order", func(t *testing.T) { accessFilter(t, f) })
	t.Run("storage.access.grants_listed", func(t *testing.T) { accessGrants(t, f) })
	t.Run("storage.access.access_signal", func(t *testing.T) { accessSignal(t, f) })

	t.Run("storage.jobs.enqueue_checked", func(t *testing.T) { jobsEnqueueChecked(t, f) })
	t.Run("storage.jobs.enqueue_queued", func(t *testing.T) { jobsEnqueueQueued(t, f) })
	t.Run("storage.jobs.enqueue_idempotent", func(t *testing.T) { jobsEnqueueIdempotent(t, f) })
	t.Run("storage.jobs.jobs_listed", func(t *testing.T) { jobsListed(t, f) })
	t.Run("storage.jobs.log_read", func(t *testing.T) { jobsLogRead(t, f) })
	t.Run("storage.jobs.cancel", func(t *testing.T) { jobsCancel(t, f) })
	t.Run("storage.jobs.retry_ended", func(t *testing.T) { jobsRetry(t, f) })
	run("storage.jobs.claim_oldest_ready", func(t *testing.T) { jobsClaimOldest(t, f) })
	run("storage.jobs.claim_once", func(t *testing.T) { jobsClaimOnce(t, f) })
	run("storage.jobs.heartbeat_renews", func(t *testing.T) { jobsHeartbeat(t, f) })
	t.Run("storage.jobs.log_numbered", func(t *testing.T) { jobsLogNumbered(t, f) })
	t.Run("storage.jobs.finish_attempt", func(t *testing.T) { jobsFinish(t, f) })
	t.Run("storage.jobs.cancel_wins", func(t *testing.T) { jobsCancelWins(t, f) })
	t.Run("storage.jobs.fail_queued_by_prefix", func(t *testing.T) { jobsFailQueued(t, f) })
	t.Run("storage.jobs.job_signal", func(t *testing.T) { jobsJobSignal(t, f) })
	t.Run("storage.jobs.steps_kept", func(t *testing.T) { jobsSteps(t, f) })
	t.Run("storage.storage_values.set_many_together", func(t *testing.T) { valuesSetMany(t, f) })
	run("storage.jobs.recover_interrupted", func(t *testing.T) { jobsRecover(t, func() api.Facilities { return f }) })
	run("storage.jobs.reclaim_lapsed", func(t *testing.T) { jobsFenced(t, f, "t.reclaim") })
	run("storage.jobs.fenced_changes", func(t *testing.T) { jobsFenced(t, f, "t.fence") })
	t.Run("storage.jobs.queued_signal", func(t *testing.T) { jobsQueuedSignal(t, f) })
	t.Run("storage.jobs.next_ready", func(t *testing.T) { jobsNextReady(t, f) })
}

func admin(t *testing.T, f api.Facilities) {
	t.Helper()
	if _, err := f.Users().Seen(context.Background(), "user:root"); err != nil {
		t.Fatal(err)
	}
}

func accessGrantChecked(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	if _, err := a.Grant(c, api.ResourceGrant{Resource: "host", Principal: "user:a", Level: api.LevelUse}); err == nil {
		t.Fatal("a bad resource was accepted")
	}
	for _, bad := range []string{"a", "user:", "key:", "plugin:", "plugin:Lint", "plugin:rookery"} {
		if _, err := a.Grant(c, api.ResourceGrant{Resource: "host://principals", Principal: bad, Level: api.LevelUse}); !errors.Is(err, api.ErrInvalid) {
			t.Fatalf("the principal %q: %v", bad, err)
		}
	}
	for _, good := range []string{"plugin:lint", "peer:hub-b/user:eve", "group:ops", "node:n1", "key:0a1b2c", "*"} {
		if _, err := a.Grant(c, api.ResourceGrant{Resource: "host://principals", Principal: good, Level: api.LevelUse}); err != nil {
			t.Fatalf("the principal %q: %v", good, err)
		}
	}
	if _, err := a.Grant(c, api.ResourceGrant{Resource: "host://h", Principal: "user:a", Level: api.LevelNone}); err == nil {
		t.Fatal("no level was accepted")
	}
	if _, err := a.Grant(c, api.ResourceGrant{Resource: "host://h", Principal: "user:a", Level: api.LevelView}); err != nil {
		t.Fatal(err)
	}
}

func accessGrantReplaces(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	first, err := a.Grant(c, api.ResourceGrant{Resource: "host://h", Principal: "user:a", Level: api.LevelView, CreatedBy: "user:one"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.Grant(c, api.ResourceGrant{Resource: "host://h", Principal: "user:a", Level: api.LevelManage, CreatedBy: "user:two"})
	if err != nil {
		t.Fatal(err)
	}
	if !second.CreatedAt.After(first.CreatedAt) || second.CreatedBy != "user:two" || second.Level != api.LevelManage {
		t.Fatalf("the replaced grant: %+v then %+v", first, second)
	}
	gs, err := a.Grants(c, "host://h")
	if err != nil || len(gs.Grants) != 1 || gs.Grants[0].Level != api.LevelManage {
		t.Fatalf("one grant per principal: %+v %v", gs, err)
	}
}

func accessRevokeMissing(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	if err := a.Revoke(c, "host://revoke-missing", "user:nobody"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("revoking a missing grant: %v", err)
	}
}

func accessLevel(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	if _, err := a.Grant(c, api.ResourceGrant{Resource: "space://s", Principal: "user:a", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Grant(c, api.ResourceGrant{Resource: "host://h", Principal: "user:a", Level: api.LevelView}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetOwner(c, "host://h", "user:owner"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetParent(c, "host://h", "space://s"); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		p, r string
		want api.Level
	}{
		{"user:owner", "host://h", api.LevelManage},
		{"user:a", "host://h", api.LevelUse},
		{"user:b", "host://h", api.LevelNone},
	} {
		got, err := a.Level(c, x.p, nil, x.r)
		if err != nil || got != x.want {
			t.Fatalf("%s on %s: %v %v", x.p, x.r, got, err)
		}
	}
}

// accessLevelOfForwarded checks that a call's level is its principal set's:
// a group the hub forwards with the call holds a grant for its callers,
// and the filter judges by the same set.
func accessLevelOfForwarded(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	member, other := "user:zed@"+idp, "user:rue@"+idp
	with, without, elsewhere := []string{eng}, []string(nil), []string{"group:ops@" + idp}
	at, nowhere := "host://by-group", "host://not-granted"
	got := func(principal string, forwarded []string, resources ...string) (api.Level, []string) {
		l, err := a.Level(c, principal, forwarded, resources[0])
		must(t, err)
		kept, err := a.Filter(c, principal, forwarded, resources, api.LevelUse)
		must(t, err)
		return l, kept
	}
	if l, kept := got(member, with, at, nowhere); l != api.LevelNone || len(kept) != 0 {
		t.Fatalf("a caller of the group holds %v before the grant, keeping %v", l, kept)
	}
	grant(t, f, at, eng)
	for _, x := range []struct {
		what      string
		principal string
		forwarded []string
		level     api.Level
		kept      []string
	}{
		{"a caller of the group", member, with, api.LevelUse, []string{at}},
		{"another caller of the group", other, with, api.LevelUse, []string{at}},
		{"the same person, the group not forwarded", member, without, api.LevelNone, nil},
		{"a caller of another group", member, elsewhere, api.LevelNone, nil},
		{"a caller of a group that is no provider's", member, []string{"group:eng"}, api.LevelNone, nil},
	} {
		l, kept := got(x.principal, x.forwarded, at, nowhere)
		if l != x.level || fmt.Sprint(kept) != fmt.Sprint(x.kept) {
			t.Fatalf("%s holds %v and keeps %v, want %v and %v", x.what, l, kept, x.level, x.kept)
		}
	}
	// The owner's manage comes from the acting principal, not from a group.
	must(t, a.SetOwner(c, nowhere, member))
	if l, kept := got(member, without, nowhere); l != api.LevelManage || fmt.Sprint(kept) != "["+nowhere+"]" {
		t.Fatalf("an owner holds %v and keeps %v", l, kept)
	}
	if l, _ := got(other, with, nowhere); l != api.LevelNone {
		t.Fatalf("a group of the owner's holds %v", l)
	}
	must(t, a.SetOwner(c, nowhere, eng))
	if l, kept := got(member, with, nowhere); l != api.LevelNone || len(kept) != 0 {
		t.Fatalf("a caller of the group that owns holds %v, keeping %v", l, kept)
	}
}

func accessSixteen(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	at := func(i int) string { return fmt.Sprintf("host://h%d", i) }
	for i := 0; i < 16; i++ {
		if err := a.SetParent(c, at(i), at(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.Grant(c, api.ResourceGrant{Resource: at(16), Principal: "user:a", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Grant(c, api.ResourceGrant{Resource: at(17), Principal: "user:b", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetParent(c, at(16), at(17)); err != nil {
		t.Fatal(err)
	}
	if l, err := a.Level(c, "user:a", nil, at(0)); err != nil || l != api.LevelUse {
		t.Fatalf("a grant 16 levels up: %v %v", l, err)
	}
	if l, err := a.Level(c, "user:b", nil, at(0)); err != nil || l != api.LevelNone {
		t.Fatalf("a grant 17 levels up: %v %v", l, err)
	}
}

func accessAdministrators(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	if l, err := a.Level(c, "user:root", nil, "anything://at-all"); err != nil || l != api.LevelManage {
		t.Fatalf("an administrator: %v %v", l, err)
	}
	// So does a caller the provider's admin group is forwarded for, and one of
	// a group that Rookery's admins hold.
	zed := "user:zed@" + idp
	for _, x := range []struct {
		what      string
		forwarded []string
		level     api.Level
	}{
		{"no group", nil, api.LevelNone},
		{"another group", []string{eng}, api.LevelNone},
		{"the admin group of another issuer", []string{api.AdminGroup("login.other.test")}, api.LevelNone},
		{"the admin group", []string{api.AdminGroup(idp)}, api.LevelManage},
	} {
		if l, err := a.Level(c, zed, x.forwarded, "anything://at-all"); err != nil || l != x.level {
			t.Fatalf("%s: %v %v", x.what, l, err)
		}
		kept, err := a.Filter(c, zed, x.forwarded, []string{"anything://at-all"}, api.LevelManage)
		if err != nil || (len(kept) == 1) != (x.level == api.LevelManage) {
			t.Fatalf("%s, filtered: %v %v", x.what, kept, err)
		}
	}
	must(t, f.Groups().AddMember(c, admins, eng))
	if l, err := a.Level(c, zed, []string{eng}, "anything://at-all"); err != nil || l != api.LevelManage {
		t.Fatalf("a group of the admins: %v %v", l, err)
	}
	if l, err := a.Level(c, zed, nil, "anything://at-all"); err != nil || l != api.LevelNone {
		t.Fatalf("a person of no group: %v %v", l, err)
	}
	must(t, f.Groups().RemoveMember(c, admins, eng))
}

func accessOneOwner(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	if err := a.SetOwner(c, "host://h", "user:a"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetOwner(c, "host://h", "user:b"); err != nil {
		t.Fatal(err)
	}
	gs, err := a.Grants(c, "host://h")
	if err != nil || gs.Owner != "user:b" {
		t.Fatalf("the owner: %+v %v", gs, err)
	}
	if err := a.SetOwner(c, "host://h", ""); err != nil {
		t.Fatal(err)
	}
	if gs, _ := a.Grants(c, "host://h"); gs.Owner != "" {
		t.Fatalf("the cleared owner: %+v", gs)
	}
}

func accessOneParent(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	if err := a.SetParent(c, "host://parent-child", "space://parent-a"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetParent(c, "host://parent-child", "space://parent-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Grant(c, api.ResourceGrant{Resource: "space://parent-a", Principal: "user:a", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if l, _ := a.Level(c, "user:a", nil, "host://parent-child"); l != api.LevelNone {
		t.Fatalf("the replaced parent still gives a level: %v", l)
	}
	if err := a.SetParent(c, "host://parent-child", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Grant(c, api.ResourceGrant{Resource: "space://parent-b", Principal: "user:b", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if l, _ := a.Level(c, "user:b", nil, "host://parent-child"); l != api.LevelNone {
		t.Fatalf("the removed parent still gives a level: %v", l)
	}
}

func accessNoCycles(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	if err := a.SetParent(c, "host://a", "host://b"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetParent(c, "host://b", "host://a"); err == nil {
		t.Fatal("a cycle was accepted")
	}
	if err := a.SetParent(c, "host://a", "host://a"); err == nil {
		t.Fatal("a resource inside itself was accepted")
	}
}

func accessForget(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	if _, err := a.Grant(c, api.ResourceGrant{Resource: "host://h", Principal: "user:a", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetOwner(c, "host://h", "user:o"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetParent(c, "host://h", "space://s"); err != nil {
		t.Fatal(err)
	}
	if err := a.Forget(c, "host://h"); err != nil {
		t.Fatal(err)
	}
	gs, err := a.Grants(c, "host://h")
	if err != nil || gs.Owner != "" || len(gs.Grants) != 0 || len(gs.Inherited) != 0 {
		t.Fatalf("a forgotten resource: %+v %v", gs, err)
	}
}

func accessFilter(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	for _, r := range []string{"host://a", "host://b"} {
		if _, err := a.Grant(c, api.ResourceGrant{Resource: r, Principal: "user:a", Level: api.LevelUse}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := a.Filter(c, "user:a", nil, []string{"host://b", "host://x", "host://a"}, api.LevelUse)
	if err != nil || fmt.Sprint(got) != "[host://b host://a]" {
		t.Fatalf("the filter: %v %v", got, err)
	}
	many := make([]string, 1001)
	for i := range many {
		many[i] = fmt.Sprintf("host://h%d", i)
	}
	if _, err := a.Filter(c, "user:a", nil, many, api.LevelUse); err == nil {
		t.Fatal("more than 1000 resources was accepted")
	}
}

func accessGrants(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, a := ctx(t), f.Access()
	if err := a.SetParent(c, "host://leaf", "host://near"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetParent(c, "host://near", "host://far"); err != nil {
		t.Fatal(err)
	}
	for _, g := range []api.ResourceGrant{
		{Resource: "host://leaf", Principal: "user:z", Level: api.LevelView},
		{Resource: "host://leaf", Principal: "user:a", Level: api.LevelManage},
		{Resource: "host://near", Principal: "user:n", Level: api.LevelUse},
		{Resource: "host://far", Principal: "user:f", Level: api.LevelView},
	} {
		if _, err := a.Grant(c, g); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.SetOwner(c, "host://leaf", "user:o"); err != nil {
		t.Fatal(err)
	}
	gs, err := a.Grants(c, "host://leaf")
	if err != nil {
		t.Fatal(err)
	}
	if gs.Owner != "user:o" || len(gs.Grants) != 2 || gs.Grants[0].Principal != "user:a" || gs.Grants[1].Principal != "user:z" {
		t.Fatalf("the grants: %+v", gs)
	}
	if len(gs.Inherited) != 2 || gs.Inherited[0].Principal != "user:n" || gs.Inherited[1].Principal != "user:f" {
		t.Fatalf("the inherited, nearest first: %+v", gs.Inherited)
	}
}

func accessSignal(t *testing.T, f api.Facilities) {
	sig, ok := f.(data.Signals)
	if !ok {
		t.Skip("the facilities give no signals here")
	}
	admin(t, f)
	c, a := ctx(t), f.Access()
	ch := sig.Signal(c, "access")
	if _, err := a.Grant(c, api.ResourceGrant{Resource: "host://h", Principal: "user:a", Level: api.LevelUse}); err != nil {
		t.Fatal(err)
	}
	wait(t, "a signal after a grant", func() bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	})
}

func jobsEnqueueChecked(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	if _, err := j.Enqueue(c, api.NewJob{Kind: "bad kind!"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("a bad kind: %v", err)
	}
	if _, err := j.Enqueue(c, api.NewJob{Kind: "x.y", Subject: "nope"}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("a bad subject: %v", err)
	}
	if _, err := j.Enqueue(c, api.NewJob{Kind: "x.y", MaxAttempts: 101}); !errors.Is(err, api.ErrInvalid) {
		t.Fatalf("too many attempts: %v", err)
	}
}

func jobsEnqueueQueued(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	at := time.Now().Add(time.Hour).UTC()
	x, err := j.Enqueue(c, api.NewJob{Kind: "x.y", Params: api.Values{"n": int64(1), "at": time.Unix(5, 0).UTC()}, RunAt: at, CreatedBy: "user:a"})
	if err != nil {
		t.Fatal(err)
	}
	if x.State != api.JobQueued || x.Attempt != 0 || x.MaxAttempts != 1 || x.ID[6]>>4 != 7 || x.CreatedBy != "user:a" || x.RunAt == nil {
		t.Fatalf("enqueued: %+v", x)
	}
	got, err := j.Get(c, x.ID)
	if err != nil || got.Params["n"] != int64(1) || !got.Params["at"].(time.Time).Equal(time.Unix(5, 0)) {
		t.Fatalf("read back: %+v %v", got, err)
	}
	if _, err := j.Get(c, [16]byte{1}); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("a missing job: %v", err)
	}
}

func jobsEnqueueIdempotent(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	a, err := j.Enqueue(c, api.NewJob{Kind: "x.y", IdempotencyKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := j.Enqueue(c, api.NewJob{Kind: "x.y", IdempotencyKey: "k"})
	if err != nil || a.ID != b.ID {
		t.Fatalf("an idempotency key made a second job: %+v %+v %v", a, b, err)
	}
	if _, err := j.Cancel(c, a.ID); err != nil {
		t.Fatal(err)
	}
	c2, err := j.Enqueue(c, api.NewJob{Kind: "x.y", IdempotencyKey: "k"})
	if err != nil || c2.ID != a.ID || c2.State != api.JobCancelled {
		t.Fatalf("the key after it ended: %+v %v", c2, err)
	}
}

func jobsListed(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	var ids [][16]byte
	for i := 0; i < 3; i++ {
		x, err := j.Enqueue(c, api.NewJob{Kind: "x.y", Subject: fmt.Sprintf("host://h%d", i), CreatedBy: "user:a"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, x.ID)
	}
	p, err := j.List(c, api.JobQuery{Limit: 2})
	if err != nil || len(p.Jobs) != 2 || p.Jobs[0].ID != ids[2] || p.Jobs[1].ID != ids[1] || p.Next == "" {
		t.Fatalf("a page: %+v %v", p, err)
	}
	p, err = j.List(c, api.JobQuery{Subject: "host://h1", CreatedBy: "user:a", States: []api.JobState{api.JobQueued}})
	if err != nil || len(p.Jobs) != 1 || p.Jobs[0].ID != ids[1] {
		t.Fatalf("by subject: %+v %v", p, err)
	}
}

func jobsLogRead(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	started := make(chan struct{})
	release := make(chan struct{})
	j.Handle("t.log", api.JobHandlerFunc(func(ctx context.Context, r api.JobRun) (api.Value, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		if err := r.Log(ctx, api.LogLine{Text: "one"}); err != nil {
			return nil, err
		}
		if err := r.Log(ctx, api.LogLine{Text: "two"}); err != nil {
			return nil, err
		}
		return nil, nil
	}), api.HandlerOptions{})
	wctx, stop := context.WithCancel(c)
	done := make(chan struct{})
	go func() { defer close(done); _ = j.Work(wctx) }()
	defer func() { stop(); <-done }()
	x, err := j.Enqueue(c, api.NewJob{Kind: "t.log"})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if items, err := j.Log(c, x.ID, 0, 0); err != nil || len(items) != 0 {
		t.Fatalf("a log before any line: %+v %v", items, err)
	}
	close(release)
	wait(t, "the job ends", func() bool {
		got, _ := j.Get(c, x.ID)
		return got.State.Done()
	})
	items, err := j.Log(c, x.ID, 1, 0)
	if err != nil || len(items) != 1 || items[0].Seq != 2 || items[0].Text != "two" {
		t.Fatalf("the log after 1: %+v %v", items, err)
	}
}

func jobsCancel(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	x, err := j.Enqueue(c, api.NewJob{Kind: "x.y"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := j.Cancel(c, x.ID)
	if err != nil || got.State != api.JobCancelled || !got.CancelRequested || got.FinishedAt == nil {
		t.Fatalf("cancelled: %+v %v", got, err)
	}
	again, err := j.Cancel(c, x.ID)
	if err != nil || again.State != api.JobCancelled {
		t.Fatalf("cancelling an ended job: %+v %v", again, err)
	}
}

func jobsRetry(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	x, err := j.Enqueue(c, api.NewJob{Kind: "x.y", Subject: "host://h", Params: api.Values{"n": int64(1)}, MaxAttempts: 2, CreatedBy: "user:a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.Retry(c, x.ID, "user:b"); !errors.Is(err, api.ErrPrecondition) {
		t.Fatalf("retrying a queued job: %v", err)
	}
	if _, err := j.Cancel(c, x.ID); err != nil {
		t.Fatal(err)
	}
	r, err := j.Retry(c, x.ID, "user:b")
	if err != nil || r.ID == x.ID || r.State != api.JobQueued || r.Kind != "x.y" || r.Subject != "host://h" ||
		r.Params["n"] != int64(1) || r.MaxAttempts != 2 || r.CreatedBy != "user:b" || (r.Parent == nil) != (x.Parent == nil) {
		t.Fatalf("retried: %+v %v", r, err)
	}
}

func jobsClaimOldest(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	var order []string
	done := make(chan struct{}, 3)
	j.Handle("t.old", api.JobHandlerFunc(func(ctx context.Context, r api.JobRun) (api.Value, error) {
		order = append(order, r.Job().Params["name"].(string))
		done <- struct{}{}
		return nil, nil
	}), api.HandlerOptions{})
	wctx, stop := context.WithCancel(c)
	doneWork := make(chan struct{})
	go func() { defer close(doneWork); _ = j.Work(wctx) }()
	defer func() { stop(); <-doneWork }()
	first, _ := j.Enqueue(c, api.NewJob{Kind: "t.old", Params: api.Values{"name": "first"}, RunAt: time.Now().Add(-time.Hour)})
	second, _ := j.Enqueue(c, api.NewJob{Kind: "t.old", Params: api.Values{"name": "second"}, RunAt: time.Now().Add(-time.Minute)})
	if first.RunAt == nil || second.RunAt == nil {
		t.Fatal("the times to run were not kept")
	}
	for range 2 {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the jobs did not run")
		}
	}
	for _, id := range [][16]byte{first.ID, second.ID} {
		wait(t, "the job ends", func() bool { got, _ := j.Get(c, id); return got.State.Done() })
	}
	if len(order) != 2 || order[0] != "first" || order[1] != "second" {
		t.Fatalf("the claim order: %v", order)
	}
}

func jobsClaimOnce(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	var starts atomic.Int32
	release := make(chan struct{})
	j.Handle("t.once", api.JobHandlerFunc(func(ctx context.Context, r api.JobRun) (api.Value, error) {
		starts.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, nil
	}), api.HandlerOptions{})
	wctx, stop := context.WithCancel(c)
	var work sync.WaitGroup
	defer func() { stop(); work.Wait() }()
	for range 2 {
		work.Add(1)
		go func() { defer work.Done(); _ = j.Work(wctx) }()
	}
	x, err := j.Enqueue(c, api.NewJob{Kind: "t.once"})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, "one worker claims it", func() bool { return starts.Load() == 1 })
	close(release)
	wait(t, "the job ends", func() bool {
		got, _ := j.Get(c, x.ID)
		return got.State.Done()
	})
	if starts.Load() != 1 {
		t.Fatalf("the job started %d times", starts.Load())
	}
}

func jobsHeartbeat(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	var starts atomic.Int32
	release := make(chan struct{})
	j.Handle("t.heart", api.JobHandlerFunc(func(ctx context.Context, r api.JobRun) (api.Value, error) {
		starts.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil, nil
	}), api.HandlerOptions{})
	wctx, stop := context.WithCancel(c)
	var work sync.WaitGroup
	defer func() { stop(); work.Wait() }()
	for range 2 {
		work.Add(1)
		go func() { defer work.Done(); _ = j.Work(wctx) }()
	}
	x, err := j.Enqueue(c, api.NewJob{Kind: "t.heart"})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, "it runs", func() bool { return starts.Load() == 1 })
	time.Sleep(1500 * time.Millisecond)
	close(release)
	wait(t, "it ends once", func() bool {
		got, _ := j.Get(c, x.ID)
		return got.State.Done()
	})
	if starts.Load() != 1 || func() api.JobState { got, _ := j.Get(c, x.ID); return got.State }() != api.JobSucceeded {
		t.Fatalf("the heartbeat kept the claim: %d", starts.Load())
	}
}

func jobsLogNumbered(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	j.Handle("t.lines", api.JobHandlerFunc(func(ctx context.Context, r api.JobRun) (api.Value, error) {
		if err := r.Log(ctx, api.LogLine{Text: "one", Level: api.LogWarn, Fields: api.Values{"a": int64(1)}}); err != nil {
			return nil, err
		}
		return nil, nil
	}), api.HandlerOptions{})
	wctx, stop := context.WithCancel(c)
	done := make(chan struct{})
	go func() { defer close(done); _ = j.Work(wctx) }()
	defer func() { stop(); <-done }()
	x, err := j.Enqueue(c, api.NewJob{Kind: "t.lines"})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, "it ends", func() bool { got, _ := j.Get(c, x.ID); return got.State.Done() })
	items, err := j.Log(c, x.ID, 0, 0)
	if err != nil || len(items) != 1 || items[0].Seq != 1 || items[0].Attempt != 1 || items[0].Level != api.LogWarn || items[0].Fields["a"] != int64(1) {
		t.Fatalf("the numbered log: %+v %v", items, err)
	}
}

func jobsFinish(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	j.Handle("t.ok", api.JobHandlerFunc(func(context.Context, api.JobRun) (api.Value, error) { return "done", nil }), api.HandlerOptions{})
	j.Handle("t.fail", api.JobHandlerFunc(func(context.Context, api.JobRun) (api.Value, error) {
		return nil, api.Fail(3, "t.bad", "no")
	}), api.HandlerOptions{})
	wctx, stop := context.WithCancel(c)
	done := make(chan struct{})
	go func() { defer close(done); _ = j.Work(wctx) }()
	defer func() { stop(); <-done }()
	ok, _ := j.Enqueue(c, api.NewJob{Kind: "t.ok"})
	bad, _ := j.Enqueue(c, api.NewJob{Kind: "t.fail"})
	wait(t, "both end", func() bool {
		a, _ := j.Get(c, ok.ID)
		b, _ := j.Get(c, bad.ID)
		return a.State.Done() && b.State.Done()
	})
	a, _ := j.Get(c, ok.ID)
	b, _ := j.Get(c, bad.ID)
	if a.State != api.JobSucceeded || a.Result != "done" || a.Failure != nil || a.FinishedAt == nil ||
		b.State != api.JobFailed || b.Failure == nil || b.Failure.Code != 3 {
		t.Fatalf("the ends: %+v %+v", a, b)
	}
}

func jobsCancelWins(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	started := make(chan struct{})
	release := make(chan struct{})
	j.Handle("t.cancel", api.JobHandlerFunc(func(ctx context.Context, r api.JobRun) (api.Value, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "late", nil
	}), api.HandlerOptions{})
	wctx, stop := context.WithCancel(c)
	done := make(chan struct{})
	go func() { defer close(done); _ = j.Work(wctx) }()
	defer func() { stop(); <-done }()
	x, err := j.Enqueue(c, api.NewJob{Kind: "t.cancel"})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := j.Cancel(c, x.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	wait(t, "it ends cancelled", func() bool {
		got, _ := j.Get(c, x.ID)
		return got.State.Done()
	})
	got, _ := j.Get(c, x.ID)
	if got.State != api.JobCancelled || got.Result != nil || got.Failure != nil {
		t.Fatalf("cancel won: %+v", got)
	}
}

func jobsFailQueued(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	a, _ := j.Enqueue(c, api.NewJob{Kind: "t.q.one"})
	b, _ := j.Enqueue(c, api.NewJob{Kind: "t.q.two"})
	keep, _ := j.Enqueue(c, api.NewJob{Kind: "t.keep"})
	n, err := j.FailQueued(c, "t.q.", api.Failure{Code: 9, Message: "gone"})
	if err != nil || n != 2 {
		t.Fatalf("failed %d jobs: %v", n, err)
	}
	for _, id := range [][16]byte{a.ID, b.ID} {
		x, _ := j.Get(c, id)
		if x.State != api.JobFailed || x.Failure == nil || x.FinishedAt == nil {
			t.Fatalf("a failed job: %+v", x)
		}
	}
	if x, _ := j.Get(c, keep.ID); x.State != api.JobQueued {
		t.Fatalf("another kind: %+v", x)
	}
}

func jobsJobSignal(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	x, err := j.Enqueue(c, api.NewJob{Kind: "x.y"})
	if err != nil {
		t.Fatal(err)
	}
	ch := j.Changed(c, x.ID)
	if _, err := j.Cancel(c, x.ID); err != nil {
		t.Fatal(err)
	}
	wait(t, "a change after a cancel", func() bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	})
}

func jobsQueuedSignal(t *testing.T, f api.Facilities) {
	sig, ok := f.(data.Signals)
	if !ok {
		t.Skip("the facilities give no signals here")
	}
	c, j := ctx(t), f.Jobs()
	ch := sig.Signal(c, "jobs")
	if _, err := j.Enqueue(c, api.NewJob{Kind: "x.y"}); err != nil {
		t.Fatal(err)
	}
	wait(t, "a signal after a queue", func() bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	})
}

func jobsNextReady(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	j.Handle("t.next", api.JobHandlerFunc(func(context.Context, api.JobRun) (api.Value, error) { return nil, nil }), api.HandlerOptions{})
	wctx, stop := context.WithCancel(c)
	done := make(chan struct{})
	go func() { defer close(done); _ = j.Work(wctx) }()
	defer func() { stop(); <-done }()
	x, err := j.Enqueue(c, api.NewJob{Kind: "t.next", RunAt: time.Now().Add(200 * time.Millisecond)})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, "it runs when ready", func() bool { got, _ := j.Get(c, x.ID); return got.State.Done() })
}

// jobsFenced stops a worker's heartbeats with its context and lets another
// worker reclaim the lapsed claim; the first worker's late write is then a
// conflict (storage.jobs.fenced_changes, storage.jobs.reclaim_lapsed).
func jobsFenced(t *testing.T, f api.Facilities, kind string) {
	c, j := ctx(t), f.Jobs()
	started := make(chan struct{})
	reclaimed := make(chan struct{})
	var calls atomic.Int32
	lateCh := make(chan error, 1)
	j.Handle(kind, api.JobHandlerFunc(func(ctx context.Context, r api.JobRun) (api.Value, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-reclaimed
			lateCh <- r.Log(context.WithoutCancel(ctx), api.LogLine{Text: "late"})
			return "old", nil
		}
		close(reclaimed)
		return "new", nil
	}), api.HandlerOptions{MaxAttempts: 2})
	actx, acancel := context.WithCancel(c)
	adone := make(chan struct{})
	go func() { defer close(adone); _ = j.Work(actx) }()
	x, err := j.Enqueue(c, api.NewJob{Kind: kind})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the first worker did not claim it")
	}
	acancel()
	time.Sleep(1500 * time.Millisecond) // well past the short lease
	bctx, bcancel := context.WithCancel(c)
	bdone := make(chan struct{})
	go func() { defer close(bdone); _ = j.Work(bctx) }()
	defer func() { bcancel(); <-bdone; <-adone }()
	wait(t, "the second worker reclaims it", func() bool {
		got, _ := j.Get(c, x.ID)
		return got.State.Done()
	})
	got, _ := j.Get(c, x.ID)
	if got.State != api.JobSucceeded || got.Result != "new" {
		t.Fatalf("the reclaimed job: %+v", got)
	}
	select {
	case late := <-lateCh:
		if !errors.Is(late, api.ErrConflict) {
			t.Fatalf("the old worker's late log: %v", late)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the old worker did not try to log")
	}
}

func jobsSteps(t *testing.T, f api.Facilities) {
	c, j := ctx(t), f.Jobs()
	type seen struct {
		attempt int
		steps   []api.Step
		bad     []error
	}
	got := make(chan seen, 2)
	j.Handle("t.steps", api.JobHandlerFunc(func(ctx context.Context, r api.JobRun) (api.Value, error) {
		id := r.Job().ID
		now, _ := j.Get(ctx, id)
		if r.Job().Attempt > 1 {
			got <- seen{attempt: r.Job().Attempt, steps: now.Steps}
			return nil, nil
		}
		at := time.Now().UTC().Truncate(time.Millisecond)
		for _, st := range []api.Step{
			{ID: "connect", Name: "Connect", State: api.StepRunning, StartedAt: &at},
			{ID: "play:a", Name: "a", State: api.StepRunning},
			{ID: "connect", Name: "Connect", State: api.StepSucceeded, Summary: "done", StartedAt: &at, EndedAt: &at},
		} {
			if err := r.Step(ctx, st); err != nil {
				return nil, err
			}
		}
		var bad []error
		for _, st := range []api.Step{
			{Name: "no id", State: api.StepRunning},
			{ID: "no name", State: api.StepRunning},
			{ID: "bad state", Name: "x", State: "done"},
			{ID: "long", Name: "x", State: api.StepRunning, Summary: string(make([]byte, 501))},
		} {
			bad = append(bad, r.Step(ctx, st))
		}
		if err := r.Log(ctx, api.LogLine{Level: api.LogInfo, Text: "in connect", Step: "connect"}); err != nil {
			return nil, err
		}
		now, _ = j.Get(ctx, id)
		got <- seen{attempt: 1, steps: now.Steps, bad: bad}
		return nil, api.Fail(14, "t.again", "again")
	}), api.HandlerOptions{MaxAttempts: 2})
	wctx, stop := context.WithCancel(c)
	done := make(chan struct{})
	go func() { defer close(done); _ = j.Work(wctx) }()
	defer func() { stop(); <-done }()
	x, err := j.Enqueue(c, api.NewJob{Kind: "t.steps"})
	if err != nil {
		t.Fatal(err)
	}
	first := <-got
	if len(first.steps) != 2 {
		t.Fatalf("the steps: %+v", first.steps)
	}
	if st := first.steps[0]; st.ID != "connect" || st.Ordinal != 1 || st.State != api.StepSucceeded || st.Summary != "done" ||
		st.StartedAt == nil || st.EndedAt == nil {
		t.Fatalf("the replaced step: %+v", st)
	}
	if st := first.steps[1]; st.ID != "play:a" || st.Ordinal != 2 || st.State != api.StepRunning {
		t.Fatalf("the second step: %+v", st)
	}
	for i, err := range first.bad {
		var fe *api.FailureError
		if !errors.As(err, &fe) || fe.Failure.Code != 3 || fe.Failure.Reason != "jobs.step_invalid" {
			t.Errorf("bad step %d: %v", i, err)
		}
	}
	items, err := j.Log(c, x.ID, 0, 0)
	if err != nil || len(items) != 1 || items[0].Step != "connect" {
		t.Fatalf("a log line's step: %+v %v", items, err)
	}
	select {
	case second := <-got:
		if second.attempt != 2 || len(second.steps) != 0 {
			t.Fatalf("the next attempt: %+v", second)
		}
	case <-c.Done():
		t.Fatal("no second attempt")
	}
}

func valuesSetMany(t *testing.T, f api.Facilities) {
	c, s := ctx(t), f.Storage()
	k := func(key string) api.StorageKey {
		return api.StorageKey{Namespace: "t", Scope: api.StorageGlobal, Key: "many." + key}
	}
	zero := uint64(0)
	revs, err := s.SetMany(c, []api.StorageSet{{Key: k("a"), Value: "1"}, {Key: k("b"), Value: int64(2), IfRevision: &zero}})
	if err != nil || len(revs) != 2 || revs[0] != 1 || revs[1] != 1 {
		t.Fatalf("set many: %v %v", revs, err)
	}
	// One that fails stores none: b is at revision 1 now.
	if _, err := s.SetMany(c, []api.StorageSet{{Key: k("a"), Value: "changed"}, {Key: k("b"), Value: int64(3), IfRevision: &zero}}); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("a failing set: %v", err)
	}
	if e, err := s.Get(c, k("a")); err != nil || e == nil || e.Value != "1" || e.Revision != 1 {
		t.Fatalf("a after the failed set: %+v %v", e, err)
	}
}
