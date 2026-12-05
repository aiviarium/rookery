package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// selfUpdate is what `rookery update` reads of this machine, replaced in
// tests: the program that runs, and the files that say the machine is a
// server or a host, whose program follows the server instead.
var selfUpdate = struct {
	executable           func() (string, error)
	serverFile, hostFile string
	installed            string
}{os.Executable, config.ServerFile, hostd.IdentityFile, install.BinaryPath}

// updateTimeout bounds `rookery update`: the program is the largest file.
const updateTimeout = release.DownloadTimeout + time.Minute

func runUpdate(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "update")
	to := fs.String("to", "", "a release's version, such as 0.9.1; an older one too (default: the newest release)")
	releaseURL := fs.String("release-url", "", "a mirror of the releases: a folder with a file latest and a folder per tag (default: GitHub)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *to != "" && !upgrade.ValidVersion(*to) {
		return usagef("--to takes a release's version, such as 0.9.1")
	}
	exe, err := selfUpdate.executable()
	if err != nil {
		return fmt.Errorf("finding this program: %w", err)
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	if exe == selfUpdate.installed {
		if _, err := os.Stat(selfUpdate.serverFile); err == nil {
			return errors.New("this is a Rookery server's program: upgrade the server with `rookery server upgrade`, which keeps the program before and rolls back")
		}
		if _, err := os.Stat(selfUpdate.hostFile); err == nil {
			return errors.New("this is a Rookery host's program, which follows the server's version: `rookery host update` updates it from the server")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	src := release.Source{URL: *releaseURL}
	running := release.ManifestVersion(e.Version)
	var tag string
	if *to != "" {
		tag = "v" + strings.TrimPrefix(*to, "v")
	} else {
		if tag, _, err = src.Latest(ctx); err != nil {
			return fmt.Errorf("the newest release from %s: %w", src.Name(), err)
		}
		if release.ValidTag(e.Version) && !release.Newer(tag, e.Version) {
			fmt.Fprintf(e.Stdout, "rookery %s is the newest release.\n", running)
			return nil
		}
	}
	want := strings.TrimPrefix(tag, "v")
	if want == running {
		fmt.Fprintf(e.Stdout, "rookery %s is the version that runs.\n", running)
		return nil
	}
	sums, err := src.Sums(ctx, tag)
	if err != nil {
		return fmt.Errorf("the checksums of %s: %w", tag, err)
	}
	name := "rookery-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	sum, ok := sums[name]
	if !ok {
		return fmt.Errorf("the release %s has no program for %s/%s (%s)", tag, runtime.GOOS, runtime.GOARCH, name)
	}
	dir := filepath.Dir(exe)
	fmt.Fprintf(e.Stderr, "Fetching %s of %s from %s\n", name, tag, src.Name())
	tmp, err := src.Download(ctx, tag, name, dir, sum)
	if errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("%s can't be written here: run `rookery update` as the user who installed it, or with sudo", dir)
	}
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	out, err := exec.CommandContext(ctx, tmp, "version").Output()
	if err != nil {
		return fmt.Errorf("the program of %s does not run here: %w", tag, err)
	}
	if got := strings.TrimPrefix(strings.TrimSpace(string(out)), "rookery "); got != want {
		return fmt.Errorf("the program of %s says it is %q", tag, got)
	}
	if err := replaceProgram(tmp, exe); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "Updated rookery from %s to %s (%s).\n", running, want, exe)
	return nil
}

// replaceProgram puts next in the place of the program that runs. A
// rename over it leaves the running process its file. Windows doesn't
// replace a running program, but lets it be renamed: it goes aside, and
// the next update removes it.
func replaceProgram(next, exe string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(next, exe)
	}
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(next, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}
