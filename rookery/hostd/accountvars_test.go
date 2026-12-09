package hostd

import (
	"os/user"
	"testing"
)

func TestAccountVars(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	vars := func(d *Daemon) map[string]any {
		local := map[string]any{}
		d.accountVars(local)
		return local
	}

	// A host whose agent account exists installs the features for it.
	d := &Daemon{layout: Layout{Single: false}}
	d.apl.rec.Agent = me.Username
	if got := vars(d); got["rookery_host_agent"] != me.Username || len(got) != 1 {
		t.Fatalf("a host with its agent: %v", got)
	}

	// Without one the role falls back to root.
	d.apl.rec.Agent = "no-such-account-x7q"
	if got := vars(d); len(got) != 0 {
		t.Fatalf("a host without its agent: %v", got)
	}

	// A single-machine install names its folder instead.
	single := &Daemon{layout: Layout{Single: true, Home: "/srv/rookery-test"}}
	if got := vars(single); got["rookery_home"] != "/srv/rookery-test" || len(got) != 1 {
		t.Fatalf("a single-machine install: %v", got)
	}
}
