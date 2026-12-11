package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/supervise"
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
	Devices     []string              `yaml:"devices"`
	CapAdd      []string              `yaml:"cap_add"`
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

// The project is one rookery service that runs `rookery server run`, on
// the volumes etc and state, with no Docker socket and no secret
// (rookery.setup.docker.docker_install, docker_one_process, docker_volumes,
// docker_no_socket).
func TestComposeServices(t *testing.T) {
	text, _ := composeFor(t, false)
	d := parseCompose(t, text)
	if len(d.Services) != 1 {
		t.Fatalf("the project's services are %v, not the one rookery service:\n%s", d.Services, text)
	}
	r := d.Services[DockerService]
	if r.Image != DockerImageRepo+":0.9.0" {
		t.Errorf("the image is %q", r.Image)
	}
	if cmd := strings.Join(r.Command, " "); cmd != "server run --config "+config.ServerFile+" --address 192.0.2.2/32" {
		t.Errorf("the command is %q", cmd)
	}
	for _, v := range []string{"etc:" + config.EtcDir, "state:" + config.DataDir} {
		if !containsString(r.Volumes, v) {
			t.Errorf("the volumes are %v, without %s", r.Volumes, v)
		}
	}
	if strings.Contains(text, "docker.sock") || strings.Contains(text, "- ./") {
		t.Errorf("the project mounts the Docker socket or a folder:\n%s", text)
	}
	// Sparrow names the hub's 0.0.0.0 listener hub, which the local host
	// reaches by name, as it does the edge's names.
	for _, a := range []string{"hub", "hub.example.com", "id.example.com"} {
		if !containsString(r.Networks["default"].Aliases, a) {
			t.Errorf("the aliases are %v, without %s", r.Networks["default"].Aliases, a)
		}
	}
	if !containsString(r.Tmpfs, "/run/rookery") {
		t.Errorf("the tmpfs is %v", r.Tmpfs)
	}
	if len(d.Secrets) != 0 {
		t.Errorf("the project has top-level secrets: %v", d.Secrets)
	}
	for _, port := range []string{"127.0.0.1:443:443/tcp", "127.0.0.1:7443:7444/tcp", "127.0.0.1:7443:7444/udp"} {
		if !containsString(r.Ports, port) {
			t.Errorf("the service lacks the port %q: %v", port, r.Ports)
		}
	}
	if len(r.Ports) != 3 {
		t.Errorf("the service publishes %v", r.Ports)
	}
}

func TestComposeIPv6Ports(t *testing.T) {
	text, _ := Compose(DockerCompose{Tag: "0.9.0", HubName: "hub.example.com", IdentityName: "id.example.com",
		Address: "2001:db8::1/128", Ports: dockerPorts("::1", 7443)})
	d := parseCompose(t, text)
	for _, port := range []string{"[::1]:443:443/tcp", "[::1]:7443:7444/tcp", "[::1]:7443:7444/udp"} {
		if !containsString(d.Services[DockerService].Ports, port) {
			t.Errorf("the service lacks the bracketed port %q: %v", port, d.Services[DockerService].Ports)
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
	if h.Privileged || len(h.Devices) != 0 || strings.Join(h.CapAdd, ",") != "SYS_ADMIN,NET_ADMIN" || h.Cgroup != "private" || h.Hostname != "local" || h.StopSignal != "SIGRTMIN+3" {
		t.Errorf("host is %+v", h)
	}
	if len(h.Command) != 3 || !strings.Contains(h.Command[2], "--unit=multi-user.target") {
		t.Errorf("unexpected boot command: %v", h.Command)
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
		Domain: "localhost", HubName: "hub.localhost", IdentityName: "id.localhost"}
	got := strings.Join(dockerSetupArgs(a), " ")
	for _, want := range []string{"--address 192.0.2.5", "--admin-email ada@example.test", "--edge-address 127.0.0.1",
		"--domain localhost", "--hub-name hub.localhost", "--identity-name id.localhost", "--hub-port 7443"} {
		if !strings.Contains(got, want) {
			t.Errorf("the args lack %q: %s", want, got)
		}
	}
	if strings.Contains(got, "--overlay") {
		t.Errorf("the args name an overlay: %s", got)
	}
}

// installAnswers publishes the hub on a port this machine leaves free: the
// install checks its ports, and a developer's own hub may hold 7443.
func installAnswers() Answers {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer l.Close()
	return Answers{HubName: "hub.example.test", AdminEmail: "ada@example.test", EdgeAddress: "127.0.0.1",
		HubPort: l.Addr().(*net.TCPAddr).Port}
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
		{"run --rm --no-deps -T rookery server install --inside-docker --docker-stage files", false},
		{"run --rm --no-deps -T rookery server install --inside-docker --docker-stage config", false},
		{prefix + " up -d --remove-orphans", true},
		{"cp rookery:" + config.CAFile + " " + filepath.Join(dir, "ca.pem"), false},
		{"exec -T rookery rookery server install --inside-docker --docker-stage finish", false},
		{"exec -T host test -f " + hostd.IdentityFile, false},
		{"exec -T host systemctl is-system-running", false},
		{"exec -T rookery cat " + BinaryPath, false},
		{"exec -T host /usr/local/bin/rookery host join -", false},
		{"exec -T rookery rookery host list --local --json --name local", false},
		{"exec -T rookery rookery profile show local --local --json", false},
		{"exec -T rookery rookery apply local --local", false},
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
	// A first install restarts nothing: the parts read the configuration
	// when the container starts.
	for _, c := range calls {
		if strings.Contains(c, "--restart") {
			t.Errorf("a first install restarted a part: %s", c)
		}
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

// A local host container made again keeps its enrolment in its volumes:
// the install starts its rookeryd again and applies it, though it was
// applied at its revision, and invites nothing. One whose rookeryd runs is
// left as it is (rookery.setup.docker.docker_local_kept).
func TestInstallDockerStartsAMadeAgainLocalHost(t *testing.T) {
	for _, running := range []bool{false, true} {
		dir := t.TempDir()
		for _, name := range []string{"ca.pem", "admin-password"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		sys := &fakeSystem{fail: func(name string, args []string) error {
			switch {
			case name == "docker" && containsAll(args, "image", "inspect"):
				return errors.New("missing")
			case name == "docker" && containsAll(args, "systemctl", "is-active") && !running:
				return errors.New("inactive")
			}
			return nil
		}, out: func(name string, args []string) []byte {
			switch {
			case name != "docker":
			case containsAll(args, "systemctl", "is-system-running"):
				return []byte("running\n")
			case containsAll(args, "host", "list"):
				return []byte(`[{"name":"local","state":"online","profileRevision":2,"applied":{"revision":2,"ok":true}}]`)
			case containsAll(args, "profile", "show"):
				return []byte(`{"type":"nest","features":[{"feature":"docker/engine"}]}`)
			}
			return nil
		}}
		var out strings.Builder
		if err := InstallDocker(context.Background(), DockerOptions{Dir: dir, LocalHost: true, Answers: installAnswers(),
			Version: "v0.9.0", System: sys, Out: &out}); err != nil {
			t.Fatal(err)
		}
		started, applied := false, false
		for _, call := range sys.calls {
			line := strings.Join(call, " ")
			started = started || strings.Contains(line, "exec -T host "+BinaryPath+" host start")
			applied = applied || strings.Contains(line, "rookery apply local --local")
			if strings.Contains(line, "host invite") || strings.Contains(line, "host join") {
				t.Errorf("rookeryd running %v: the install joined the host again: %s", running, line)
			}
		}
		if started == running || applied == running {
			t.Errorf("rookeryd running %v: started %v, applied %v\n%s", running, started, applied, out.String())
		}
		if b, _ := os.ReadFile(filepath.Join(dir, dockerCompose)); !strings.Contains(string(b), "host-etc:/etc/rookery") || !strings.Contains(string(b), "host-state:/var/lib/rookeryd") {
			t.Errorf("the host's enrolment is not on volumes:\n%s", b)
		}
	}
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
	i := &Installer{o: Options{InsideDocker: true, DockerStage: stage}, a: a}
	return stepNames(i)
}

func TestDockerStageSteps(t *testing.T) {
	for _, tc := range []struct {
		stage string
		want  []string
	}{
		{DockerStageFiles, []string{"directories", "secrets", "database", "certificates"}},
		{DockerStageConfig, []string{"server config"}},
		{DockerStageFinish, []string{"hub and serve", "first administrator"}},
	} {
		got := stageNames(t, tc.stage)
		if strings.Join(got, " ") != strings.Join(tc.want, " ") {
			t.Errorf("stage %s is %v, want %v", tc.stage, got, tc.want)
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

// The units' systemctl commands are requests to the supervisor inside a
// Docker install's container (rookery.setup.docker.docker_upgrade).
func TestSupervisorSystem(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s.sock")
	sup := &supervise.Supervisor{FirstPause: 10 * time.Millisecond, StopTimeout: time.Second, Parts: []supervise.Part{
		{Name: "hub", Command: func() *exec.Cmd { return exec.Command("sleep", "60") }},
		{Name: "serve", Command: func() *exec.Cmd { return exec.Command("sleep", "60") }},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = sup.Run(ctx) }()
	go func() { _ = sup.Serve(ctx, sock) }()
	inner := &fakeSystem{}
	c := SupervisorSystem{Socket: sock, Inner: inner}
	active := func() bool {
		out, err := c.Run(ctx, nil, "systemctl", "is-active", ServeUnit)
		return err == nil && strings.TrimSpace(string(out)) == "active"
	}
	for end := time.Now().Add(10 * time.Second); !active(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("serve is not active")
		}
	}
	if _, err := c.Run(ctx, nil, "systemctl", "stop", ServeUnit); err != nil {
		t.Fatal(err)
	}
	if active() {
		t.Fatal("serve is active after a stop")
	}
	if _, err := c.Run(ctx, nil, "systemctl", "start", ServeUnit); err != nil || !active() {
		t.Fatalf("start: %v", err)
	}
	if _, err := c.Run(ctx, nil, "systemctl", "restart", HubUnit); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Run(ctx, nil, "systemctl", "daemon-reload"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Run(ctx, nil, "systemctl", "restart", HostdUnit); err == nil {
		t.Error("a unit a Docker install doesn't have restarted")
	}
	if _, err := c.Run(ctx, nil, "rookery", "version"); err != nil {
		t.Fatal(err)
	}
	if len(inner.calls) != 1 || strings.Join(inner.calls[0], " ") != "rookery version" {
		t.Errorf("the inner system ran %v", inner.calls)
	}
}

func composeProject(t *testing.T, withHost bool) (string, string) {
	t.Helper()
	stubNames(t, map[string][]string{"hub.example.com": {"127.0.0.1"}, "id.example.com": {"127.0.0.1"}})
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
			if name == "docker" && containsAll(args, "exec", "server", "status") {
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
	for _, s := range []string{"rookery", "host"} {
		entries += fmt.Sprintf("{\"Service\":%q,\"State\":\"running\",\"Health\":\"healthy\"}\n", s)
	}
	inner := `{"installed":true,"components":[{"name":"part hub","ok":true,"state":"running","detail":"0 restart(s)"},{"name":"rookery serve","ok":true,"state":"linked"}],"serve":{"linked":true,"version":"0.9.0"}}`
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
	want := "rookery host image names part hub rookery serve"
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
	entries := `[{"Service":"rookery","State":"restarting","Health":"unhealthy"}]`
	s, err := DockerStatus(context.Background(), dockerStatusSystem(entries, `{"components":[]}`, nil), dir)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Component{}
	for _, c := range s.Components {
		byName[c.Name] = c
	}
	if byName["rookery"].OK || byName["rookery"].Fix == "" {
		t.Errorf("rookery is %+v", byName["rookery"])
	}
	if byName["image"].Detail != DockerImageRepo+":0.9.0" || !byName["image"].OK {
		t.Errorf("the image is %+v", byName["image"])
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
	if err := os.WriteFile(archive, []byte("archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	sys := &fakeSystem{}
	if err := DockerRestore(context.Background(), sys, dir, archive, true, false); err != nil {
		t.Fatal(err)
	}
	if len(sys.calls) != 3 {
		t.Fatalf("calls = %v", sys.calls)
	}
	copied := sys.calls[0]
	if !containsAll(copied, "docker", "compose", "-f", project, "cp", archive) || !strings.HasPrefix(copied[len(copied)-1], "rookery:/var/lib/rookery/restore-") {
		t.Fatalf("the copy is %v", copied)
	}
	restore := sys.calls[1]
	if !containsAll(restore, "compose", "-f", project, "exec", "-T", "rookery", "server", "restore", "--supervised", "--force") {
		t.Fatalf("the restore is %v", restore)
	}
	if !containsAll(sys.calls[2], "exec", "-T", "rookery", "rm", "-f") {
		t.Fatalf("the remove is %v", sys.calls[2])
	}
}

func TestDockerRestoreNeedsTheArchive(t *testing.T) {
	dir, _ := composeProject(t, false)
	if err := DockerRestore(context.Background(), &fakeSystem{}, dir, filepath.Join(dir, "none.tar.gz"), false, false); err == nil {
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

// healthyDocker answers a project whose server runs version.
func healthyDocker(version string, failUp func(args []string) error) *fakeSystem {
	return &fakeSystem{fail: func(name string, args []string) error {
		if failUp != nil && containsAll(args, "up") {
			return failUp(args)
		}
		return nil
	}, out: func(name string, args []string) []byte {
		if containsAll(args, "server", "status", "--json") {
			return []byte(`{"serve":{"linked":true,"version":"` + version + `"}}`)
		}
		return nil
	}}
}

// --image moves the project to the release that runs, pulls it, recreates
// the container and waits for the server on it
// (rookery.setup.docker.docker_image_moved).
func TestUpgradeDockerImage(t *testing.T) {
	dir, project := composeProject(t, true)
	sys := healthyDocker("0.9.4", nil)
	if err := UpgradeDockerImage(context.Background(), DockerImageOptions{Dir: dir, System: sys, HealthEvery: time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(project)
	if !strings.Contains(string(b), DockerImageRepo+":0.9.4") || !strings.Contains(string(b), DockerMachineImageRepo+":0.9.0") {
		t.Errorf("the project is\n%s", b)
	}
	var calls []string
	for _, c := range sys.calls {
		calls = append(calls, strings.Join(c, " "))
	}
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "docker pull "+DockerImageRepo+":0.9.4") || !strings.Contains(joined, "up -d rookery") {
		t.Errorf("the calls are\n%s", joined)
	}
	if _, err := os.Stat(project + ".previous"); err == nil {
		t.Error("the previous project is left behind")
	}
}

// A server that doesn't come up on the new image returns to the previous
// one.
func TestUpgradeDockerImageReturns(t *testing.T) {
	dir, project := composeProject(t, false)
	before, _ := os.ReadFile(project)
	sys := healthyDocker("0.9.0", nil)
	err := UpgradeDockerImage(context.Background(), DockerImageOptions{Dir: dir, To: "0.9.5", System: sys,
		HealthTimeout: 50 * time.Millisecond, HealthEvery: time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "runs 0.9.0 again") {
		t.Fatalf("UpgradeDockerImage: %v", err)
	}
	if after, _ := os.ReadFile(project); string(after) != string(before) {
		t.Errorf("the project is not back:\n%s", after)
	}
	ups := 0
	for _, c := range sys.calls {
		if containsAll(c, "up", "-d", "rookery") {
			ups++
		}
	}
	if ups != 2 {
		t.Errorf("the container was recreated %d times, not twice: %v", ups, sys.calls)
	}
}

// An uninstall keeps the volumes and folder; --purge removes them only
// after a confirmation (rookery.setup.docker.docker_uninstall).
func TestUninstallDocker(t *testing.T) {
	dir, _ := composeProject(t, true)
	sys := &fakeSystem{}
	var out strings.Builder
	if err := UninstallDocker(context.Background(), DockerUninstallOptions{Dir: dir, System: sys, Out: &out}); err != nil {
		t.Fatal(err)
	}
	if len(sys.calls) != 1 || !containsAll(sys.calls[0], "down", "--remove-orphans") || containsAll(sys.calls[0], "--volumes") {
		t.Errorf("the calls are %v", sys.calls)
	}
	if !strings.HasPrefix(out.String(), "To keep a backup first: rookery server backup --docker "+dir) {
		t.Errorf("the backup command is not first:\n%s", out.String())
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("the folder went without --purge")
	}
	sys = &fakeSystem{}
	out.Reset()
	if err := UninstallDocker(context.Background(), DockerUninstallOptions{Dir: dir, Purge: true, System: sys, In: strings.NewReader("no\n"), Out: &out}); err == nil {
		t.Fatal("a purge went on without a yes")
	}
	if len(sys.calls) != 0 {
		t.Errorf("a refused purge ran %v", sys.calls)
	}
	if !strings.Contains(out.String(), "rookery_host-docker") || !strings.Contains(out.String(), dir) {
		t.Errorf("the confirmation doesn't name the volumes and folder:\n%s", out.String())
	}
	if err := UninstallDocker(context.Background(), DockerUninstallOptions{Dir: dir, Purge: true, Yes: true, System: sys, Out: &out}); err != nil {
		t.Fatal(err)
	}
	if !containsAll(sys.calls[0], "down", "--volumes") {
		t.Errorf("the purge ran %v", sys.calls)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the folder is left after --purge")
	}
}

// stubNames answers name lookups from names, as this machine's resolver
// would.
func stubNames(t *testing.T, names map[string][]string) {
	t.Helper()
	old := lookupName
	lookupName = func(_ context.Context, n string) ([]string, error) {
		if a, ok := names[n]; ok {
			return a, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { lookupName = old })
}

// The status says when the names don't resolve on this machine to the
// edge, though the server answers inside its container.
func TestDockerStatusNames(t *testing.T) {
	dir, _ := composeProject(t, false)
	entries := `[{"Service":"rookery","State":"running","Health":"healthy"}]`
	names := func() Component {
		s, err := DockerStatus(context.Background(), dockerStatusSystem(entries, `{"components":[]}`, nil), dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range s.Components {
			if c.Name == "names" {
				return c
			}
		}
		t.Fatalf("no names component: %+v", s.Components)
		return Component{}
	}
	if c := names(); !c.OK {
		t.Errorf("names that resolve to the edge: %+v", c)
	}
	stubNames(t, map[string][]string{"hub.example.com": {"127.0.0.1"}})
	if c := names(); c.OK || c.State != "unresolved" || !strings.Contains(c.Detail, "id.example.com") || !strings.Contains(c.Fix, "--domain localhost") {
		t.Errorf("a name that doesn't resolve: %+v", c)
	}
	stubNames(t, map[string][]string{"hub.example.com": {"192.0.2.7"}, "id.example.com": {"127.0.0.1"}})
	if c := names(); c.OK || c.State != "elsewhere" {
		t.Errorf("a name that resolves elsewhere: %+v", c)
	}
}

// A missing --admin-email stops the install before Docker is asked for
// anything.
func TestInstallDockerChecksTheAnswersFirst(t *testing.T) {
	sys := &fakeSystem{}
	a := installAnswers()
	a.AdminEmail = ""
	err := InstallDocker(context.Background(), DockerOptions{Dir: filepath.Join(t.TempDir(), "p"), Answers: a, Version: "v0.9.0", System: sys})
	if err == nil || !strings.Contains(err.Error(), "--admin-email") {
		t.Fatalf("InstallDocker: %v", err)
	}
	if len(sys.calls) != 0 {
		t.Errorf("the install ran %v", sys.calls)
	}
}

// On 127.0.0.1 the names default to localhost's, not sslip.io's.
func TestDockerOnLoopbackUsesLocalhost(t *testing.T) {
	for _, tc := range []struct {
		edge, domain, hub string
	}{
		{"127.0.0.1", "", "hub.localhost"},
		{"::1", "", "hub.localhost"},
		{"127.0.0.1", "example.test", "hub.example.test"},
		{"192.0.2.10", "", "hub.192-0-2-10.sslip.io"},
	} {
		a := Answers{AdminEmail: "ada@example.test", EdgeAddress: tc.edge, Domain: tc.domain, Docker: true}
		localhostNames(&a)
		a.Defaults()
		if a.HubName != tc.hub {
			t.Errorf("an edge on %s with the domain %q: the hub is %s, want %s", tc.edge, tc.domain, a.HubName, tc.hub)
		}
	}
}

// TestInstallDockerRefusesATakenProjectName: a new folder while Docker holds
// volumes of a project of the same name is refused before anything is
// written or started, since the install would take that project over.
func TestInstallDockerRefusesATakenProjectName(t *testing.T) {
	dir := t.TempDir()
	sys := &fakeSystem{out: func(name string, args []string) []byte {
		if name == "docker" && containsAll(args, "volume", "ls") {
			return []byte("rookery_state\n")
		}
		return nil
	}}
	err := InstallDocker(context.Background(), DockerOptions{Dir: dir, Answers: installAnswers(), Version: "v0.9.0", System: sys})
	if err == nil || !strings.Contains(err.Error(), "a Compose project named rookery is already in Docker") {
		t.Fatalf("err = %v, want the taken project refused", err)
	}
	if _, err := os.Stat(filepath.Join(dir, dockerCompose)); err == nil {
		t.Error("the refused install wrote its compose file")
	}
	for _, c := range sys.calls {
		if containsAll(c, "compose") && !containsAll(c, "version") {
			t.Errorf("the refused install ran %v", c)
		}
	}
}

// An install into a folder keeps the name its project file has, so that
// running it again without COMPOSE_PROJECT_NAME never moves the project
// onto another install's volumes.
func TestInstallDockerKeepsTheProjectsName(t *testing.T) {
	t.Setenv("COMPOSE_PROJECT_NAME", "")
	dir := t.TempDir()
	project := filepath.Join(dir, dockerCompose)
	if err := os.WriteFile(project, []byte("name: rookery-studio\nservices: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The install stops at the pull, after it wrote the project file.
	sys := &fakeSystem{fail: func(name string, args []string) error {
		if name == "docker" && (containsAll(args, "image", "inspect") || containsAll(args, "pull")) {
			return errors.New("no image here")
		}
		return nil
	}}
	_ = InstallDocker(context.Background(), DockerOptions{Dir: dir, Answers: installAnswers(), Version: "v0.9.0", System: sys})
	if b, err := os.ReadFile(project); err != nil || !strings.HasPrefix(string(b), "name: rookery-studio\n") {
		t.Fatalf("the project file starts %q (%v)", string(b)[:min(len(b), 30)], err)
	}
}

// TestComposeNamesTheProject: the file carries the project's name,
// COMPOSE_PROJECT_NAME's where it is set, so that later commands find the
// project without the variable.
func TestComposeNamesTheProject(t *testing.T) {
	for env, want := range map[string]string{"": "name: rookery\n", "rookery-studio": "name: rookery-studio\n"} {
		t.Setenv("COMPOSE_PROJECT_NAME", env)
		text, err := Compose(DockerCompose{Tag: "0.9.0", HubName: "hub.example.com", IdentityName: "id.example.com"})
		if err != nil || !strings.HasPrefix(text, want) {
			t.Errorf("COMPOSE_PROJECT_NAME=%q: the file starts %q, want %q (%v)", env, text[:min(len(text), 30)], want, err)
		}
	}
}
