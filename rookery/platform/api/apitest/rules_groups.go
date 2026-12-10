package apitest

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
)

// runGroupRules covers the rules of storage.groups that the backend answers.
// Each check gets a backend of its own, as they count the administrators
// and the people in groups, which another check's changes would move.
func runGroupRules(t *testing.T, backing FacilitiesBacking) {
	for _, r := range []struct {
		rule  string
		check func(*testing.T, api.Facilities)
	}{
		{"storage.groups.members_kept", groupsMembersKept},
		{"storage.groups.nesting", groupsNesting},
		{"storage.groups.inherited_membership", groupsInherited},
		{"storage.groups.principal_set_expanded", groupsPrincipalSet},
		{"storage.groups.forwarded_not_kept", groupsForwardedNotKept},
		{"storage.groups.disabled_out", groupsDisabledOut},
		{"storage.groups.group_deleted", groupsDeleted},
		{"storage.groups.last_admin", groupsLastAdmin},
		{"storage.groups.groups_signal", groupsSignal},
	} {
		t.Run(r.rule, func(t *testing.T) { t.Parallel(); r.check(t, backing(t)()) })
	}
}

// eng is a group that an identity provider holds, which the hub forwards.
const (
	idp = "login.example.test"
	eng = "group:eng@" + idp
)

const admins = "group:" + api.AdminsGroup

func person(t *testing.T, f api.Facilities, name string) string {
	t.Helper()
	u, err := f.Users().Seen(ctx(t), "user:"+name)
	must(t, err)
	return u.Principal
}

// disable disables a person, or lets them in again, and answers the error.
func disable(t *testing.T, f api.Facilities, principal string, off bool) error {
	t.Helper()
	u, err := f.Users().GetByPrincipal(ctx(t), principal)
	must(t, err)
	_, err = f.Users().SetDisabled(ctx(t), u.ID, off)
	return err
}

func newGroup(t *testing.T, f api.Facilities, name string) string {
	t.Helper()
	g, err := f.Groups().Create(ctx(t), name, "")
	must(t, err)
	return g.Principal
}

func add(t *testing.T, f api.Facilities, group, member string) {
	t.Helper()
	must(t, f.Groups().AddMember(ctx(t), group, member))
}

// members answers everyone in a group, directly or through nesting, each
// as "<member> in <the group that holds it>", in the order the backend
// gives them.
func members(t *testing.T, f api.Facilities, group string) []string {
	t.Helper()
	ms, err := f.Groups().Members(ctx(t), group)
	must(t, err)
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Principal+" in "+m.Via)
	}
	return out
}

// holders answers the names of the groups that hold a principal.
func holders(t *testing.T, f api.Facilities, principal string) []string {
	t.Helper()
	gs, err := f.Groups().Of(ctx(t), principal)
	must(t, err)
	out := []string{}
	for _, g := range gs {
		out = append(out, g.Name)
	}
	return out
}

func principalSet(t *testing.T, f api.Facilities, principal string, forwarded ...string) []string {
	t.Helper()
	ps, err := f.Groups().PrincipalsOf(ctx(t), principal, forwarded)
	must(t, err)
	return ps
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

// level is a call's level on a resource, as the principal with the groups the
// hub forwarded.
func level(t *testing.T, f api.Facilities, principal string, forwarded []string, resource string) api.Level {
	t.Helper()
	l, err := f.Access().Level(ctx(t), principal, forwarded, resource)
	must(t, err)
	return l
}

// kept answers which of resources a call holds at least use on.
func kept(t *testing.T, f api.Facilities, principal string, forwarded []string, resources ...string) []string {
	t.Helper()
	got, err := f.Access().Filter(ctx(t), principal, forwarded, resources, api.LevelUse)
	must(t, err)
	return append([]string{}, got...)
}

func grant(t *testing.T, f api.Facilities, resource, principal string) {
	t.Helper()
	_, err := f.Access().Grant(ctx(t), api.ResourceGrant{Resource: resource, Principal: principal, Level: api.LevelUse})
	must(t, err)
}

func groupsMembersKept(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, g := ctx(t), f.Groups()
	ada, guest := person(t, f, "ada"), "peer:hub.example.test/user:gus"
	ops := newGroup(t, f, "ops")
	for _, m := range []string{ada, guest, ada, eng} { // the second add of ada is done
		add(t, f, ops, m)
	}
	group, direct, err := g.Get(c, ops)
	must(t, err)
	var got []string
	for _, m := range direct {
		got = append(got, m.Principal)
	}
	same(t, "direct members", got, []string{eng, guest, ada})
	if group.Members != 3 {
		t.Fatalf("members counted: %+v", group)
	}
	for _, bad := range []string{"", "ada", "*", "node:lint", "plugin:x", "user:", "peer:hub", "peer:hub/ada", "group:", "group:Bad Name"} {
		is(t, g.AddMember(c, ops, bad), api.ErrInvalid, "the member "+bad)
	}
	is(t, g.AddMember(c, "ops", ada), api.ErrInvalid, "a group named without group:")
	must(t, g.RemoveMember(c, ops, guest))
	must(t, g.RemoveMember(c, ops, guest))
	same(t, "members after a removal", members(t, f, ops), []string{eng + " in " + ops, ada + " in " + ops})
}

func groupsNesting(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, g := ctx(t), f.Groups()
	a, b, d := newGroup(t, f, "a"), newGroup(t, f, "b"), newGroup(t, f, "d")
	add(t, f, a, b)
	add(t, f, b, d)
	add(t, f, a, b)
	is(t, g.AddMember(c, a, a), api.ErrInvalid, "a group inside itself")
	is(t, g.AddMember(c, b, a), api.ErrInvalid, "a group inside one it holds")
	is(t, g.AddMember(c, d, a), api.ErrInvalid, "a group inside one it holds through another")
	is(t, g.AddMember(c, a, "group:missing"), api.ErrNotFound, "a group that is not there")
	add(t, f, newGroup(t, f, "e"), d) // a group may be in more than one

	// Writes that put each of a pair in the other at the same time: of each
	// pair, one is done and one refused.
	const pairs = 12
	type outcome [2]error
	got := make([]outcome, pairs)
	start, wg := make(chan struct{}), sync.WaitGroup{}
	for i := range pairs {
		x, y := newGroup(t, f, fmt.Sprintf("x%d", i)), newGroup(t, f, fmt.Sprintf("y%d", i))
		for k, ends := range [2][2]string{{x, y}, {y, x}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				got[i][k] = g.AddMember(c, ends[0], ends[1])
			}()
		}
	}
	close(start)
	wg.Wait()
	for i, o := range got {
		if (o[0] == nil) == (o[1] == nil) {
			t.Fatalf("pair %d added to each other: %v and %v", i, o[0], o[1])
		}
		for _, err := range o {
			if err != nil {
				is(t, err, api.ErrInvalid, "the write that would close a cycle")
			}
		}
	}
}

func groupsInherited(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, g := ctx(t), f.Groups()
	ada, bob := person(t, f, "ada"), person(t, f, "bob")
	outer, mid, inner, other := newGroup(t, f, "outer"), newGroup(t, f, "mid"), newGroup(t, f, "inner"), newGroup(t, f, "other")
	add(t, f, outer, mid)
	add(t, f, mid, inner)
	add(t, f, inner, ada)
	same(t, "everyone in outer", members(t, f, outer), []string{inner + " in " + mid, mid + " in " + outer, ada + " in " + inner})
	_, direct, err := g.Get(c, outer)
	must(t, err)
	if len(direct) != 1 || direct[0].Principal != mid {
		t.Fatalf("outer holds directly: %+v", direct)
	}
	same(t, "the groups that hold ada", holders(t, f, ada), []string{"inner", "mid", "outer"})
	// A grant to the outer group reaches those in the groups below it, and
	// moving a group moves its people's access.
	grant(t, f, "space://s", outer)
	grant(t, f, "space://t", other)
	if level(t, f, ada, nil, "space://s") != api.LevelUse || level(t, f, bob, nil, "space://s") != api.LevelNone || level(t, f, ada, nil, "space://t") != api.LevelNone {
		t.Fatal("a grant to the outer group")
	}
	must(t, g.RemoveMember(c, outer, mid))
	add(t, f, other, mid)
	if level(t, f, ada, nil, "space://s") != api.LevelNone || level(t, f, ada, nil, "space://t") != api.LevelUse {
		t.Fatal("a group moved with its people's access")
	}
	groupsSixteenLevels(t, f)
}

func groupsSixteenLevels(t *testing.T, f api.Facilities) {
	admin(t, f)
	ada, bob := person(t, f, "deep"), person(t, f, "near")
	name := func(i int) string { return fmt.Sprintf("c%d", i) }
	for i := 1; i <= 17; i++ {
		newGroup(t, f, name(i))
		if i > 1 {
			add(t, f, "group:"+name(i-1), "group:"+name(i))
		}
	}
	add(t, f, "group:"+name(17), ada) // 17 groups up: the first is out of reach
	add(t, f, "group:"+name(16), bob)
	if got := holders(t, f, ada); len(got) != 16 || slices.Contains(got, name(1)) || !slices.Contains(got, name(2)) {
		t.Fatalf("the groups that hold someone 16 levels down: %v", got)
	}
	if got := holders(t, f, bob); len(got) != 16 || !slices.Contains(got, name(1)) {
		t.Fatalf("the groups that hold someone in the 16th: %v", got)
	}
	if got := members(t, f, "group:"+name(1)); !slices.Contains(got, bob+" in group:"+name(16)) || slices.Contains(got, ada+" in group:"+name(17)) {
		t.Fatalf("the members of the first group: %v", got)
	}
	if got := members(t, f, "group:"+name(2)); !slices.Contains(got, ada+" in group:"+name(17)) {
		t.Fatalf("the members of the second group: %v", got)
	}
}

func groupsPrincipalSet(t *testing.T, f api.Facilities) {
	admin(t, f)
	ada, guest, sso := person(t, f, "ada"), "peer:hub.example.test/user:gus", "user:ada@"+idp
	inner, outer, dev, all := newGroup(t, f, "inner"), newGroup(t, f, "outer"), newGroup(t, f, "dev"), newGroup(t, f, "all")
	add(t, f, inner, ada)
	add(t, f, inner, guest)
	add(t, f, outer, inner)
	same(t, "a person's set", principalSet(t, f, ada), []string{ada, "*", inner, outer})
	same(t, "a guest's set, with no *", principalSet(t, f, guest), []string{guest, inner, outer})
	same(t, "a node's set", principalSet(t, f, "node:lint"), []string{"node:lint", "*"})
	// The provider's groups are in the set, and the groups that hold them.
	add(t, f, dev, eng)
	add(t, f, all, dev)
	same(t, "a person of the provider, with no groups forwarded", principalSet(t, f, sso), []string{sso, "*"})
	same(t, "a person of the provider", principalSet(t, f, sso, eng), []string{sso, "*", all, dev, eng})
	same(t, "a group that is no provider's", principalSet(t, f, sso, "group:plain"), []string{sso, "*"})

	// A grant to a group of Rookery's that holds a provider's group reaches
	// the people the hub forwards that group for, however deep it is nested,
	// and no one else.
	const room, hall = "space://room", "space://hall"
	with := []string{eng}
	grant(t, f, room, dev)
	grant(t, f, hall, all)
	for _, x := range []struct {
		what      string
		forwarded []string
		room      api.Level
		hall      api.Level
		kept      []string
	}{
		{"a person of the provider's group", with, api.LevelUse, api.LevelUse, []string{hall, room}},
		{"the same person, the group not forwarded", nil, api.LevelNone, api.LevelNone, []string{}},
		{"a person of another group", []string{"group:ops@" + idp}, api.LevelNone, api.LevelNone, []string{}},
	} {
		got := kept(t, f, sso, x.forwarded, hall, room)
		if r, h := level(t, f, sso, x.forwarded, room), level(t, f, sso, x.forwarded, hall); r != x.room || h != x.hall {
			t.Fatalf("%s holds %v on room and %v on hall", x.what, r, h)
		}
		same(t, x.what+", filtered", got, x.kept)
	}
	// Taking the provider's group out of the group takes the grant with it.
	must(t, f.Groups().RemoveMember(ctx(t), dev, eng))
	if l := level(t, f, sso, with, room); l != api.LevelNone {
		t.Fatalf("a group no longer held still reaches: %v", l)
	}
	if l := level(t, f, sso, with, hall); l != api.LevelNone {
		t.Fatalf("a group above one no longer held still reaches: %v", l)
	}
}

func groupsForwardedNotKept(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, g := ctx(t), f.Groups()
	ada, ops := person(t, f, "ada"), newGroup(t, f, "ops")
	is(t, g.AddMember(c, eng, ada), api.ErrInvalid, "a member for a provider's group")
	is(t, g.RemoveMember(c, eng, ada), api.ErrInvalid, "taking a member out of a provider's group")
	is(t, g.Delete(c, eng), api.ErrInvalid, "deleting a provider's group")
	_, _, err := g.Get(c, eng)
	is(t, err, api.ErrInvalid, "a provider's group")
	_, err = g.Members(c, eng)
	is(t, err, api.ErrInvalid, "the members of a provider's group")
	_, err = g.Create(c, "eng@"+idp, "")
	is(t, err, api.ErrInvalid, "making a provider's group")
	// Rookery places it in its own groups.
	add(t, f, ops, eng)
	same(t, "the groups that hold a provider's group", holders(t, f, eng), []string{"ops"})
	if gs, _ := g.List(c); len(gs) != 2 {
		t.Fatalf("a provider's group is kept: %+v", gs)
	}
}

func groupsDisabledOut(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, g := ctx(t), f.Groups()
	ada, bob := person(t, f, "ada"), person(t, f, "bob")
	ops, crew := newGroup(t, f, "ops"), newGroup(t, f, "crew")
	add(t, f, ops, ada)
	add(t, f, ops, bob)
	add(t, f, ops, crew)
	add(t, f, crew, ada)
	must(t, disable(t, f, ada, true))
	same(t, "members of ops while ada is disabled", members(t, f, ops), []string{crew + " in " + ops, bob + " in " + ops})
	for group, want := range map[string]int{ops: 2, crew: 0} {
		if got, _, err := g.Get(c, group); err != nil || got.Members != want {
			t.Fatalf("%s counts %d members: %+v %v", group, want, got, err)
		}
	}
	same(t, "the groups that hold ada while disabled", holders(t, f, ada), []string{})
	same(t, "the set of ada while disabled", principalSet(t, f, ada), []string{ada, "*"})
	must(t, disable(t, f, ada, false))
	same(t, "members of ops once ada is let in", members(t, f, ops),
		[]string{crew + " in " + ops, ada + " in " + crew, ada + " in " + ops, bob + " in " + ops})
	same(t, "the groups that hold ada once let in", holders(t, f, ada), []string{"crew", "ops"})
}

func groupsDeleted(t *testing.T, f api.Facilities) {
	admin(t, f)
	c, g := ctx(t), f.Groups()
	ada := person(t, f, "ada")
	ops, inner, outer := newGroup(t, f, "ops"), newGroup(t, f, "inner"), newGroup(t, f, "outer")
	add(t, f, ops, ada)
	add(t, f, ops, inner)
	add(t, f, outer, ops)
	grant(t, f, "space://s", ops)
	is(t, g.Delete(c, admins), api.ErrPrecondition, "deleting a built-in group")
	if level(t, f, ada, nil, "space://s") != api.LevelUse {
		t.Fatal("a grant to a group")
	}
	must(t, g.Delete(c, ops))
	if level(t, f, ada, nil, "space://s") != api.LevelNone {
		t.Fatal("a deleted group's grant stays")
	}
	if gs, err := f.Access().Grants(c, "space://s"); err != nil || len(gs.Grants) != 0 {
		t.Fatalf("the grants after the delete: %+v %v", gs, err)
	}
	_, _, err := g.Get(c, ops)
	is(t, err, api.ErrNotFound, "a deleted group")
	same(t, "what outer holds", members(t, f, outer), []string{})
	// A group made again by that name takes none of it back.
	newGroup(t, f, "ops")
	same(t, "the new ops", members(t, f, ops), []string{})
	same(t, "what outer holds, with a new ops", members(t, f, outer), []string{})
	same(t, "the groups that hold ada", holders(t, f, ada), []string{})
	if _, _, err := g.Get(c, inner); err != nil {
		t.Fatalf("a group that was in the deleted one: %v", err)
	}
}

func groupsLastAdmin(t *testing.T, f api.Facilities) {
	root := "user:root"
	admin(t, f)
	c, g := ctx(t), f.Groups()
	ada, ops := person(t, f, "ada"), newGroup(t, f, "ops")
	adminThroughOps := func(want bool) {
		t.Helper()
		if ok, err := g.IsAdmin(c, ada, nil); err != nil || ok != want {
			t.Fatalf("ada, an administrator through ops: %v %v, want %v", ok, err, want)
		}
	}
	is(t, g.RemoveMember(c, admins, root), api.ErrPrecondition, "taking out the only administrator")
	is(t, disable(t, f, root, true), api.ErrPrecondition, "disabling the only administrator")
	is(t, g.Delete(c, admins), api.ErrPrecondition, "deleting admins")
	add(t, f, ops, ada)
	add(t, f, admins, ops)
	must(t, g.RemoveMember(c, admins, root)) // ada is one through ops
	adminThroughOps(true)
	is(t, g.RemoveMember(c, admins, ops), api.ErrPrecondition, "taking out the group that holds the last administrator")
	is(t, g.RemoveMember(c, ops, ada), api.ErrPrecondition, "taking the last administrator out of a nested group")
	is(t, disable(t, f, ada, true), api.ErrPrecondition, "disabling the last administrator, who is one through nesting")
	is(t, g.Delete(c, ops), api.ErrPrecondition, "deleting the group that holds the last administrator")
	adminThroughOps(true)
	// A group the provider holds counts as a member, and then ops may go.
	add(t, f, admins, eng)
	must(t, g.RemoveMember(c, admins, ops))
	adminThroughOps(false)
	is(t, g.RemoveMember(c, admins, eng), api.ErrPrecondition, "taking out the last member")
}

func groupsSignal(t *testing.T, f api.Facilities) {
	sig, ok := f.(data.Signals)
	if !ok {
		t.Skip("the facilities give no signals here")
	}
	admin(t, f)
	c, g := ctx(t), f.Groups()
	ada := person(t, f, "ada")
	changes := []struct {
		what   string
		change func()
	}{
		{"a group is made", func() { newGroup(t, f, "ops") }},
		{"a member is added", func() { add(t, f, "group:ops", ada) }},
		{"a member is removed", func() { must(t, g.RemoveMember(c, "group:ops", ada)) }},
		{"a group is deleted", func() { must(t, g.Delete(c, "group:ops")) }},
	}
	for _, x := range changes {
		ch := sig.Signal(c, "access")
		x.change()
		wait(t, "a signal after "+x.what, func() bool {
			select {
			case <-ch:
				return true
			default:
				return false
			}
		})
	}
}
