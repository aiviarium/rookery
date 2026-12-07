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
	"runtime"
	"strconv"
	"strings"
	"text/template"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/release"
)

// Docker mode (spec: rookery.setup.docker_install): the server runs as a
// Compose project of published images on a machine that has only Docker.
// The mesh container's network namespace is the host: hub, serve and caddy
// join it, and every secret lives in the state volume where it lives on a
// host.
const (
	// DockerImageRepo is where the release publishes the server image.
	DockerImageRepo = "ghcr.io/aiviarium/rookery"
	// DockerMachineImageRepo is where it publishes the machine image,
	// beside the one machine/image/build.sh makes.
	DockerMachineImageRepo = "ghcr.io/aiviarium/rookery-machine"
	// DockerProjectName names the Compose project.
	DockerProjectName = "rookery"
	// DockerEdgePort is the hub's edge port inside the mesh container's
	// network namespace, which the project publishes at the public hub
	// port.
	DockerEdgePort = 7444

	dockerCompose = "compose.yaml"
)

// DockerCredentialFiles are the files in the etc directory, by their path
// there, that a Docker project's services read at start and that its first
// install makes: the identity provider's machine key and the login client's
// token. A backup takes them along, since a restored identity database
// knows only the ones it was made with.
var DockerCredentialFiles = []string{
	"login-client.pat",
	"zitadel-setup-key.json",
}

// DockerStepTimeout bounds one long step: an image pull, a setup stage, or
// a restore.
const DockerStepTimeout = 10 * time.Minute

// DockerTag is the image tag of this build: its release version, or
// dev-<commit12> for a build that is not a release.
func DockerTag(version, commit string) string {
	if release.ValidTag(version) {
		return strings.TrimPrefix(version, "v")
	}
	if commit == "" {
		return "dev"
	}
	if len(commit) > 12 {
		commit = commit[:12]
	}
	return "dev-" + commit
}

// DockerDir is the default project folder: ~/.rookery/docker, or
// %USERPROFILE%\.rookery\docker on Windows.
func DockerDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("your home folder, for --dir: %w", err)
	}
	return filepath.Join(home, ".rookery", "docker"), nil
}

// DockerCompose is what the Compose template needs. Ports is made by
// dockerPorts, and the project holds no secret.
type DockerCompose struct {
	Tag          string
	HubName      string
	IdentityName string
	// Address is the server's own address. The mesh container's
	// namespace is the host, so it holds the address on its loopback and
	// the local host container reaches the lighthouse there.
	Address   string
	Ports     []string
	LocalHost bool
}

// addressPrefix is an address as an interface prefix: /32 for IPv4 and
// /128 for IPv6.
func addressPrefix(address string) string {
	if ip := net.ParseIP(address); ip != nil && ip.To4() == nil {
		return address + "/128"
	}
	return address + "/32"
}

// dockerPorts are the published ports: Nebula's UDP port on every
// address, and the edge's HTTPS and hub ports on edge.
func dockerPorts(edge string, hubPort int) []string {
	edgePort := strconv.Itoa(hubPort) + ":" + strconv.Itoa(DockerEdgePort)
	return []string{
		net.JoinHostPort("0.0.0.0", "4242:4242/udp"),
		net.JoinHostPort(edge, "443:443/tcp"),
		net.JoinHostPort(edge, edgePort+"/tcp"),
		net.JoinHostPort(edge, edgePort+"/udp"),
	}
}

// dockerComposeTemplate writes the project the design lists: postgres,
// zitadel, login, caddy, hub, serve, mesh, a one-off setup service, the
// upgrader, and a host beside it with --local-host.
var dockerComposeTemplate = template.Must(template.New("compose").Parse(`name: ` + DockerProjectName + `
services:
  postgres:
    image: ` + PostgresImage + `
    restart: unless-stopped
    environment:
      PGDATA: ` + config.DataDir + `/postgres
      POSTGRES_PASSWORD_FILE: ` + config.SecretsDir(config.DataDir) + `/postgres-password
    volumes:
      - state:` + config.DataDir + `
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U postgres"]
      interval: 5s
      timeout: 5s
      retries: 30
  zitadel:
    image: ` + ZitadelImage + `
    restart: unless-stopped
    user: "0"
    command: ["start-from-init", "--masterkeyFile", "` + filepath.Join(config.SecretsDir(config.DataDir), masterkeyFile) + `", "--config", "` + filepath.Join(config.SecretsDir(config.DataDir), zitadelConfigFile) + `", "--steps", "` + filepath.Join(config.SecretsDir(config.DataDir), zitadelStepsFile) + `"]
    environment:
      ZITADEL_PORT: "8080"
      ZITADEL_TLS_ENABLED: "false"
      ZITADEL_EXTERNALDOMAIN: "{{.IdentityName}}"
      ZITADEL_EXTERNALPORT: "443"
      ZITADEL_EXTERNALSECURE: "true"
      ZITADEL_FIRSTINSTANCE_ORG_NAME: Instance
      ZITADEL_FIRSTINSTANCE_ORG_HUMAN_USERNAME: iam-admin
      ZITADEL_FIRSTINSTANCE_ORG_HUMAN_PASSWORDCHANGEREQUIRED: "false"
      ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_USERNAME: rookery-setup
      ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_NAME: Rookery setup
      ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINEKEY_TYPE: "1"
      ZITADEL_FIRSTINSTANCE_MACHINEKEYPATH: /zitadel/bootstrap/zitadel-setup-key.json
      ZITADEL_FIRSTINSTANCE_LOGINCLIENTPATPATH: /zitadel/bootstrap/login-client.pat
      ZITADEL_FIRSTINSTANCE_ORG_LOGINCLIENT_MACHINE_USERNAME: login-client
      ZITADEL_FIRSTINSTANCE_ORG_LOGINCLIENT_MACHINE_NAME: Login client
      ZITADEL_FIRSTINSTANCE_ORG_LOGINCLIENT_PAT_EXPIRATIONDATE: "2099-01-01T00:00:00Z"
      ZITADEL_DEFAULTINSTANCE_FEATURES_LOGINV2_REQUIRED: "true"
      ZITADEL_DEFAULTINSTANCE_FEATURES_LOGINV2_BASEURI: "https://{{.IdentityName}}/ui/v2/login/"
      ZITADEL_OIDC_DEFAULTLOGINURLV2: "https://{{.IdentityName}}/ui/v2/login/login?authRequest="
      ZITADEL_OIDC_DEFAULTLOGOUTURLV2: "https://{{.IdentityName}}/ui/v2/login/logout?post_logout_redirect="
      ZITADEL_SAML_DEFAULTLOGINURLV2: "https://{{.IdentityName}}/ui/v2/login/login?samlRequest="
    volumes:
      - etc:/zitadel/bootstrap
      - state:` + config.DataDir + `:ro
    depends_on:
      postgres:
        condition: service_healthy
    networks:
      default:
        aliases:
          - ` + ZitadelName + `
  login:
    image: ` + LoginImage + `
    restart: unless-stopped
    user: "0"
    entrypoint: ["/bin/sh", "-c", "set -a && . ` + filepath.Join(config.SecretsDir(config.DataDir), zitadelLoginEnvFile) + ` && set +a && exec /app/entrypoint.sh node apps/login/server.js"]
    environment:
      ZITADEL_API_URL: http://` + ZitadelName + `:8080
      NEXT_PUBLIC_BASE_PATH: /ui/v2/login
      ZITADEL_SERVICE_USER_TOKEN_FILE: ` + config.EtcDir + `/login-client.pat
      CUSTOM_REQUEST_HEADERS: "Host:{{.IdentityName}},X-Forwarded-Proto:https"
    volumes:
      - etc:` + config.EtcDir + `:ro
      - state:` + config.DataDir + `:ro
    depends_on:
      - zitadel
    networks:
      default:
        aliases:
          - ` + LoginName + `
  mesh:
    image: ` + DockerImageRepo + `:{{.Tag}}
    restart: unless-stopped
    entrypoint: ["/bin/sh", "-c"]
    command: ["ip addr replace {{.Address}} dev lo && exec rookery mesh daemon --config ` + filepath.Join(config.MeshDir, nebcfg.FileName) + `"]
    cap_add:
      - NET_ADMIN
    devices:
      - /dev/net/tun
    ports:
{{range .Ports}}      - "{{.}}"
{{end}}    volumes:
      - etc:` + config.EtcDir + `
      - state:` + config.DataDir + `
    networks:
      default:
        aliases:
          - "{{.HubName}}"
          - "{{.IdentityName}}"
  hub:
    image: ` + DockerImageRepo + `:{{.Tag}}
    restart: unless-stopped
    network_mode: service:mesh
    entrypoint: ["/bin/sh", "-c"]
    command: ["rookery hub-config --config ` + config.ServerFile + ` && exec /usr/lib/rookery/sparrow hub -config ` + filepath.Join(config.HubDir(config.DataDir), config.SparrowConfigFile) + ` -addr-file ` + filepath.Join(config.HubDir(config.DataDir), config.AddrsFile) + `"]
    volumes:
      - etc:` + config.EtcDir + `:ro
      - state:` + config.DataDir + `
    depends_on:
      - mesh
  serve:
    image: ` + DockerImageRepo + `:{{.Tag}}
    restart: unless-stopped
    network_mode: service:mesh
    command: ["serve", "--config", "` + config.ServerFile + `"]
    volumes:
      - etc:` + config.EtcDir + `
      - state:` + config.DataDir + `
    tmpfs:
      - /run/rookery
    depends_on:
      - mesh
      - hub
      - caddy
      - zitadel
      - login
  caddy:
    image: ` + ProxyImage + `
    restart: unless-stopped
    network_mode: service:mesh
    command: ["caddy", "run", "--config", "` + config.EtcDir + `/Caddyfile", "--adapter", "caddyfile"]
    volumes:
      - etc:` + config.EtcDir + `:ro
      - state:` + config.DataDir + `:ro
    depends_on:
      - mesh
      - zitadel
      - login
  setup:
    image: ` + DockerImageRepo + `:{{.Tag}}
    profiles:
      - setup
    volumes:
      - etc:` + config.EtcDir + `
      - state:` + config.DataDir + `
  upgrader:
    image: ` + DockerImageRepo + `:{{.Tag}}
    restart: unless-stopped
    command: ["server", "upgrader", "--project", "/project"]
    environment:
      COMPOSE_PROJECT_NAME: ${COMPOSE_PROJECT_NAME:-` + DockerProjectName + `}
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - ./:/project
      - etc:` + config.EtcDir + `
      - state:` + config.DataDir + `
    depends_on:
      - serve
{{if .LocalHost}}  host:
    image: ` + DockerMachineImageRepo + `:{{.Tag}}
    restart: unless-stopped
    privileged: true
    cgroup: private
    hostname: local
    stop_signal: SIGRTMIN+3
    tmpfs:
      - /run
      - /run/lock
    volumes:
      - host-docker:/var/lib/docker
      - host-containerd:/var/lib/containerd
{{end}}volumes:
  state:
  etc:
{{if .LocalHost}}  host-docker:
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
	images = append(images, PostgresImage, ZitadelImage, LoginImage, ProxyImage)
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

// Compose renders the Docker project.
func Compose(c DockerCompose) (string, error) {
	var b strings.Builder
	if err := dockerComposeTemplate.Execute(&b, c); err != nil {
		return "", err
	}
	return b.String(), nil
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
	if a.Overlay != "" {
		args = append(args, "--overlay", a.Overlay)
	}
	if a.NoInvite {
		args = append(args, "--no-invite")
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
		add("--relay is for a Linux host's mesh", "leave out --relay: a Docker project's edge is published on this machine")
	}
	if a.IdentityPort != 0 {
		add("--identity-port is for a Linux host's edge", "leave out --identity-port: a Docker project publishes port 443")
	}
	if a.OIDCIssuer != "" || a.OIDCClient != "" || a.OIDCAudience != "" {
		add("--oidc-issuer, --oidc-client and --oidc-audience are for a Linux host", "leave them out: a Docker project installs Zitadel")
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

// dockerProjectRunning reports whether the project's service runs.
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
	nebulaFix := "Nebula's UDP port is fixed: stop the other Nebula or Rookery server holding it."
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
	check("udp", net.JoinHostPort("0.0.0.0", strconv.Itoa(nebcfg.Port)), nebulaFix)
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
	a.Defaults()
	project := filepath.Join(dir, dockerCompose)
	meshWasRunning := dockerProjectRunning(ctx, o.System, project, "mesh")
	if !meshWasRunning {
		if p := dockerPortProblems(a.EdgeAddress, a.HubPort); len(p) > 0 {
			return p
		}
	}
	tag := DockerTag(o.Version, o.Commit)
	composeText, err := Compose(DockerCompose{Tag: tag, HubName: a.HubName, IdentityName: a.IdentityName,
		Address: addressPrefix(a.Address), Ports: dockerPorts(a.EdgeAddress, a.HubPort), LocalHost: o.LocalHost})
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
		args := []string{"compose", "-f", project, "run", "--rm", "setup", "server", "install", "--inside-docker", "--docker-stage", s}
		args = append(args, dockerSetupArgs(a)...)
		return append(args, "--yes")
	}
	fmt.Fprintln(o.Out, "Running the server's setup: its files.")
	if err := runLong(ctx, o.System, nil, o.Out, "docker", stage(DockerStageFiles)...); err != nil {
		return fmt.Errorf("the setup's files stage: %w", err)
	}
	if err := def("starting Postgres, the mesh, the proxy and Zitadel", "docker", "compose", "-f", project, "up", "-d",
		"postgres", "mesh", "caddy", "zitadel", "login"); err != nil {
		return err
	}
	fmt.Fprintln(o.Out, "Running the server's setup: its configuration.")
	if err := runLong(ctx, o.System, nil, o.Out, "docker", stage(DockerStageConfig)...); err != nil {
		return fmt.Errorf("the setup's config stage: %w", err)
	}
	if err := def("restarting the login pages for their new look", "docker", "compose", "-f", project, "restart", "login"); err != nil {
		return err
	}
	if meshWasRunning {
		// The mesh container is the host the services share: a changed
		// profile only takes effect when it is made again.
		if err := def("recreating the services on the changed mesh", "docker", "compose", "-f", project, "up", "-d", "--force-recreate", "mesh", "caddy", "hub", "serve"); err != nil {
			return err
		}
	}
	if err := def("bringing the services up", "docker", "compose", "-f", project, "up", "-d"); err != nil {
		return err
	}
	caFile := filepath.Join(dir, "ca.pem")
	passwordFile := filepath.Join(dir, "admin-password")
	for _, f := range []struct {
		what, from, to string
	}{
		{"the CA", "serve:" + config.CAFile, caFile},
		{"the admin's password", "serve:" + secretPath(adminPasswordFile), passwordFile},
	} {
		if err := runLong(ctx, o.System, nil, o.Out, "docker", "compose", "-f", project, "cp", f.from, f.to); err != nil {
			return fmt.Errorf("copying %s into the project folder: %w", f.what, err)
		}
		if err := os.Chmod(f.to, 0o600); err != nil {
			return err
		}
	}
	finish := []string{"compose", "-f", project, "exec", "-T", "serve", "rookery", "server", "install", "--inside-docker", "--docker-stage", DockerStageFinish}
	finish = append(finish, dockerSetupArgs(a)...)
	finish = append(finish, "--yes")
	fmt.Fprintln(o.Out, "Finishing the server's setup: the hub, serve and the invite.")
	if err := runLong(ctx, o.System, nil, o.Out, "docker", finish...); err != nil {
		return fmt.Errorf("the setup's finish stage: %w", err)
	}
	nest := ""
	if o.LocalHost {
		if err := joinLocalHost(ctx, o.System, project, a.Address, o.Out); err != nil {
			return fmt.Errorf("adding the local host: %w", err)
		}
		// A failed apply leaves a working server: the install finishes,
		// and says how to apply the host again (rookery.setup.docker_local_nest_failure).
		var err error
		if nest, err = localNest(ctx, o.System, project, o.Out); err != nil {
			nest = "a local host container, joined, but not a nest yet: " + err.Error()
		}
	}
	fmt.Fprintf(o.Out, "\nRookery is installed from %s.\n\n  project %s\n  hub     https://%s\n  ca      %s\n  admin   the password is in %s\n",
		tag, dir, net.JoinHostPort(a.HubName, strconv.Itoa(a.HubPort)), caFile, passwordFile)
	if o.LocalHost {
		fmt.Fprintln(o.Out, "  host    "+nest)
	}
	fmt.Fprintf(o.Out, "\n`rookery server status --docker %s` shows how it runs.\n", dir)
	return nil
}

// joinLocalHost copies the server's binary into the host container, makes
// an invite for it and joins it over exec's standard input, so the token
// is never on a command line.
func joinLocalHost(ctx context.Context, sys System, project, address string, out io.Writer) error {
	run := func(stdin io.Reader, args ...string) ([]byte, error) {
		return sys.Run(ctx, stdin, "docker", append([]string{"compose", "-f", project, "exec", "-T"}, args...)...)
	}
	// The host container is on the project's network, not the host's, so
	// the server's address is not local to it: route the lighthouse
	// through the mesh container, which holds the address in its
	// namespace. A reinstall recreates the mesh container, so the route
	// is replaced each time, joined or not.
	if ip := net.ParseIP(address); ip != nil && !ip.IsLoopback() {
		if b, err := run(nil, "host", "getent", "hosts", "mesh"); err == nil {
			var meshIP string
			for _, f := range strings.Fields(string(b)) {
				if net.ParseIP(f).To4() != nil {
					meshIP = f
					break
				}
			}
			if meshIP != "" {
				if _, err := run(nil, "host", "ip", "route", "replace", address+"/32", "via", meshIP); err != nil {
					return fmt.Errorf("routing %s through the mesh container at %s: %w", address, meshIP, err)
				}
			}
		}
	}
	if _, err := run(nil, "host", "test", "-f", hostd.IdentityFile); err == nil {
		fmt.Fprintln(out, "The local host joined already.")
		return nil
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
		return err
	}
	bin, err := run(nil, "serve", "cat", BinaryPath)
	if err != nil {
		return fmt.Errorf("reading the server's binary: %w", err)
	}
	if _, err := run(bytes.NewReader(bin), "host", "sh", "-c",
		"cat >"+BinaryPath+".new && chmod 0755 "+BinaryPath+".new && mv "+BinaryPath+".new "+BinaryPath); err != nil {
		return fmt.Errorf("putting the binary on the local host: %w", err)
	}
	inviteArgs := []string{"serve", "rookery", "host", "invite", LocalHostName, "--local", "--json", "--type", "nest"}
	for _, f := range LocalNestFeatures {
		inviteArgs = append(inviteArgs, "--feature", f)
	}
	b, err := run(nil, inviteArgs...)
	if err != nil {
		if strings.Contains(err.Error(), "exists") {
			fmt.Fprintf(out, "The local host exists already; it was left as it is.\n")
			return nil
		}
		return fmt.Errorf("inviting the local host: %w", err)
	}
	var inv struct {
		Invite struct {
			Token string `json:"token"`
		} `json:"invite"`
	}
	if err := json.Unmarshal(b, &inv); err != nil || inv.Invite.Token == "" {
		return fmt.Errorf("the local host's invite is not in %s", strings.TrimSpace(string(b)))
	}
	if _, err := run(strings.NewReader(inv.Invite.Token+"\n"), "host", BinaryPath, "host", "join", "-"); err != nil {
		return fmt.Errorf("joining the local host: %w", err)
	}
	fmt.Fprintln(out, "The local host joined.")
	return nil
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
// applied at its current revision is not applied again. It answers what
// the host is now, for the summary.
func localNest(ctx context.Context, sys System, project string, out io.Writer) (string, error) {
	serve := func(args ...string) ([]byte, error) {
		return sys.Run(ctx, nil, "docker", append([]string{"compose", "-f", project, "exec", "-T", "serve", "rookery"}, args...)...)
	}
	again := "docker compose -f " + project + " exec serve rookery apply " + LocalHostName + " --local"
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
	if host.Applied != nil && host.Applied.OK && host.Applied.Revision == host.ProfileRevision {
		return "a local nest, applied, which makes machines with Docker", nil
	}
	fmt.Fprintln(out, "Applying the local host, which installs Docker in its container.")
	if err := runLong(ctx, sys, nil, out, "docker", "compose", "-f", project, "exec", "-T", "serve", "rookery", "apply", LocalHostName, "--local"); err != nil {
		fmt.Fprintf(out, "The local host's apply failed: %v\nThe server works; apply the host again with: %s\n", err, again)
		return "", fmt.Errorf("its apply failed; apply it again with: %s", again)
	}
	return "a local nest, applied, which makes machines with Docker", nil
}

// setupKeyPath is Zitadel's setup key: the file its container writes into
// the etc volume, which the setup shares.
func (i *Installer) setupKeyPath() string {
	if i.o.InsideDocker {
		return filepath.Join(config.EtcDir, setupKeyFile)
	}
	return secretPath(setupKeyFile)
}

// networkConfig is where the services listen and how they are named. In
// Docker the mesh container's namespace is the host, so the answers give
// it unchanged.
func (i *Installer) networkConfig() network { return i.a.Network() }

// issuer is the identity provider's issuer.
func (i *Installer) issuer() string { return i.a.Issuer() }

// ComposeSystem runs systemctl's stop, start, restart and is-active for
// Rookery's units as Compose commands on the project's services.
type ComposeSystem struct {
	Project string
	Inner   System
}

var composeServiceForUnit = map[string]string{
	HubUnit:   "hub",
	ServeUnit: "serve",
	MeshUnit:  "mesh",
}

// Run implements System.
func (c ComposeSystem) Run(ctx context.Context, stdin io.Reader, name string, args ...string) ([]byte, error) {
	inner := c.Inner
	if inner == nil {
		inner = Exec{}
	}
	service, mapped := "", false
	if name == "systemctl" && len(args) == 2 {
		service, mapped = composeServiceForUnit[args[1]]
	}
	if !mapped {
		return inner.Run(ctx, stdin, name, args...)
	}
	compose := func(verb ...string) ([]byte, error) {
		return inner.Run(ctx, nil, "docker", append([]string{"compose", "-f", c.Project}, verb...)...)
	}
	switch args[0] {
	case "stop":
		return compose("stop", service)
	case "start":
		return compose("up", "-d", service)
	case "restart":
		return compose("restart", service)
	case "is-active":
		out, err := compose("ps", "-q", "--status", "running", service)
		if err != nil {
			return out, err
		}
		if strings.TrimSpace(string(out)) == "" {
			return out, fmt.Errorf("%s is not running", service)
		}
		return []byte("active\n"), nil
	}
	return inner.Run(ctx, stdin, name, args...)
}

// DockerStatus shows the project's services and the server's own status
// from inside its serve service.
func DockerStatus(ctx context.Context, sys System, dir string) (*ServerStatus, error) {
	project := filepath.Join(dir, dockerCompose)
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
	services := []string{"postgres", "zitadel", "login", "mesh", "hub", "serve", "caddy", "upgrader"}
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
			c.OK = e.state == "running" && (e.health == "" || e.health == "healthy")
		}
		if !c.OK {
			c.Fix = fmt.Sprintf("docker compose -f %s logs --tail 50 %s", project, name)
		}
		s.Components = append(s.Components, c)
	}
	out, err = sys.Run(ctx, nil, "docker", "compose", "-f", project, "exec", "-T", "serve", "rookery", "server", "status", "--json")
	var inner ServerStatus
	if e := json.Unmarshal(bytes.TrimSpace(out), &inner); e != nil {
		detail := strings.TrimSpace(string(out))
		if detail == "" && err != nil {
			detail = err.Error()
		}
		s.Components = append(s.Components, Component{Name: "rookery serve", State: "unknown", Detail: detail,
			Fix: fmt.Sprintf("docker compose -f %s logs --tail 50 serve", project)})
	} else {
		s.Components = append(s.Components, inner.Components...)
		s.Endpoints, s.Serve, s.DesktopLink = inner.Endpoints, inner.Serve, inner.DesktopLink
	}
	return s, nil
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
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var doc struct {
		Services map[string]any `yaml:"services"`
	}
	if yaml.Unmarshal(b, &doc) != nil {
		return false
	}
	_, ok := doc.Services[name]
	return ok
}

// ComposeDirHost is the project folder as Compose sees it on the host.
func ComposeDirHost(dir string) string {
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(dir, `\`, "/")
	}
	return dir
}

// runDocker runs one docker command for the project helpers.
func runDocker(ctx context.Context, sys System, args ...string) error {
	_, err := sys.Run(ctx, nil, "docker", args...)
	return err
}

// DockerBackup runs the server's backup inside the project's serve
// service and copies the archive out. out defaults to a backup name in
// the project folder.
func DockerBackup(ctx context.Context, sys System, dir, out string) error {
	if sys == nil {
		sys = Exec{}
	}
	project := filepath.Join(dir, dockerCompose)
	name := "backup-" + randHex(6) + ".tar.gz"
	inside := filepath.Join(config.DataDir, name)
	if out == "" {
		out = filepath.Join(dir, "rookery-backup-"+time.Now().UTC().Format("20060102T150405Z")+".tar.gz")
	}
	if _, err := os.Stat(out); err == nil {
		return fmt.Errorf("%s exists: a backup is never written over a file; name another", out)
	}
	args := []string{"compose", "-f", project, "exec", "-T", "serve", "rookery", "server", "backup", "--local", "--out", inside}
	if err := runDocker(ctx, sys, args...); err != nil {
		return fmt.Errorf("backing the server up in its container: %w", err)
	}
	defer func() { _ = runDocker(ctx, sys, "compose", "-f", project, "exec", "-T", "serve", "rm", "-f", inside) }()
	if err := runDocker(ctx, sys, "compose", "-f", project, "cp", "serve:"+inside, out); err != nil {
		return fmt.Errorf("copying the backup out: %w", err)
	}
	return nil
}

// DockerRestore restores an archive on a Docker project: it copies the
// archive into the upgrader, which runs the server's restore against the
// project's Compose file, then restarts the services the database feeds.
func DockerRestore(ctx context.Context, sys System, dir, archive string, force, keepAddress bool, offlineCA string) error {
	if sys == nil {
		sys = Exec{}
	}
	project := filepath.Join(dir, dockerCompose)
	if _, err := os.Stat(archive); err != nil {
		return fmt.Errorf("the archive: %w", err)
	}
	if _, err := os.Stat(project); err != nil {
		return fmt.Errorf("%s is not a Docker project: %w", dir, err)
	}
	name := "restore-" + randHex(6) + ".tar.gz"
	inside := filepath.Join(config.DataDir, name)
	if err := runLong(ctx, sys, nil, io.Discard, "docker", "compose", "-f", project, "cp", archive, "upgrader:"+inside); err != nil {
		return fmt.Errorf("copying the archive in: %w", err)
	}
	defer func() {
		_ = runDocker(ctx, sys, "compose", "-f", project, "exec", "-T", "upgrader", "rm", "-f", inside)
	}()
	args := []string{"compose", "-f", project, "exec", "-T", "upgrader", "rookery", "server", "restore", inside,
		"--compose", "/project/" + dockerCompose}
	if force {
		args = append(args, "--force")
	}
	if keepAddress {
		args = append(args, "--keep-address")
	}
	if offlineCA != "" {
		// The key is copied in beside the archive, and read there.
		key := filepath.Join(config.DataDir, "restore-offline-ca.key")
		if err := runDocker(ctx, sys, "compose", "-f", project, "cp", offlineCA, "upgrader:"+key); err != nil {
			return fmt.Errorf("copying the offline CA's key in: %w", err)
		}
		defer func() { _ = runDocker(ctx, sys, "compose", "-f", project, "exec", "-T", "upgrader", "rm", "-f", key) }()
		args = append(args, "--offline-ca", key)
	}
	if err := runLong(ctx, sys, nil, io.Discard, "docker", args...); err != nil {
		return fmt.Errorf("restoring the backup in its container: %w", err)
	}
	if err := runDocker(ctx, sys, "compose", "-f", project, "restart", "zitadel", "login", "hub"); err != nil {
		return fmt.Errorf("restarting the services after the restore: %w", err)
	}
	return nil
}
