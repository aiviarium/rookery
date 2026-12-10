// Command rookery is the Rookery CLI, server installer, hub and server
// (package cli). This is the one place the domain meets the plugin
// runtime.
package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/aiviarium/rookery/rookery/platform/seal"

	"github.com/aiviarium/rookery/rookery/cli"
)

// version and commit are set at link time with -X main.version=… and
// -X main.commit=….
var (
	version = "dev"
	commit  string
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	args := os.Args[1:]
	if filepath.Base(os.Args[0]) == "box" {
		args = append([]string{"box"}, args...) // box is a link to rookery on hosts
	}
	code := cli.Run(ctx, &cli.Env{Version: version, Commit: commit, Wiring: cli.Wiring{NewSecretKey: seal.Generate,
		ServePlugins: servePlugins}}, args)
	stop()
	os.Exit(code)
}
