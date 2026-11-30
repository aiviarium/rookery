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

// Text for typed arguments, as the CLI gives key=value, is read as a size
// or a number, and the engines get sizes they read back.
func TestTypedArgumentsFromText(t *testing.T) {
	f, err := machine.Facet("host.x.prov.p.t", incus.NewVMs(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := machine.Arguments(&f.Def, api.Values{"memory": "2GiB", "cpus": "4", "disk": ""}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []api.Values{{"memory": "lots"}, {"cpus": "1.5"}, {"cpus": "two"}} {
		if _, err := machine.Arguments(&f.Def, bad); err == nil {
			t.Fatalf("%v was taken", bad)
		}
	}
	for v, want := range map[any]string{uint64(2 << 30): "2GiB", uint64(512 << 20): "512MiB", uint64(1000): "1000", "3GiB": "3GiB"} {
		if got := machine.SizeText(api.Values{"m": v}, "m"); got != want {
			t.Fatalf("SizeText(%v) = %q, want %q", v, got, want)
		}
	}
	for s, want := range map[string]int64{"4GiB": 4 << 30, "512m": 512 << 20, "1048576": 1 << 20} {
		if got, err := machine.ParseSize(s); err != nil || got != want {
			t.Fatalf("ParseSize(%q) = %d %v", s, got, err)
		}
	}
}
