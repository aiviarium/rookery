package machines_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/machines"
	"github.com/aiviarium/rookery/rookery/machines/store"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

// A machine is in the spaces that link it by its address, lists by space and
// shows its spaces, and leaves them when it is destroyed
// (rookery.machines.machines_in_spaces).
func TestMachinesInSpaces(t *testing.T) {
	w := newWorldIn(t, func(e *testenv.Env, o *serve.Options) { e.WithPlatform(o) })
	w.forge(t)
	dc := w.provisioner(t, "docker/container")
	rt := w.types(t, machines.Name)
	st := w.types(t, "rookery.spaces")
	w.mu.Lock()
	w.failJoin["alpha"], w.failJoin["beta"] = 5, 5
	w.mu.Unlock()
	mk := func(name string) map[string]any {
		t.Helper()
		v, err := w.call(w.ada, machines.Name, "Machines.create", rt.MustStruct("CreateMachine", map[string]any{"name": name,
			"provisioner": dc["facet"], "arguments": map[string]any{},
			"host": rt.MustStruct("NewHost", map[string]any{"name": name, "type": rt.Enum("HostType.managed"), "features": []any{}, "labels": map[string]any{}})}))
		if err != nil {
			t.Fatal(err)
		}
		c, _ := rt.Fields("Created", v)
		w.waitJob(t, jobID(t, rt, c["job"]))
		return c
	}
	alpha, beta := mk("alpha"), mk("beta")

	v, err := w.call(w.ada, "rookery.spaces", "Spaces.create", st.MustStruct("CreateSpace", map[string]any{"name": "Lab", "kind": "project"}))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := st.Fields("SpaceInfo", v)
	lab := f["id"].(value.UUID)
	link := func(c map[string]any) {
		t.Helper()
		if _, err := w.call(w.ada, "rookery.spaces", "Spaces.link", st.MustStruct("LinkSpace", map[string]any{"space": lab, "uri": store.URI([16]byte(c["machine"].(value.UUID)))})); err != nil {
			t.Fatal(err)
		}
	}
	link(alpha)
	link(beta)

	list := func(as string, q map[string]any) ([]map[string]any, error) {
		t.Helper()
		v, err := w.call(w.e.Client(as), machines.Name, "Machines.list", rt.MustStruct("MachineQuery", q))
		if err != nil {
			return nil, err
		}
		page, _ := rt.Fields("MachinePage", v)
		var out []map[string]any
		for _, x := range sval.List(page, "machines") {
			m, _ := rt.Fields("Machine", x)
			out = append(out, m)
		}
		return out, nil
	}
	got, err := list(testenv.AdminToken, map[string]any{"space": lab})
	if err != nil || len(got) != 2 {
		t.Fatalf("the machines of the lab: %v, %v", got, err)
	}
	for _, m := range got {
		if spaces := sval.List(m, "spaces"); len(spaces) != 1 || spaces[0] != lab {
			t.Fatalf("%v shows its spaces: %v", m["name"], m["spaces"])
		}
	}
	other, err := w.call(w.ada, "rookery.spaces", "Spaces.create", st.MustStruct("CreateSpace", map[string]any{"name": "Empty", "kind": "project"}))
	if err != nil {
		t.Fatal(err)
	}
	of, _ := st.Fields("SpaceInfo", other)
	if got, err = list(testenv.AdminToken, map[string]any{"space": of["id"]}); err != nil || len(got) != 0 {
		t.Fatalf("the machines of a space with none: %v, %v", got, err)
	}
	if got, err = list(testenv.AdminToken, map[string]any{}); err != nil || len(got) != 2 {
		t.Fatalf("every machine without the filter: %v, %v", got, err)
	}
	if _, err := list(testenv.MemberToken, map[string]any{"space": lab}); session.Code(err) != status.NotFound {
		t.Fatalf("a member lists the machines of a space they do not see: %v", err)
	}

	// Destroying a machine drops its links, and not another machine's.
	dv, err := w.call(w.ada, machines.Name, "Machines.destroy", alpha["machine"])
	if err != nil {
		t.Fatal(err)
	}
	if j := w.waitJob(t, jobID(t, rt, dv)); j.State != rk.JobSucceeded {
		t.Fatalf("destroying alpha: %s %+v", j.State, j.Failure)
	}
	pv, err := w.call(w.ada, "rookery.spaces", "Spaces.links", st.MustStruct("SpaceLinkQuery", map[string]any{"space": lab}))
	if err != nil {
		t.Fatal(err)
	}
	page, _ := st.Fields("SpaceLinkPage", pv)
	ls := sval.List(page, "links")
	if len(ls) != 1 {
		t.Fatalf("the links of the lab after alpha went: %v", ls)
	}
	if l, _ := st.Fields("SpaceLink", ls[0]); l["uri"] != store.URI([16]byte(beta["machine"].(value.UUID))) {
		t.Fatalf("the link that stays: %v", l)
	}
}
