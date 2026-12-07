package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/state"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// runServerRestore restores a backup on this server, as root: the same
// work the upgrade unit does for a call from a client, with no hub.
func runServerRestore(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server restore")
	force := fs.Bool("force", false, "restore even when this install holds hosts or users")
	keep := fs.Bool("keep-address", false, "keep this machine's address fields from server.json, for a server moved to a new address")
	offlineCA := fs.String("offline-ca", "", "the offline CA's key, for a backup that holds none")
	cfgPath := fs.String("config", config.ServerFile, "server.json")
	docker := fs.String("docker", "", "restore into the Docker project in this folder, inside its serve service")
	compose := fs.String("compose", "", "restore inside the Docker project this Compose file describes (used by --docker)")
	// The archive may come before or after the flags.
	var rest []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return usageError{err}
		}
		if fs.NArg() == 0 {
			break
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(rest) != 1 {
		return usagef("rookery server restore ARCHIVE [--force] [--keep-address] [--offline-ca FILE] [--docker DIR]")
	}
	archive := rest[0]
	if *docker != "" {
		return install.DockerRestore(ctx, install.Exec{}, *docker, archive, *force, *keep, *offlineCA)
	}
	if *compose != "" {
		c, err := config.ReadServer(*cfgPath)
		if err != nil {
			return err
		}
		o := backup.RestoreOptions{Server: c, ServerFile: *cfgPath, NewestSchema: state.NewestVersion(), Force: *force, KeepAddress: *keep,
			OfflineCAKey: *offlineCA, HubURL: install.HubURL(c), Version: e.Version,
			System: install.ComposeSystem{Project: *compose, Inner: install.Exec{}},
			Healthy: func(ctx context.Context) error {
				return composeHealthy(ctx, *compose, e.Version)
			},
			Log: func(level, text string) { fmt.Fprintf(e.Stdout, "%s: %s\n", level, text) }}
		return backup.Restore(ctx, o, archive)
	}
	if os.Geteuid() != 0 {
		return errors.New("restoring a server needs root: run it with sudo")
	}
	c, err := config.ReadServer(*cfgPath)
	if err != nil {
		return err
	}
	o := backup.RestoreOptions{Server: c, ServerFile: *cfgPath, NewestSchema: state.NewestVersion(), Force: *force, KeepAddress: *keep,
		OfflineCAKey: *offlineCA, HubURL: install.HubURL(c), Version: e.Version, System: install.Exec{},
		Log: func(level, text string) { fmt.Fprintf(e.Stdout, "%s: %s\n", level, text) }}
	return backup.Restore(ctx, o, archive)
}

// composeHealthy asks the project's serve service for its status: it is
// linked to the hub, and runs the version the restore expects.
func composeHealthy(ctx context.Context, project, version string) error {
	out, err := install.Exec{}.Run(ctx, nil, "docker", "compose", "-f", project, "exec", "-T", "serve", "rookery", "server", "status", "--json")
	var s install.ServerStatus
	if e := json.Unmarshal(bytes.TrimSpace(out), &s); e != nil {
		if err != nil {
			return err
		}
		return fmt.Errorf("reading rookery serve's status: %w", e)
	}
	switch {
	case s.Serve == nil:
		return errors.New("rookery serve does not answer on its socket")
	case !s.Serve.Linked:
		return errors.New("rookery serve is not linked to the hub")
	case version != "" && s.Serve.Version != version:
		return fmt.Errorf("rookery serve runs %s", s.Serve.Version)
	}
	return nil
}

// runServerRestoreHere restores a backup through the hub, keeping this
// machine's own address, and follows the job until the server is back.
func runServerRestoreHere(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server restore-here")
	noFollow := fs.Bool("no-follow", false, "do not stream the job's log; wait for the server to say how it came out")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	offlineCA := fs.String("offline-ca", "", "the offline CA's key, for a backup that holds none (with --local as root: a file on this machine)")
	pos, err := leading(fs, args, 1, "server restore-here NAME [--no-follow] [--local] [--offline-ca FILE]")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("usage: rookery server restore-here NAME [--no-follow] [--local] [--offline-ca FILE]")
	}
	name := pos[0]
	if !backup.Valid(name) {
		return usagef("%s is not a backup's name: a backup is rookery-backup-<UTC time>.tar.gz", name)
	}
	if *offlineCA != "" {
		// The key is a file on the server, not something the hub carries:
		// the restore runs here, as `server restore --keep-address` does.
		if !*local || os.Geteuid() != 0 {
			return usagef("--offline-ca needs the key on the server: run `rookery server restore --keep-address --offline-ca FILE` there")
		}
		c, err := config.ReadServer(config.ServerFile)
		if err != nil {
			return err
		}
		return runServerRestore(ctx, e, []string{"--keep-address", "--offline-ca", *offlineCA, backup.Path(filepath.Join(c.DataDir, "backups"), name)})
	}
	n, err := connect(ctx, e, *local)
	if err != nil {
		return err
	}
	t, err := facetTypes(n, serverFacet, *local)
	if err != nil {
		n.Close()
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*CallTimeout)
	res, err := n.Call(cctx, serverFacet, "Server.restoreHere", name)
	cancel()
	if err != nil {
		n.Close()
		return callError("restore the backup", err)
	}
	ref, err := t.Fields("JobRef", res)
	if err != nil {
		n.Close()
		return err
	}
	jobID, _ := ref["id"].(value.UUID)
	job := hex.EncodeToString(jobID[:])
	fmt.Fprintf(e.Stderr, "job %s (%s)\n", job, sval.String(ref, "kind"))
	// The server stops while the backup goes back, so a stream that is cut
	// is not yet a failure.
	var followErr error
	if !*noFollow {
		followErr = followJob(ctx, e, n, jobID)
	}
	n.Close()
	return waitRestoreHere(ctx, e, job, followErr)
}

// waitRestoreHere reads how the restore the job asked for came out, once
// the server is back.
func waitRestoreHere(ctx context.Context, e *Env, job string, followErr error) error {
	if followErr == nil {
		fmt.Fprintln(e.Stderr, "waiting for the server to come back")
	}
	ctx, cancel := context.WithTimeout(ctx, upgradeWait)
	defer cancel()
	tries := 0
	for {
		i, err := serverCall(ctx, e, false, "the server's status", "Server.status", nil)
		switch {
		case err == nil && i.Upgrade != nil && i.Upgrade.Job == job && i.Upgrade.isEnded():
			switch i.Upgrade.State {
			case upgrade.Done:
				fmt.Fprintf(e.Stderr, "done: %s\n", i.Upgrade.Message)
				return nil
			case upgrade.RolledBack:
				return fmt.Errorf("the restore did not hold: %s", i.Upgrade.Message)
			default:
				return fmt.Errorf("the restore failed: %s", i.Upgrade.Message)
			}
		case err == nil && followErr != nil:
			// The server answers, and holds no restore of this job: the
			// job failed before one started.
			return followErr
		}
		tries++
		if ctx.Err() != nil || followErr != nil && tries > 30 {
			if followErr != nil {
				return followErr
			}
			return errors.New("the server did not report how the restore came out in time; `rookery server status` says when it does")
		}
		select {
		case <-ctx.Done():
		case <-time.After(upgradePoll):
		}
	}
}
