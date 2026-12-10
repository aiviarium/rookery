package upgrade

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/dbdump"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/store"
	sparrowupgrade "github.com/aiviarium/sparrow/upgrade"
)

// Options of one upgrade.
type Options struct {
	Layout Layout
	// ReleaseDir holds the programs for other systems that hosts of those
	// systems fetch (release.Dir); none when "".
	ReleaseDir string
	Source     release.Source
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
	// Units are restarted in this order.
	Units []string
	// Reinstall installs the server again from the answers server.json
	// keeps, for the network actions (default: install.Run, as `rookery
	// server install --yes` does).
	Reinstall func(ctx context.Context, a install.Answers, out io.Writer) error
	// NewSecretKey makes a sealing key, which installing again needs only
	// when the server lost its own.
	NewSecretKey func() string
	// Docker is an upgrade inside a Docker install's container, in
	// DockerLayout: System is the supervisor's, there are no unit files,
	// the hub's program beside the binary is kept and put back with it,
	// and the refresh fetches that program (rookery.setup.docker.docker_upgrade).
	Docker bool
}

// DefaultHealthTimeout is how long the server has to come up on the new
// program, and again on the old one.
const DefaultHealthTimeout = sparrowupgrade.DefaultHealthTimeout

// withDefaults fills in what every action needs.
func (o Options) withDefaults() Options {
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
		o.Units = install.ServerUnits()
	}
	if o.Request.ID == "" {
		o.Request.ID = NewID()
	}
	return o
}

// Apply upgrades the server. The state it ends in is the answer; an error
// is for what stopped it from saying so.
func Apply(ctx context.Context, o Options) (State, error) {
	o = o.withDefaults()
	if o.Docker && o.Request.Action != "" {
		st := State{ID: o.Request.ID, State: Failed, Action: o.Request.Action, From: o.Version, Job: o.Request.Job, At: time.Now().UTC(),
			Message: "a Docker install doesn't take the " + o.Request.Action + " action through the hub; nothing was changed. Restore one with `rookery server restore --docker DIR`, and change its edge with `rookery server install --docker`"}
		if err := os.MkdirAll(o.Layout.Dir, 0o755); err != nil {
			return st, err
		}
		return st, o.Layout.WriteState(st)
	}
	switch o.Request.Action {
	case ActionRestore:
		return restoreApply(ctx, o)
	case ActionEdge:
		return networkApply(ctx, o)
	}
	files := unitFiles
	keep := func(ctx context.Context, j *sparrowupgrade.Journal) error { return keepState(j, o.Layout) }
	restore := func(ctx context.Context, j *sparrowupgrade.Journal) error { return restoreState(ctx, j, o) }
	if o.Docker {
		files = nil
		keep = func(ctx context.Context, j *sparrowupgrade.Journal) error {
			if err := keepDockerSparrow(j, o.Layout); err != nil {
				return err
			}
			return keepState(j, o.Layout)
		}
		restore = func(ctx context.Context, j *sparrowupgrade.Journal) error {
			if err := restoreDockerSparrow(j, o.Layout); err != nil {
				return err
			}
			return restoreState(ctx, j, o)
		}
		if o.Refresh == nil {
			o.Refresh = dockerRefresh(o)
		}
	}
	healthy := o.Healthy
	if healthy == nil {
		healthy = func(ctx context.Context, version string) error { return defaultHealthy(ctx, o, version) }
	}
	return sparrowupgrade.Apply(ctx, sparrowupgrade.Options{
		Layout:  o.Layout,
		Program: "rookery",
		Source: func(warn func(msg string)) sparrowupgrade.Source {
			s := o.Source
			s.Warn = warn
			return s
		},
		Newer: release.Newer, ValidTag: release.ValidTag,
		System: o.System,
		From:   o.Version, To: o.Request.Version, ID: o.Request.ID, Job: o.Request.Job,
		Log: o.Log, OS: o.OS, Arch: o.Arch,
		Healthy: healthy, HealthTimeout: o.HealthTimeout, HealthEvery: o.HealthEvery,
		Refresh: o.Refresh,
		Others: func(ctx context.Context, j *sparrowupgrade.Journal, f sparrowupgrade.Fetched) error {
			return fetchOthers(ctx, j, o.ReleaseDir, f)
		},
		Units: func() []string {
			units := append([]string(nil), o.Units...)
			// A server that is a nest of its own runs rookeryd, which takes the
			// new program on its restart.
			if _, err := os.Stat(filepath.Join(o.Layout.UnitDir, install.HostdUnit)); err == nil && !o.Docker {
				units = append(units, install.HostdUnit)
			}
			return units
		},
		UnitFiles:  files,
		BeforeMode: 0o755,
		Keep:       keep,
		Restore:    restore,
	})
}

// fetchOthers replaces the programs for other systems that the server
// offers its hosts, with those of the release, so hosts of those systems
// follow the server too. A system the release has no program for is
// left alone, and said.
func fetchOthers(ctx context.Context, j *sparrowupgrade.Journal, dir string, f sparrowupgrade.Fetched) error {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "rookery-") || name == f.Own {
			continue
		}
		sum, ok := f.Sums[name]
		if !ok {
			j.Logf("warn", "the release %s has no %s; hosts of that system keep the program they have", f.Tag, name)
			continue
		}
		dst := filepath.Join(dir, name)
		j.Logf("info", "fetching %s for hosts of that system", name)
		tmp, err := f.Source.Download(ctx, f.Tag, name, filepath.Dir(dst), sum)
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

// keepState copies the state as it is: the new program may migrate it to a
// schema the old one refuses, so a rollback needs the copy. It is a SQLite
// store's file, or a Postgres database's dump.
func keepState(j *sparrowupgrade.Journal, l Layout) error {
	c := storeOf(l)
	if c == nil {
		return nil
	}
	if c.Database != nil {
		return keepDatabase(context.Background(), j, l, c)
	}
	sp := config.StoreFile(c.DataDir)
	switch err := store.SnapshotFile(context.Background(), sp, stateBefore(l)); {
	case err == nil:
		// It holds sealed values and credentials, and before/ is open.
		if err := os.Chmod(stateBefore(l), 0o600); err != nil {
			return err
		}
		if err := chownAccount(stateBefore(l)); err != nil {
			return fmt.Errorf("giving the kept state to %s: %w", config.Account, err)
		}
		j.Logf("info", "kept the state %s in %s", sp, stateBefore(l))
	case errors.Is(err, os.ErrNotExist):
		j.Logf("info", "there is no state at %s yet, so none is kept", sp)
	default:
		return fmt.Errorf("the state %s: %w", sp, err)
	}
	return nil
}

// database is the Postgres database server.json names, as the upgrade
// reaches it.
func database(l Layout, c *config.Server) (dbdump.Database, error) {
	url, err := c.DatabaseURL()
	if err != nil {
		return dbdump.Database{}, err
	}
	d := dbdump.Of(url)
	d.Dir = l.BeforeDir()
	return d, nil
}

// keepDatabase dumps the server's Postgres database, which only the
// server's account and root read. An upgrade that cannot keep it replaces
// nothing.
func keepDatabase(ctx context.Context, j *sparrowupgrade.Journal, l Layout, c *config.Server) error {
	d, err := database(l, c)
	if err != nil {
		return err
	}
	kept := dumpBefore(l)
	// A dump of an earlier try is not this one.
	if err := os.Remove(kept); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := dbdump.Dump(ctx, d, kept); err != nil {
		return fmt.Errorf("keeping the database: %w", err)
	}
	if err := chownAccount(kept); err != nil {
		return fmt.Errorf("giving the kept database to %s: %w", config.Account, err)
	}
	j.Logf("info", "kept %s in %s", d, kept)
	return nil
}

// restoreState puts the state kept before the upgrade back, with rookery
// serve stopped: the new program may have migrated it past what the old
// one reads. Nothing kept (no state existed) leaves the state alone.
func restoreState(ctx context.Context, j *sparrowupgrade.Journal, o Options) error {
	l := o.Layout
	c := storeOf(l)
	if c == nil {
		return nil
	}
	kept, sp := stateBefore(l), config.StoreFile(c.DataDir)
	if c.Database != nil {
		kept = dumpBefore(l)
	}
	if _, err := os.Stat(kept); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if _, err := o.System.Run(ctx, nil, "systemctl", "stop", install.ServeUnit); err != nil {
		return fmt.Errorf("stopping %s: %w", install.ServeUnit, err)
	}
	if c.Database != nil {
		d, err := database(l, c)
		if err != nil {
			return err
		}
		if err := dbdump.Restore(ctx, d, kept); err != nil {
			return fmt.Errorf("putting the database back: %w (the dump before the upgrade is %s)", err, kept)
		}
		j.Logf("info", "put %s back as it was before the upgrade", d)
		return nil
	}
	// The write-ahead log and its index belong to the database that goes.
	for _, ext := range []string{"-wal", "-shm"} {
		if err := os.Remove(sp + ext); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := sparrowupgrade.CopyFile(kept, sp, 0o600); err != nil {
		return fmt.Errorf("putting the state back: %w", err)
	}
	if err := chownAccount(sp); err != nil {
		return fmt.Errorf("giving the state to %s: %w", config.Account, err)
	}
	j.Logf("info", "put the state %s back as it was before the upgrade", sp)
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

// defaultHealthy: the hub and rookery serve are active, and rookery serve
// says it runs the version and holds the hub link.
func defaultHealthy(ctx context.Context, o Options, version string) error {
	for _, u := range o.Units {
		if out, err := o.System.Run(ctx, nil, "systemctl", "is-active", u); err != nil || strings.TrimSpace(string(out)) != "active" {
			return fmt.Errorf("%s is not active", u)
		}
	}
	st, err := localsock.GetStatus(ctx, o.Layout.Socket)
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
