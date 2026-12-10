package machine_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/machine"
	"github.com/aiviarium/rookery/rookery/machine/docker"
	"github.com/aiviarium/rookery/rookery/machine/incus"
	"github.com/aiviarium/rookery/rookery/rk"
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
		if _, err := machine.Arguments(&f.Def, rk.Values{"image": 3}); err == nil {
			t.Fatal("an image that is a number")
		}
		if v, err := machine.Arguments(&f.Def, rk.Values{"image": "x", "cpus": "2"}); err != nil || len(v) != 2 {
			t.Fatalf("arguments: %v %v", v, err)
		}
		if d := machine.Defaults(st.Fields, rk.Values{}); d["image"] == nil {
			t.Fatalf("defaults: %v", d)
		}
	}
}

// Arguments stay Text or Boolean, whatever the form makes of them: a
// changed type makes a nest's facet an incompatible successor, and the hub
// then refuses the nest's link. Sizes read back as engines take them.
func TestArgumentsKeepTheirTypes(t *testing.T) {
	text, boolean := machine.Text, machine.Boolean
	for _, p := range []machine.Provisioner{incus.NewContainers(), incus.NewVMs(), docker.New()} {
		for _, f := range p.Arguments() {
			if f.Type.Kind != schema.RefOptional || f.Type.Elem == nil || (*f.Type.Elem != text && *f.Type.Elem != boolean) {
				t.Fatalf("%s: %s is %+v", p.About().Label, f.Name, f.Type)
			}
		}
	}
	for v, want := range map[any]string{"2147483648": "2GiB", "536870912": "512MiB", "1000": "1000", "3GiB": "3GiB", "": ""} {
		if got := machine.SizeText(rk.Values{"m": v}, "m"); got != want {
			t.Fatalf("SizeText(%v) = %q, want %q", v, got, want)
		}
	}
	for s, want := range map[string]int64{"4GiB": 4 << 30, "512m": 512 << 20, "1048576": 1 << 20} {
		if got, err := machine.ParseSize(s); err != nil || got != want {
			t.Fatalf("ParseSize(%q) = %d %v", s, got, err)
		}
	}
}
