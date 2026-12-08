package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/supervise"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// runExecEnv marks a `server run` that replaced itself with the newer
// program an upgrade kept, so that it doesn't do it again.
const runExecEnv = "ROOKERY_RUN_EXEC"

// runServerRun is a Docker install's first process: it runs the hub and
// rookery serve as parts it keeps running, on the programs of the newest
// release it has, takes requests for the parts on its socket, and carries
// out the upgrades rookery serve asks for (rookery.setup.docker.docker_one_process,
// docker_newer_program, docker_upgrade). With --check, --parts or
// --restart it is a client of that socket instead.
func runServerRun(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server run")
	path := fs.String("config", config.ServerFile, "the server's config file")
	address := fs.String("address", "", "the edge address, ADDR/BITS, to put on the container's loopback device so that the hub answers on it")
	check := fs.Bool("check", false, "exit 0 when every part runs, 1 otherwise (the container's health check)")
	parts := fs.Bool("parts", false, "print the parts and their restarts as JSON")
	var restart multiFlag
	fs.Var(&restart, "restart", "restart a part, hub or serve, and wait until it started again (repeatable)")
	if err := parse(fs, args); err != nil {
		return err
	}
	switch {
	case *check:
		return checkParts(ctx)
	case *parts:
		st, err := callSupervisor(ctx, 10*time.Second, supervise.OpStatus, "")
		if err != nil {
			return err
		}
		enc := json.NewEncoder(e.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	case len(restart) > 0:
		for _, p := range restart {
			// A container that was just made may not answer yet.
			if _, err := callSupervisor(ctx, time.Minute, supervise.OpRestart, p); err != nil {
				return fmt.Errorf("restarting %s: %w", p, err)
			}
			fmt.Fprintf(e.Stderr, "%s restarted\n", p)
		}
		return nil
	}
	if os.Getenv(runExecEnv) == "" {
		if newer, _ := install.DockerPrograms(ctx, install.DockerProgramDir); newer != install.DockerImageProgram {
			// The program the latest upgrade kept is newer than the image's:
			// it supervises, and carries out the next upgrade.
			fmt.Fprintf(e.Stderr, "running %s, which an upgrade kept and which is newer than the image's\n", newer)
			if err := execProgram(newer, append([]string{newer}, os.Args[1:]...), append(os.Environ(), runExecEnv+"=1")); err != nil {
				fmt.Fprintf(e.Stderr, "note: can't run %s (%v); the image's program supervises\n", newer, err)
			}
		}
	}
	if *address != "" {
		if out, err := exec.CommandContext(ctx, "ip", "addr", "replace", *address, "dev", "lo").CombinedOutput(); err != nil {
			return fmt.Errorf("putting %s on the loopback device (the container needs NET_ADMIN): %v: %s", *address, err, out)
		}
	}
	programs := func() (string, string) { return install.DockerPrograms(ctx, install.DockerProgramDir) }
	sup := &supervise.Supervisor{Log: e.Stderr, Parts: []supervise.Part{
		{
			Name: "hub",
			Before: func(context.Context) error {
				c, err := config.ReadServer(*path)
				if err != nil {
					return err
				}
				return c.Hub.WriteSparrowConfig(config.HubDir(c.DataDir))
			},
			Command: func() *exec.Cmd {
				_, sparrow := programs()
				dir := config.HubDir(config.DataDir)
				if c, err := config.ReadServer(*path); err == nil {
					dir = config.HubDir(c.DataDir)
				}
				return exec.Command(sparrow, "hub", "-config", filepath.Join(dir, config.SparrowConfigFile), "-addr-file", filepath.Join(dir, config.AddrsFile))
			},
		},
		{
			Name: "serve",
			Command: func() *exec.Cmd {
				rookery, _ := programs()
				return exec.Command(rookery, "serve", "--config", *path)
			},
		},
	}}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go func() {
		if err := sup.Serve(ctx, install.SuperviseSocket); err != nil {
			fmt.Fprintf(e.Stderr, "the supervisor's socket: %v\n", err)
		}
	}()
	go watchUpgrades(ctx, e, *path)
	return sup.Run(ctx)
}

// callSupervisor sends one request to the supervisor's socket, trying
// again until it answers or wait ends.
func callSupervisor(ctx context.Context, wait time.Duration, op, part string) ([]supervise.State, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		cctx, ccancel := context.WithTimeout(ctx, 2*time.Minute)
		st, err := supervise.Call(cctx, install.SuperviseSocket, op, part)
		ccancel()
		if !errors.Is(err, supervise.ErrUnreachable) {
			return st, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(time.Second):
		}
	}
}

// checkParts is the container's health check: every part runs.
func checkParts(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := supervise.Call(ctx, install.SuperviseSocket, supervise.OpStatus, "")
	if err != nil {
		return err
	}
	for _, p := range st {
		if !p.Running {
			return fmt.Errorf("%s is not running", p.Name)
		}
	}
	return nil
}

// watchUpgrades carries out the upgrades rookery serve asks for, as
// rookery-upgrade.path and .service do on a Linux host: it looks for a
// request every 2 seconds, and says it is alive every
// upgrade.HeartbeatEvery (rookery.setup.docker.docker_upgrade).
func watchUpgrades(ctx context.Context, e *Env, path string) {
	l := upgrade.DockerLayout()
	upgrade.Heartbeat(l)
	beat := time.NewTicker(upgrade.HeartbeatEvery)
	defer beat.Stop()
	look := time.NewTicker(2 * time.Second)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			upgrade.Heartbeat(l)
		case <-look.C:
			if _, err := os.Stat(l.RequestFile()); err != nil {
				continue
			}
			req, err := (upgrade.Channel{L: l}).Take()
			if err != nil {
				fmt.Fprintf(e.Stderr, "upgrade: %v\n", err)
				continue
			}
			if err := dockerUpgrade(ctx, e, path, l, req); err != nil {
				fmt.Fprintf(e.Stderr, "upgrade: %v\n", err)
			}
		}
	}
}

// dockerUpgrade carries out one request: the programs the container runs
// go into the state volume first, so that the upgrade replaces and keeps
// them there.
func dockerUpgrade(ctx context.Context, e *Env, path string, l upgrade.Layout, req upgrade.Request) error {
	c, err := config.ReadServer(path)
	if err != nil {
		return err
	}
	if err := install.SeedDockerPrograms(ctx, install.DockerProgramDir); err != nil {
		return err
	}
	o := upgrade.Options{Layout: l, Version: e.Version, Request: req, Docker: true, NewSecretKey: e.Wiring.NewSecretKey,
		System: install.SupervisorSystem{},
		Log:    func(level, text string) { fmt.Fprintf(e.Stderr, "upgrade %s: %s\n", level, text) }}
	if c.Release != nil {
		o.Source = release.Source{Repo: c.Release.Repo, URL: c.Release.URL}
	}
	st, err := upgrade.Apply(ctx, o)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stderr, "upgrade %s: %s\n", st.State, st.Message)
	return nil
}
