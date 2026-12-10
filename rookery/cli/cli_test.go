package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
)

type connector func(ctx context.Context) (*node.Node, error)

func (c connector) Connect(ctx context.Context) (*node.Node, error) { return c(ctx) }

func run(t *testing.T, e *Env, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut strings.Builder
	e.Stdout, e.Stderr = &out, &errOut
	code := Run(context.Background(), e, args)
	return code, out.String(), errOut.String()
}

// hubEnv is a hub with rookery serve and two hosts, and a CLI that reaches
// the hub as the person with token.
func hubEnv(t *testing.T, token string) (*testenv.Env, *Env) {
	return hubEnvWith(t, token, nil)
}

// hubEnvWith is hubEnv with serve's options changed by mod.
func hubEnvWith(t *testing.T, token string, mod func(*serve.Options)) (*testenv.Env, *Env) {
	te := testenv.New(t)
	p := te.State
	for _, h := range []rk.Host{{Name: "forge", Type: rk.HostNest, Labels: map[string]string{"site": "home"}}, {Name: "anvil", Type: rk.HostManaged}} {
		if _, err := p.Hosts().Create(te.Ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	o := te.ServeOptions()
	if mod != nil {
		mod(&o)
	}
	te.Serve(o, true)
	probe := te.Client(testenv.AdminToken)
	te.Eventually("the hub lists rookery.hosts", func() bool { return testenv.Sees(probe, "rookery.hosts") })
	return te, &Env{Version: "test", Hub: connector(func(context.Context) (*node.Node, error) { return te.Client(token), nil })}
}

func TestHostList(t *testing.T) {
	_, e := hubEnv(t, testenv.AdminToken)
	code, out, errOut := run(t, e, "host", "list")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "NAME") || !strings.Contains(out, "site=home") || !strings.Contains(out, "pending") {
		t.Fatalf("output:\n%s", out)
	}

	code, out, errOut = run(t, e, "host", "list", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var hosts []struct{ ID, Level string }
	if err := json.Unmarshal([]byte(out), &hosts); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(hosts) != 2 || hosts[0].Level != "manage" || hosts[0].ID == "" { // an admin, by the groups the hub forwards
		t.Fatalf("hosts %+v", hosts)
	}

	code, out, _ = run(t, e, "host", "list", "--json", "--name", "anv")
	if code != 0 || !strings.Contains(out, `"anvil"`) || strings.Contains(out, "forge") {
		t.Fatalf("filtered: %s", out)
	}
}

func TestHostListWithoutRole(t *testing.T) {
	_, e := hubEnv(t, testenv.NobodyToken)
	code, _, errOut := run(t, e, "host", "list")
	if code != 1 || !strings.Contains(errOut, "no role in the Rookery project") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
}

func TestHostListLocal(t *testing.T) {
	te := testenv.New(t)
	dir, err := os.MkdirTemp("", "rk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "rookery.sock")
	o := te.ServeOptions()
	o.SocketPath = sock
	o.LocalUIDs = []uint32{uint32(os.Getuid())}
	if _, err := o.State.Hosts().Create(te.Ctx, rk.Host{Name: "forge", Type: rk.HostNest}); err != nil {
		t.Fatal(err)
	}
	te.Serve(o, true)
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "rookery"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Write(filepath.Join(dir, "rookery", "config.json"), config.Client{Socket: sock}, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, &Env{Version: "test"}, "host", "list", "--local", "--json")
	if code != 0 || !strings.Contains(out, `"forge"`) || !strings.Contains(out, `"manage"`) {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	// The global --local reaches the socket for a command without a flag
	// of its own.
	code, out, errOut = run(t, &Env{Version: "test"}, "--local", "profile", "show", "forge", "--json")
	if code != 0 || !strings.Contains(out, "{") {
		t.Fatalf("--local profile show: exit %d: %s %s", code, out, errOut)
	}
	// profile set, profile features and apply take --local of their own,
	// so the server's install and an admin on it need no signed-in CLI.
	code, out, errOut = run(t, &Env{Version: "test"}, "profile", "features", "--local", "--json")
	if code != 0 || !strings.Contains(out, "docker/engine") {
		t.Fatalf("profile features --local: exit %d: %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, &Env{Version: "test"}, "profile", "set", "forge", "--type", "nest", "--feature", "docker/engine", "--local", "--json")
	if code != 0 || !strings.Contains(out, "docker/engine") {
		t.Fatalf("profile set --local: exit %d: %s %s", code, out, errOut)
	}
	code, out, errOut = run(t, &Env{Version: "test"}, "apply", "forge", "--local", "--no-follow")
	if strings.Contains(errOut, "not defined") || strings.Contains(errOut, "hub lists no facet") {
		t.Fatalf("apply --local: exit %d: %s %s", code, out, errOut)
	}
}

func TestUsage(t *testing.T) {
	e := &Env{Version: "test"}
	if code, _, errOut := run(t, e, "host", "list", "--bogus"); code != 2 || !strings.Contains(errOut, "bogus") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "frobnicate"); code != 2 || !strings.Contains(errOut, "rookery help") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, a := range []string{"version", "--version"} {
		if code, out, _ := run(t, e, a); code != 0 || out != "rookery test\n" {
			t.Fatalf("%s: %d %q", a, code, out)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if code, _, errOut := run(t, e, "login", "--hub", "https://h:7443"); code != 2 || !strings.Contains(errOut, "--pin") {
		t.Fatalf("login without pin: %d %s", code, errOut)
	}
}

func TestWho(t *testing.T) {
	// header.{"preferred_username":"ada@example.com"}.signature
	tok := "e30.eyJwcmVmZXJyZWRfdXNlcm5hbWUiOiJhZGFAZXhhbXBsZS5jb20ifQ.c2ln"
	if got := who(tok); got != "ada@example.com" {
		t.Fatalf("who %q", got)
	}
	// {"sub":"0c9f2d"}: a subject alone names no one people know.
	if got := who("e30.eyJzdWIiOiIwYzlmMmQifQ.c2ln"); got != "" {
		t.Fatalf("subject only: %q", got)
	}
	if who("") != "" {
		t.Fatal("empty token")
	}
}

// An install again on the server starts from what the first one was
// given; a flag changes one answer, and a target is another machine,
// which has its own.
func TestInstallFlagsOverSaved(t *testing.T) {
	saved := &config.Install{Address: "192.0.2.10", Overlay: "10.42.0.0/16", AdminEmail: "ada@example.com", Domain: "example.net", HubPort: 7444,
		Nest: true, NestFeatures: []string{"incus/server", "docker/engine"}}
	e := &Env{Stderr: io.Discard}
	f, target, err := parseInstall(e, []string{"--yes"}, saved)
	if err != nil || target != "" || f.a.Domain != "example.net" || f.a.HubPort != 7444 || !f.a.Nest || len(f.a.NestFeatures) != 2 || !f.yes {
		t.Fatalf("saved answers: %+v %q %v", f, target, err)
	}
	f, _, err = parseInstall(e, []string{"--domain", "example.org", "--nest-feature", "docker/engine", "--nest=false"}, saved)
	if err != nil || f.a.Domain != "example.org" || f.a.Nest || f.a.HubPort != 7444 || !slices.Equal(f.a.NestFeatures, []string{"docker/engine"}) {
		t.Fatalf("flags over saved: %+v %v", f.a, err)
	}
	for _, args := range [][]string{{"root@192.0.2.20", "--yes"}, {"--yes", "root@192.0.2.20"}} {
		f, target, err = parseInstall(e, args, saved)
		if err != nil || target != "root@192.0.2.20" || f.a.Domain != "" || f.a.Nest || !f.yes {
			t.Fatalf("%v: %+v %q %v", args, f, target, err)
		}
	}
	if _, _, err = parseInstall(e, []string{"a", "b"}, saved); err == nil {
		t.Fatal("two targets")
	}
}

// server uninstall takes a server over SSH, and refuses what does not go with one.
func TestServerUninstallUsage(t *testing.T) {
	e := &Env{Version: "test"}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"server", "uninstall", "192.0.2.7", "--docker", "/srv/rookery"}, "does not take one over SSH"},
		{[]string{"server", "uninstall", "--ssh-key", "/home/ada/.ssh/id_test"}, "give it as [USER@]HOST"},
		{[]string{"server", "uninstall", "192.0.2.7", "192.0.2.8"}, "unexpected arguments"},
	} {
		if code, _, errOut := run(t, e, c.args...); code != 2 || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: code %d, %s", c.args, code, errOut)
		}
	}
}
