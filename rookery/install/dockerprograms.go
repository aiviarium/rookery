package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/release"
)

// DockerProgramDir is where an upgrade of a Docker install keeps the
// release's programs, in the state volume, so that they outlive the
// container (rookery.setup.docker.docker_upgrade).
var DockerProgramDir = filepath.Join(config.DataDir, "bin")

// DockerImageProgram is the rookery program of the server image.
var DockerImageProgram = "/usr/local/bin/rookery"

// DockerPrograms are the rookery program and the hub's program that a
// Docker install's container runs: the image's, or those the latest
// upgrade kept in dir when they are of a newer release
// (rookery.setup.docker.docker_newer_program).
func DockerPrograms(ctx context.Context, dir string) (rookery, sparrow string) {
	rookery, sparrow = DockerImageProgram, SparrowPath
	kept, keptSparrow := filepath.Join(dir, "rookery"), filepath.Join(dir, "sparrow")
	if _, err := os.Stat(keptSparrow); err != nil {
		return rookery, sparrow
	}
	v := programVersion(ctx, kept)
	if v != "" && release.Newer(v, programVersion(ctx, DockerImageProgram)) {
		return kept, keptSparrow
	}
	return rookery, sparrow
}

// SeedDockerPrograms puts the programs the container runs into dir, when
// they are the image's, so that an upgrade replaces and keeps them there
// as it does a host's program.
func SeedDockerPrograms(ctx context.Context, dir string) error {
	rookery, sparrow := DockerPrograms(ctx, dir)
	if rookery == filepath.Join(dir, "rookery") {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for from, to := range map[string]string{rookery: filepath.Join(dir, "rookery"), sparrow: filepath.Join(dir, "sparrow")} {
		if err := copyProgram(from, to); err != nil {
			return fmt.Errorf("copying %s into %s: %w", from, dir, err)
		}
	}
	return nil
}

func copyProgram(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := to + ".new"
	dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		os.Remove(tmp)
		return err
	}
	if err := dst.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, to)
}

// programVersion is what `PROGRAM version` prints after "rookery ", ""
// when it can't be run.
func programVersion(ctx context.Context, program string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, "version").Output()
	if err != nil {
		return ""
	}
	v, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "rookery ")
	if !ok {
		return ""
	}
	return v
}

// RefreshDocker brings the hub's program in dir in step with this program,
// after an upgrade of a Docker install put it there: the Sparrow release
// it is built with.
func RefreshDocker(ctx context.Context, dir string, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	detail, err := installSparrow(ctx, filepath.Join(dir, "sparrow"), "")
	if err != nil {
		return fmt.Errorf("sparrow: %w", err)
	}
	fmt.Fprintf(out, "sparrow: %s\n", detail)
	return nil
}

var errNoSparrowTag = errors.New("this rookery names no Sparrow release (a build with a replaced or pseudo-version Sparrow)")
