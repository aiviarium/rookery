package hubctl

import (
	"slices"
	"testing"

	"github.com/aiviarium/sparrow/go/admin"
)

// A slice whose scope holds a node of the desired document is dropped with
// the grants on its facet; the others are carried over with theirs.
func TestKeepSlicesDropsOneThatHoldsANodeOfOurs(t *testing.T) {
	want := &admin.Config{Nodes: map[string]*admin.NodeConfig{"rookery": {}, "tools.box-1": {}}}
	have := &admin.Config{
		Slices: map[string]*admin.Slice{"acme": {Scope: []string{"acme.*"}}, "tools": {Scope: []string{"tools.*"}}},
		Grants: []admin.Grant{
			{Principal: "key:acme-controller", Target: "sparrow.hub.slice.acme", Level: admin.LevelManage},
			{Principal: "key:tools-controller", Target: "sparrow.hub.slice.tools", Level: admin.LevelManage},
			{Principal: "user:mallory", Target: "*", Level: admin.LevelManage},
		},
	}
	dropped := keepSlices(want, have)
	if !slices.Equal(dropped, []droppedSlice{{"tools", "tools.box-1"}}) {
		t.Errorf("dropped %v", dropped)
	}
	if len(want.Slices) != 1 || want.Slices["acme"] == nil || !slices.Equal(want.Slices["acme"].Scope, []string{"acme.*"}) {
		t.Errorf("slices %v", want.Slices)
	}
	if !slices.Equal(want.Grants, have.Grants[:1]) {
		t.Errorf("grants %v", want.Grants)
	}
	// Carrying over again adds nothing twice.
	keepSlices(want, have)
	if len(want.Grants) != 1 {
		t.Errorf("grants after a second pass %v", want.Grants)
	}
}
