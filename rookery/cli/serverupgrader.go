package cli

import (
	"context"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// runServerUpgrader is the `upgrader` service of a Docker project: it
// watches the request rookery serve writes and recreates the services on
// the release's image, rolling back when they do not come up healthy.
func runServerUpgrader(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server upgrader")
	project := fs.String("project", "", "the Compose project folder")
	poll := fs.Duration("poll", 2*time.Second, "how often to look for a request")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *project == "" {
		return usagef("pass --project DIR, the Compose project folder")
	}
	u := &upgrade.DockerUpgrader{
		Project: *project,
		Layout:  upgrade.Layout{Dir: config.UpgradeDir, RequestDir: config.UpgradeRequestDir},
		Source:  release.Source{Repo: "aiviarium/rookery"},
		System:  install.Exec{},
		Poll:    *poll,
		Out:     e.Stdout,
	}
	return u.Run(ctx)
}
