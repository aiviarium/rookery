// Package apply is the root-side upgrader: it runs one upgrade that
// magpie serve asked for through package upgrade's channel.
package apply

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/dbdump"
	"github.com/aiviarium/rookery/rookery/platform/install"
	"github.com/aiviarium/rookery/rookery/platform/release"
	"github.com/aiviarium/rookery/rookery/platform/upgrade"
	sparrowupgrade "github.com/aiviarium/sparrow/upgrade"
)

// Options configure Apply.
type Options struct {
	Layout upgrade.Layout
	Source release.Source
	System install.System
	// Version is the version the server runs now.
	Version string
	Request upgrade.Request
	// Log is told each line as it is written to the upgrade's log.
	Log      func(level, text string)
	OS, Arch string
	// Healthy reports whether the server runs version and is linked
	// (default: the units are active and the local socket says so).
	Healthy                    func(ctx context.Context, version string) error
	HealthTimeout, HealthEvery time.Duration
	// Refresh brings the units and Bun in step with the new program
	// (default: run `magpie server refresh` with it).
	Refresh func(ctx context.Context) error
	// Database dumps and restores the database Magpie runs in Docker;
	// nil when it runs elsewhere, so a rollback cannot restore it.
	Database *Database
}

// Database is the Postgres container an upgrade dumps before it switches
// and restores on a rollback.
type Database = dbdump.Database

// ManagedDatabase is the database of server.json when the install runs
// it in Docker: its URL is the install's own secret file.
func ManagedDatabase(serverFile string) *Database { return dbdump.Managed(serverFile) }

// unitFiles are the units an upgrade keeps and puts back.
var unitFiles = []string{install.HubUnit, install.ServeUnit, upgrade.UpgradeUnit, upgrade.UpgradePath}

// dumpFile is the database's dump.
func dumpFile(l upgrade.Layout) string { return filepath.Join(l.BeforeDir(), "magpie.dump") }

// Apply runs one upgrade to its end: it fetches and checks the release,
// keeps the program, server.json, the units and a dump of the database,
// switches, and rolls back when the new program does not come up healthy.
// Its error is only for a state it cannot record; how the upgrade went
// is the State.
func Apply(ctx context.Context, o Options) (upgrade.State, error) {
	if o.System == nil {
		o.System = install.Exec{}
	}
	l := o.Layout
	// The units that run the server: magpie serve, and the hub of
	// --own-hub when it is installed.
	units := func() []string {
		if _, err := os.Stat(filepath.Join(l.UnitDir, install.HubUnit)); err == nil {
			return []string{install.HubUnit, install.ServeUnit}
		}
		return []string{install.ServeUnit}
	}
	healthy := o.Healthy
	if healthy == nil {
		healthy = func(ctx context.Context, version string) error {
			return install.Healthy(ctx, o.System, units(), l.Socket, version)
		}
	}
	// dumped says the database was dumped, so a rollback restores it.
	dumped := false
	return sparrowupgrade.Apply(ctx, sparrowupgrade.Options{
		Layout:  l,
		Program: "magpie",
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
		Refresh:   o.Refresh,
		Units:     units,
		UnitFiles: unitFiles,
		// The before folder holds the database's dump.
		BeforeMode: 0o700,
		Keep: func(ctx context.Context, j *sparrowupgrade.Journal) error {
			if db := o.Database; db != nil {
				if err := dbdump.Dump(ctx, o.System, *db, dumpFile(l)); err != nil {
					return err
				}
				dumped = true
				j.Logf("info", "dumped the database into %s", dumpFile(l))
			} else {
				j.Logf("warn", "the database is not one Magpie runs, so a rollback cannot restore it; back it up yourself")
			}
			return nil
		},
		// Restore puts the dump back, with magpie serve stopped.
		Restore: func(ctx context.Context, j *sparrowupgrade.Journal) error {
			if o.Database == nil || !dumped {
				return nil
			}
			if _, err := o.System.Run(ctx, nil, "systemctl", "stop", install.ServeUnit); err != nil {
				return fmt.Errorf("stopping %s: %w", install.ServeUnit, err)
			}
			if err := dbdump.Restore(ctx, o.System, *o.Database, dumpFile(l)); err != nil {
				return err
			}
			j.Logf("info", "put the database back as it was before the upgrade")
			return nil
		},
	})
}
