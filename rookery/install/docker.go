package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	machineimage "github.com/aiviarium/rookery/rookery/machine/image"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/supervise"
)

// Docker mode (spec: rookery.setup.docker): the server runs as one
// container of one published image on a machine that has only Docker.
// `rookery server run`, the container's first process, runs the hub and
// rookery serve in it; the container's network namespace is the host, and
// every secret lives in the state volume where it lives on a host.
const (
	// DockerImageRepo is where the release publishes the server image.
	DockerImageRepo = "ghcr.io/aiviarium/rookery"
	// DockerMachineImageRepo is where it publishes the machine image,
	// beside the one machine/image/build.sh makes.
	DockerMachineImageRepo = "ghcr.io/aiviarium/rookery-machine"
	// DockerProjectName names the Compose project.
	DockerProjectName = "rookery"
	// DockerService is the project's one long-running service.
	DockerService = "rookery"
	// DockerEdgePort is the hub's edge port inside the container's network
	// namespace, which the project publishes at the public hub port.
	DockerEdgePort = 7444
	// SuperviseSocket is where `rookery server run` takes requests for its
	// parts, in the container's own /run/rookery.
	SuperviseSocket = "/run/rookery/supervise.sock"

	dockerCompose = "compose.yaml"
)

// DockerStepTimeout bounds one long step: an image pull, a setup stage, or
// a restore.
const DockerStepTimeout = 10 * time.Minute

// DockerTag is the image tag of this build: its release version, or
// dev-<commit12> for a build that is not a release.
func DockerTag(version, commit string) string { return release.ImageTag(version, commit) }

// DockerDir is the default project folder: ~/.rookery/docker, or
// %USERPROFILE%\.rookery\docker on Windows.
func DockerDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("your home folder, for --dir: %w", err)
	}
	return filepath.Join(home, ".rookery", "docker"), nil
}

// DockerProject is the Compose file of the project in dir.
func DockerProject(dir string) string { return filepath.Join(dir, dockerCompose) }

// DockerCompose is what the Compose template needs. Ports is made by
// dockerPorts, and the project holds no secret.
type DockerCompose struct {
	// Name is the project's name, dockerProjectName when empty, written into
	// the file so that later commands find the project without the variable.
	Name         string
	Tag          string
	HubName      string
	IdentityName string
	// Address is the server's own address, as a prefix. The container's
	// namespace is the host, so it holds the address on its loopback and
	// the local host container reaches the hub there.
	Address   string
	Ports     []string
	LocalHost bool
	// Postgres adds the project's own Postgres service: without it the
	// server keeps its state in the operator's database.
	Postgres bool
}

// addressPrefix is an address as an interface prefix: /32 for IPv4 and
// /128 for IPv6.
func addressPrefix(address string) string {
	if ip := net.ParseIP(address); ip != nil && ip.To4() == nil {
		return address + "/128"
	}
	return address + "/32"
}

// dockerPorts are the published ports: the edge's HTTPS and hub ports on
// edge.
func dockerPorts(edge string, hubPort int) []string {
	edgePort := strconv.Itoa(hubPort) + ":" + strconv.Itoa(DockerEdgePort)
	return []string{
		net.JoinHostPort(edge, "443:443/tcp"),
		net.JoinHostPort(edge, edgePort+"/tcp"),
		net.JoinHostPort(edge, edgePort+"/udp"),
	}
}

// dockerComposeTemplate writes the project: the rookery service, Postgres
// beside it unless the operator's database serves, and a host with
// --local-host (rookery.setup.docker.docker_install, docker_volumes,
// docker_no_socket, docker_local_host, rookery.topology.shape.managed_postgres).
var dockerComposeTemplate = template.Must(template.New("compose").Parse(`name: {{.Name}}
services:
  ` + DockerService + `:
    image: ` + DockerImageRepo + `:{{.Tag}}
    restart: unless-stopped
    command: ["server", "run", "--config", "` + config.ServerFile + `", "--address", "{{.Address}}"]
    cap_add:
      - NET_ADMIN
    stop_grace_period: 30s
    healthcheck:
      test: ["CMD", "rookery", "server", "run", "--check"]
      interval: 30s
      timeout: 10s
      start_period: 1m
{{if .Postgres}}    depends_on:
      ` + PostgresService + `:
        condition: service_healthy
{{end}}    ports:
{{range .Ports}}      - "{{.}}"
{{end}}    volumes:
      - etc:` + config.EtcDir + `
      - state:` + config.DataDir + `
    tmpfs:
      - /run/rookery
    networks:
      default:
        aliases:
          - hub
          - "{{.HubName}}"
          - "{{.IdentityName}}"
{{if .Postgres}}  ` + PostgresService + `:
    image: ` + PostgresImage + `
    restart: unless-stopped
    environment:
      POSTGRES_USER: ` + DatabaseName + `
      POSTGRES_DB: ` + DatabaseName + `
      POSTGRES_PASSWORD_FILE: ` + config.EtcDir + `/` + PostgresPasswordFile + `
    volumes:
      - etc:` + config.EtcDir + `:ro
      - postgres:/var/lib/postgresql
    healthcheck:
      # Over TCP: the image's first start answers on its socket while it initialises.
      test: ["CMD", "pg_isready", "-q", "-h", "127.0.0.1", "-U", "` + DatabaseName + `", "-d", "` + DatabaseName + `"]
      interval: 5s
      timeout: 5s
      retries: 24
{{end}}{{if .LocalHost}}  host:
    image: ` + DockerMachineImageRepo + `:{{.Tag}}
    restart: unless-stopped
    cap_add: {{.Caps}}
    security_opt: {{.Security}}
    command: {{.Boot}}
    cgroup: private
    hostname: local
    stop_signal: SIGRTMIN+3
    tmpfs:
      - /run
      - /run/lock
    volumes:
      - host-etc:/etc/rookery
      - host-state:/var/lib/rookeryd
      - host-docker:/var/lib/docker
      - host-containerd:/var/lib/containerd
{{end}}volumes:
  state:
  etc:
{{if .Postgres}}  postgres:
{{end}}{{if .LocalHost}}  host-etc:
  host-state:
  host-docker:
  host-containerd:
{{end}}`))

// pullError is an image the install could not pull, with where the images
// come from.
type pullError struct {
	image string
	err   error
}

func (e pullError) Error() string {
	return "can't pull " + e.image + ": " + e.err.Error() + "\n" +
		"The image may be private or the tag may not exist. Images are published by Rookery's release workflow to ghcr.io/aiviarium."
}

func (e pullError) Unwrap() error { return e.err }

// pullImages pulls the images the project names, before anything starts,
// so a private image or a missing tag stops the install with the image it
// could not read. An image that is here already, as a locally built tag
// is, is left alone.
func pullImages(ctx context.Context, sys System, out io.Writer, tag string, localHost bool) error {
	images := []string{DockerImageRepo + ":" + tag}
	if localHost {
		images = append(images, DockerMachineImageRepo+":"+tag)
	}
	for _, image := range images {
		if _, err := sys.Run(ctx, nil, "docker", "image", "inspect", image); err == nil {
			continue
		}
		if err := runLong(ctx, sys, nil, out, "docker", "pull", image); err != nil {
			return pullError{image, err}
		}
	}
	return nil
}

// Streamer runs a long command and copies its standard output as it
// comes. Exec implements it; a test's fake may not, and runLong falls back
// to Run.
type Streamer interface {
	Stream(ctx context.Context, stdin io.Reader, out io.Writer, timeout time.Duration, name string, args ...string) error
}

// runLong runs a long step through Stream when the system has it.
func runLong(ctx context.Context, sys System, stdin io.Reader, out io.Writer, name string, args ...string) error {
	if s, ok := sys.(Streamer); ok {
		return s.Stream(ctx, stdin, out, DockerStepTimeout, name, args...)
	}
	_, err := sys.Run(ctx, stdin, name, args...)
	return err
}

// DockerOptions is one `server install --docker`.
type DockerOptions struct {
	Dir          string
	LocalHost    bool
	Answers      Answers
	Version      string
	Commit       string
	NewSecretKey func() string
	System       System
	Out          io.Writer
}

// dockerSetupArgs are the answers every setup stage is given, so that each
// reads the same install and the config stage writes them all to
// server.json.
func dockerSetupArgs(a Answers) []string {
	args := []string{"--address", a.Address, "--admin-email", a.AdminEmail, "--edge-address", a.EdgeAddress}
	if a.Domain != "" {
		args = append(args, "--domain", a.Domain)
	}
	if a.HubName != "" {
		args = append(args, "--hub-name", a.HubName)
	}
	if a.IdentityName != "" {
		args = append(args, "--identity-name", a.IdentityName)
	}
	if a.HubPort != 0 {
		args = append(args, "--hub-port", strconv.Itoa(a.HubPort))
	}
	if a.NoPasswords {
		args = append(args, "--no-passwords")
	}
	if a.Database != "" {
		args = append(args, "--database", a.Database)
	}
	return args
}

// dockerAnswerProblems are the answers a Docker project cannot take.
func dockerAnswerProblems(a Answers) ProblemsError {
	var p ProblemsError
	add := func(what, fix string) { p = append(p, Problem{what, fix}) }
	if a.Private {
		add("--private is for a Linux host: a Docker project publishes its edge on this machine", "leave out --private, or install on a Linux host")
	}
	if a.Relay != "" {
		add("--relay is for a Linux host", "leave out --relay: a Docker project's edge is published on this machine")
	}
	if a.IdentityPort != 0 {
		add("--identity-port is for a Linux host's edge", "leave out --identity-port: a Docker project publishes port 443")
	}
	if a.AdminEmail == "" {
		add("the admin's email address is not given", "add --admin-email ADDRESS: the first administrator's invite is for it")
	}
	if a.HubPort == DockerEdgePort {
		add(fmt.Sprintf("the hub's port %d is the edge's port inside the project", DockerEdgePort), "pass --hub-port with another port, such as 7443")
	}
	if ip := net.ParseIP(a.EdgeAddress); ip != nil && ip.IsUnspecified() {
		if a.Domain == "" && (a.HubName == "" || a.IdentityName == "") {
			add(fmt.Sprintf("the edge address %s is every address, so its sslip.io names cannot point at it", a.EdgeAddress),
				"pass --domain, or both --hub-name and --identity-name, or --edge-address with the address people reach")
		}
	}
	return p
}

// localhostNames gives an edge on this machine's loopback address
// localhost's names, which resolve there without DNS: a router's rebinding
// protection drops sslip.io's answers for it.
func localhostNames(a *Answers) {
	if a.Domain == "" && a.HubName == "" && a.IdentityName == "" && localhostEdge(a.EdgeAddress) {
		a.Domain = "localhost"
	}
}

// localhostEdge reports whether an edge address is the one localhost's
// names resolve to: 127.0.0.1 or ::1.
func localhostEdge(address string) bool {
	ip := net.ParseIP(address)
	return ip != nil && (ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback))
}

// dockerProjectRunning reports whether the project's service runs.
// dockerProjectName is the Compose project's name: COMPOSE_PROJECT_NAME,
// which Compose puts before the file's own name, else the name the project
// file already has, else DockerProjectName
// (rookery.setup.docker.docker_project_kept).
func dockerProjectName(project string) string {
	if n := os.Getenv("COMPOSE_PROJECT_NAME"); n != "" {
		return n
	}
	if doc, err := readComposeFile(project); err == nil && doc.Name != "" {
		return doc.Name
	}
	return DockerProjectName
}

// dockerProjectTaken refuses a folder with no project yet while Docker holds
// containers or volumes of a project of the same name: another install's,
// whose volumes this one would take over (rookery.setup.docker_project_taken).
func dockerProjectTaken(ctx context.Context, sys System, project string) error {
	if _, err := os.Stat(project); err == nil {
		return nil
	}
	name := dockerProjectName(project)
	filter := "label=com.docker.compose.project=" + name
	for _, args := range [][]string{{"ps", "-aq", "--filter", filter}, {"volume", "ls", "-q", "--filter", filter}} {
		out, err := sys.Run(ctx, nil, "docker", args...)
		if err != nil {
			return fmt.Errorf("asking Docker for the project %s: %w", name, err)
		}
		if strings.TrimSpace(string(out)) != "" {
			return fmt.Errorf("a Compose project named %s is already in Docker, another Rookery install's: install into its folder, remove it with `rookery server uninstall --docker DIR --purge`, or set COMPOSE_PROJECT_NAME to install beside it", name)
		}
	}
	return nil
}

func dockerProjectRunning(ctx context.Context, sys System, project, service string) bool {
	if _, err := os.Stat(project); err != nil {
		return false
	}
	out, err := sys.Run(ctx, nil, "docker", "compose", "-f", project, "ps", "-q", "--status", "running", service)
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// dockerPortProblems checks the ports the project publishes. A project
// that is up already holds them itself.
func dockerPortProblems(edge string, hubPort int) ProblemsError {
	var p ProblemsError
	edgeFix := "free it (Linux: `sudo ss -lntup 'sport = :443'`; tailscale serve holds 443 on its tailnet address only), or publish the edge elsewhere with `--edge-address ADDR`, such as 127.0.0.2 on Linux. Without `--domain`, its names come from sslip.io and resolve to that address."
	check := func(network, addr, fix string) {
		// A non-root CLI cannot bind a port below 1024 to try it, and
		// Docker's proxy binds it as root: permission is not a taken port.
		if network == "udp" {
			c, err := net.ListenPacket("udp", addr)
			if err == nil {
				c.Close()
				return
			}
			if !errors.Is(err, os.ErrPermission) {
				p = append(p, Problem{What: fmt.Sprintf("UDP %s is in use (%v)", addr, err), Fix: fix})
			}
			return
		}
		l, err := net.Listen("tcp", addr)
		if err == nil {
			l.Close()
			return
		}
		if !errors.Is(err, os.ErrPermission) {
			p = append(p, Problem{What: fmt.Sprintf("TCP %s is in use (%v)", addr, err), Fix: fix})
		}
	}
	check("tcp", net.JoinHostPort(edge, "443"), edgeFix)
	check("tcp", net.JoinHostPort(edge, strconv.Itoa(hubPort)), edgeFix)
	check("udp", net.JoinHostPort(edge, strconv.Itoa(hubPort)), edgeFix)
	return p
}

// InstallDocker writes the project, runs the setup in three stages inside
// the project's containers, and brings the services up. It changes nothing
// outside the project folder and Docker's own state.
func InstallDocker(ctx context.Context, o DockerOptions) error {
	if o.System == nil {
		o.System = Exec{}
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	def := func(what, name string, args ...string) error {
		if _, err := o.System.Run(ctx, nil, name, args...); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		return nil
	}
	// Every answer is checked before Docker is asked for anything, so a
	// missing flag changes nothing.
	a := o.Answers
	if a.EdgeAddress == "" {
		a.EdgeAddress = "127.0.0.1"
	}
	a.Docker = true
	if a.AdminEmail != "" && !strings.Contains(a.AdminEmail, "@") {
		return fmt.Errorf("%q is not an email address: pass --admin-email NAME@DOMAIN", a.AdminEmail)
	}
	if p := dockerAnswerProblems(a); len(p) > 0 {
		return p
	}
	localhostNames(&a)
	if err := def("Docker is not installed or does not answer; install Docker (Docker Desktop on macOS and Windows)", "docker", "version"); err != nil {
		return err
	}
	if err := def("Docker Compose is not installed; install the Compose plugin", "docker", "compose", "version"); err != nil {
		return err
	}
	dir := o.Dir
	if dir == "" {
		var err error
		if dir, err = DockerDir(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	a.Defaults()
	project := DockerProject(dir)
	if err := dockerProjectTaken(ctx, o.System, project); err != nil {
		return err
	}
	wasRunning := dockerProjectRunning(ctx, o.System, project, DockerService)
	if !wasRunning {
		if p := dockerPortProblems(a.EdgeAddress, a.HubPort); len(p) > 0 {
			return p
		}
	}
	tag := DockerTag(o.Version, o.Commit)
	composeText, err := Compose(DockerCompose{Name: dockerProjectName(project), Tag: tag, HubName: a.HubName, IdentityName: a.IdentityName,
		Address: addressPrefix(a.Address), Ports: dockerPorts(a.EdgeAddress, a.HubPort), LocalHost: o.LocalHost, Postgres: a.Database == ""})
	if err != nil {
		return err
	}
	if err := config.WriteFile(project, []byte(composeText), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "Wrote %s.\n", project)
	if err := pullImages(ctx, o.System, o.Out, tag, o.LocalHost); err != nil {
		return err
	}
	stage := func(s string) []string {
		// -T: the files stage reads the operator's database password on its standard input.
		args := []string{"compose", "-f", project, "run", "--rm", "--no-deps", "-T", DockerService, "server", "install", "--inside-docker", "--docker-stage", s}
		args = append(args, dockerSetupArgs(a)...)
		return append(args, "--yes")
	}
	fmt.Fprintln(o.Out, "Running the server's setup: its files.")
	var password io.Reader
	if a.DatabasePassword != "" {
		password = strings.NewReader(a.DatabasePassword + "\n")
	}
	if err := runLong(ctx, o.System, password, o.Out, "docker", stage(DockerStageFiles)...); err != nil {
		return fmt.Errorf("the setup's files stage: %w", err)
	}
	fmt.Fprintln(o.Out, "Running the server's setup: its configuration.")
	if err := runLong(ctx, o.System, nil, o.Out, "docker", stage(DockerStageConfig)...); err != nil {
		return fmt.Errorf("the setup's config stage: %w", err)
	}
	if err := def("bringing the server up", "docker", "compose", "-f", project, "up", "-d", "--remove-orphans"); err != nil {
		return err
	}
	if wasRunning {
		// The hub and rookery serve read the configuration the setup wrote
		// when they start.
		if err := def("restarting the hub and rookery serve on the new configuration", "docker", "compose", "-f", project, "exec", "-T", DockerService,
			"rookery", "server", "run", "--restart", "hub", "--restart", "serve"); err != nil {
			return err
		}
	}
	caFile := filepath.Join(dir, "ca.pem")
	if err := runLong(ctx, o.System, nil, o.Out, "docker", "compose", "-f", project, "cp", DockerService+":"+config.CAFile, caFile); err != nil {
		return fmt.Errorf("copying the CA into the project folder: %w", err)
	}
	if err := os.Chmod(caFile, 0o600); err != nil {
		return err
	}
	finish := []string{"compose", "-f", project, "exec", "-T", DockerService, "rookery", "server", "install", "--inside-docker", "--docker-stage", DockerStageFinish}
	finish = append(finish, dockerSetupArgs(a)...)
	finish = append(finish, "--yes")
	fmt.Fprintln(o.Out, "Finishing the server's setup: the hub, serve, the first administrator and the invite.")
	if err := runLong(ctx, o.System, nil, o.Out, "docker", finish...); err != nil {
		return fmt.Errorf("the setup's finish stage: %w", err)
	}
	nest := ""
	if o.LocalHost {
		fresh, err := joinLocalHost(ctx, o.System, project, a.Address, o.Out)
		if err != nil {
			return fmt.Errorf("adding the local host: %w", err)
		}
		// A failed apply leaves a working server: the install finishes,
		// and says how to apply the host again (rookery.setup.docker_local_nest_failure).
		if nest, err = localNest(ctx, o.System, project, fresh, o.Out); err != nil {
			nest = "a local host container, joined, but not a nest yet: " + err.Error()
		}
	}
	fmt.Fprintf(o.Out, "\nRookery is installed from %s.\n\n  project %s\n  hub     https://%s\n  ca      %s\n",
		tag, dir, net.JoinHostPort(a.HubName, strconv.Itoa(a.HubPort)), caFile)
	if o.LocalHost {
		fmt.Fprintln(o.Out, "  host    "+nest)
	}
	fmt.Fprintf(o.Out, "\n`rookery server status --docker %s` shows how it runs.\n", dir)
	return nil
}

// joinLocalHost copies the server's binary into the host container, makes
// an invite for it and joins it over exec's standard input, so the token
// is never on a command line. A container made again keeps the enrolment
// in its volumes and starts rookeryd from it; then joinLocalHost reports
// it fresh, to be applied again (rookery.setup.docker.docker_local_kept).
func joinLocalHost(ctx context.Context, sys System, project, address string, out io.Writer) (fresh bool, _ error) {
	run := func(stdin io.Reader, args ...string) ([]byte, error) {
		return sys.Run(ctx, stdin, "docker", append([]string{"compose", "-f", project, "exec", "-T"}, args...)...)
	}
	// The host container is on the project's network, not the host's, so
	// the server's address is not local to it: route it through the server's
	// container, which holds the address in its namespace. A reinstall may
	// recreate that container, so the route is replaced each time, joined
	// or not.
	if ip := net.ParseIP(address); ip != nil && !ip.IsLoopback() {
		if b, err := run(nil, "host", "getent", "hosts", DockerService); err == nil {
			var edgeIP string
			for _, f := range strings.Fields(string(b)) {
				if net.ParseIP(f).To4() != nil {
					edgeIP = f
					break
				}
			}
			if edgeIP != "" {
				if _, err := run(nil, "host", "ip", "route", "replace", address+"/32", "via", edgeIP); err != nil {
					return false, fmt.Errorf("routing %s through the server's container at %s: %w", address, edgeIP, err)
				}
			}
		}
	}
	_, notJoined := run(nil, "host", "test", "-f", hostd.IdentityFile)
	joined := notJoined == nil
	if joined {
		if _, err := run(nil, "host", "systemctl", "is-active", "--quiet", "rookeryd"); err == nil {
			fmt.Fprintln(out, "The local host joined already.")
			return false, nil
		}
	}
	if err := poll(ctx, "the host container's systemd", 2*time.Minute, time.Second, func(ctx context.Context) error {
		b, err := run(nil, "host", "systemctl", "is-system-running")
		switch strings.TrimSpace(string(b)) {
		case "running", "degraded":
			return nil
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("systemd says %q", strings.TrimSpace(string(b)))
	}); err != nil {
		return false, err
	}
	bin, err := run(nil, DockerService, "cat", BinaryPath)
	if err != nil {
		return false, fmt.Errorf("reading the server's binary: %w", err)
	}
	if _, err := run(bytes.NewReader(bin), "host", "sh", "-c",
		"cat >"+BinaryPath+".new && chmod 0755 "+BinaryPath+".new && mv "+BinaryPath+".new "+BinaryPath); err != nil {
		return false, fmt.Errorf("putting the binary on the local host: %w", err)
	}
	if joined {
		if _, err := run(nil, "host", BinaryPath, "host", "start"); err != nil {
			return false, fmt.Errorf("starting the local host's rookeryd again: %w", err)
		}
		fmt.Fprintln(out, "The local host's container is new: rookeryd runs again as the host it was, which is applied again.")
		return true, nil
	}
	inviteArgs := []string{DockerService, "rookery", "host", "invite", LocalHostName, "--local", "--json", "--type", "nest"}
	for _, f := range LocalNestFeatures {
		inviteArgs = append(inviteArgs, "--feature", f)
	}
	b, err := run(nil, inviteArgs...)
	if err != nil {
		if strings.Contains(err.Error(), "exists") {
			return false, fmt.Errorf("rookery has a host %s, but its container holds no enrolment, so it can't be that host: remove it with `docker compose -f %s exec %s rookery --local host remove %s` and install again", LocalHostName, project, DockerService, LocalHostName)
		}
		return false, fmt.Errorf("inviting the local host: %w", err)
	}
	var inv struct {
		Invite struct {
			Token string `json:"token"`
		} `json:"invite"`
	}
	if err := json.Unmarshal(b, &inv); err != nil || inv.Invite.Token == "" {
		return false, fmt.Errorf("the local host's invite is not in %s", strings.TrimSpace(string(b)))
	}
	if _, err := run(strings.NewReader(inv.Invite.Token+"\n"), "host", BinaryPath, "host", "join", "-"); err != nil {
		return false, fmt.Errorf("joining the local host: %w", err)
	}
	fmt.Fprintln(out, "The local host joined.")
	return false, nil
}

// The local host is a nest whose Docker engine, inside its container,
// makes the machines, so a fresh install can make one with no further
// step (rookery.setup.docker_local_nest).
const LocalHostName = "local"

// LocalNestFeatures are the local host's features.
var LocalNestFeatures = []string{"docker/engine"}

// LocalOnlineTimeout bounds waiting for the local host at the hub; its
// apply, which installs Docker, is a step of DockerStepTimeout.
const LocalOnlineTimeout = 2 * time.Minute

// localNest makes the local host a nest with LocalNestFeatures and applies
// it, through rookery serve's local socket. A profile someone changed is
// left as it is (rookery.setup.docker_local_profile_kept), and a host
// applied at its current revision is not applied again unless its
// container is fresh. It answers what the host is now, for the summary.
func localNest(ctx context.Context, sys System, project string, fresh bool, out io.Writer) (string, error) {
	serve := func(args ...string) ([]byte, error) {
		return sys.Run(ctx, nil, "docker", append([]string{"compose", "-f", project, "exec", "-T", DockerService, "rookery"}, args...)...)
	}
	again := "docker compose -f " + project + " exec " + DockerService + " rookery apply " + LocalHostName + " --local"
	type hostInfo struct {
		Name            string  `json:"name"`
		State           string  `json:"state"`
		ProfileRevision float64 `json:"profileRevision"`
		Applied         *struct {
			Revision float64 `json:"revision"`
			OK       bool    `json:"ok"`
		} `json:"applied"`
	}
	var host hostInfo
	read := func(ctx context.Context) error {
		b, err := serve("host", "list", "--local", "--json", "--name", LocalHostName)
		if err != nil {
			return err
		}
		var hosts []hostInfo
		if err := json.Unmarshal(b, &hosts); err != nil {
			return fmt.Errorf("the hosts are not in %s", strings.TrimSpace(string(b)))
		}
		for _, h := range hosts {
			if h.Name == LocalHostName {
				host = h
				return nil
			}
		}
		return errors.New("rookery has no host " + LocalHostName)
	}
	if err := poll(ctx, "the local host online", LocalOnlineTimeout, 2*time.Second, func(ctx context.Context) error {
		if err := read(ctx); err != nil {
			return err
		}
		if host.State != "online" {
			return errors.New(host.State)
		}
		return nil
	}); err != nil {
		return "", fmt.Errorf("%w; once it is online, %s makes it a nest", err, again)
	}
	b, err := serve("profile", "show", LocalHostName, "--local", "--json")
	if err != nil {
		return "", fmt.Errorf("reading the local host's profile: %w", err)
	}
	var prof struct {
		Type     string `json:"type"`
		Features []struct {
			Feature string `json:"feature"`
		} `json:"features"`
	}
	if err := json.Unmarshal(b, &prof); err != nil {
		return "", fmt.Errorf("the local host's profile is not in %s", strings.TrimSpace(string(b)))
	}
	switch {
	case prof.Type == "managed" && len(prof.Features) == 0:
		args := []string{"profile", "set", LocalHostName, "--type", "nest", "--local"}
		for _, f := range LocalNestFeatures {
			args = append(args, "--feature", f)
		}
		if _, err := serve(args...); err != nil {
			return "", fmt.Errorf("making the local host a nest: %w", err)
		}
		fmt.Fprintf(out, "The local host is a nest with %s now.\n", strings.Join(LocalNestFeatures, ", "))
		if err := read(ctx); err != nil {
			return "", err
		}
	case prof.Type != "nest":
		fmt.Fprintf(out, "The local host's profile was changed to a %s; it is left as it is.\n", prof.Type)
		return "a local host container, which joined by itself", nil
	}
	if !fresh && host.Applied != nil && host.Applied.OK && host.Applied.Revision == host.ProfileRevision {
		return "a local nest, applied, which makes machines with Docker", nil
	}
	fmt.Fprintln(out, "Applying the local host, which installs Docker in its container.")
	if err := runLong(ctx, sys, nil, out, "docker", "compose", "-f", project, "exec", "-T", DockerService, "rookery", "apply", LocalHostName, "--local"); err != nil {
		fmt.Fprintf(out, "The local host's apply failed: %v\nThe server works; apply the host again with: %s\n", err, again)
		return "", fmt.Errorf("its apply failed; apply it again with: %s", again)
	}
	return "a local nest, applied, which makes machines with Docker", nil
}

// networkConfig is where the services listen and how they are named. In
// Docker the edge container's namespace is the host, so the answers give
// it unchanged.
func (i *Installer) networkConfig() network { return i.a.Network() }

// issuer is the sign-in's issuer.
func (i *Installer) issuer() string { return i.a.Issuer() }

// SupervisorSystem runs systemctl's stop, start, restart and is-active for
// the hub's and rookery serve's units as requests to `rookery server run`
// on its socket, inside a Docker install's container; daemon-reload does
// nothing there. Everything else runs on Inner.
type SupervisorSystem struct {
	// Socket is the supervisor's socket (default SuperviseSocket).
	Socket string
	Inner  System
}

var supervisedPart = map[string]string{
	HubUnit:   "hub",
	ServeUnit: "serve",
}

// Run implements System.
func (c SupervisorSystem) Run(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	inner := c.Inner
	if inner == nil {
		inner = Exec{}
	}
	sock := c.Socket
	if sock == "" {
		sock = SuperviseSocket
	}
	if name != "systemctl" || len(args) == 0 {
		return inner.Run(ctx, stdin, name, args...)
	}
	if args[0] == "daemon-reload" {
		return nil, nil
	}
	if len(args) != 2 {
		return inner.Run(ctx, stdin, name, args...)
	}
	part, ok := supervisedPart[args[1]]
	if !ok {
		return nil, fmt.Errorf("a Docker install has no unit %s", args[1])
	}
	switch args[0] {
	case "stop", "start", "restart":
		_, err := supervise.Call(ctx, sock, args[0], part)
		return nil, err
	case "is-active":
		parts, err := supervise.Call(ctx, sock, supervise.OpStatus, "")
		if err != nil {
			return nil, err
		}
		for _, p := range parts {
			if p.Name == part && p.Running {
				return []byte("active\n"), nil
			}
		}
		return []byte("inactive\n"), fmt.Errorf("%s is not running", part)
	}
	return inner.Run(ctx, stdin, name, args...)
}

// partComponents are the parts `rookery server run` keeps, with their
// restarts, for the server's status inside its container; none when the
// supervisor doesn't answer (rookery.setup.docker.docker_status).
func partComponents(ctx context.Context) []Component {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	parts, err := supervise.Call(ctx, SuperviseSocket, supervise.OpStatus, "")
	if err != nil {
		return nil
	}
	out := make([]Component, 0, len(parts))
	for _, p := range parts {
		c := Component{Name: "part " + p.Name, State: "running", OK: p.Running, Detail: fmt.Sprintf("%d restart(s)", p.Restarts)}
		switch {
		case p.Held:
			c.State, c.Fix = "stopped", "rookery server run --restart "+p.Name+" (in the container) starts it"
		case !p.Running:
			c.State, c.Fix = "starting again", "docker compose logs --tail 50 "+DockerService
		}
		if p.LastError != "" && p.Restarts > 0 {
			c.Detail += ", last stop: " + p.LastError
		}
		out = append(out, c)
	}
	return out
}

// DockerStatus shows the project's containers, the image's version and the
// server's own status from inside its container: the parts, the version
// that runs, the endpoints and the desktop link
// (rookery.setup.docker.docker_status).
func DockerStatus(ctx context.Context, sys System, dir string) (*ServerStatus, error) {
	project := DockerProject(dir)
	if _, err := os.Stat(project); err != nil {
		return nil, fmt.Errorf("%s is not a Docker project: %w", dir, err)
	}
	if sys == nil {
		sys = Exec{}
	}
	s := &ServerStatus{Installed: true}
	out, err := sys.Run(ctx, nil, "docker", "compose", "-f", project, "ps", "-a", "--format", "json")
	if err != nil {
		return nil, fmt.Errorf("reading the project's services: %w", err)
	}
	entries, err := parseComposePS(out)
	if err != nil {
		return nil, err
	}
	byService := map[string]composePS{}
	for _, e := range entries {
		byService[e.service] = e
	}
	server := DockerService
	services := []string{DockerService}
	if composeHasService(project, "host") {
		services = append(services, "host")
	}
	for _, name := range services {
		e, ok := byService[name]
		c := Component{Name: name, State: "missing"}
		if ok {
			c.State, c.Detail = e.state, e.status
			if e.health != "" {
				c.Detail = e.health
			}
			c.OK = e.state == "running" && (e.health == "" || e.health == "healthy" || e.health == "starting")
		}
		if !c.OK {
			c.Fix = fmt.Sprintf("docker compose -f %s logs --tail 50 %s", project, name)
		}
		s.Components = append(s.Components, c)
	}
	image := Component{Name: "image", State: "missing", Fix: "rookery server upgrade --docker " + dir + " --image"}
	if b, err := os.ReadFile(project); err == nil {
		if tag := RookeryImageTag(string(b)); tag != "" {
			image.State, image.OK, image.Detail = "release", true, DockerImageRepo+":"+tag
			image.Fix = ""
		}
	}
	s.Components = append(s.Components, image)
	if c, ok := dockerNames(ctx, project); ok {
		s.Components = append(s.Components, c)
	}
	out, err = sys.Run(ctx, nil, "docker", "compose", "-f", project, "exec", "-T", server, "rookery", "server", "status", "--json")
	var inner ServerStatus
	if e := json.Unmarshal(bytes.TrimSpace(out), &inner); e != nil {
		detail := strings.TrimSpace(string(out))
		if detail == "" && err != nil {
			detail = err.Error()
		}
		s.Components = append(s.Components, Component{Name: "rookery serve", State: "unknown", Detail: detail,
			Fix: fmt.Sprintf("docker compose -f %s logs --tail 50 %s", project, server)})
	} else {
		s.Components = append(s.Components, inner.Components...)
		s.Endpoints, s.Serve, s.DesktopLink = inner.Endpoints, inner.Serve, inner.DesktopLink
	}
	return s, nil
}

// lookupName resolves a name as this machine's clients do; tests replace
// it.
var lookupName = net.DefaultResolver.LookupHost

// dockerNames checks that the hub's and the sign-in's names resolve on this
// machine to the address the project publishes its edge on, as a client
// here resolves them: answers that a resolver drops, as a router's DNS
// rebinding protection does for sslip.io, make the server unreachable
// though it answers inside its container. It answers false for
// a project it can't read the names of.
func dockerNames(ctx context.Context, project string) (Component, bool) {
	doc, err := readComposeFile(project)
	if err != nil {
		return Component{}, false
	}
	svc, ok := doc.Services[DockerService]
	if !ok {
		return Component{}, false
	}
	var names []string
	for _, a := range svc.Networks["default"].Aliases {
		if a != "hub" {
			names = append(names, a)
		}
	}
	edge := ""
	for _, p := range svc.Ports {
		if host, ok := strings.CutSuffix(p, ":443:443/tcp"); ok {
			edge = strings.Trim(host, "[]")
		}
	}
	if len(names) == 0 || edge == "" {
		return Component{}, false
	}
	anyAddr := net.ParseIP(edge) != nil && net.ParseIP(edge).IsUnspecified()
	c := Component{Name: "names", State: "resolving", OK: true, Detail: strings.Join(names, ", ") + " on this machine"}
	for _, n := range names {
		lctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		addrs, err := lookupName(lctx, n)
		cancel()
		switch {
		case err != nil || len(addrs) == 0:
			c.State, c.OK = "unresolved", false
			c.Detail = fmt.Sprintf("%s does not resolve on this machine", n)
		case !anyAddr && !containsIP(addrs, edge):
			c.State, c.OK = "elsewhere", false
			c.Detail = fmt.Sprintf("%s resolves to %s, not the edge at %s", n, strings.Join(addrs, ", "), edge)
		default:
			continue
		}
		c.Fix = "a resolver may drop answers for private addresses (a router's DNS rebinding protection does for sslip.io): install again with --domain localhost on 127.0.0.1, or --domain with names your DNS serves, or add the names to the hosts file"
		break
	}
	return c, true
}

func containsIP(addrs []string, ip string) bool {
	want := net.ParseIP(ip)
	for _, a := range addrs {
		if got := net.ParseIP(a); got != nil && got.Equal(want) {
			return true
		}
	}
	return false
}

// composePS is one service of `docker compose ps --format json`.
type composePS struct {
	service, state, health, status string
}

// parseComposePS reads Compose's JSON, which is an array in some versions
// and one object per line in others.
func parseComposePS(b []byte) ([]composePS, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, nil
	}
	objects := [][]byte{}
	if b[0] == '[' {
		var raw []json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			return nil, fmt.Errorf("docker compose ps: %w", err)
		}
		for _, r := range raw {
			objects = append(objects, r)
		}
	} else {
		for _, line := range bytes.Split(b, []byte("\n")) {
			if len(bytes.TrimSpace(line)) > 0 {
				objects = append(objects, line)
			}
		}
	}
	var out []composePS
	for _, obj := range objects {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(obj, &m); err != nil {
			return nil, fmt.Errorf("docker compose ps: %w", err)
		}
		out = append(out, composePS{service: jsonField(m, "Service"), state: jsonField(m, "State"),
			health: jsonField(m, "Health"), status: jsonField(m, "Status")})
	}
	return out, nil
}

// jsonField reads a string field by its name, whatever its case.
func jsonField(m map[string]json.RawMessage, name string) string {
	for k, v := range m {
		if !strings.EqualFold(k, name) {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
	}
	return ""
}

// composeHasService reports whether a Compose file has a service.
func composeHasService(path, name string) bool {
	doc, err := readComposeFile(path)
	if err != nil {
		return false
	}
	_, ok := doc.Services[name]
	return ok
}

// composeFile is what Rookery reads of a Compose file.
type composeFile struct {
	Name     string `yaml:"name"`
	Services map[string]struct {
		Image    string   `yaml:"image"`
		Command  []string `yaml:"command"`
		Ports    []string `yaml:"ports"`
		Networks map[string]struct {
			Aliases []string `yaml:"aliases"`
		} `yaml:"networks"`
	} `yaml:"services"`
}

func readComposeFile(path string) (*composeFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc composeFile
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &doc, nil
}

// Compose renders the Docker project.
func Compose(c DockerCompose) (string, error) {
	if c.Name == "" {
		c.Name = dockerProjectName("")
	}
	var b strings.Builder
	// JSON arrays are also YAML sequences. Keep both engine paths identical.
	profile := machineimage.DockerProfile()
	caps, _ := json.Marshal(profile.CapAdd)
	security, _ := json.Marshal(profile.SecurityOpt)
	boot, _ := json.Marshal(profile.Cmd)
	if err := dockerComposeTemplate.Execute(&b, struct {
		DockerCompose
		Caps, Security, Boot string
	}{c, string(caps), string(security), string(boot)}); err != nil {
		return "", err
	}
	return b.String(), nil
}

// rookeryImageRE matches a Rookery server image's tag. The machine image is
// a different repository (it has -machine after rookery), so it is not
// matched.
var rookeryImageRE = regexp.MustCompile(regexp.QuoteMeta(DockerImageRepo+":") + `[^\s"',]+`)

// RewriteRookeryImage points every Rookery server image in a Compose file
// at tag. The machine image is a different repository, so it is left as
// it is.
func RewriteRookeryImage(compose, tag string) string {
	return rookeryImageRE.ReplaceAllString(compose, DockerImageRepo+":"+tag)
}

// RookeryImageTag is the tag of the first Rookery server image in a
// Compose file, "" when there is none.
func RookeryImageTag(compose string) string {
	m := rookeryImageRE.FindString(compose)
	return strings.TrimPrefix(m, DockerImageRepo+":")
}

// runDocker runs one docker command for the project helpers.
func runDocker(ctx context.Context, sys System, args ...string) error {
	_, err := sys.Run(ctx, nil, "docker", args...)
	return err
}

// DockerBackup runs the server's backup inside the project's container and
// copies the archive out. out defaults to a backup name in the project
// folder (rookery.setup.docker.docker_backup).
func DockerBackup(ctx context.Context, sys System, dir, out string) error {
	if sys == nil {
		sys = Exec{}
	}
	project := DockerProject(dir)
	name := "backup-" + randHex(6) + ".tar.gz"
	inside := filepath.Join(config.DataDir, name)
	if out == "" {
		out = filepath.Join(dir, "rookery-backup-"+time.Now().UTC().Format("20060102T150405Z")+".tar.gz")
	}
	if _, err := os.Stat(out); err == nil {
		return fmt.Errorf("%s exists: a backup is never written over a file; name another", out)
	}
	args := []string{"compose", "-f", project, "exec", "-T", DockerService, "rookery", "server", "backup", "--local", "--out", inside}
	if err := runDocker(ctx, sys, args...); err != nil {
		return fmt.Errorf("backing the server up in its container: %w", err)
	}
	defer func() {
		_ = runDocker(ctx, sys, "compose", "-f", project, "exec", "-T", DockerService, "rm", "-f", inside)
	}()
	if err := runDocker(ctx, sys, "compose", "-f", project, "cp", DockerService+":"+inside, out); err != nil {
		return fmt.Errorf("copying the backup out: %w", err)
	}
	return nil
}

// DockerRestore restores an archive on a Docker project: it copies the
// archive into the server's container and runs the server's restore there,
// with the supervisor stopping rookery serve and starting it and the hub
// again on what the archive brought.
func DockerRestore(ctx context.Context, sys System, dir, archive string, force, keepAddress bool) error {
	if sys == nil {
		sys = Exec{}
	}
	project := DockerProject(dir)
	if _, err := os.Stat(archive); err != nil {
		return fmt.Errorf("the archive: %w", err)
	}
	if _, err := os.Stat(project); err != nil {
		return fmt.Errorf("%s is not a Docker project: %w", dir, err)
	}
	name := "restore-" + randHex(6) + ".tar.gz"
	inside := filepath.Join(config.DataDir, name)
	if err := runLong(ctx, sys, nil, io.Discard, "docker", "compose", "-f", project, "cp", archive, DockerService+":"+inside); err != nil {
		return fmt.Errorf("copying the archive in: %w", err)
	}
	defer func() {
		_ = runDocker(ctx, sys, "compose", "-f", project, "exec", "-T", DockerService, "rm", "-f", inside)
	}()
	args := []string{"compose", "-f", project, "exec", "-T", DockerService, "rookery", "server", "restore", inside, "--supervised"}
	if force {
		args = append(args, "--force")
	}
	if keepAddress {
		args = append(args, "--keep-address")
	}
	if err := runLong(ctx, sys, nil, io.Discard, "docker", args...); err != nil {
		return fmt.Errorf("restoring the backup in its container: %w", err)
	}
	return nil
}

// DockerHealthTimeout bounds waiting for a recreated container's server.
var DockerHealthTimeout = 3 * time.Minute

// dockerServeHealthy asks the server in the project's container for its
// status: rookery serve answers, runs version when one is given, and holds
// its hub link.
func dockerServeHealthy(ctx context.Context, sys System, project, version string) error {
	out, err := sys.Run(ctx, nil, "docker", "compose", "-f", project, "exec", "-T", DockerService, "rookery", "server", "status", "--json")
	var st ServerStatus
	if e := json.Unmarshal(bytes.TrimSpace(out), &st); e != nil {
		if err != nil {
			return fmt.Errorf("the server's status: %w", err)
		}
		return fmt.Errorf("the server's status: %w", e)
	}
	switch {
	case st.Serve == nil:
		return errors.New("rookery serve does not answer yet")
	case version != "" && strings.TrimPrefix(st.Serve.Version, "v") != strings.TrimPrefix(version, "v"):
		return fmt.Errorf("rookery serve runs %s", st.Serve.Version)
	case !st.Serve.Linked:
		return errors.New("rookery serve is not linked to the hub yet")
	}
	return nil
}

// DockerImageOptions is one `server upgrade --docker DIR --image`.
type DockerImageOptions struct {
	Dir string
	// To is the release to move to; "" is the release the server runs.
	To     string
	System System
	Out    io.Writer
	// HealthTimeout and HealthEvery bound the wait for the server on the
	// new image (default DockerHealthTimeout and 2 s).
	HealthTimeout, HealthEvery time.Duration
}

// UpgradeDockerImage moves the project's image to a release: it pulls the
// image, recreates the server's container on it, and returns to the
// previous image when the server doesn't come up healthy
// (rookery.setup.docker.docker_image_moved).
func UpgradeDockerImage(ctx context.Context, o DockerImageOptions) error {
	if o.System == nil {
		o.System = Exec{}
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.HealthTimeout == 0 {
		o.HealthTimeout = DockerHealthTimeout
	}
	if o.HealthEvery == 0 {
		o.HealthEvery = 2 * time.Second
	}
	project := DockerProject(o.Dir)
	current, err := os.ReadFile(project)
	if err != nil {
		return fmt.Errorf("%s is not a Docker project: %w", o.Dir, err)
	}
	to := strings.TrimPrefix(o.To, "v")
	if to == "" {
		out, err := o.System.Run(ctx, nil, "docker", "compose", "-f", project, "exec", "-T", DockerService, "rookery", "server", "status", "--json")
		var st ServerStatus
		if e := json.Unmarshal(bytes.TrimSpace(out), &st); e != nil || st.Serve == nil {
			return fmt.Errorf("the release the server runs is not known (%v); name one with --to", err)
		}
		to = strings.TrimPrefix(st.Serve.Version, "v")
	}
	if !release.ValidTag("v" + to) {
		return fmt.Errorf("%q is not a release's version, such as 0.9.1", to)
	}
	from := RookeryImageTag(string(current))
	if from == to {
		fmt.Fprintf(o.Out, "The project's image is %s already.\n", to)
		return nil
	}
	image := DockerImageRepo + ":" + to
	if err := runLong(ctx, o.System, nil, o.Out, "docker", "pull", image); err != nil {
		return pullError{image, err}
	}
	previous := project + ".previous"
	if err := config.WriteFile(previous, current, 0o600); err != nil {
		return fmt.Errorf("keeping the project: %w", err)
	}
	if err := config.WriteFile(project, []byte(RewriteRookeryImage(string(current), to)), 0o600); err != nil {
		return err
	}
	up := func() error { return runDocker(ctx, o.System, "compose", "-f", project, "up", "-d", DockerService) }
	fmt.Fprintf(o.Out, "Recreating the server's container on %s.\n", image)
	cause := ""
	if err := up(); err != nil {
		cause = err.Error()
	} else if err := WaitDockerServe(ctx, o.System, project, to, o.HealthTimeout, o.HealthEvery); err != nil {
		cause = err.Error()
	}
	if cause == "" {
		_ = os.Remove(previous)
		fmt.Fprintf(o.Out, "The project runs %s.\n", image)
		return nil
	}
	fmt.Fprintf(o.Out, "The server did not come up on %s: %s\nReturning to %s.\n", to, cause, from)
	if err := config.WriteFile(project, current, 0o600); err != nil {
		return fmt.Errorf("%s; and putting the project back failed: %w (it is kept as %s)", cause, err, previous)
	}
	if err := up(); err != nil {
		return fmt.Errorf("%s; and recreating the container on %s failed: %w", cause, from, err)
	}
	_ = os.Remove(previous)
	return fmt.Errorf("the server did not come up on %s (%s); the project runs %s again", to, cause, from)
}

// DockerUninstallOptions is one `server uninstall --docker DIR`.
type DockerUninstallOptions struct {
	Dir string
	// Purge removes the volumes and the folder too, after a confirmation
	// that names them; Yes gives it.
	Purge, Yes bool
	System     System
	In         io.Reader
	Out        io.Writer
}

// UninstallDocker stops and removes the project's containers and network,
// keeping its volumes and folder, so that an install into the folder finds
// the server as it was; with Purge, after a confirmation, it removes them
// too (rookery.setup.docker.docker_uninstall).
func UninstallDocker(ctx context.Context, o DockerUninstallOptions) error {
	if o.System == nil {
		o.System = Exec{}
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	project := DockerProject(o.Dir)
	if _, err := os.Stat(project); err != nil {
		return fmt.Errorf("%s is not a Docker project: %w", o.Dir, err)
	}
	fmt.Fprintf(o.Out, "To keep a backup first: rookery server backup --docker %s\n", o.Dir)
	if o.Purge {
		volumes := []string{"etc", "state"}
		if composeHasService(project, "postgres") {
			volumes = append(volumes, "postgres")
		}
		if composeHasService(project, "host") {
			volumes = append(volumes, "host-etc", "host-state", "host-docker", "host-containerd")
		}
		name := dockerProjectName(project)
		for i, v := range volumes {
			volumes[i] = name + "_" + v
		}
		fmt.Fprintf(o.Out, "This removes the server for good: the volumes %s and the folder %s.\n", strings.Join(volumes, ", "), o.Dir)
		if err := confirmPurge(o.Yes, o.In, o.Out, "pass --yes to remove the volumes and the folder"); err != nil {
			return err
		}
	}
	args := []string{"compose", "-f", project, "down", "--remove-orphans"}
	if o.Purge {
		args = append(args, "--volumes")
	}
	if err := runLong(ctx, o.System, nil, o.Out, "docker", args...); err != nil {
		return fmt.Errorf("removing the project's containers: %w", err)
	}
	if !o.Purge {
		fmt.Fprintf(o.Out, "The containers and network are gone; the volumes and %s are kept, and `rookery server install --docker --dir %s` brings the server back.\n", o.Dir, o.Dir)
		return nil
	}
	if err := os.RemoveAll(o.Dir); err != nil {
		return fmt.Errorf("removing %s: %w", o.Dir, err)
	}
	fmt.Fprintln(o.Out, "The server, its volumes and its folder are gone.")
	return nil
}

// WaitDockerServe waits until the server in the project's container is
// healthy: rookery serve answers, runs version when one is given, and
// holds its hub link.
func WaitDockerServe(ctx context.Context, sys System, project, version string, timeout, every time.Duration) error {
	return poll(ctx, "the server in its container", timeout, every, func(ctx context.Context) error {
		return dockerServeHealthy(ctx, sys, project, version)
	})
}
