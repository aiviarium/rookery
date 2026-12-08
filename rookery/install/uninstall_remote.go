package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// RemoteUninstall says how UninstallRemote removes a server over SSH.
type RemoteUninstall struct {
	// Purge removes the server's data too, after a confirmation here.
	Purge, Yes bool
	In         io.Reader
}

// UninstallRemote removes a server that `rookery server install` set up,
// over SSH, as `rookery server uninstall` does from the server's shell
// (rookery.setup.install.server_uninstall_remote). It runs this machine's
// rookery on the server, as the install does, so a server whose rookery
// predates uninstalling can still be removed. A purge is confirmed here,
// before anything on the server changes, and also removes what this machine
// keeps of the server.
func UninstallRemote(ctx context.Context, o RemoteOptions, u RemoteUninstall) error {
	if o.Out == nil {
		o.Out = io.Discard
	}
	host := o.Target
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	if host == "" {
		return usageErr("server uninstall: give the server as USER@ADDRESS")
	}
	fmt.Fprintf(o.Out, "Uninstalling Rookery on %s over SSH.\n", o.Target)
	if _, err := o.ssh(ctx, sshTimeout, nil, nil, "test \"$(id -u)\" = 0"); err != nil {
		return fmt.Errorf("%w; uninstalling needs root on the server (ssh root@ADDRESS, with your key in its authorized_keys)", err)
	}
	if u.Purge {
		fmt.Fprintf(o.Out, "This removes the server on %s for good: its configuration, its state with its keys and backups, its account and its firewall.\n", host)
		if err := confirmPurge(u.Yes, u.In, o.Out, "pass --yes to remove the server's data"); err != nil {
			return err
		}
	}
	bin := o.Binary
	if bin == "" {
		var err error
		if bin, err = os.Executable(); err != nil {
			return err
		}
	}
	remoteBin := RemoteDir + "/rookery"
	if _, err := o.upload(ctx, bin, remoteBin, 0o755); err != nil {
		return err
	}
	cmd := shellQuote(remoteBin) + " server uninstall"
	if u.Purge {
		// Confirmed here: the server's command has no terminal to ask on.
		cmd += " --purge --yes"
	}
	fmt.Fprintln(o.Out)
	if _, err := o.ssh(ctx, 5*time.Minute, nil, indent(o.Out), cmd+" 2>&1"); err != nil {
		return fmt.Errorf("the uninstall on the server failed: %w", err)
	}
	// The install's copies go with the server; installing again copies them anew.
	if _, err := o.ssh(ctx, sshTimeout, nil, nil, "rm -rf "+shellQuote(RemoteDir)); err != nil {
		return err
	}
	if u.Purge {
		dir := o.Dir
		if dir == "" {
			var err error
			if dir, err = ServerDir(host); err != nil {
				return err
			}
		}
		if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("removing %s: %w", dir, err)
		}
	}
	return nil
}
