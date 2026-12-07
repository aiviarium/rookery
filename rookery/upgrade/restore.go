package upgrade

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/state"
)

// restoreApply restores a backup as root, in the upgrade unit, because a
// restore stops the server that asked for it. It records its state and
// log where the server follows an upgrade.
func restoreApply(ctx context.Context, o Options) (State, error) {
	if o.OS == "" {
		o.OS = runtime.GOOS
	}
	if o.Arch == "" {
		o.Arch = runtime.GOARCH
	}
	if o.HealthTimeout == 0 {
		o.HealthTimeout = DefaultHealthTimeout
	}
	if o.HealthEvery == 0 {
		o.HealthEvery = 2 * time.Second
	}
	if o.System == nil {
		o.System = install.Exec{}
	}
	if o.Units == nil {
		o.Units = []string{install.HubUnit, install.ServeUnit}
	}
	if o.Request.ID == "" {
		o.Request.ID = NewID()
	}
	r := &run{o: o, st: State{ID: o.Request.ID, From: o.Version, To: "backup " + o.Request.Backup, Job: o.Request.Job}}
	if l := o.Layout; l.Dir != "" {
		if err := os.MkdirAll(l.Dir, 0o755); err != nil {
			return r.st, err
		}
		f, err := os.OpenFile(l.logFile(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return r.st, err
		}
		defer f.Close()
		r.logf = f
	}
	r.set(Running, "")
	c, err := config.ReadServer(o.Layout.ServerFile)
	if err != nil {
		return r.fail(Failed, "reading server.json: %v", err), nil
	}
	if c.DataDir == "" {
		return r.fail(Failed, "server.json names no data directory"), nil
	}
	path := backup.Path(filepath.Join(c.DataDir, "backups"), o.Request.Backup)
	r.log("info", "restoring %s", path)
	err = backup.Restore(ctx, backup.RestoreOptions{
		Server: c, ServerFile: o.Layout.ServerFile, NewestSchema: state.NewestVersion(),
		Force: o.Request.Force, KeepAddress: o.Request.KeepAddress, HubURL: install.HubURL(c),
		Version: o.Version, System: o.System, Service: install.ServeUnit, Units: o.Units, Socket: o.Layout.Socket,
		Healthy:       func(ctx context.Context) error { return r.defaultHealthy(ctx, o.Version) },
		HealthTimeout: o.HealthTimeout, HealthEvery: o.HealthEvery,
		OnStop: func() { r.set(Restarting, "the server stopped while the backup goes back") },
		Log:    func(level, text string) { r.log(level, "%s", text) },
	}, path)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return r.st, err
		}
		return r.fail(Failed, "%v", err), nil
	}
	r.log("info", "restored %s", o.Request.Backup)
	r.set(Done, "restored "+o.Request.Backup)
	return r.st, nil
}
