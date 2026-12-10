package install

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostsfile"
)

// UninstallOptions say how `rookery server uninstall` removes a server
// that `rookery server install` set up with systemd.
type UninstallOptions struct {
	System System
	// Purge removes the configuration, the state with its keys and
	// backups, the system account and the firewall too, after a
	// confirmation.
	Purge, Yes bool
	In         io.Reader
	Out        io.Writer
	// Root is put before every file path (tests).
	Root string
}

func (o UninstallOptions) path(p string) string { return filepath.Join(o.Root, p) }

// serverUnits are the units the install writes, in the order they stop:
// the upgrade's first, so that nothing starts the server again.
var serverUnits = []string{UpgradePath, UpgradeUnit, ServeUnit, HubUnit, RelayLinkUnit}

// firewallUnits stay unless the server is purged: they keep the machine
// closed but for SSH until someone decides otherwise.
var firewallUnits = []string{FirewallUnit, RelayFirewallUnit}

// Uninstall stops and removes a systemd install's units, its hub program
// and its names in /etc/hosts. It keeps /etc/rookery and /var/lib/rookery,
// from which installing again brings the same server back, unless Purge.
// The rookery program stays while rookeryd, a host on this machine, runs
// it.
func Uninstall(ctx context.Context, o UninstallOptions) error {
	if o.System == nil {
		o.System = Exec{}
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	if !exists(o.path(config.ServerFile)) && !exists(o.path(filepath.Join(UnitDir, HubUnit))) {
		return fmt.Errorf("no server is installed here: there is neither %s nor %s", config.ServerFile, filepath.Join(UnitDir, HubUnit))
	}
	fmt.Fprintln(o.Out, "To keep a backup first: rookery server backup --out FILE")
	if o.Purge {
		database := ""
		if o.managesDatabase() {
			database = "the database " + DatabaseName + " that the install made in Postgres, "
		}
		fmt.Fprintf(o.Out, "This removes the server for good: %s, %s (its keys, state and backups), %sthe account %s and the firewall.\n",
			config.EtcDir, config.DataDir, database, config.Account)
		if err := confirmPurge(o.Yes, o.In, o.Out, "pass --yes to remove the configuration, the state and the account"); err != nil {
			return err
		}
	}
	units := serverUnits
	if o.Purge {
		units = append(append([]string{}, serverUnits...), firewallUnits...)
	}
	for _, u := range units {
		file := o.path(filepath.Join(UnitDir, u))
		if !exists(file) {
			continue
		}
		if _, err := o.System.Run(ctx, nil, "systemctl", "disable", "--now", u); err != nil {
			return fmt.Errorf("stopping %s: %w", u, err)
		}
		if err := os.Remove(file); err != nil {
			return err
		}
		fmt.Fprintf(o.Out, "stopped and removed %s\n", u)
	}
	if _, err := o.System.Run(ctx, nil, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if o.Purge {
		if err := o.dropDatabase(ctx); err != nil {
			return err
		}
	}
	if err := os.Remove(o.path(SparrowPath)); err == nil {
		fmt.Fprintf(o.Out, "removed %s\n", SparrowPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(o.path(filepath.Dir(SparrowPath))) // only when empty
	if _, err := hostsfile.Update(o.path(hostsfile.Path), nil); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing the server's names from %s: %w", hostsfile.Path, err)
	}
	if exists(o.path(filepath.Join(UnitDir, HostdUnit))) {
		fmt.Fprintf(o.Out, "%s stays: %s, this machine's host, runs it.\n", BinaryPath, HostdUnit)
	} else if err := os.Remove(o.path(BinaryPath)); err == nil {
		fmt.Fprintf(o.Out, "removed %s\n", BinaryPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !o.Purge {
		fmt.Fprintf(o.Out, "The server is stopped and removed; %s and %s are kept, and `rookery server install` brings it back. `rookery server uninstall --purge` removes them.\n",
			config.EtcDir, config.DataDir)
		return nil
	}
	for _, d := range []string{config.EtcDir, config.DataDir} {
		if err := os.RemoveAll(o.path(d)); err != nil {
			return fmt.Errorf("removing %s: %w", d, err)
		}
	}
	if o.Root == "" {
		if _, err := user.Lookup(config.Account); err == nil {
			if _, err := o.System.Run(ctx, nil, "userdel", config.Account); err != nil {
				return fmt.Errorf("removing the account %s: %w", config.Account, err)
			}
		}
	}
	fmt.Fprintln(o.Out, "The server, its configuration, state and account are gone.")
	return nil
}

// managesDatabase says the server's database is one the install made in the
// machine's Postgres: not the operator's own, and not a Docker project's.
func (o UninstallOptions) managesDatabase() bool {
	c, err := config.ReadServer(o.path(config.ServerFile))
	return err == nil && c.Database != nil && c.Install != nil && !c.Install.Docker && c.Install.Database == ""
}

// dropDatabase removes the database and the role the install made in the
// machine's Postgres, whose package stays: the database holds values sealed
// with a key that goes with the purge, so a server installed again must
// not find it.
func (o UninstallOptions) dropDatabase(ctx context.Context) error {
	if !o.managesDatabase() {
		return nil
	}
	for _, q := range []string{"DROP DATABASE IF EXISTS " + DatabaseName + " WITH (FORCE)", "DROP ROLE IF EXISTS " + config.Account} {
		if _, err := psql(ctx, o.System, q); err != nil {
			return fmt.Errorf("removing the server's database from Postgres: %w", err)
		}
	}
	fmt.Fprintf(o.Out, "removed the database %s and its role\n", DatabaseName)
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// confirmPurge asks for "yes" on in, unless yes was passed; with no input
// it answers what to pass instead.
func confirmPurge(yes bool, in io.Reader, out io.Writer, pass string) error {
	if yes {
		return nil
	}
	if in == nil {
		return errors.New(pass)
	}
	fmt.Fprint(out, "Type yes to go on: ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	if strings.TrimSpace(line) != "yes" {
		return errors.New("nothing was removed")
	}
	return nil
}
