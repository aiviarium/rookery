package install

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/release"
)

// Docker mode (spec: rookery.setup.docker_install): the server runs as a
// Compose project of published images on a machine that has only Docker.
// The host's CLI writes the project and its secrets, starts the setup
// inside the server's own container, and leaves everything else to
// Compose.
const (
	// DockerImageRepo is where the release publishes the server image.
	DockerImageRepo = "ghcr.io/aiviarium/rookery"
	// DockerMachineImageRepo is where it publishes the machine image,
	// beside the one machine/image/build.sh makes.
	DockerMachineImageRepo = "ghcr.io/aiviarium/rookery-machine"
	// DockerProjectName names the Compose project.
	DockerProjectName = "rookery"
	// LocalHostInvite is the invite the local-host container joins with,
	// in the volume serve writes and host reads.
	LocalHostInvite = "local-host.invite"

	dockerSecretsDir = "secrets"
	dockerCompose    = "compose.yaml"
)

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

// DockerCompose is what the Compose template needs. It holds no secret:
// the secrets are files beside the project.
type DockerCompose struct {
	Tag          string
	HubName      string
	IdentityName string
	IdentityPort int
	LocalHost    bool
}

// dockerComposeTemplate writes the project the design lists: postgres,
// zitadel, login, caddy, hub, serve, mesh, upgrader, and a host beside it
// with --local-host.
var dockerComposeTemplate = template.Must(template.New("compose").Parse(`name: ` + DockerProjectName + `
services:
  postgres:
    image: ` + PostgresImage + `
    restart: unless-stopped
    environment:
      PGDATA: /var/lib/rookery/postgres
      POSTGRES_PASSWORD_FILE: /run/secrets/postgres-password
    volumes:
      - state:/var/lib/rookery
    secrets:
      - postgres-password
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U postgres"]
      interval: 5s
      timeout: 5s
      retries: 30
  zitadel:
    image: ` + ZitadelImage + `
    restart: unless-stopped
    command: ["start-from-init", "--masterkeyFile", "/run/secrets/zitadel-masterkey", "--config", "/etc/rookery/zitadel.yaml", "--steps", "/etc/rookery/zitadel-steps.yaml"]
    environment:
      ZITADEL_PORT: "8080"
      ZITADEL_TLS_ENABLED: "false"
      ZITADEL_EXTERNALDOMAIN: "{{.IdentityName}}"
      ZITADEL_EXTERNALPORT: "{{.IdentityPort}}"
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
      - etc:/etc/rookery
      - etc:/zitadel/bootstrap
    secrets:
      - postgres-password
      - postgres-zitadel-password
      - zitadel-masterkey
    depends_on:
      - postgres
  login:
    image: ` + LoginImage + `
    restart: unless-stopped
    environment:
      ZITADEL_API_URL: http://zitadel:8080
      NEXT_PUBLIC_BASE_PATH: /ui/v2/login
      ZITADEL_SERVICE_USER_TOKEN_FILE: /etc/rookery/login-client.pat
      ZITADEL_SESSION_COOKIE_SECRET_FILE: /run/secrets/zitadel-login-cookie-secret
      CUSTOM_REQUEST_HEADERS: "Host:{{.IdentityName}},X-Forwarded-Proto:https"
    volumes:
      - etc:/etc/rookery:ro
    secrets:
      - zitadel-login-cookie-secret
    depends_on:
      - zitadel
  hub:
    image: ` + DockerImageRepo + `:{{.Tag}}
    restart: unless-stopped
    command: ["/bin/sh", "-c", "rookery hub-config --config /etc/rookery/server.json && exec /usr/lib/rookery/sparrow hub -config /var/lib/rookery/hub/sparrow.yaml -addr-file /var/lib/rookery/hub/addrs.json"]
    volumes:
      - etc:/etc/rookery:ro
      - state:/var/lib/rookery
    secrets:
      - hub-bootstrap
    depends_on:
      - mesh
  serve:
    image: ` + DockerImageRepo + `:{{.Tag}}
    restart: unless-stopped
    command: ["serve", "--config", "/etc/rookery/server.json"]
    volumes:
      - etc:/etc/rookery
      - state:/var/lib/rookery
      - invite:/var/lib/rookery-shared
    secrets:
      - seal.key
      - hub-bootstrap
      - postgres-password
      - postgres-zitadel-password
      - zitadel-masterkey
      - zitadel-iam-password
      - zitadel-login-cookie-secret
    tmpfs:
      - /run/rookery
    depends_on:
      - postgres
      - zitadel
      - login
      - caddy
      - mesh
  mesh:
    image: ` + DockerImageRepo + `:{{.Tag}}
    restart: unless-stopped
    command: ["mesh", "daemon", "--config", "/etc/rookery/mesh/nebula.yaml"]
    cap_add:
      - NET_ADMIN
    devices:
      - /dev/net/tun
    ports:
      - "4242:4242/udp"
    volumes:
      - etc:/etc/rookery
      - state:/var/lib/rookery
  caddy:
    image: ` + ProxyImage + `
    restart: unless-stopped
    command: ["caddy", "run", "--config", "/etc/rookery/Caddyfile", "--adapter", "caddyfile"]
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - etc:/etc/rookery:ro
      - state:/var/lib/rookery
    depends_on:
      - hub
      - zitadel
      - login
    networks:
      default:
        aliases:
          - "{{.HubName}}"
          - "{{.IdentityName}}"
  upgrader:
    image: ` + DockerImageRepo + `:{{.Tag}}
    restart: unless-stopped
    command: ["server", "upgrader", "--project", "/project"]
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - ./:/project
      - state:/var/lib/rookery
    secrets:
      - seal.key
      - hub-bootstrap
    depends_on:
      - serve
{{if .LocalHost}}  host:
    image: ` + DockerMachineImageRepo + `:{{.Tag}}
    restart: unless-stopped
    privileged: true
    cgroup: host
    tmpfs:
      - /run
    command: ["/bin/bash", "-lc", "if [ ! -f /var/lib/rookery-shared/joined ]; then rookery host join \"$(cat /var/lib/rookery-shared/` + LocalHostInvite + `)\" && touch /var/lib/rookery-shared/joined; fi; exec /sbin/init"]
    volumes:
      - invite:/var/lib/rookery-shared:ro
{{end}}volumes:
  state:
  etc:
  invite:
secrets:
  seal.key:
    file: ./secrets/seal.key
  hub-bootstrap:
    file: ./secrets/hub-bootstrap
  postgres-password:
    file: ./secrets/postgres-password
  postgres-zitadel-password:
    file: ./secrets/postgres-zitadel-password
  zitadel-masterkey:
    file: ./secrets/zitadel-masterkey
  zitadel-iam-password:
    file: ./secrets/zitadel-iam-password
  zitadel-login-cookie-secret:
    file: ./secrets/zitadel-login-cookie-secret
`))

// pull is one `docker compose pull` and the image its services read.
type pull struct {
	image    string
	services []string
}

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

// pullImages pulls the Rookery images the project names, before anything
// starts, so a private image or a missing tag stops the install with the
// image it could not read.
func pullImages(ctx context.Context, sys System, project, tag string, localHost bool) error {
	pulls := []pull{{DockerImageRepo + ":" + tag, []string{"hub", "serve", "mesh", "upgrader"}}}
	if localHost {
		pulls = append(pulls, pull{DockerMachineImageRepo + ":" + tag, []string{"host"}})
	}
	for _, p := range pulls {
		args := append([]string{"compose", "-f", project, "pull"}, p.services...)
		if _, err := sys.Run(ctx, nil, "docker", args...); err != nil {
			return pullError{p.image, err}
		}
	}
	return nil
}

// Compose renders the Docker project.
func Compose(c DockerCompose) (string, error) {
	if c.IdentityPort == 0 {
		c.IdentityPort = 443
	}
	var b strings.Builder
	if err := dockerComposeTemplate.Execute(&b, c); err != nil {
		return "", err
	}
	return b.String(), nil
}

// dockerSecretNames are the files the CLI makes and Compose mounts. They
// are the install's own secrets, besides the hub's client secret and the
// key it manages people with, which the setup writes into the state.
var dockerSecretNames = []string{sealKeyFile, bootstrapFile, postgresPassFile, zitadelDBPassFile, masterkeyFile, iamPasswordFile, cookieSecretFile}

// GenerateDockerSecrets writes the secrets the install makes, one file
// each, mode 0600, unless the file is there already. It answers how many
// it made.
func GenerateDockerSecrets(dir string, newKey func() string) (int, error) {
	secrets := filepath.Join(dir, dockerSecretsDir)
	if err := os.MkdirAll(secrets, 0o700); err != nil {
		return 0, err
	}
	gens := map[string]func() string{
		sealKeyFile:       newKey,
		bootstrapFile:     func() string { return randHex(32) },
		postgresPassFile:  func() string { return randHex(24) },
		zitadelDBPassFile: func() string { return randHex(24) },
		masterkeyFile:     func() string { return randHex(16) },
		iamPasswordFile:   password,
		cookieSecretFile:  func() string { return randHex(24) },
	}
	made := 0
	for _, name := range dockerSecretNames {
		path := filepath.Join(secrets, name)
		if _, err := os.Stat(path); err == nil {
			if err := os.Chmod(path, 0o600); err != nil {
				return made, err
			}
			continue
		} else if !os.IsNotExist(err) {
			return made, err
		}
		gen := gens[name]
		if gen == nil {
			return made, fmt.Errorf("no generator for %s", name)
		}
		if err := config.WriteFile(path, []byte(gen()+"\n"), 0o600); err != nil {
			return made, err
		}
		made++
	}
	return made, nil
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

// InstallDocker writes the project and its secrets, starts the setup
// inside the server's container, and brings the services up. It changes
// nothing outside the project folder and Docker's own state.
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
	if o.Answers.Defaults(); o.Answers.AdminEmail != "" && !strings.Contains(o.Answers.AdminEmail, "@") {
		return fmt.Errorf("%q is not an email address: pass --admin-email NAME@DOMAIN", o.Answers.AdminEmail)
	}
	if _, err := GenerateDockerSecrets(dir, o.NewSecretKey); err != nil {
		return fmt.Errorf("writing the secrets in %s: %w", filepath.Join(dir, dockerSecretsDir), err)
	}
	tag := DockerTag(o.Version, o.Commit)
	composeText, err := Compose(DockerCompose{Tag: tag, HubName: o.Answers.HubName, IdentityName: o.Answers.IdentityName,
		IdentityPort: o.Answers.IdentityPort, LocalHost: o.LocalHost})
	if err != nil {
		return err
	}
	project := filepath.Join(dir, dockerCompose)
	if err := config.WriteFile(project, []byte(composeText), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "Wrote %s, with secrets only you can read in %s.\n", project, filepath.Join(dir, dockerSecretsDir))
	if err := pullImages(ctx, o.System, project, tag, o.LocalHost); err != nil {
		return err
	}
	if err := def("starting Postgres", "docker", "compose", "-f", project, "up", "-d", "postgres"); err != nil {
		return err
	}
	setup := []string{"compose", "-f", project, "run", "--rm", "serve", "server", "install", "--inside-docker"}
	for _, f := range []struct {
		set  bool
		flag string
		val  string
	}{
		{o.Answers.AdminEmail != "", "--admin-email", o.Answers.AdminEmail},
		{o.Answers.Domain != "", "--domain", o.Answers.Domain},
		{o.Answers.Address != "", "--address", o.Answers.Address},
		{o.Answers.Private, "--private", ""},
		{o.LocalHost, "--local-host", ""},
	} {
		if !f.set {
			continue
		}
		setup = append(setup, f.flag)
		if f.val != "" {
			setup = append(setup, f.val)
		}
	}
	fmt.Fprintln(o.Out, "Running the server's setup inside its container.")
	if err := def("running the setup inside the server's container", "docker", setup...); err != nil {
		return err
	}
	if err := def("bringing the services up", "docker", "compose", "-f", project, "up", "-d"); err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "\nRookery is installed from %s.\n\n  project %s\n  hub     https://%s\n\n", tag, dir, o.Answers.HubName)
	if o.LocalHost {
		fmt.Fprintf(o.Out, "  host    a local host container, which joined by itself\n")
	}
	fmt.Fprint(o.Out, "The console and the command line reach it at the hub's address; `rookery server status` reads it there.\n")
	return nil
}

// composeSecret reports whether a secret is one Compose mounts from the
// project's files at /run/secrets. The rest are written into the state's
// secrets folder by the setup.
func composeSecret(name string) bool {
	switch name {
	case hubSecretFile, usersKeyFile, setupKeyFile:
		return false
	}
	return true
}

// secretPath is where the install finds a secret: /run/secrets in Docker
// mode, which Compose mounts, and the state's secrets folder otherwise.
func (i *Installer) secretPath(name string) string {
	if i.o.InsideDocker && composeSecret(name) {
		return filepath.Join("/run/secrets", name)
	}
	return secretPath(name)
}

// readSecret reads a secret from where this install keeps it.
func (i *Installer) readSecret(name string) (string, error) {
	if i.o.InsideDocker && composeSecret(name) {
		b, err := os.ReadFile(i.secretPath(name))
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	return readSecret(name)
}

// setupKeyPath is Zitadel's setup key: the file Zitadel writes into its
// bootstrap volume, which is the etc volume Docker mode shares.
func (i *Installer) setupKeyPath() string {
	if i.o.InsideDocker {
		return filepath.Join(config.EtcDir, setupKeyFile)
	}
	return secretPath(setupKeyFile)
}

// networkConfig is where the services listen and how they are named: the
// container network's when the setup runs in Docker.
func (i *Installer) networkConfig() network {
	if i.o.InsideDocker {
		return dockerNetwork(i.a)
	}
	return i.a.Network()
}

// issuer is the identity provider's issuer as the running install reaches
// it: Caddy's name on the container network in Docker mode.
func (i *Installer) issuer() string {
	if i.o.InsideDocker && i.a.Zitadel() {
		return dockerIssuer(i.a)
	}
	return i.a.Issuer()
}

// dockerNetwork is the container network's view of the answers: the hub
// listens on the container's own interfaces, and Caddy is the edge.
func dockerNetwork(a Answers) network {
	n := network{Listen: []string{"0.0.0.0"}, HubName: a.HubName, IdentityName: a.IdentityName,
		HubPort: a.HubPort, IdentityPort: a.IdentityPort, Public: a.Address}
	if n.HubPort == 0 {
		n.HubPort = 7443
	}
	if n.IdentityPort == 0 {
		n.IdentityPort = 443
	}
	if !a.Private {
		n.Edge = a.EdgeAddress
		if n.Edge == "" {
			n.Edge = a.Address
		}
		n.EdgeTLS = a.EdgeTLS()
	}
	return n
}

// dockerIssuer is the identity provider's issuer inside the project: the
// name Caddy answers to on the Compose network.
func dockerIssuer(a Answers) string {
	n := dockerNetwork(a)
	if n.IdentityPort == 443 {
		return "https://" + n.IdentityName
	}
	return "https://" + n.IdentityName + ":" + itoa(n.IdentityPort)
}

func itoa(n int) string { return fmt.Sprint(n) }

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
// archive into serve and runs the server's restore there.
func DockerRestore(ctx context.Context, sys System, dir, archive string, force, keepAddress bool) error {
	if sys == nil {
		sys = Exec{}
	}
	project := filepath.Join(dir, dockerCompose)
	name := "restore-" + randHex(6) + ".tar.gz"
	inside := filepath.Join(config.DataDir, name)
	if err := runDocker(ctx, sys, "compose", "-f", project, "cp", archive, "serve:"+inside); err != nil {
		return fmt.Errorf("copying the archive in: %w", err)
	}
	defer func() { _ = runDocker(ctx, sys, "compose", "-f", project, "exec", "-T", "serve", "rm", "-f", inside) }()
	args := []string{"compose", "-f", project, "exec", "-T", "serve", "rookery", "server", "restore", inside}
	if force {
		args = append(args, "--force")
	}
	if keepAddress {
		args = append(args, "--keep-address")
	}
	if err := runDocker(ctx, sys, args...); err != nil {
		return fmt.Errorf("restoring the backup in its container: %w", err)
	}
	return nil
}
