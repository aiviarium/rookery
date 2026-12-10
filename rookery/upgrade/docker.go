package upgrade

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
