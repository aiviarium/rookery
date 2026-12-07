package cli

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/install"
)

func TestDockerRefusesLinuxOnlyFlags(t *testing.T) {
	for _, a := range []install.Answers{{Nest: true}, {NestName: "nest"}, {Single: true}, {OfflineCAOut: "ca"}, {NoFirewallConfirm: true}, {Images: "images.tar"}} {
		if err := refuseOutsideDocker(&installFlags{a: a}); err == nil {
			t.Errorf("--docker accepted %+v, which changes a Linux host", a)
		}
	}
	if err := refuseOutsideDocker(&installFlags{a: install.Answers{Address: "192.0.2.1", AdminEmail: "ada@example.com"}}); err != nil {
		t.Fatalf("--docker refused a plain install: %v", err)
	}
}
