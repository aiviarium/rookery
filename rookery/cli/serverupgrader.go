package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// runServerUpgrader is what the `upgrader` service of an earlier release's
// Docker project runs once that release's upgrade recreated it on this
// image: it turns the project into the one rookery service, in a helper
// container outside the project, and then waits to be removed with the
// services it replaced (rookery.setup.docker.docker_from_services). With
// --finish it is that helper.
func runServerUpgrader(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "server upgrader")
	project := fs.String("project", "", "the Compose project folder")
	finish := fs.Bool("finish", false, "bring the one service up in place of the earlier ones (the helper container runs this)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *project == "" {
		return usagef("pass --project DIR, the Compose project folder")
	}
	m := &upgrade.Migrator{Project: install.DockerProject(*project), Name: os.Getenv("COMPOSE_PROJECT_NAME"), Dir: config.UpgradeDir, Out: e.Stdout}
	if *finish {
		return m.Finish(ctx)
	}
	self, _ := os.Hostname()
	image, err := dockerInspect(ctx, self, "{{.Config.Image}}")
	if err != nil {
		return fmt.Errorf("this container's image: %w", err)
	}
	hostDir, err := dockerInspect(ctx, self, `{{range .Mounts}}{{if eq .Destination "/project"}}{{.Source}}{{end}}{{end}}`)
	if err != nil || hostDir == "" {
		return fmt.Errorf("the project folder on the machine: %v", err)
	}
	if _, err := m.Start(ctx, image, hostDir); err != nil {
		return err
	}
	// Removed with the services it replaces, or left here doing nothing.
	<-ctx.Done()
	return nil
}

func dockerInspect(ctx context.Context, container, format string) (string, error) {
	out, err := (install.Exec{}).Run(ctx, nil, "docker", "inspect", "--format", format, container)
	return strings.TrimSpace(string(out)), err
}
