package facets_test

import (
	"fmt"
	"testing"

	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// The groups facet: administrators change groups, everyone who may call it
// reads who is in them, through nesting.
func TestGroupsFacet(t *testing.T) {
	e := newEnv(t)
	e.seen()
	const groups = "rookery.groups"
	gt := e.ty(groups)
	create := func(as, name string) (any, error) {
		return e.call(as, groups, "Groups.create", gt.MustStruct("CreateGroup", map[string]any{"name": name, "description": "the " + name}))
	}
	membership := func(group, member string) any {
		return gt.MustStruct("Membership", map[string]any{"group": group, "member": member})
	}
	for _, name := range []string{"eng", "all"} {
		if _, err := create(ada, name); err != nil {
			t.Fatal(err)
		}
	}
	_, err := create(ada, "eng")
	wantCode(t, "a second eng", err, status.AlreadyExists)
	_, err = create(ada, "Bad Name")
	wantCode(t, "a bad name", err, status.InvalidArgument)
	_, err = create(mo, "ops")
	wantCode(t, "a person making a group", err, status.PermissionDenied)

	e.must(ada, groups, "Groups.addMember", membership("group:all", "group:eng"))
	e.must(ada, groups, "Groups.addMember", membership("group:eng", mo))
	e.must(ada, groups, "Groups.addMember", membership("group:eng", mo)) // done
	e.must(ada, groups, "Groups.addMember", membership("group:eng", "group:dev@"+testIssuer))
	_, err = e.call(mo, groups, "Groups.removeMember", membership("group:eng", mo))
	wantCode(t, "a person changing a group", err, status.PermissionDenied)
	_, err = e.call(ada, groups, "Groups.addMember", membership("group:eng", "group:all"))
	wantCode(t, "a group inside the group it is in", err, status.InvalidArgument)
	_, err = e.call(ada, groups, "Groups.addMember", membership("group:dev@"+testIssuer, mo))
	wantCode(t, "a member of a group the provider holds", err, status.InvalidArgument)
	_, err = e.call(ada, groups, "Groups.addMember", membership("group:eng", "mo"))
	wantCode(t, "a member of no kind", err, status.InvalidArgument)
	_, err = e.call(ada, groups, "Groups.addMember", membership("group:none", mo))
	wantCode(t, "a group that is not there", err, status.NotFound)

	// What a person sees: each group once, by name, with its direct count.
	list := e.must(mo, groups, "Groups.list", nil).([]any)
	var seen []string
	for _, g := range list {
		f := e.fields(groups, "Group", g)
		seen = append(seen, fmt.Sprintf("%s:%d", f["name"], f["members"]))
	}
	if fmt.Sprint(seen) != "[admins:1 all:1 eng:2]" {
		t.Fatalf("groups: %v", seen)
	}
	detail := e.fields(groups, "GroupDetail", e.must(mo, groups, "Groups.get", "group:eng"))
	direct := sval.List(detail, "members")
	if g := e.fields(groups, "Group", detail["group"]); g["description"] != "the eng" || len(direct) != 2 {
		t.Fatalf("eng: %v with %v", g, direct)
	}
	var in []string
	for _, m := range e.must(mo, groups, "Groups.members", "group:all").([]any) {
		f := e.fields(groups, "Member", m)
		in = append(in, fmt.Sprintf("%s<%s", f["principal"], f["via"]))
	}
	if fmt.Sprint(in) != fmt.Sprint([]string{"group:dev@" + testIssuer + "<group:eng", "group:eng<group:all", mo + "<group:eng"}) {
		t.Fatalf("everyone in all: %v", in)
	}
	var of []string
	for _, g := range e.must(mo, groups, "Groups.of", mo).([]any) {
		of = append(of, e.fields(groups, "Group", g)["name"].(string))
	}
	if fmt.Sprint(of) != "[all eng]" {
		t.Fatalf("the groups that hold mo: %v", of)
	}
	_, err = e.call(mo, groups, "Groups.get", "group:none")
	wantCode(t, "a group that is not there", err, status.NotFound)
	_, err = e.call(mo, groups, "Groups.get", "group:dev@"+testIssuer)
	wantCode(t, "a group the provider holds", err, status.InvalidArgument)

	// Taking out and deleting are recorded, and a deleted group is gone from the others.
	e.must(ada, groups, "Groups.removeMember", membership("group:eng", mo))
	e.must(ada, groups, "Groups.delete", "group:eng")
	if left := e.must(mo, groups, "Groups.members", "group:all").([]any); len(left) != 0 {
		t.Fatalf("all after eng is deleted: %v", left)
	}
	_, err = e.call(ada, groups, "Groups.delete", "group:admins")
	wantCode(t, "deleting admins", err, status.FailedPrecondition)
}
