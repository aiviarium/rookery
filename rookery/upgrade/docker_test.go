package upgrade

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/install"
)

type fakeDocker struct{ calls [][]string }

func (f *fakeDocker) Run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	return nil, nil
}

func (f *fakeDocker) last() []string {
	if len(f.calls) == 0 {
		return nil
	}
	return f.calls[len(f.calls)-1]
}

func projectFile(t *testing.T) (dir, project string) {
	t.Helper()
	dir = t.TempDir()
	project = filepath.Join(dir, "compose.yaml")
	text := "services:\n  serve:\n    image: " + install.DockerImageRepo + ":0.9.0\n  host:\n    image: " + install.DockerMachineImageRepo + ":0.9.0\n"
	if err := os.WriteFile(project, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, project
}

func TestDockerUpgraderUpgrades(t *testing.T) {
	dir, project := projectFile(t)
	sys := &fakeDocker{}
	u := &DockerUpgrader{Project: project, Layout: Layout{Dir: filepath.Join(dir, "upgrade")}, System: sys,
		Healthy: func(context.Context, string) error { return nil }, HealthTimeout: time.Second, HealthEvery: time.Millisecond, Out: io.Discard}
	st, err := u.Handle(context.Background(), Request{ID: "abc", Version: "0.9.1"})
	if err != nil {
		t.Fatal(err)
	}
	if st.State != Done || st.From != "0.9.0" || st.To != "0.9.1" {
		t.Fatalf("state = %+v", st)
	}
	got, _ := os.ReadFile(project)
	if !strings.Contains(string(got), install.DockerImageRepo+":0.9.1") {
		t.Fatalf("the project was not rewritten:\n%s", got)
	}
	if strings.Contains(string(got), install.DockerMachineImageRepo+":0.9.1") {
		t.Fatalf("the machine image was rewritten too:\n%s", got)
	}
	if last := sys.last(); !hasArg(last, "upgrader") {
		t.Fatalf("the upgrader was not recreated last: %v", sys.calls)
	}
	b, err := os.ReadFile(u.Layout.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"state": "done"`) {
		t.Fatalf("the outcome file is %s", b)
	}
}

// A request to move the identity stack is no upgrade: a project does not
// move it, and nothing is pulled or recreated.
func TestDockerUpgraderRefusesTheIdentityMove(t *testing.T) {
	dir, project := projectFile(t)
	before, _ := os.ReadFile(project)
	sys := &fakeDocker{}
	u := &DockerUpgrader{Project: project, Layout: Layout{Dir: filepath.Join(dir, "upgrade")}, System: sys, Out: io.Discard}
	for _, action := range []string{ActionMigrateIdentity, ActionRemoveIdentityStack} {
		st, err := u.Handle(context.Background(), Request{ID: "abc", Action: action})
		if err != nil || st.State != Failed || !strings.Contains(st.Message, "nothing was changed") {
			t.Fatalf("%s: %+v, %v", action, st, err)
		}
	}
	if after, _ := os.ReadFile(project); string(after) != string(before) || len(sys.calls) != 0 {
		t.Fatalf("something changed: %v", sys.calls)
	}
}

func TestDockerUpgraderRollsBack(t *testing.T) {
	dir, project := projectFile(t)
	before, _ := os.ReadFile(project)
	sys := &fakeDocker{}
	u := &DockerUpgrader{Project: project, Layout: Layout{Dir: filepath.Join(dir, "upgrade")}, System: sys,
		Healthy: func(context.Context, string) error { return errors.New("not linked") }, HealthTimeout: 5 * time.Millisecond, HealthEvery: time.Millisecond, Out: io.Discard}
	st, err := u.Handle(context.Background(), Request{ID: "def", Version: "0.9.1"})
	if err != nil {
		t.Fatal(err)
	}
	if st.State != RolledBack {
		t.Fatalf("state = %+v, want rolledBack", st)
	}
	got, _ := os.ReadFile(project)
	if string(got) != string(before) {
		t.Fatalf("the project was not put back:\n%s", got)
	}
	b, err := os.ReadFile(u.Layout.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"state": "rolledBack"`) {
		t.Fatalf("the outcome file is %s", b)
	}
	ups := 0
	for _, c := range sys.calls {
		if hasArg(c, "up") {
			ups++
		}
	}
	if ups != 2 {
		t.Fatalf("want an up and a rollback up, calls: %v", sys.calls)
	}
}

func TestRewriteRookeryImage(t *testing.T) {
	in := "a: " + install.DockerImageRepo + ":0.9.0\nb: " + install.DockerMachineImageRepo + ":0.9.0\n"
	out := RewriteRookeryImage(in, "1.0.0")
	if !strings.Contains(out, install.DockerImageRepo+":1.0.0") || !strings.Contains(out, install.DockerMachineImageRepo+":0.9.0") {
		t.Fatalf("rewrote to:\n%s", out)
	}
	if got := RookeryImageTag(out); got != "1.0.0" {
		t.Fatalf("RookeryImageTag = %q", got)
	}
}

func hasArg(got []string, want string) bool {
	for _, g := range got {
		if g == want {
			return true
		}
	}
	return false
}

// The services that share the mesh's network namespace come up together,
// because hub and serve depend on the mesh container that the upgrade
// replaces.
func TestDockerUpgraderRecreatesTheMeshNamespace(t *testing.T) {
	_, project := projectFile(t)
	sys := &fakeDocker{}
	u := &DockerUpgrader{Project: project, System: sys, Healthy: func(context.Context, string) error { return nil },
		HealthTimeout: time.Second, HealthEvery: time.Millisecond, Out: io.Discard}
	if _, err := u.Handle(context.Background(), Request{ID: "abc", Version: "0.9.1"}); err != nil {
		t.Fatal(err)
	}
	if got := upped(t, sys); got != "mesh hub serve" {
		t.Fatalf("the services are %q: %v", got, sys.calls)
	}
}

// A project of an earlier release has a proxy in the mesh's namespace
// too, which comes up with it.
func TestDockerUpgraderKeepsAnEarlierReleasesProxyWithTheMesh(t *testing.T) {
	_, project := projectFile(t)
	old, _ := os.ReadFile(project)
	if err := os.WriteFile(project, append(old, []byte("  caddy:\n    image: example.test/proxy:1\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	sys := &fakeDocker{}
	u := &DockerUpgrader{Project: project, System: sys, Healthy: func(context.Context, string) error { return nil },
		HealthTimeout: time.Second, HealthEvery: time.Millisecond, Out: io.Discard}
	if _, err := u.Handle(context.Background(), Request{ID: "abc", Version: "0.9.1"}); err != nil {
		t.Fatal(err)
	}
	if got := upped(t, sys); got != "mesh caddy hub serve" {
		t.Fatalf("the services are %q: %v", got, sys.calls)
	}
}

// upped is the services of the one `up -d` that is not the upgrader's.
func upped(t *testing.T, sys *fakeDocker) string {
	t.Helper()
	for _, c := range sys.calls {
		if hasArg(c, "up") && hasArg(c, "-d") && !hasArg(c, "upgrader") {
			i := slices.Index(c, "-d")
			return strings.Join(c[i+1:], " ")
		}
	}
	t.Fatalf("no up of the services: %v", sys.calls)
	return ""
}
