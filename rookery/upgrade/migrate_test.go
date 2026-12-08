package upgrade

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
)

// stackSystem is a machine with the identity stack's containers, which
// docker stops, starts and removes, and systemd, which restarts.
type stackSystem struct {
	mu      sync.Mutex
	cmds    []string
	running map[string]bool
	exists  map[string]bool
	volumes map[string]bool
	// failStop makes stopping that container fail.
	failStop string
}

func newStack() *stackSystem {
	s := &stackSystem{running: map[string]bool{}, exists: map[string]bool{}, volumes: map[string]bool{}}
	for _, n := range install.LegacyStackContainers {
		s.running[n], s.exists[n] = true, true
	}
	for _, v := range install.LegacyStackVolumes {
		s.volumes[v] = true
	}
	return s
}

func (s *stackSystem) Run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cmds = append(s.cmds, name+" "+strings.Join(args, " "))
	switch {
	case name == "systemctl" && args[0] == "is-active":
		return []byte("active\n"), nil
	case name == "docker" && args[0] == "ps":
		var out strings.Builder
		for _, n := range install.LegacyStackContainers {
			if s.exists[n] {
				state := "exited"
				if s.running[n] {
					state = "running"
				}
				out.WriteString(n + " " + state + "\n")
			}
		}
		out.WriteString("something-else running\n")
		return []byte(out.String()), nil
	case name == "docker" && args[0] == "stop":
		if args[1] == s.failStop {
			return nil, errors.New("cannot stop")
		}
		s.running[args[1]] = false
	case name == "docker" && args[0] == "start":
		s.running[args[1]] = true
	case name == "docker" && args[0] == "rm":
		delete(s.exists, args[2])
		delete(s.running, args[2])
	case name == "docker" && args[0] == "volume" && args[1] == "ls":
		var out strings.Builder
		for v := range s.volumes {
			out.WriteString(v + "\n")
		}
		out.WriteString("unrelated\n")
		return []byte(out.String()), nil
	case name == "docker" && args[0] == "volume" && args[1] == "rm":
		delete(s.volumes, args[2])
	}
	return nil, nil
}

func (s *stackSystem) docker(verb string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.cmds {
		if rest, ok := strings.CutPrefix(c, "docker "+verb+" "); ok {
			out = append(out, rest)
		}
	}
	return out
}

func (s *stackSystem) restarts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.cmds {
		if rest, ok := strings.CutPrefix(c, "systemctl restart "); ok {
			out = append(out, rest)
		}
	}
	return out
}

// legacyServer is the server.json of a server installed with the stack: it
// names Zitadel and keeps the answers of its install.
const legacyServer = `{"dataDir": "/d", "secretKeyFile": "/d/secrets/seal.key",
 "hub": {"listen": ["10.42.0.1:7443"], "bootstrap": {"principal": "node:bootstrap", "credentialFile": "/d/secrets/bootstrap"},
   "oidc": {"issuer": "https://id.mesh.internal", "clientId": "209", "audience": "208", "introspectionUrl": "https://id.mesh.internal/oauth/v2/introspect", "caFile": "/etc/rookery/ca.pem"}},
 "install": {"address": "192.0.2.10", "adminEmail": "ada@example.test", "private": true},
 "mesh": {"network": "10.42.0.0/16", "lighthouses": [], "hubPort": 7443},
 "zitadel": {"orgId": "org-1", "projectId": "project-1", "keyFile": "/d/secrets/zitadel-users-key.json"}}`

type move struct {
	t   *testing.T
	l   Layout
	sys *stackSystem
	// answers is what the issuer checks say; nil is a healthy one.
	answers func() error
}

func newMove(t *testing.T, server string) *move {
	t.Helper()
	root := t.TempDir()
	m := &move{t: t, sys: newStack(), l: Layout{Dir: filepath.Join(root, "upgrade"), ServerFile: filepath.Join(root, "server.json"), UnitDir: filepath.Join(root, "units")}}
	if err := os.WriteFile(m.l.ServerFile, []byte(server), 0o644); err != nil {
		t.Fatal(err)
	}
	return m
}

func (m *move) apply(action string) State {
	m.t.Helper()
	st, err := Apply(m.t.Context(), Options{Layout: m.l, System: m.sys, Version: "1.0.0", HealthTimeout: 20 * time.Millisecond, HealthEvery: time.Millisecond,
		Request: Request{ID: "m1", Action: action, Job: "j1"},
		Healthy: func(context.Context, string) error { return nil },
		Identity: Identity{Certify: func(*config.Server) error { return nil },
			IssuerAnswers: func(context.Context, *config.OIDC) error {
				if m.answers != nil {
					return m.answers()
				}
				return nil
			}}})
	if err != nil {
		m.t.Fatal(err)
	}
	return st
}

func (m *move) server() *config.Server {
	m.t.Helper()
	c, err := config.ReadServer(m.l.ServerFile)
	if err != nil {
		m.t.Fatal(err)
	}
	return c
}

func TestMoveToTheBuiltInIssuer(t *testing.T) {
	m := newMove(t, legacyServer)
	st := m.apply(ActionMigrateIdentity)
	if st.State != Done || st.Job != "j1" {
		t.Fatalf("the state: %+v", st)
	}
	c := m.server()
	if c.LegacyIdentity() || c.Zitadel != nil || c.Issuer == nil || c.Issuer.Admin == nil || c.Issuer.AdminLinkFile == "" {
		t.Fatalf("server.json after: legacy %v, issuer %+v", c.LegacyIdentity(), c.Issuer)
	}
	o := c.Hub.OIDC
	if o.Issuer != "https://id.mesh.internal" || o.ClientID != "rookery-client" || o.Audience != "rookery-client" || o.IntrospectionURL != "" || o.CAFile != "/etc/rookery/ca.pem" {
		t.Fatalf("hub.oidc after: %+v", o)
	}
	// This release runs no mesh: the sign-in keeps loopback, without the
	// mesh's address the proxy also had.
	if got := strings.Join(c.Issuer.Listen, " "); got != "127.0.0.1:443" {
		t.Fatalf("the sign-in listens on %s", got)
	}
	// The stack's people-facing end stops first; nothing is removed.
	if got := m.sys.docker("stop"); !slices.Equal(got, install.LegacyStackContainers) {
		t.Fatalf("stopped %v", got)
	}
	if rm := m.sys.docker("rm"); len(rm) != 0 {
		t.Fatalf("removed %v", rm)
	}
	if got := m.sys.restarts(); !slices.Equal(got, []string{install.HubUnit, install.ServeUnit}) {
		t.Fatalf("restarted %v", got)
	}
}

func TestMoveRollsBackWhenTheIssuerDoesNotAnswer(t *testing.T) {
	m := newMove(t, legacyServer)
	m.answers = func() error { return errors.New("connection refused") }
	st := m.apply(ActionMigrateIdentity)
	if st.State != RolledBack || !strings.Contains(st.Message, "connection refused") {
		t.Fatalf("the state: %+v", st)
	}
	if b, _ := os.ReadFile(m.l.ServerFile); string(b) != legacyServer {
		t.Fatalf("server.json is not as it was: %s", b)
	}
	if !m.server().LegacyIdentity() {
		t.Fatal("the stack's server.json lost its marker")
	}
	// Started again in the order of the stack, Postgres first.
	want := slices.Clone(install.LegacyStackContainers)
	slices.Reverse(want)
	if got := m.sys.docker("start"); !slices.Equal(got, want) {
		t.Fatalf("started %v, want %v", got, want)
	}
	if got := m.sys.restarts(); len(got) != 4 {
		t.Fatalf("restarted %v: once on the built-in issuer, once back", got)
	}
}

func TestMoveStopsWithTheStackRunningWhenACommandFails(t *testing.T) {
	m := newMove(t, legacyServer)
	m.sys.failStop = "rookery-zitadel"
	st := m.apply(ActionMigrateIdentity)
	if st.State != Failed || !strings.Contains(st.Message, "rookery-zitadel") {
		t.Fatalf("the state: %+v", st)
	}
	if b, _ := os.ReadFile(m.l.ServerFile); string(b) != legacyServer {
		t.Fatal("server.json changed")
	}
	if got := m.sys.docker("start"); !slices.Equal(got, []string{"rookery-login", "rookery-proxy"}) {
		t.Fatalf("started %v: the stack runs again", got)
	}
	if r := m.sys.restarts(); len(r) != 0 {
		t.Fatalf("restarted %v", r)
	}
}

func TestMoveChangesNothingWithoutAStackOrWithoutAnswers(t *testing.T) {
	for name, server := range map[string]string{
		"no stack": strings.Replace(legacyServer, `"zitadel":`, `"x":`, 1),
		"no install answers": strings.Replace(legacyServer,
			`"install": {"address": "192.0.2.10", "adminEmail": "ada@example.test", "private": true},
 "mesh": {"network": "10.42.0.0/16", "lighthouses": [], "hubPort": 7443},`, "", 1),
	} {
		m := newMove(t, server)
		st := m.apply(ActionMigrateIdentity)
		if st.State != Failed || !strings.Contains(st.Message, "nothing was changed") {
			t.Errorf("%s: %+v", name, st)
		}
		if b, _ := os.ReadFile(m.l.ServerFile); string(b) != server {
			t.Errorf("%s: server.json changed", name)
		}
		if len(m.sys.docker("stop")) != 0 || len(m.sys.restarts()) != 0 {
			t.Errorf("%s: it stopped or restarted something", name)
		}
	}
}

// A server that runs as a Docker Compose project is not moved: the unit
// changes nothing, whichever action asks.
func TestMoveRefusesADockerProject(t *testing.T) {
	server := strings.Replace(legacyServer, `"private": true`, `"private": true, "docker": true`, 1)
	for _, action := range []string{ActionMigrateIdentity, ActionRemoveIdentityStack} {
		m := newMove(t, server)
		st := m.apply(action)
		if st.State != Failed || !strings.Contains(st.Message, "Docker Compose project") {
			t.Errorf("%s: %+v", action, st)
		}
		if b, _ := os.ReadFile(m.l.ServerFile); string(b) != server {
			t.Errorf("%s: server.json changed", action)
		}
		if len(m.sys.docker("stop")) != 0 || len(m.sys.docker("rm")) != 0 || len(m.sys.restarts()) != 0 {
			t.Errorf("%s: it stopped, removed or restarted something", action)
		}
	}
}

func TestRemoveTheStoppedStack(t *testing.T) {
	m := newMove(t, legacyServer)
	// While the stack serves the server, it is not removed.
	if st := m.apply(ActionRemoveIdentityStack); st.State != Failed || len(m.sys.docker("rm")) != 0 {
		t.Fatalf("removing the stack that serves: %+v", st)
	}
	if st := m.apply(ActionMigrateIdentity); st.State != Done {
		t.Fatalf("the move: %+v", st)
	}
	st := m.apply(ActionRemoveIdentityStack)
	if st.State != Done {
		t.Fatalf("the removal: %+v", st)
	}
	if len(m.sys.exists) != 0 || len(m.sys.volumes) != 0 {
		t.Fatalf("left: containers %v, volumes %v", m.sys.exists, m.sys.volumes)
	}
	// Only the stack's volumes: the listing held an unrelated one too.
	if got := m.sys.docker("volume rm"); len(got) != 2 {
		t.Fatalf("removed volumes %v", got)
	}
	if st := m.apply(ActionRemoveIdentityStack); st.State != Done || !strings.Contains(st.Message, "no identity stack") {
		t.Fatalf("removing again: %+v", st)
	}
}

// The unit takes the requests that move the server off the stack and that
// remove it, and refuses an action it does not know.
func TestTheUnitTakesTheMigrationRequests(t *testing.T) {
	w := newWorld(t)
	if err := os.MkdirAll(w.l.RequestDir, 0o750); err != nil {
		t.Fatal(err)
	}
	c := Channel{L: w.l}
	for _, action := range []string{ActionMigrateIdentity, ActionRemoveIdentityStack} {
		if err := c.Ask(Request{ID: "r1", Action: action, Job: "j", By: "user:ada"}); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		r, err := readRequest(w.l)
		if err != nil || r.Action != action || r.By != "user:ada" {
			t.Fatalf("%s: %+v %v", action, r, err)
		}
	}
	if err := os.WriteFile(w.l.RequestFile(), []byte(`{"id":"x","action":"format-disk"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := readRequest(w.l); err == nil {
		t.Fatal("an action that is not known was taken")
	}
}
