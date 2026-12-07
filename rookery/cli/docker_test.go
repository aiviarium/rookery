package cli

import (
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/install"
)

func TestDockerRefusesLinuxOnlyFlags(t *testing.T) {
	for _, a := range []install.Answers{
		{Nest: true}, {NestName: "nest"}, {NoFirewallConfirm: true}, {Images: "images.tar"},
		{Private: true}, {IdentityPort: 8443},
		{OIDCIssuer: "https://id.example.test", OIDCClient: "cli"}, {OIDCAudience: "aud"},
		{HubPort: install.DockerEdgePort},
		{EdgeAddress: "0.0.0.0"},
	} {
		if err := refuseOutsideDocker(&installFlags{a: a}); err == nil {
			t.Errorf("--docker accepted %+v, which a Docker project cannot do", a)
		}
	}
	if err := refuseOutsideDocker(&installFlags{relay: true}); err == nil {
		t.Error("--docker accepted --relay, which a Docker project cannot do")
	}
	if err := refuseOutsideDocker(&installFlags{a: install.Answers{Address: "192.0.2.1", AdminEmail: "ada@example.com"}}); err != nil {
		t.Fatalf("--docker refused a plain install: %v", err)
	}
	// --single is what Docker mode does anyway.
	if err := refuseOutsideDocker(&installFlags{a: install.Answers{Address: "192.0.2.1", AdminEmail: "ada@example.com", Single: true}}); err != nil {
		t.Fatalf("--docker refused --single: %v", err)
	}
	// An unspecified edge address is fine when the names are given.
	if err := refuseOutsideDocker(&installFlags{a: install.Answers{EdgeAddress: "0.0.0.0", HubName: "hub.example.test", IdentityName: "id.example.test"}}); err != nil {
		t.Fatalf("--docker refused names with 0.0.0.0: %v", err)
	}
}

func TestDockerRefusesTheOfflineCAFlags(t *testing.T) {
	for _, a := range []install.Answers{{OfflineCAOut: "ca"}, {OfflineCA: "ca.crt"}, {ControlCert: "c.crt"}} {
		err := refuseOutsideDocker(&installFlags{a: a})
		if err == nil || !strings.Contains(err.Error(), "state volume") {
			t.Errorf("%+v: %v", a, err)
		}
	}
}

func TestInsideDockerNeedsAStage(t *testing.T) {
	code, _, errOut := run(t, &Env{Version: "test"}, "server", "install", "--inside-docker")
	if code == 0 || !strings.Contains(errOut, "--docker-stage") {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
	code, _, errOut = run(t, &Env{Version: "test"}, "server", "install", "--inside-docker", "--docker-stage", "nope")
	if code == 0 || !strings.Contains(errOut, "--docker-stage") {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
	code, _, errOut = run(t, &Env{Version: "test"}, "server", "install", "--docker-stage", "files")
	if code == 0 || !strings.Contains(errOut, "--docker-stage is for --inside-docker") {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
}

func TestStatusDockerDispatches(t *testing.T) {
	code, _, errOut := run(t, &Env{Version: "test"}, "server", "status", "--docker", t.TempDir())
	if code == 0 || !strings.Contains(errOut, "is not a Docker project") {
		t.Fatalf("exit %d, stderr %s", code, errOut)
	}
}
