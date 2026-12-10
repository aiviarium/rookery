package apitest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/internal/names"
)

// adminsPrincipal is the principal of the built-in group admins.
const adminsPrincipal = "group:" + api.AdminsGroup

// The helpers below work on the backend's state, with its lock held.

func (b *FakeBackend) groupNamed(name string) *api.Group {
	for _, g := range b.groups {
		if g.Name == name {
			return g
		}
	}
	return nil
}

// groupOf is the group a principal names, when Rookery keeps it.
func (b *FakeBackend) groupOf(principal string) *api.Group {
	if name, ok := strings.CutPrefix(principal, "group:"); ok {
		return b.groupNamed(name)
	}
	return nil
}

func (b *FakeBackend) personNamed(principal string) *api.User {
	for _, u := range b.users {
		if u.Principal == principal {
			return u
		}
	}
	return nil
}

// disabled reports whether principal is a person who is disabled.
func (b *FakeBackend) disabled(principal string) bool {
	u := b.personNamed(principal)
	return u != nil && u.Disabled
}

// live reports whether a member counts: it is not a disabled person.
func (b *FakeBackend) live(member string) bool { return !b.disabled(member) }

func (b *FakeBackend) hasMembers(group string) bool {
	for k := range b.members {
		if k[0] == group {
			return true
		}
	}
	return false
}

// holders are the groups that hold the principals of start, directly or
// through nesting, up to api.MaxNesting levels.
func (b *FakeBackend) holders(start []string) map[string]bool {
	found := map[string]bool{}
	level := start
	for depth := 0; depth < api.MaxNesting && len(level) > 0; depth++ {
		var next []string
		for k := range b.members {
			if slices.Contains(level, k[1]) && !found[k[0]] {
				found[k[0]] = true
				next = append(next, k[0])
			}
		}
		level = next
	}
	return found
}

// principalSet is a call's principal set.
func (b *FakeBackend) principalSet(principal string, forwarded []string) []string {
	var found []string
	if !b.disabled(principal) {
		start := append([]string{principal}, api.ForwardedGroups(forwarded)...)
		found = append(start, slices.Collect(maps.Keys(b.holders(start)))...)
	}
	return api.PrincipalSet(principal, found)
}

// below are the members of a group, with the group that holds each, down to
// api.MaxNesting levels.
func (b *FakeBackend) below(group string) (members []api.Member) {
	seen := map[string]bool{group: true}
	level := []string{group}
	for depth := 0; depth < api.MaxNesting && len(level) > 0; depth++ {
		var next []string
		for _, via := range level {
			for k := range b.members {
				if k[0] != via || !b.live(k[1]) {
					continue
				}
				m := api.Member{Principal: k[1], Via: via}
				if u := b.personNamed(k[1]); u != nil {
					m.Name = u.Name
				}
				members = append(members, m)
				if b.groupOf(k[1]) != nil && !seen[k[1]] {
					seen[k[1]] = true
					next = append(next, k[1])
				}
			}
		}
		level = next
	}
	sortMembers(members)
	return members
}

func sortMembers(ms []api.Member) {
	sort.Slice(ms, func(i, j int) bool {
		if ms[i].Principal != ms[j].Principal {
			return ms[i].Principal < ms[j].Principal
		}
		return ms[i].Via < ms[j].Via
	})
}

// liveAdmins counts the members of admins who count, directly or through
// nesting: people who are not disabled, guests and groups the identity
// provider holds, not the groups Rookery keeps.
func (b *FakeBackend) liveAdmins() int {
	n := map[string]bool{}
	for _, m := range b.below(adminsPrincipal) {
		if b.groupOf(m.Principal) == nil {
			n[m.Principal] = true
		}
	}
	return len(n)
}

// keepAdmins refuses a change that left admins with nobody who counts, after
// it was made, and undoes it. before is liveAdmins before the change.
func (b *FakeBackend) keepAdmins(before int, undo func()) error {
	if before > 0 && b.liveAdmins() == 0 {
		undo()
		return fmt.Errorf("they are the last administrator: %w", api.ErrPrecondition)
	}
	return nil
}

// reaches reports whether group holds target, directly or through any
// number of levels, or is it.
func (b *FakeBackend) reaches(group, target string) bool {
	seen := map[string]bool{}
	for todo := []string{group}; len(todo) > 0; {
		g := todo[0]
		todo = todo[1:]
		if g == target {
			return true
		}
		if seen[g] {
			continue
		}
		seen[g] = true
		for k := range b.members {
			if k[0] == g {
				todo = append(todo, k[1])
			}
		}
	}
	return false
}

type fakeGroups struct{ b *FakeBackend }

func (x fakeGroups) group(g *api.Group) api.Group {
	c := *g
	c.Members = 0
	for k := range x.b.members {
		if k[0] == g.Principal && x.b.live(k[1]) {
			c.Members++
		}
	}
	return c
}

// named finds the group a principal names, as a group Rookery keeps.
func (x fakeGroups) named(group string) (*api.Group, error) {
	kind, err := names.Member(group)
	switch {
	case err != nil || kind == names.Person || kind == names.Guest:
		return nil, fmt.Errorf("%q is not a group such as group:<name>: %w", group, api.ErrInvalid)
	case kind == names.Forwarded:
		return nil, fmt.Errorf("%s is held by the identity provider, which Rookery keeps no members of: %w", group, api.ErrInvalid)
	}
	return x.b.groupNamed(names.GroupName(group)), nil
}

func (x fakeGroups) List(_ context.Context) ([]api.Group, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	out := []api.Group{}
	for _, g := range x.b.groups {
		out = append(out, x.group(g))
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, nil
}

func (x fakeGroups) Get(ctx context.Context, group string) (api.Group, []api.Member, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	g, err := x.named(group)
	if err != nil {
		return api.Group{}, nil, err
	}
	if g == nil {
		return api.Group{}, nil, fmt.Errorf("group %s: %w", group, api.ErrNotFound)
	}
	all := x.b.below(group)
	return x.group(g), slices.DeleteFunc(all, func(m api.Member) bool { return m.Via != group }), nil
}

func (x fakeGroups) Members(_ context.Context, group string) ([]api.Member, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	g, err := x.named(group)
	if err != nil {
		return nil, err
	}
	if g == nil {
		return nil, fmt.Errorf("group %s: %w", group, api.ErrNotFound)
	}
	ms := x.b.below(group)
	if ms == nil {
		ms = []api.Member{}
	}
	return ms, nil
}

func (x fakeGroups) Of(_ context.Context, principal string) ([]api.Group, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	out := []api.Group{}
	if !x.b.disabled(principal) {
		for p := range x.b.holders([]string{principal}) {
			out = append(out, x.group(x.b.groupOf(p)))
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, nil
}

func (x fakeGroups) Create(_ context.Context, name, description string) (api.Group, error) {
	if err := names.Group(name); err != nil {
		return api.Group{}, err
	}
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	if x.b.groupNamed(name) != nil {
		return api.Group{}, fmt.Errorf("group %s: %w", name, api.ErrExists)
	}
	g := &api.Group{Principal: "group:" + name, Name: name, Description: description}
	x.b.groups[g.Principal] = g
	return *g, nil
}

func (x fakeGroups) Delete(_ context.Context, group string) error {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	g, err := x.named(group)
	if err != nil || g == nil {
		return err
	}
	if g.Builtin {
		return fmt.Errorf("group %s is built in: %w", g.Name, api.ErrPrecondition)
	}
	before := x.b.liveAdmins()
	members, grants := maps.Clone(x.b.members), maps.Clone(x.b.grants)
	delete(x.b.groups, g.Principal)
	for k := range x.b.members {
		if k[0] == group || k[1] == group {
			delete(x.b.members, k)
		}
	}
	for k := range x.b.grants {
		if k[1] == group {
			delete(x.b.grants, k)
		}
	}
	return x.b.keepAdmins(before, func() { x.b.groups[g.Principal], x.b.members, x.b.grants = g, members, grants })
}

func (x fakeGroups) AddMember(_ context.Context, group, member string) error {
	kind, err := names.Member(member)
	if err != nil {
		return err
	}
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	g, err := x.named(group)
	if err != nil {
		return err
	}
	if g == nil {
		return fmt.Errorf("group %s: %w", group, api.ErrNotFound)
	}
	switch kind {
	case names.Person:
		if x.b.personNamed(member) == nil {
			return fmt.Errorf("person %s: %w", member, api.ErrNotFound)
		}
	case names.Rookery:
		if x.b.groupNamed(names.GroupName(member)) == nil {
			return fmt.Errorf("group %s: %w", member, api.ErrNotFound)
		}
		if x.b.reaches(member, group) {
			return fmt.Errorf("%s holds %s already, or is it: %w", member, group, api.ErrInvalid)
		}
	}
	x.b.members[[2]string{group, member}] = true
	return nil
}

func (x fakeGroups) RemoveMember(_ context.Context, group, member string) error {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	if _, err := x.named(group); err != nil {
		return err
	}
	k := [2]string{group, member}
	if !x.b.members[k] {
		return nil
	}
	before := x.b.liveAdmins()
	delete(x.b.members, k)
	return x.b.keepAdmins(before, func() { x.b.members[k] = true })
}

func (x fakeGroups) PrincipalsOf(_ context.Context, principal string, forwarded []string) ([]string, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	return x.b.principalSet(principal, forwarded), nil
}

func (x fakeGroups) IsAdmin(_ context.Context, principal string, forwarded []string) (bool, error) {
	x.b.mu.Lock()
	defer x.b.mu.Unlock()
	return slices.Contains(x.b.principalSet(principal, forwarded), adminsPrincipal), nil
}
