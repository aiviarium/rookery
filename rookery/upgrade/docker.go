package upgrade

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	sparrowupgrade "github.com/aiviarium/sparrow/upgrade"
)

// DockerHeartbeat is the file a Docker install's `rookery server run`
// touches every HeartbeatEvery, which tells rookery serve that the server
// can upgrade itself.
const DockerHeartbeat = "upgrader.heartbeat"

// HeartbeatEvery is how often the supervisor says it is alive.
const HeartbeatEvery = 30 * time.Second

// Heartbeat records, in the upgrade's directory of l, that a Docker
// install's supervisor takes upgrade requests.
func Heartbeat(l Layout) {
	if l.Dir == "" {
		return
	}
	_ = os.MkdirAll(l.Dir, 0o755)
	_ = os.WriteFile(filepath.Join(l.Dir, DockerHeartbeat), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
}

// DockerLayout is where a Docker install's upgrade has its files: the
// programs in the state volume, which outlive the container
// (rookery.setup.docker.docker_upgrade), and no units.
func DockerLayout() Layout {
	bin := filepath.Join(install.DockerProgramDir, "rookery")
	return Layout{Binary: bin, Previous: bin + ".previous", Dir: config.UpgradeDir,
		RequestDir: config.UpgradeRequestDir, ServerFile: config.ServerFile, Socket: config.SocketPath}
}

// sparrowBefore is the copy of a Docker install's hub program an upgrade
// keeps.
func sparrowBefore(l Layout) string { return filepath.Join(l.BeforeDir(), "sparrow") }

// dockerSparrow is the hub program beside a Docker install's kept rookery.
func dockerSparrow(l Layout) string { return filepath.Join(filepath.Dir(l.Binary), "sparrow") }

// keepDockerSparrow copies the hub program the upgrade replaces, so that a
// rollback runs the pair it had.
func keepDockerSparrow(j *sparrowupgrade.Journal, l Layout) error {
	if err := sparrowupgrade.CopyFile(dockerSparrow(l), sparrowBefore(l), 0o755); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("the hub's program: %w", err)
	}
	j.Logf("info", "kept the hub's program in %s", sparrowBefore(l))
	return nil
}

// restoreDockerSparrow puts the hub program kept before the upgrade back.
func restoreDockerSparrow(j *sparrowupgrade.Journal, l Layout) error {
	if _, err := os.Stat(sparrowBefore(l)); err != nil {
		return nil
	}
	if err := sparrowupgrade.CopyFile(sparrowBefore(l), dockerSparrow(l), 0o755); err != nil {
		return fmt.Errorf("putting the hub's program back: %w", err)
	}
	j.Logf("info", "put the hub's program back as it was before the upgrade")
	return nil
}

// dockerRefresh runs the new program's `server refresh --docker`, which
// fetches the hub program it is built with beside it.
func dockerRefresh(o Options) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		_, err := o.System.Run(ctx, nil, o.Layout.Binary, "server", "refresh", "--docker", "--dir", filepath.Dir(o.Layout.Binary))
		return err
	}
}

// MigrationLog is the log of turning an earlier release's project into one
// container, in the upgrade's directory.
const MigrationLog = "docker-migration.log"

// migrationFailed marks an image whose project could not be turned into
// one container, so that the upgrader doesn't try again on every start.
const migrationFailed = "docker-migration.failed"

// Migrator turns a project an earlier release wrote, with the services
// edge (or mesh), hub, serve, setup and upgrader, into the one rookery
// service on the same volumes (rookery.setup.docker.docker_from_services).
//
// The earlier release's upgrader recreates its services on the new image
// and then itself, so `server upgrader` of this release runs with the
// Docker socket once. Start writes the new project, keeping the earlier
// one, and runs Finish in a container of its own, outside the project: the
// upgrader's own container goes with the services it replaces. Finish
// brings the one service up, removing the others, and puts the earlier
// project back when the server doesn't come up healthy.
type Migrator struct {
	// Project is the Compose file, /project/compose.yaml in the upgrader.
	Project string
	// Name is the Compose project's name (default rookery).
	Name string
	// Dir is the upgrade's directory, in the state volume.
	Dir    string
	System install.System
	// HealthTimeout and HealthEvery bound the wait for the one service
	// (default install.DockerHealthTimeout and 2 s).
	HealthTimeout, HealthEvery time.Duration
	Out                        io.Writer
}

func (m *Migrator) defaults() {
	if m.System == nil {
		m.System = install.Exec{}
	}
	if m.Out == nil {
		m.Out = io.Discard
	}
	if m.Name == "" {
		m.Name = install.DockerProjectName
	}
	if m.HealthTimeout == 0 {
		m.HealthTimeout = install.DockerHealthTimeout
	}
	if m.HealthEvery == 0 {
		m.HealthEvery = 2 * time.Second
	}
}

// logf writes a line to Out and to the migration's log.
func (m *Migrator) logf(format string, args ...any) {
	line := time.Now().UTC().Format(time.RFC3339) + " " + fmt.Sprintf(format, args...) + "\n"
	fmt.Fprint(m.Out, line)
	if m.Dir == "" {
		return
	}
	_ = os.MkdirAll(m.Dir, 0o755)
	if f, err := os.OpenFile(filepath.Join(m.Dir, MigrationLog), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		_, _ = f.WriteString(line)
		f.Close()
	}
}

// earlier is where the earlier project is kept.
func (m *Migrator) earlier() string { return m.Project + ".services" }

// Start turns the project into one service when it is an earlier
// release's, and runs Finish in a helper container of image, with the
// project's folder at hostDir. It answers false when there was nothing to
// do: the project has one service, or turning it failed on this image
// before.
func (m *Migrator) Start(ctx context.Context, image, hostDir string) (bool, error) {
	m.defaults()
	if !install.LegacyDockerProject(m.Project) {
		return false, nil
	}
	current, err := os.ReadFile(m.Project)
	if err != nil {
		return false, err
	}
	tag := install.RookeryImageTag(string(current))
	if b, err := os.ReadFile(filepath.Join(m.Dir, migrationFailed)); err == nil && strings.TrimSpace(string(b)) == tag {
		m.logf("turning the project into one container failed on %s before; see %s", tag, filepath.Join(m.Dir, MigrationLog))
		return false, nil
	}
	next, err := install.OneServiceProject(m.Project, tag)
	if err != nil {
		m.logf("the project stays as it is: %v", err)
		m.markFailed(tag)
		return false, nil
	}
	if err := config.WriteFile(m.earlier(), current, 0o600); err != nil {
		return false, fmt.Errorf("keeping the project: %w", err)
	}
	if err := config.WriteFile(m.Project, []byte(next), 0o600); err != nil {
		return false, err
	}
	m.logf("wrote the one-service project on %s; the earlier one is %s", tag, m.earlier())
	args := []string{"run", "-d", "--rm", "--name", m.Name + "-migrate",
		"-v", "/var/run/docker.sock:/var/run/docker.sock",
		"-v", hostDir + ":/project",
		"-v", m.Name + "_state:" + config.DataDir,
		"-e", "COMPOSE_PROJECT_NAME=" + m.Name,
		image, "server", "upgrader", "--project", "/project", "--finish"}
	if _, err := m.System.Run(ctx, nil, "docker", args...); err != nil {
		m.logf("starting the helper container: %v; the earlier project is back", err)
		_ = config.WriteFile(m.Project, current, 0o600)
		m.markFailed(tag)
		return false, err
	}
	m.logf("the helper container %s-migrate brings the one service up", m.Name)
	return true, nil
}

// Finish brings the one service up in place of the earlier ones, and puts
// the earlier project back when the server doesn't come up healthy.
func (m *Migrator) Finish(ctx context.Context) error {
	m.defaults()
	compose := func(args ...string) error {
		_, err := m.System.Run(ctx, nil, "docker", append([]string{"compose", "-f", m.Project}, args...)...)
		return err
	}
	cause := ""
	if err := compose("up", "-d", "--remove-orphans"); err != nil {
		cause = err.Error()
	} else if err := install.WaitDockerServe(ctx, m.System, m.Project, "", m.HealthTimeout, m.HealthEvery); err != nil {
		cause = err.Error()
	}
	if cause == "" {
		_ = os.Remove(m.earlier())
		m.logf("the server runs in one container")
		return nil
	}
	m.logf("the one service did not come up healthy: %s; putting the earlier project back", cause)
	earlier, err := os.ReadFile(m.earlier())
	if err != nil {
		return fmt.Errorf("%s; and the earlier project is gone: %w", cause, err)
	}
	m.markFailed(install.RookeryImageTag(string(earlier)))
	if err := config.WriteFile(m.Project, earlier, 0o600); err != nil {
		return fmt.Errorf("%s; and putting the earlier project back failed: %w", cause, err)
	}
	if err := compose("up", "-d", "--remove-orphans"); err != nil {
		return fmt.Errorf("%s; and bringing the earlier services back failed: %w", cause, err)
	}
	m.logf("the earlier services run again")
	return errors.New(cause)
}

func (m *Migrator) markFailed(tag string) {
	if m.Dir == "" {
		return
	}
	_ = os.MkdirAll(m.Dir, 0o755)
	_ = os.WriteFile(filepath.Join(m.Dir, migrationFailed), []byte(tag+"\n"), 0o644)
}
