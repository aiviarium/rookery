package upgrade

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/install"
)

// A Docker install's upgrade keeps the hub's program beside the binary and
// puts it back with it, writes no units, and restarts the parts
// (rookery.setup.docker.docker_upgrade).
func TestDockerUpgradeRollsBackTheHubProgramToo(t *testing.T) {
	w := newWorld(t)
	w.l.UnitDir = ""
	sparrow := filepath.Join(filepath.Dir(w.l.Binary), "sparrow")
	if err := os.WriteFile(sparrow, []byte("hub of 1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := w.options(Request{ID: "d1"})
	o.Docker = true
	o.ReleaseDir = ""
	o.Refresh = func(context.Context) error {
		w.refresh++
		return os.WriteFile(sparrow, []byte("hub of 1.1.0"), 0o755)
	}
	st, err := Apply(context.Background(), o)
	if err != nil || st.State != RolledBack {
		t.Fatalf("%+v %v", st, err)
	}
	if read(t, w.l.Binary) != string(program("1.0.0")) || read(t, sparrow) != "hub of 1.0.0" {
		t.Fatal("the programs are not back as they were")
	}
	for _, c := range w.sys.commands() {
		if strings.Contains(c, install.HostdUnit) {
			t.Errorf("a Docker install restarted %s", c)
		}
	}
}

// A Docker install takes only upgrades through the hub; another action
// changes nothing and says how to do it.
func TestDockerUpgradeRefusesOtherActions(t *testing.T) {
	w := newWorld(t)
	o := w.options(Request{ID: "d2", Action: ActionEdge, EdgeAddress: "192.0.2.9"})
	o.Docker = true
	st, err := Apply(context.Background(), o)
	if err != nil || st.State != Failed || !strings.Contains(st.Message, "nothing was changed") {
		t.Fatalf("%+v %v", st, err)
	}
	if s, _ := (Channel{L: w.l}).State(); s == nil || s.ID != "d2" || s.State != Failed {
		t.Fatalf("the state rookery serve reads: %+v", s)
	}
	if read(t, w.l.Binary) != string(program("1.0.0")) || len(w.sys.commands()) != 0 {
		t.Fatal("something was changed")
	}
}
