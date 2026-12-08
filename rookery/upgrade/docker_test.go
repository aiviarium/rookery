package upgrade

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

// dockerSystem records docker commands and answers them.
type dockerSystem struct {
	mu    sync.Mutex
	calls []string
	// unhealthy makes the server's status say it is not linked.
	unhealthy bool
}

func (d *dockerSystem) Run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	d.calls = append(d.calls, line)
	if strings.Contains(line, "server status --json") {
		if d.unhealthy {
			return nil, errors.New("no such service")
		}
		return []byte(`{"serve":{"linked":true,"version":"0.10.0"}}`), nil
	}
	return nil, nil
}

func (d *dockerSystem) commands() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.calls, "\n")
}

const earlierProject = `name: rookery
services:
  edge:
    image: ghcr.io/aiviarium/rookery:0.10.0
    command: ["ip addr replace 192.0.2.2/32 dev lo && exec sleep infinity"]
    ports:
      - "127.0.0.1:443:443/tcp"
      - "127.0.0.1:7443:7444/tcp"
    networks:
      default:
        aliases:
          - hub
          - "hub.example.com"
          - "id.example.com"
  hub:
    image: ghcr.io/aiviarium/rookery:0.10.0
  serve:
    image: ghcr.io/aiviarium/rookery:0.10.0
  upgrader:
    image: ghcr.io/aiviarium/rookery:0.10.0
volumes:
  state:
  etc:
`

// The upgrader an earlier release recreated on this image turns its
// project into the one service, in a helper container outside the project
// with the project's folder and state volume
// (rookery.setup.docker.docker_from_services).
func TestMigratorStart(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(project, []byte(earlierProject), 0o600); err != nil {
		t.Fatal(err)
	}
	sys := &dockerSystem{}
	m := &Migrator{Project: project, Name: "rk", Dir: filepath.Join(dir, "upgrade"), System: sys}
	started, err := m.Start(context.Background(), "ghcr.io/aiviarium/rookery:0.10.0", "/home/someone/.rookery/docker")
	if err != nil || !started {
		t.Fatalf("Start: %v %v", started, err)
	}
	if install.LegacyDockerProject(project) || read(t, project+".services") != earlierProject {
		t.Fatalf("the project is\n%s", read(t, project))
	}
	got := sys.commands()
	for _, want := range []string{"docker run -d --rm --name rk-migrate", "-v /home/someone/.rookery/docker:/project", "-v rk_state:/var/lib/rookery",
		"-e COMPOSE_PROJECT_NAME=rk", "ghcr.io/aiviarium/rookery:0.10.0 server upgrader --project /project --finish"} {
		if !strings.Contains(got, want) {
			t.Errorf("the helper's command lacks %q:\n%s", want, got)
		}
	}
	// A project with one service is left alone.
	if started, err := m.Start(context.Background(), "x", "/y"); started || err != nil {
		t.Errorf("a second Start: %v %v", started, err)
	}
}

// Finish brings the one service up and removes the earlier ones; when the
// server doesn't come up, the earlier project runs again and the upgrader
// doesn't try again on that image.
func TestMigratorFinish(t *testing.T) {
	for _, healthy := range []bool{true, false} {
		dir := t.TempDir()
		project := filepath.Join(dir, "compose.yaml")
		if err := os.WriteFile(project, []byte(earlierProject), 0o600); err != nil {
			t.Fatal(err)
		}
		sys := &dockerSystem{unhealthy: !healthy}
		m := &Migrator{Project: project, Dir: filepath.Join(dir, "upgrade"), System: sys, HealthTimeout: 50 * time.Millisecond, HealthEvery: time.Millisecond}
		if started, err := m.Start(context.Background(), "img", "/p"); !started || err != nil {
			t.Fatalf("Start: %v %v", started, err)
		}
		err := m.Finish(context.Background())
		if healthy {
			if err != nil || install.LegacyDockerProject(project) {
				t.Fatalf("Finish: %v", err)
			}
			if _, err := os.Stat(project + ".services"); err == nil {
				t.Error("the earlier project is left behind")
			}
			if !strings.Contains(sys.commands(), "docker compose -f "+project+" up -d --remove-orphans") {
				t.Errorf("the calls:\n%s", sys.commands())
			}
			continue
		}
		if err == nil || read(t, project) != earlierProject {
			t.Fatalf("Finish of an unhealthy server: %v\n%s", err, read(t, project))
		}
		if strings.Count(sys.commands(), "up -d --remove-orphans") != 2 {
			t.Errorf("the earlier services were not brought back:\n%s", sys.commands())
		}
		if started, _ := m.Start(context.Background(), "img", "/p"); started {
			t.Error("the upgrader tried again on the image that failed")
		}
		if !strings.Contains(read(t, filepath.Join(dir, "upgrade", MigrationLog)), "putting the earlier project back") {
			t.Error("the log doesn't say what happened")
		}
	}
}
