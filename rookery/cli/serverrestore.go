package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/state"
)

// runServerRestore restores a backup on this server, as root: the same
// work the upgrade unit does for a call from a client, with no hub.
func runServerRestore(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server restore")
	force := fs.Bool("force", false, "restore even when this install holds hosts or users")
	keep := fs.Bool("keep-address", false, "keep this machine's address fields from server.json, for a server moved to a new address")
	cfgPath := fs.String("config", config.ServerFile, "server.json")
	docker := fs.String("docker", "", "restore into the Docker project in this folder, inside its serve service")
	if err := fs.Parse(args); err != nil {
		return usageError{err}
	}
	if fs.NArg() != 1 {
		return usagef("rookery server restore ARCHIVE [--force] [--keep-address] [--docker DIR]")
	}
	if *docker != "" {
		return install.DockerRestore(ctx, install.Exec{}, *docker, fs.Arg(0), *force, *keep)
	}
	if os.Geteuid() != 0 {
		return errors.New("restoring a server needs root: run it with sudo")
	}
	c, err := config.ReadServer(*cfgPath)
	if err != nil {
		return err
	}
	o := backup.RestoreOptions{Server: c, ServerFile: *cfgPath, NewestSchema: state.NewestVersion(), Force: *force, KeepAddress: *keep,
		HubURL: install.HubURL(c), Version: e.Version, System: install.Exec{},
		Log: func(level, text string) { fmt.Fprintf(e.Stdout, "%s: %s\n", level, text) }}
	return backup.Restore(ctx, o, fs.Arg(0))
}
