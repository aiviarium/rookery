package upgrade

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/store"
	sparrowupgrade "github.com/aiviarium/sparrow/upgrade"
)

// restoreApply restores a backup as root, in the upgrade unit, because a
// restore stops the server that asked for it. It records its state and
// log where the server follows an upgrade.
func restoreApply(ctx context.Context, o Options) (State, error) {
	st := State{ID: o.Request.ID, From: o.Version, To: "backup " + o.Request.Backup, Job: o.Request.Job}
	j, err := sparrowupgrade.OpenJournal(o.Layout, st, o.Log)
	if err != nil {
		return st, err
	}
	defer j.Close()
	j.Set(Running, "")
	c, err := config.ReadServer(o.Layout.ServerFile)
	if err != nil {
		return j.Fail(Failed, "reading server.json: %v", err), nil
	}
	if c.DataDir == "" {
		return j.Fail(Failed, "server.json names no data directory"), nil
	}
	path := backup.Path(filepath.Join(c.DataDir, "backups"), o.Request.Backup)
	j.Logf("info", "restoring %s", path)
	err = backup.Restore(ctx, backup.RestoreOptions{
		Server: c, ServerFile: o.Layout.ServerFile, NewestSchema: store.NewestVersion(),
		Force: o.Request.Force, KeepAddress: o.Request.KeepAddress, HubURL: install.HubURL(c),
		Version: o.Version, System: o.System, Service: install.ServeUnit, Units: o.Units, Socket: o.Layout.Socket,
		Healthy:       func(ctx context.Context) error { return defaultHealthy(ctx, o, o.Version) },
		HealthTimeout: o.HealthTimeout, HealthEvery: o.HealthEvery,
		OnStop: func() { j.Set(Restarting, "the server stopped while the backup goes back") },
		Log:    func(level, text string) { j.Logf(level, "%s", text) },
	}, path)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return j.State(), err
		}
		return j.Fail(Failed, "%v", err), nil
	}
	j.Logf("info", "restored %s", o.Request.Backup)
	j.Set(Done, "restored "+o.Request.Backup)
	return j.State(), nil
}
