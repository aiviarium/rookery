package machine_test

import (
	"testing"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
)

// Each engine's facet is a valid definition that implements
// rookery.provisioner@1 and adds createMachine with its arguments.
func TestProvisionerFacets(t *testing.T) {
	for _, p := range []machine.Provisioner{incus.NewContainers(), incus.NewVMs(), docker.New()} {
		f, err := machine.Facet("host.x.prov.p.t", p, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Def.Validate(); err != nil {
			t.Fatal(err)
		}
		conform.AssertImplements(t, f, interfaces.Provisioner)
		st := machine.ArgumentsOf(&f.Def)
		if st == nil || st.Fields[0].Name != "image" {
			t.Fatalf("%s's arguments: %+v", p.About().Label, st)
		}
		if _, err := machine.Arguments(&f.Def, api.Values{"image": 3}); err == nil {
			t.Fatal("an image that is a number")
		}
		if v, err := machine.Arguments(&f.Def, api.Values{"image": "x", "cpus": "2"}); err != nil || len(v) != 2 {
			t.Fatalf("arguments: %v %v", v, err)
		}
		if d := machine.Defaults(st.Fields, api.Values{}); d["image"] == nil {
			t.Fatalf("defaults: %v", d)
		}
	}
}
