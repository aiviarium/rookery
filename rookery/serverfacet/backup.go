package serverfacet

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/backup"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// BackupVersion is the version of the archive's layout, in manifest.json.
const BackupVersion = backup.Version

// Manifest, ManifestFile and Skipped are the archive's manifest, which
// this facet writes.
type (
	Manifest     = backup.Manifest
	ManifestFile = backup.ManifestFile
	Skipped      = backup.Skipped
)

// Excluded is what a backup never holds.
var Excluded = backup.Excluded

// RestoreKind is the job that restores a backup.
const RestoreKind = "server.restore"

// backupToken is the byte token a backup's bytes go out and come in on.
const backupToken = 1

// backup streams a backup of the server. It is built in a directory of
// rookery serve's own (0700) that goes when the call ends, and the content
// is never logged.
func (f *serverFacet) backup(ctx context.Context, call *session.ServerCall) (any, error) {
	if err := f.admin(ctx, call); err != nil {
		return nil, err
	}
	b := f.d.Backup
	if b == nil {
		return nil, unavailable("this server has no files to back up")
	}
	snap, ok := f.d.State.(backup.Snapshotter)
	if !ok {
		return nil, unavailable("this server's state cannot be copied")
	}
	if f.d.StateDir == "" {
		return nil, unavailable("this server has no directory to build a backup in")
	}
	if err := os.MkdirAll(f.d.StateDir, 0o700); err != nil {
		return nil, err
	}
	// What an earlier call left when the server died under it.
	if old, _ := filepath.Glob(filepath.Join(f.d.StateDir, "backup-*")); len(old) > 0 {
		for _, p := range old {
			if fi, err := os.Stat(p); err == nil && fi.IsDir() && time.Since(fi.ModTime()) > time.Hour {
				_ = os.RemoveAll(p)
			}
		}
	}
	tmp, err := os.MkdirTemp(f.d.StateDir, "backup-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	now := time.Now()
	a, err := backup.Create(ctx, f.backupOptions(snap), filepath.Join(tmp, "backup.tar.gz"))
	if err != nil {
		return nil, err
	}
	rf, err := os.Open(a.Path)
	if err != nil {
		return nil, err
	}
	defer rf.Close()
	name := backup.Name(now)
	if err := call.Respond(ctx, f.t.MustStruct("ServerBackup", map[string]any{"name": name, "sha256": a.Sum, "size": uint64(a.Size), "data": value.Token(backupToken)})); err != nil {
		return nil, err
	}
	w := call.Writer(ctx, backupToken)
	if _, err := io.Copy(w, rf); err != nil {
		return nil, fmt.Errorf("streaming the backup: %w", err)
	}
	return nil, w.Close()
}

// backupOptions is what one backup of this server reads.
func (f *serverFacet) backupOptions(snap backup.Snapshotter) backup.Options {
	b := f.d.Backup
	return backup.Options{State: snap, ServerFile: b.ServerFile, SecretKeyFile: b.SecretKeyFile, BootstrapFile: b.BootstrapFile,
		HubKeyFile: b.HubKeyFile, MeshCerts: b.MeshCerts, OfflineCAKey: b.OfflineCAKey, RelayFile: b.RelayFile, Identity: b.Identity, Version: f.version(), System: b.System}
}

func (f *serverFacet) admin(ctx context.Context, call *session.ServerCall) error {
	who, err := f.d.Who(ctx, call)
	if err != nil {
		return err
	}
	if err := facet.NeedAdmin(who); err != nil {
		return err
	}
	return nil
}

// backups answers the server's backups folder, newest first.
func (f *serverFacet) backups(ctx context.Context, call *session.ServerCall) (any, error) {
	if err := f.admin(ctx, call); err != nil {
		return nil, err
	}
	dir := f.backupsDir()
	list, err := backup.List(dir)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(list))
	for i, b := range list {
		out[i] = f.backupInfo(b)
	}
	return out, nil
}

func (f *serverFacet) backupsDir() string {
	if f.d.Backup != nil {
		return f.d.Backup.BackupsDir
	}
	return ""
}

func (f *serverFacet) backupInfo(b backup.Info) value.Struct {
	return f.t.MustStruct("Backup", map[string]any{"name": b.Name, "size": uint64(b.Size), "createdAt": b.CreatedAt})
}

// backupNamed finds a backup in the server's folder by name, which names
// a file there, never a path.
func (f *serverFacet) backupNamed(name string) (backup.Info, error) {
	dir := f.backupsDir()
	if dir == "" {
		return backup.Info{}, unavailable("the server has no backups folder")
	}
	list, err := backup.List(dir)
	if err != nil {
		return backup.Info{}, err
	}
	for _, b := range list {
		if b.Name == name {
			return b, nil
		}
	}
	return backup.Info{}, rk.Fail(uint64(status.NotFound), "server.no_backup", fmt.Sprintf("there is no backup %q in %s", name, dir))
}

// downloadBackup streams a backup from the server's backups folder: its
// record first, then its bytes.
func (f *serverFacet) downloadBackup(ctx context.Context, call *session.ServerCall) (any, error) {
	if err := f.admin(ctx, call); err != nil {
		return nil, err
	}
	raw, err := call.Input()
	if err != nil {
		return nil, err
	}
	in, err := f.t.Fields("DownloadBackupInput", raw)
	if err != nil {
		return nil, err
	}
	name := sval.String(in, "name")
	if name == "" {
		return nil, invalid("a download names a backup")
	}
	b, err := f.backupNamed(name)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(backup.Path(f.backupsDir(), b.Name))
	if err != nil {
		return nil, unavailable("cannot read the backup " + b.Name + ": " + err.Error())
	}
	defer file.Close()
	out := f.t.MustStruct("BackupData", map[string]any{"backup": f.backupInfo(b), "data": value.Token(backupToken)})
	if err := call.Respond(ctx, out); err != nil {
		return nil, err
	}
	w := call.Writer(ctx, backupToken)
	if _, err := io.Copy(w, file); err != nil {
		return nil, err
	}
	return nil, w.Close()
}

// uploadBackup keeps a backup from a byte stream: it writes <name>.part and
// renames it only when every byte arrived.
func (f *serverFacet) uploadBackup(ctx context.Context, call *session.ServerCall) (any, error) {
	if err := f.admin(ctx, call); err != nil {
		return nil, err
	}
	raw, err := call.Input()
	if err != nil {
		return nil, err
	}
	in, err := f.t.Fields("BackupPut", raw)
	if err != nil {
		return nil, err
	}
	name := sval.String(in, "name")
	size := sval.Uint(in, "size")
	if !backup.Valid(name) {
		return nil, invalid("a backup's name is rookery-backup-<UTC time>.tar.gz, with no path")
	}
	dir := f.backupsDir()
	if dir == "" {
		return nil, unavailable("the server has no backups folder")
	}
	if _, err := os.Stat(backup.Path(dir, name)); err == nil {
		return nil, rk.Fail(uint64(status.AlreadyExists), "server.backup_exists", fmt.Sprintf("the backup %q is there already", name))
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	tok, ok := in["data"].(value.Token)
	if !ok {
		return nil, invalid("a backup's data is a byte stream")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, unavailable("cannot make the backups folder: " + err.Error())
	}
	part := backup.Path(dir, name+".part")
	file, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, unavailable("cannot write the backup: " + err.Error())
	}
	n, err := io.Copy(file, readerCtx{ctx, call.Reader(uint64(tok))})
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(part)
		return nil, err
	}
	if uint64(n) != size {
		_ = os.Remove(part)
		return nil, invalid(fmt.Sprintf("the backup is %d bytes, not the %d it said", n, size))
	}
	if err := os.Rename(part, backup.Path(dir, name)); err != nil {
		_ = os.Remove(part)
		return nil, err
	}
	fi, err := os.Stat(backup.Path(dir, name))
	if err != nil {
		return nil, err
	}
	return f.backupInfo(backup.Info{Name: name, Size: fi.Size(), CreatedAt: fi.ModTime().UTC()}), nil
}

// restore asks the upgrade unit to put a backup back, and follows it
// until the server restarts.
func (f *serverFacet) restore(ctx context.Context, call *session.ServerCall) (any, error) {
	return f.restoreCall(ctx, call, false)
}

// restoreHere is a restore that keeps this machine's own address fields,
// for a server whose backup came from another address.
func (f *serverFacet) restoreHere(ctx context.Context, call *session.ServerCall) (any, error) {
	return f.restoreCall(ctx, call, true)
}

func (f *serverFacet) restoreCall(ctx context.Context, call *session.ServerCall, keepAddress bool) (any, error) {
	who, err := f.d.Who(ctx, call)
	if err != nil {
		return nil, err
	}
	if err := facet.NeedAdmin(who); err != nil {
		return nil, err
	}
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	// restore names the backup as its input, not in a struct.
	name, _ := in.(string)
	if name == "" {
		return nil, invalid("a restore names a backup")
	}
	if _, err := f.backupNamed(name); err != nil {
		return nil, err
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	j, err := f.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: RestoreKind, Subject: "server://rookery", MaxAttempts: 1, CreatedBy: who.Principal,
		Params: rk.Values{"name": name, "by": who.Principal, "keepAddress": keepAddress}})
	if err != nil {
		return nil, err
	}
	return f.t.MustStruct("JobRef", map[string]any{"id": value.UUID(j.ID), "kind": j.Kind, "subject": j.Subject}), nil
}

// restoreJob asks the upgrade unit to restore the backup and follows it
// until the server restarts.
func (f *serverFacet) restoreJob(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	name, _ := job.Params["name"].(string)
	by, _ := job.Params["by"].(string)
	keepAddress, _ := job.Params["keepAddress"].(bool)
	var ch facet.Restorer
	if f.d.Restore != nil {
		ch = f.d.Restore
	} else if f.d.Upgrade != nil {
		ch = f.d.Upgrade
	}
	if ch == nil {
		return nil, rk.Fail(9, "server.no_upgrade_unit", "this server cannot restore itself")
	}
	if err := canStart(f.d); err != nil {
		return nil, err
	}
	logf := func(level, text string) { _ = run.Log(ctx, rk.LogLine{Level: level, Text: text}) }
	id := upgrade.NewID()
	if err := ch.Ask(upgrade.Request{ID: id, Action: upgrade.ActionRestore, Backup: name, KeepAddress: keepAddress, Job: hex.EncodeToString(job.ID[:]), By: by}); err != nil {
		return nil, rk.Fail(9, "server.restore_asked", err.Error())
	}
	logf(rk.LogInfo, "asked the upgrade unit to restore "+name)
	return followUnit(ctx, run, ch, id, "restore")
}

// followUnit follows what the upgrade unit was asked for, by the
// request's id, into the job's log, until the server restarts or the unit
// says how it ended. what names it in the job's errors.
func followUnit(ctx context.Context, run rk.JobRun, ch facet.Restorer, id, what string) (rk.Value, error) {
	logf := func(level, text string) { _ = run.Log(ctx, rk.LogLine{Level: level, Text: text}) }
	ctx, cancel := context.WithTimeout(ctx, UpgradeTimeout)
	defer cancel()
	started := time.Now()
	var offset int64
	tick := time.NewTicker(followEvery)
	defer tick.Stop()
	for {
		st, err := ch.State()
		if err != nil {
			return nil, err
		}
		mine := st != nil && st.ID == id
		if mine {
			lines, next, err := ch.Lines(offset)
			if err != nil {
				return nil, err
			}
			offset = next
			for _, l := range lines {
				logf(l.Level, l.Text)
			}
		}
		switch {
		case mine && (st.State == upgrade.Restarting || st.State == upgrade.Done):
			return rk.Values{"to": st.To, "state": st.State}, nil
		case mine && (st.State == upgrade.RolledBack || st.State == upgrade.Failed):
			return nil, rk.Fail(9, "server."+what+"_"+st.State, st.Message)
		case !mine && time.Since(started) > UnitStartTimeout:
			ch.Withdraw()
			return nil, rk.Fail(14, "server."+what+"_unit", "the upgrade unit did not start within "+UnitStartTimeout.String()+"; see `systemctl status "+install.UpgradeUnit+"` on the server")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}

// invalid answers a call whose input names nothing it can act on.
func invalid(msg string) error {
	return &session.Error{Code: status.InvalidArgument, Message: msg}
}

// unavailable answers a call the server cannot carry out now.
func unavailable(msg string) error {
	return &session.Error{Code: status.Unavailable, Message: msg}
}

// readerCtx stops a reader when the call ends.
type readerCtx struct {
	ctx context.Context
	r   io.Reader
}

func (r readerCtx) Read(p []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	default:
		return r.r.Read(p)
	}
}
