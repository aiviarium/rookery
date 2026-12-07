package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
)

// fakeSystem records the commands a helper runs, with their standard
// input and output.
type fakeSystem struct {
	calls  [][]string
	stdins []string
	out    func(name string, args []string) []byte
	fail   func(name string, args []string) error
}

func (f *fakeSystem) Run(_ context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	in := ""
	if stdin != nil {
		b, _ := io.ReadAll(stdin)
		in = string(b)
	}
	f.stdins = append(f.stdins, in)
	if f.fail != nil {
		if err := f.fail(name, args); err != nil {
			return nil, err
		}
	}
	if f.out != nil {
		return f.out(name, args), nil
	}
	return nil, nil
}

func composeFor(t *testing.T, local bool) (string, DockerCompose) {
	t.Helper()
	c := DockerCompose{Tag: "0.9.0", HubName: "hub.example.com", IdentityName: "id.example.com",
		Address: "192.0.2.2/32", Ports: dockerPorts("127.0.0.1", 7443), LocalHost: local}
	out, err := Compose(c)
	if err != nil {
		t.Fatal(err)
	}
	return out, c
}

type composeDoc struct {
	Name     string                    `yaml:"name"`
	Services map[string]composeService `yaml:"services"`
	Volumes  map[string]any            `yaml:"volumes"`
	Secrets  map[string]any            `yaml:"secrets"`
}

type composeService struct {
	Image       string                `yaml:"image"`
	User        string                `yaml:"user"`
	Entrypoint  []string              `yaml:"entrypoint"`
	Command     []string              `yaml:"command"`
	NetworkMode string                `yaml:"network_mode"`
	Ports       []string              `yaml:"ports"`
	Volumes     []string              `yaml:"volumes"`
	Profiles    []string              `yaml:"profiles"`
	Privileged  bool                  `yaml:"privileged"`
	Cgroup      string                `yaml:"cgroup"`
	Hostname    string                `yaml:"hostname"`
	StopSignal  string                `yaml:"stop_signal"`
	Tmpfs       []string              `yaml:"tmpfs"`
	Networks    map[string]composeNet `yaml:"networks"`
}

type composeNet struct {
	Aliases []string `yaml:"aliases"`
}

func parseCompose(t *testing.T, text string) composeDoc {
	t.Helper()
	var d composeDoc
	if err := yaml.Unmarshal([]byte(text), &d); err != nil {
		t.Fatalf("%v:\n%s", err, text)
	}
	return d
}

func TestComposeServices(t *testing.T) {
	text, _ := composeFor(t, false)
	d := parseCompose(t, text)
	for _, name := range []string{"hub", "serve"} {
		if got := d.Services[name].NetworkMode; got != "service:mesh" {
			t.Errorf("%s's network mode is %q, not the mesh's", name, got)
		}
	}
	hub := d.Services["hub"]
	if strings.Join(hub.Entrypoint, " ") != "/bin/sh -c" {
		t.Errorf("hub's entrypoint is %v", hub.Entrypoint)
	}
	if cmd := strings.Join(hub.Command, " "); !strings.Contains(cmd, config.SparrowConfigFile) || !strings.Contains(cmd, config.AddrsFile) {
		t.Errorf("hub's command is %q", cmd)
	}
	mesh := d.Services["mesh"]
	want := filepath.Join(config.MeshDir, nebcfg.FileName)
	if cmd := strings.Join(mesh.Command, " "); !strings.Contains(cmd, want) {
		t.Errorf("mesh's command is %q, want %s", cmd, want)
	}
	if cmd := strings.Join(mesh.Command, " "); !strings.Contains(cmd, "ip addr replace 192.0.2.2/32 dev lo") {
		t.Errorf("mesh's command lacks the server's address: %q", cmd)
	}
	// The sign-in is rookery serve's: no identity container is in the project.
	for _, gone := range []string{"postgres", "zitadel", "login", "caddy"} {
		if _, ok := d.Services[gone]; ok {
			t.Errorf("the project has the service %s, which rookery serve replaced", gone)
		}
	}
	if p := d.Services["setup"].Profiles; len(p) != 1 || p[0] != "setup" {
		t.Errorf("setup's profiles are %v", p)
	}
	if len(d.Secrets) != 0 {
		t.Errorf("the project has top-level secrets: %v", d.Secrets)
	}
	if strings.Count(text, "- ./") != 1 || !strings.Contains(text, "- ./:/project") {
		t.Errorf("the project has a relative source besides the upgrader's:\n%s", text)
	}
	if _, ok := d.Services["host"]; ok {
		t.Errorf("the project has a host without --local-host:\n%s", text)
	}
	for _, port := range []string{"0.0.0.0:4242:4242/udp", "127.0.0.1:443:443/tcp", "127.0.0.1:7443:7444/tcp", "127.0.0.1:7443:7444/udp"} {
		if !containsString(d.Services["mesh"].Ports, port) {
			t.Errorf("mesh lacks the port %q: %v", port, d.Services["mesh"].Ports)
		}
	}
}

func TestComposeIPv6Ports(t *testing.T) {
	text, _ := Compose(DockerCompose{Tag: "0.9.0", HubName: "hub.example.com", IdentityName: "id.example.com",
		Address: "2001:db8::1/128", Ports: dockerPorts("::1", 7443)})
	d := parseCompose(t, text)
	for _, port := range []string{"[::1]:443:443/tcp", "[::1]:7443:7444/tcp", "[::1]:7443:7444/udp"} {
		if !containsString(d.Services["mesh"].Ports, port) {
			t.Errorf("mesh lacks the bracketed port %q: %v", port, d.Services["mesh"].Ports)
		}
	}
}

func TestComposeLocalHost(t *testing.T) {
	text, _ := composeFor(t, true)
	d := parseCompose(t, text)
	h, ok := d.Services["host"]
	if !ok {
		t.Fatalf("the project has no host:\n%s", text)
	}
	if !h.Privileged || h.Cgroup != "private" || h.Hostname != "local" || h.StopSignal != "SIGRTMIN+3" {
		t.Errorf("host is %+v", h)
	}
	if len(h.Command) != 0 {
		t.Errorf("host has a command: %v", h.Command)
	}
	if !containsString(h.Tmpfs, "/run") || !containsString(h.Tmpfs, "/run/lock") {
		t.Errorf("host's tmpfs is %v", h.Tmpfs)
	}
	if h.Image != DockerMachineImageRepo+":0.9.0" {
		t.Errorf("host's image is %q", h.Image)
	}
	// Its Docker engine keeps its state in volumes, so overlay storage
	// works inside it and its machines outlive the container: the
	// containerd snapshotter builds images under /var/lib/containerd.
	for _, v := range []string{"host-docker:/var/lib/docker", "host-containerd:/var/lib/containerd"} {
		if !containsString(h.Volumes, v) {
			t.Errorf("host's volumes are %v, without %s", h.Volumes, v)
		}
	}
	for _, v := range []string{"host-docker", "host-containerd"} {
		if _, ok := d.Volumes[v]; !ok {
			t.Errorf("the project declares no volume %s: %v", v, d.Volumes)
		}
	}
}

func TestDockerSetupArgs(t *testing.T) {
	a := Answers{Address: "192.0.2.5", AdminEmail: "ada@example.test", EdgeAddress: "127.0.0.1", HubPort: 7443,
		Overlay: DefaultOverlay, Domain: "localhost", HubName: "hub.localhost", IdentityName: "id.localhost", NoInvite: true}
	got := strings.Join(dockerSetupArgs(a), " ")
	for _, want := range []string{"--address 192.0.2.5", "--admin-email ada@example.test", "--edge-address 127.0.0.1",
		"--domain localhost", "--hub-name hub.localhost", "--identity-name id.localhost", "--hub-port 7443", "--overlay 10.42.0.0/16", "--no-invite"} {
		if !strings.Contains(got, want) {
			t.Errorf("the args lack %q: %s", want, got)
		}
	}
}

func installAnswers() Answers {
	return Answers{HubName: "hub.example.test", AdminEmail: "ada@example.test", EdgeAddress: "127.0.0.1"}
}

func TestInstallDockerCommandOrder(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, dockerCompose)
	for _, name := range []string{"ca.pem", "admin-password"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	invite := `{"invite":{"token":"one-time-token"}}`
	sys := localHostSystem(invite, `{"type":"nest","features":[{"feature":"docker/engine"}]}`)
	var out strings.Builder
	err := InstallDocker(context.Background(), DockerOptions{Dir: dir, LocalHost: true, Answers: installAnswers(),
		Version: "v0.9.0", System: sys, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	for _, c := range sys.calls {
		calls = append(calls, strings.Join(c, " "))
	}
	prefix := "docker compose -f " + project
	index := func(want string) int {
		for i, c := range calls {
			if strings.Contains(c, want) {
				return i
			}
		}
		t.Fatalf("no call with %q: %v", want, calls)
		return -1
	}
	exact := func(want string) int {
		for i, c := range calls {
			if c == want {
				return i
			}
		}
		t.Fatalf("no call %q: %v", want, calls)
		return -1
	}
	stages := []struct {
		what  string
		exact bool
	}{
		{"run --rm setup server install --inside-docker --docker-stage files", false},
		{"run --rm setup server install --inside-docker --docker-stage config", false},
		{prefix + " up -d", true},
		{"cp serve:" + config.CAFile + " " + filepath.Join(dir, "ca.pem"), false},
		{"exec -T serve rookery server install --inside-docker --docker-stage finish", false},
		{"exec -T host test -f " + hostd.IdentityFile, false},
		{"exec -T host systemctl is-system-running", false},
		{"exec -T serve cat " + BinaryPath, false},
		{"exec -T host /usr/local/bin/rookery host join -", false},
		{"exec -T serve rookery host list --local --json --name local", false},
		{"exec -T serve rookery profile show local --local --json", false},
		{"exec -T serve rookery apply local --local", false},
	}
	last := -1
	for _, s := range stages {
		i := index(s.what)
		if s.exact {
			i = exact(s.what)
		}
		if i < last {
			t.Errorf("%q is out of order: %v", s.what, calls)
		}
		last = i
	}
	if index("docker image inspect "+DockerImageRepo+":0.9.0") > index("--docker-stage files") {
		t.Errorf("an image was pulled after the setup began: %v", calls)
	}
	for _, image := range []string{DockerMachineImageRepo + ":0.9.0"} {
		index("docker pull " + image)
	}
	for _, c := range calls {
		for _, gone := range []string{"postgres", "zitadel", "caddy", "login "} {
			if strings.Contains(c, "docker pull") && strings.Contains(c, gone) {
				t.Errorf("an identity image was pulled: %q", c)
			}
		}
	}
	// The invite's token is on standard input only.
	join := index("host join -")
	if strings.Contains(strings.Join(sys.calls[join], " "), "one-time-token") {
		t.Errorf("the invite is on a command line: %v", sys.calls[join])
	}
	if got := sys.stdins[join]; got != "one-time-token\n" {
		t.Errorf("the join's stdin is %q", got)
	}
	// The local host is invited as a nest with the Docker engine, and its
	// profile, which the invite set, is not set again.
	if i := index("host invite local"); !strings.HasSuffix(calls[i], "--type nest --feature docker/engine") {
		t.Errorf("the local host's invite: %s", calls[i])
	}
	for _, c := range calls {
		if strings.Contains(c, "profile set") {
			t.Errorf("the profile the invite set was set again: %s", c)
		}
	}
	if !strings.Contains(out.String(), "a local nest, applied") {
		t.Errorf("the summary:\n%s", out.String())
	}
}

// localHostSystem answers a Docker install with a local host whose
// profile is profile.
func localHostSystem(invite, profile string) *fakeSystem {
	return &fakeSystem{fail: func(name string, args []string) error {
		if name == "docker" && containsAll(args, "image", "inspect") {
			return errors.New("missing")
		}
		if name == "docker" && containsAll(args, "test", "-f") {
			return errors.New("not joined yet")
		}
		return nil
	}, out: func(name string, args []string) []byte {
		switch {
		case name != "docker":
		case containsAll(args, "host", "invite"):
			return []byte(invite)
		case containsAll(args, "systemctl", "is-system-running"):
			return []byte("running\n")
		case containsAll(args, "host", "list"):
			return []byte(`[{"name":"local","state":"online","type":"nest","profileRevision":1}]`)
		case containsAll(args, "profile", "show"):
			return []byte(profile)
		}
		return nil
	}}
}

// TestInstallDockerMakesABareLocalHostANest: a local host an earlier
// install joined as a bare managed host becomes a nest with the Docker
// engine and is applied; one whose profile someone changed is left alone.
func TestInstallDockerMakesABareLocalHostANest(t *testing.T) {
	for _, c := range []struct {
		profile    string
		set, apply bool
	}{
		{`{"type":"managed","features":[]}`, true, true},
		{`{"type":"workstation","features":[{"feature":"workstation/desktop"}]}`, false, false},
	} {
		dir := t.TempDir()
		for _, name := range []string{"ca.pem", "admin-password"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		sys := localHostSystem(`{"invite":{"token":"one-time-token"}}`, c.profile)
		var out strings.Builder
		if err := InstallDocker(context.Background(), DockerOptions{Dir: dir, LocalHost: true, Answers: installAnswers(),
			Version: "v0.9.0", System: sys, Out: &out}); err != nil {
			t.Fatal(err)
		}
		set, apply := false, false
		for _, call := range sys.calls {
			line := strings.Join(call, " ")
			if strings.Contains(line, "rookery profile set local --type nest --local --feature docker/engine") {
				set = true
			}
			if strings.Contains(line, "rookery apply local --local") {
				apply = true
			}
		}
		if set != c.set || apply != c.apply {
			t.Errorf("a local host whose profile is %s: set %v, applied %v\n%s", c.profile, set, apply, out.String())
		}
	}
}

func TestInstallDockerStopsWhenAnImageCannotBePulled(t *testing.T) {
	dir := t.TempDir()
	msg := "pull access denied for ghcr.io/aiviarium/rookery, repository does not exist or may require 'docker login'"
	sys := &fakeSystem{fail: func(name string, args []string) error {
		if name == "docker" {
			switch {
			case containsAll(args, "image", "inspect"):
				return errors.New("missing")
			case containsAll(args, "pull"):
				return errors.New(msg)
			}
		}
		return nil
	}}
	err := InstallDocker(context.Background(), DockerOptions{Dir: dir, Answers: installAnswers(),
		Version: "v0.9.0", System: sys})
	if err == nil {
		t.Fatal("an image that cannot be pulled did not stop the install")
	}
	for _, want := range []string{"can't pull " + DockerImageRepo + ":0.9.0: " + msg, "The image may be private or the tag may not exist."} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error lacks %q:\n%v", want, err)
		}
	}
	for _, c := range sys.calls {
		if containsAll(c, "up") || containsAll(c, "run") {
			t.Errorf("the install started something: %v", c)
		}
	}
}

func stageNames(t *testing.T, stage string) []string {
	t.Helper()
	a := installAnswers()
	a.Mesh = true // a Compose project keeps its mesh (Defaults)
	i := &Installer{o: Options{InsideDocker: true, DockerStage: stage}, a: a}
	return stepNames(i)
}

func TestDockerStageSteps(t *testing.T) {
	for _, tc := range []struct {
		stage string
		want  []string
	}{
		{DockerStageFiles, []string{"directories", "mesh files", "secrets", "certificates"}},
		{DockerStageConfig, []string{"server config"}},
		{DockerStageFinish, []string{"hub and serve", "first administrator", "invite"}},
	} {
		got := stageNames(t, tc.stage)
		if strings.Join(got, " ") != strings.Join(tc.want, " ") {
			t.Errorf("stage %s is %v, want %v", tc.stage, got, tc.want)
		}
	}
}

func TestHostStepsDropDockerOnly(t *testing.T) {
	got := stepNames(&Installer{a: Answers{Address: "10.0.0.5", AdminEmail: "ada@example.com", Single: true, Private: true}})
	for _, skip := range []string{"mesh files"} {
		for _, n := range got {
			if n == skip {
				t.Errorf("the host install keeps the Docker-only step %q: %v", skip, got)
			}
		}
	}
}

func TestDockerPreflightSkipsTheHost(t *testing.T) {
	i := &Installer{o: Options{InsideDocker: true}, a: installAnswers()}
	for _, p := range i.Preflight(context.Background()) {
		for _, host := range []string{"Ubuntu", "systemd", "not an address", "/dev/net/tun", "docker and no apt-get"} {
			if strings.Contains(p.What, host) {
				t.Errorf("the Docker preflight reports the host problem %q", p.What)
			}
		}
	}
}

func TestDockerPortProblems(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	probs := dockerPortProblems("127.0.0.1", port)
	if len(probs) == 0 {
		t.Fatal("a held port is not a problem")
	}
	found := false
	for _, p := range probs {
		if strings.Contains(p.What, strconv.Itoa(port)) {
			found = true
			if !strings.Contains(p.Fix, "--edge-address") {
				t.Errorf("the port's fix is %q", p.Fix)
			}
		}
	}
	if !found {
		t.Fatalf("the problems do not name the port %d: %v", port, probs)
	}
}

func TestComposeSystem(t *testing.T) {
	sys := &fakeSystem{out: func(name string, args []string) []byte {
		if containsAll(args, "ps", "-q") {
			return []byte("abc123\n")
		}
		return nil
	}}
	c := ComposeSystem{Project: "/p/compose.yaml", Inner: sys}
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"stop", HubUnit}, []string{"docker", "compose", "-f", "/p/compose.yaml", "stop", "hub"}},
		{[]string{"start", ServeUnit}, []string{"docker", "compose", "-f", "/p/compose.yaml", "up", "-d", "serve"}},
		{[]string{"restart", MeshUnit}, []string{"docker", "compose", "-f", "/p/compose.yaml", "restart", "mesh"}},
		{[]string{"is-active", ServeUnit}, []string{"docker", "compose", "-f", "/p/compose.yaml", "ps", "-q", "--status", "running", "serve"}},
	} {
		out, err := c.Run(context.Background(), nil, "systemctl", tc.args...)
		if err != nil {
			t.Fatal(err)
		}
		got := sys.calls[len(sys.calls)-1]
		if strings.Join(got, " ") != strings.Join(tc.want, " ") {
			t.Errorf("%v ran %v, want %v", tc.args, got, tc.want)
		}
		if tc.args[0] == "is-active" && strings.TrimSpace(string(out)) != "active" {
			t.Errorf("is-active answered %q", out)
		}
	}
	empty := &fakeSystem{}
	if _, err := (ComposeSystem{Project: "/p/compose.yaml", Inner: empty}).Run(context.Background(), nil, "systemctl", "is-active", ServeUnit); err == nil {
		t.Error("is-active of a stopped service did not fail")
	}
	if _, err := c.Run(context.Background(), nil, "systemctl", "daemon-reload"); err != nil {
		t.Error(err)
	}
	if got := strings.Join(sys.calls[len(sys.calls)-1], " "); got != "systemctl daemon-reload" {
		t.Errorf("another command ran %q instead of passing through", got)
	}
}

func composeProject(t *testing.T, withHost bool) (string, string) {
	t.Helper()
	dir := t.TempDir()
	text, _ := composeFor(t, withHost)
	path := filepath.Join(dir, dockerCompose)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func dockerStatusSystem(entries string, inner string, innerErr error) *fakeSystem {
	return &fakeSystem{
		out: func(name string, args []string) []byte {
			if name == "docker" && containsAll(args, "ps", "-a") {
				return []byte(entries)
			}
			if name == "docker" && containsAll(args, "exec", "serve", "rookery", "server", "status") {
				return []byte(inner)
			}
			return nil
		},
		fail: func(name string, args []string) error {
			if innerErr != nil && containsAll(args, "status", "--json") {
				return innerErr
			}
			return nil
		},
	}
}

func TestDockerStatusNDJSON(t *testing.T) {
	dir, project := composeProject(t, true)
	entries := ""
	for _, s := range []string{"mesh", "hub", "serve", "upgrader", "host"} {
		entries += fmt.Sprintf("{\"Service\":%q,\"State\":\"running\",\"Health\":\"healthy\"}\n", s)
	}
	inner := `{"installed":true,"components":[{"name":"rookery serve","ok":true,"state":"linked"}],"serve":{"linked":true,"version":"0.9.0"}}`
	s, err := DockerStatus(context.Background(), dockerStatusSystem(entries, inner, nil), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Healthy() {
		t.Fatalf("status is unhealthy: %+v", s.Components)
	}
	var names []string
	for _, c := range s.Components {
		names = append(names, c.Name)
		if !c.OK {
			t.Errorf("%s is not ok: %+v", c.Name, c)
		}
	}
	want := "mesh hub serve upgrader host rookery serve"
	if strings.Join(names, " ") != want {
		t.Errorf("components are %v, want %s", names, want)
	}
	for _, c := range s.Components {
		if c.Fix != "" {
			t.Errorf("%s has a fix though it is ok: %q", c.Name, c.Fix)
		}
	}
	if s.Serve == nil || !s.Serve.Linked || s.Serve.Version != "0.9.0" {
		t.Errorf("the server's own status was not taken: %+v", s.Serve)
	}
	if !strings.Contains(project, dockerCompose) {
		t.Error(project)
	}
}

func TestDockerStatusArrayAndMissing(t *testing.T) {
	dir, _ := composeProject(t, false)
	entries := `[{"Service":"mesh","State":"running","Health":""},{"Service":"hub","State":"restarting","Health":"starting"}]`
	s, err := DockerStatus(context.Background(), dockerStatusSystem(entries, `{"components":[]}`, nil), dir)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Component{}
	for _, c := range s.Components {
		byName[c.Name] = c
	}
	if byName["mesh"].State != "running" || !byName["mesh"].OK {
		t.Errorf("mesh is %+v", byName["mesh"])
	}
	if byName["hub"].OK || byName["hub"].Fix == "" {
		t.Errorf("hub is %+v", byName["hub"])
	}
	if byName["serve"].State != "missing" || byName["serve"].OK {
		t.Errorf("serve is %+v", byName["serve"])
	}
	if _, ok := byName["zitadel"]; ok {
		t.Error("a project made by this release lists the earlier identity stack")
	}
	if _, ok := byName["host"]; ok {
		t.Error("a project without a host lists one")
	}
	if s.Healthy() {
		t.Error("a project with a restarting service is healthy")
	}
}

func TestDockerStatusUnknownServe(t *testing.T) {
	dir, _ := composeProject(t, false)
	s, err := DockerStatus(context.Background(), dockerStatusSystem("", "", errors.New("service is not running")), dir)
	if err != nil {
		t.Fatal(err)
	}
	last := s.Components[len(s.Components)-1]
	if last.Name != "rookery serve" || last.State != "unknown" || last.OK {
		t.Errorf("the unknown serve is %+v", last)
	}
}

func TestDockerStatusNeedsTheProject(t *testing.T) {
	if _, err := DockerStatus(context.Background(), &fakeSystem{}, t.TempDir()); err == nil {
		t.Fatal("a folder without compose.yaml is a project")
	}
}

func TestDockerRestoreSequence(t *testing.T) {
	dir, project := composeProject(t, false)
	archive := filepath.Join(dir, "backup.tar.gz")
	key := filepath.Join(dir, "offline-ca.key")
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	sys := &fakeSystem{}
	if err := DockerRestore(context.Background(), sys, dir, archive, true, false, key); err != nil {
		t.Fatal(err)
	}
	if len(sys.calls) != 6 {
		t.Fatalf("calls = %v", sys.calls)
	}
	copied := sys.calls[0]
	if !containsAll(copied, "docker", "compose", "-f", project, "cp", archive) || !strings.HasPrefix(copied[len(copied)-1], "upgrader:/var/lib/rookery/restore-") {
		t.Fatalf("the copy is %v", copied)
	}
	keyCopy := sys.calls[1]
	if !containsAll(keyCopy, "compose", "-f", project, "cp", key) || !strings.HasSuffix(keyCopy[len(keyCopy)-1], "upgrader:/var/lib/rookery/restore-offline-ca.key") {
		t.Fatalf("the key's copy is %v", keyCopy)
	}
	restore := sys.calls[2]
	if !containsAll(restore, "compose", "-f", project, "exec", "-T", "upgrader", "rookery", "server", "restore", "--compose", "/project/compose.yaml", "--force", "--offline-ca", "/var/lib/rookery/restore-offline-ca.key") {
		t.Fatalf("the restore is %v", restore)
	}
	if !containsAll(sys.calls[3], "compose", "-f", project, "restart", "hub", "serve") {
		t.Fatalf("the restart is %v", sys.calls[3])
	}
	if !containsAll(sys.calls[4], "exec", "-T", "upgrader", "rm", "-f", "/var/lib/rookery/restore-offline-ca.key") {
		t.Fatalf("the key's remove is %v", sys.calls[4])
	}
	if !containsAll(sys.calls[5], "exec", "-T", "upgrader", "rm", "-f") {
		t.Fatalf("the remove is %v", sys.calls[5])
	}
}

func TestDockerRestoreNeedsTheArchive(t *testing.T) {
	dir, _ := composeProject(t, false)
	if err := DockerRestore(context.Background(), &fakeSystem{}, dir, filepath.Join(dir, "none.tar.gz"), false, false, ""); err == nil {
		t.Fatal("a missing archive was restored")
	}
}

func containsString(got []string, want string) bool {
	for _, g := range got {
		if g == want {
			return true
		}
	}
	return false
}

func containsAll(got []string, want ...string) bool {
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// A project made by an earlier release has the identity stack's services,
// which the status lists beside the new ones while they run.
func TestDockerStatusListsALegacyStack(t *testing.T) {
	dir := t.TempDir()
	text, _ := composeFor(t, false)
	text = strings.Replace(text, "services:\n", "services:\n  zitadel:\n    image: example.test/identity:1\n  caddy:\n    image: example.test/proxy:1\n", 1)
	if err := os.WriteFile(filepath.Join(dir, dockerCompose), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	entries := `[{"Service":"zitadel","State":"running"},{"Service":"caddy","State":"exited"}]`
	s, err := DockerStatus(context.Background(), dockerStatusSystem(entries, `{"components":[]}`, nil), dir)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Component{}
	for _, c := range s.Components {
		byName[c.Name] = c
	}
	if !byName["zitadel"].OK || byName["caddy"].OK {
		t.Errorf("the legacy services are %+v and %+v", byName["zitadel"], byName["caddy"])
	}
}
