package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/state"
)

// Options of one upgrade.
type Options struct {
	Layout Layout
	Source release.Source
	// System runs commands: systemctl, and the new program's version.
	System install.System
	// Version is the version of the program that runs now.
	Version string
	// Request is what was asked: the version (the newest when "") and the
	// ids that name it.
	Request Request
	// Log gets each line as it is written, besides the log file.
	Log func(level, text string)
	// OS and Arch are the system the program is for (default this one).
	OS, Arch string
	// Healthy says whether the server runs the version and is linked; it
	// is asked until it says yes or HealthTimeout ends (default: the units
	// are active and the local socket says so).
	Healthy func(ctx context.Context, version string) error
	// HealthTimeout and HealthEvery bound the wait and space the tries.
	HealthTimeout, HealthEvery time.Duration
	// Refresh runs the new program's `server refresh`, which brings the
	// units and the hub's program in step with it (default: run it).
	Refresh func(ctx context.Context) error
	// BeforeReplace runs once the release to install is known and it is
	// worth installing, before anything is replaced. It is where the web
	// build's marker is left (nil: nothing).
	BeforeReplace func(ctx context.Context, version string) error
	// Units are restarted in this order.
	Units []string
	// Reinstall installs the server again from the answers server.json
	// keeps, for the network actions (default: install.Run, as `rookery
	// server install --yes` does).
	Reinstall func(ctx context.Context, a install.Answers, out io.Writer) error
	// RemoveMesh takes the mesh's daemon and files away (default:
	// install.RemoveMesh).
	RemoveMesh func(ctx context.Context) error
	// NewSecretKey makes a sealing key, which installing again needs only
	// when the server lost its own.
	NewSecretKey func() string
}

// DefaultHealthTimeout is how long the server has to come up on the new
// program, and again on the old one.
const DefaultHealthTimeout = 3 * time.Minute

type run struct {
	o     Options
	st    State
	logf  *os.File
	mu    sync.Mutex
	units []string
	sums  map[string][]byte
}

func (r *run) log(level, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if r.o.Log != nil {
		r.o.Log(level, text)
	}
	if r.logf != nil {
		b, _ := json.Marshal(Line{At: time.Now().UTC(), Level: level, Text: text})
		r.mu.Lock()
		_, _ = r.logf.Write(append(b, '\n'))
		r.mu.Unlock()
	}
}

// set records the state, where rookery serve reads it.
func (r *run) set(state, message string) {
	r.st.State, r.st.Message, r.st.At = state, message, time.Now().UTC().Truncate(time.Millisecond)
	b, _ := json.MarshalIndent(r.st, "", "  ")
	if r.o.Layout.Dir == "" {
		return
	}
	if err := config.WriteFile(r.o.Layout.stateFile(), append(b, '\n'), 0o644); err != nil {
		r.log("error", "cannot record the state %s: %v", state, err)
	}
}

func (r *run) fail(state, format string, args ...any) State {
	msg := fmt.Sprintf(format, args...)
	r.log("error", "%s", msg)
	r.set(state, msg)
	return r.st
}

// Apply upgrades the server. The state it ends in is the answer; an error
// is for what stopped it from saying so.
func Apply(ctx context.Context, o Options) (State, error) {
	switch o.Request.Action {
	case ActionRestore:
		return restoreApply(ctx, o)
	case ActionEdge, ActionRemoveMesh:
		return networkApply(ctx, o)
	}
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
	r := &run{o: o, st: State{ID: o.Request.ID, From: o.Version, To: o.Request.Version, Job: o.Request.Job}}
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
	tag, err := r.resolve(ctx)
	if err != nil {
		return r.fail(Failed, "%v", err), nil
	}
	r.st.To = strings.TrimPrefix(tag, "v")
	r.set(Running, "")
	// Without a version asked for, only a newer release is worth it; a
	// version asked for is taken, older too: that is how to go back.
	if r.st.To == r.st.From || o.Request.Version == "" && release.ValidTag(r.st.From) && !release.Newer(tag, r.st.From) {
		r.log("info", "the server runs %s, and the newest release is %s", r.st.From, r.st.To)
		r.set(Done, "the server runs "+r.st.From+", and the newest release is "+r.st.To)
		return r.st, nil
	}
	r.log("info", "upgrading rookery from %s to %s, from %s", r.st.From, r.st.To, o.Source.Name())
	if o.BeforeReplace != nil {
		if err := o.BeforeReplace(ctx, r.st.To); err != nil {
			return r.fail(Failed, "%v; nothing was changed", err), nil
		}
	}
	next, err := r.fetch(ctx, tag)
	if err != nil {
		return r.fail(Failed, "%v; nothing was changed", err), nil
	}
	defer os.Remove(next)
	if err := r.fetchOthers(ctx, tag); err != nil {
		return r.fail(Failed, "%v; the server's own program was not replaced", err), nil
	}
	if err := r.keepBefore(); err != nil {
		return r.fail(Failed, "keeping what is replaced: %v; nothing was changed", err), nil
	}
	return r.switchTo(ctx, next), nil
}

// resolve finds the release to install.
func (r *run) resolve(ctx context.Context) (string, error) {
	if v := r.o.Request.Version; v != "" {
		if !ValidVersion(v) {
			return "", fmt.Errorf("%q is not a release's version, such as 0.9.1", v)
		}
		return "v" + strings.TrimPrefix(v, "v"), nil
	}
	tag, _, err := r.o.Source.Latest(ctx)
	if err != nil {
		return "", fmt.Errorf("the newest release: %w", err)
	}
	return tag, nil
}

func (r *run) assetName() string { return "rookery-" + r.o.OS + "-" + r.o.Arch }

// download reads a release's file into a new file beside dst, checked
// against sum, and answers its name. It is executable.
func (r *run) download(ctx context.Context, tag, name, dst string, sum []byte) (string, error) {
	return r.o.Source.Download(ctx, tag, name, filepath.Dir(dst), sum)
}

// fetch downloads the server's own program and checks it runs here and
// is the release.
func (r *run) fetch(ctx context.Context, tag string) (string, error) {
	src := r.o.Source
	src.Warn = func(msg string) { r.log("warn", "%s", msg) }
	sums, err := src.Sums(ctx, tag)
	if err != nil {
		return "", err
	}
	r.sums = sums
	name := r.assetName()
	sum, ok := sums[name]
	if !ok {
		return "", fmt.Errorf("the release %s has no program for %s/%s (%s)", tag, r.o.OS, r.o.Arch, name)
	}
	r.log("info", "fetching %s of %s", name, tag)
	tmp, err := r.download(ctx, tag, name, r.o.Layout.Binary, sum)
	if err != nil {
		return "", err
	}
	r.log("info", "%s matches the release's SHA256SUMS", name)
	out, err := r.o.System.Run(ctx, nil, tmp, "version")
	if err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("the program of %s does not run here: %w", tag, err)
	}
	got := strings.TrimPrefix(strings.TrimSpace(string(out)), "rookery ")
	if want := strings.TrimPrefix(tag, "v"); got != want {
		os.Remove(tmp)
		return "", fmt.Errorf("the program of %s says it is %q", tag, got)
	}
	r.log("info", "it runs here as %s", got)
	return tmp, nil
}

// fetchOthers replaces the programs for other systems that the server
// offers its hosts, with those of the release, so hosts of those systems
// follow the server too. A system the release has no program for is
// left alone, and said.
func (r *run) fetchOthers(ctx context.Context, tag string) error {
	ents, err := os.ReadDir(r.o.Layout.ReleaseDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "rookery-") || name == r.assetName() {
			continue
		}
		sum, ok := r.sums[name]
		if !ok {
			r.log("warn", "the release %s has no %s; hosts of that system keep the program they have", tag, name)
			continue
		}
		dst := filepath.Join(r.o.Layout.ReleaseDir, name)
		r.log("info", "fetching %s for hosts of that system", name)
		tmp, err := r.download(ctx, tag, name, dst, sum)
		if err != nil {
			return err
		}
		if err := os.Rename(tmp, dst); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return nil
}

// keepBefore copies what the upgrade replaces: the program, server.json
// and the units, so that a rollback puts them back.
func (r *run) keepBefore() error {
	l := r.o.Layout
	dir := l.beforeDir()
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := copyFile(l.Binary, l.Previous, 0o755); err != nil {
		return fmt.Errorf("the program %s: %w", l.Binary, err)
	}
	if err := copyFile(l.ServerFile, filepath.Join(dir, filepath.Base(l.ServerFile)), 0o644); err != nil {
		return fmt.Errorf("%s: %w", l.ServerFile, err)
	}
	for _, u := range unitFiles {
		if err := copyFile(filepath.Join(l.UnitDir, u), filepath.Join(dir, u), 0o644); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("the unit %s: %w", u, err)
		}
	}
	// The state as it is: the new program may migrate it to a schema the
	// old one refuses, so a rollback needs the copy.
	if sp := l.statePath(); sp != "" {
		switch err := state.Snapshot(context.Background(), sp, l.stateBefore()); {
		case err == nil:
			// It holds sealed values and credentials, and before/ is open.
			if err := os.Chmod(l.stateBefore(), 0o600); err != nil {
				return err
			}
			if err := chownAccount(l.stateBefore()); err != nil {
				return fmt.Errorf("giving the kept state to %s: %w", config.Account, err)
			}
			r.log("info", "kept the state %s in %s", sp, l.stateBefore())
		case errors.Is(err, os.ErrNotExist):
			r.log("info", "there is no state at %s yet, so none is kept", sp)
		default:
			return fmt.Errorf("the state %s: %w", sp, err)
		}
	}
	r.log("info", "kept the program as %s, and server.json and the units in %s", l.Previous, dir)
	return nil
}

// restoreState puts the state kept before the upgrade back, with rookery
// serve stopped: the new program may have migrated it past what the old
// one reads. Nothing kept (no state existed) leaves the state alone.
func (r *run) restoreState(ctx context.Context) error {
	l := r.o.Layout
	sp, kept := l.statePath(), l.stateBefore()
	if _, err := os.Stat(kept); err != nil {
		if errors.Is(err, os.ErrNotExist) || sp == "" {
			return nil
		}
		return err
	}
	if sp == "" {
		return nil
	}
	if err := r.systemctl(ctx, "stop", install.ServeUnit); err != nil {
		return fmt.Errorf("stopping %s: %w", install.ServeUnit, err)
	}
	// The write-ahead log and its index belong to the database that goes.
	for _, ext := range []string{"-wal", "-shm"} {
		if err := os.Remove(sp + ext); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := copyFile(kept, sp, 0o600); err != nil {
		return fmt.Errorf("putting the state back: %w", err)
	}
	if err := chownAccount(sp); err != nil {
		return fmt.Errorf("giving the state to %s: %w", config.Account, err)
	}
	r.log("info", "put the state %s back as it was before the upgrade", sp)
	return nil
}

// chownAccount gives a file to the rookery account when it exists on this
// machine, and leaves it alone otherwise.
func chownAccount(path string) error {
	uid, ok := localsock.AccountUID()
	if !ok {
		return nil
	}
	if uid > math.MaxInt32 {
		return fmt.Errorf("the account's uid %d is out of range", uid)
	}
	return os.Chown(path, int(uid), -1)
}

// switchTo puts the new program in place, brings the files that go with it
// in step, restarts, and waits for the server to be healthy. When it is
// not, the old program is put back.
func (r *run) switchTo(ctx context.Context, next string) State {
	l := r.o.Layout
	if err := os.Rename(next, l.Binary); err != nil {
		return r.fail(Failed, "replacing %s: %v; nothing was changed", l.Binary, err)
	}
	r.log("info", "%s is the new program", l.Binary)
	r.set(Restarting, "")
	cause := ""
	switch err := r.refreshAndRestart(ctx); {
	case err != nil:
		cause = err.Error()
	default:
		if err := r.waitHealthy(ctx, r.st.To); err != nil {
			cause = err.Error()
		}
	}
	if cause == "" {
		r.log("info", "the server runs %s", r.st.To)
		r.set(Done, "the server runs "+r.st.To)
		return r.st
	}
	r.log("error", "the new program did not come up healthy: %s", cause)
	r.log("info", "rolling back to %s", r.st.From)
	if err := r.rollback(ctx); err != nil {
		return r.fail(Failed, "%s; and the rollback failed: %v. The program before is %s, and server.json and the units are in %s: put them back by hand and restart %s", cause, err, l.Previous, l.beforeDir(), strings.Join(r.o.Units, " and "))
	}
	return r.fail(RolledBack, "%s; the server runs %s again", cause, r.st.From)
}

func (r *run) systemctl(ctx context.Context, args ...string) error {
	_, err := r.o.System.Run(ctx, nil, "systemctl", args...)
	return err
}

func (r *run) refreshAndRestart(ctx context.Context) error {
	if r.o.Refresh != nil {
		if err := r.o.Refresh(ctx); err != nil {
			return fmt.Errorf("bringing the units and the hub's program in step with the new program: %w", err)
		}
	} else if _, err := r.o.System.Run(ctx, nil, r.o.Layout.Binary, "server", "refresh"); err != nil {
		return fmt.Errorf("bringing the units and the hub's program in step with the new program: %w", err)
	}
	return r.restart(ctx)
}

func (r *run) restart(ctx context.Context) error {
	units := append([]string(nil), r.o.Units...)
	// A server that is a nest of its own runs rookeryd, which takes the new
	// program on its restart.
	if _, err := os.Stat(filepath.Join(r.o.Layout.UnitDir, install.HostdUnit)); err == nil {
		units = append(units, install.HostdUnit)
	}
	r.units = units
	r.log("info", "restarting %s", strings.Join(units, ", "))
	for _, u := range units {
		if err := r.systemctl(ctx, "restart", u); err != nil {
			return fmt.Errorf("restarting %s: %w", u, err)
		}
	}
	return nil
}

func (r *run) waitHealthy(ctx context.Context, version string) error {
	ctx, cancel := context.WithTimeout(ctx, r.o.HealthTimeout)
	defer cancel()
	healthy := r.o.Healthy
	if healthy == nil {
		healthy = r.defaultHealthy
	}
	var last error
	for {
		if last = healthy(ctx, version); last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the server did not run %s and link to the hub within %v: %v", version, r.o.HealthTimeout, last)
		case <-time.After(r.o.HealthEvery):
		}
	}
}

// defaultHealthy: the hub and rookery serve are active, and rookery serve
// says it runs the version and holds the hub link.
func (r *run) defaultHealthy(ctx context.Context, version string) error {
	for _, u := range r.o.Units {
		if out, err := r.o.System.Run(ctx, nil, "systemctl", "is-active", u); err != nil || strings.TrimSpace(string(out)) != "active" {
			return fmt.Errorf("%s is not active", u)
		}
	}
	st, err := localsock.GetStatus(ctx, r.o.Layout.Socket)
	if err != nil {
		return err
	}
	switch {
	case st.Version != version:
		return fmt.Errorf("rookery serve runs %s", st.Version)
	case st.Leader && !st.Linked:
		return errors.New("rookery serve is not linked to the hub yet")
	}
	return nil
}

// rollback puts the program, server.json and the units back, and restarts.
func (r *run) rollback(ctx context.Context) error {
	l := r.o.Layout
	if err := copyFile(l.Previous, l.Binary+".rollback", 0o755); err != nil {
		return err
	}
	if err := os.Rename(l.Binary+".rollback", l.Binary); err != nil {
		return err
	}
	dir := l.beforeDir()
	if err := copyFile(filepath.Join(dir, filepath.Base(l.ServerFile)), l.ServerFile, 0o644); err != nil {
		return err
	}
	for _, u := range unitFiles {
		src := filepath.Join(dir, u)
		if _, err := os.Stat(src); err != nil {
			// The unit did not exist before: the new program made it.
			if errors.Is(err, os.ErrNotExist) {
				_ = os.Remove(filepath.Join(l.UnitDir, u))
				continue
			}
			return err
		}
		if err := copyFile(src, filepath.Join(l.UnitDir, u), 0o644); err != nil {
			return err
		}
	}
	if err := r.systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := r.restoreState(ctx); err != nil {
		return err
	}
	if err := r.restart(ctx); err != nil {
		return err
	}
	return r.waitHealthy(ctx, r.st.From)
}

// copyFile copies a file with a mode, atomically in its directory.
func copyFile(from, to string, mode os.FileMode) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := to + ".tmp"
	dst, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		os.Remove(tmp)
		return err
	}
	if err := dst.Chmod(mode); err != nil {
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
