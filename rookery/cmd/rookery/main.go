// Command rookery is the Rookery CLI, server installer, hub and server
// (package cli). This is the one place the domain meets the platform's
// implementation (plan section 4).
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/seal"
	"github.com/aiviarium/rookery/platform/store"

	"github.com/aiviarium/rookery/rookery/cli"
)

// version is set at link time with -X main.version=….
var version = "dev"

func openPlatform(ctx context.Context, url, keyFile string, log *slog.Logger) (api.Platform, error) {
	key, err := seal.LoadKey(keyFile)
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, store.Options{URL: url, Key: key, Logger: log})
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	args := os.Args[1:]
	if filepath.Base(os.Args[0]) == "box" {
		args = append([]string{"box"}, args...) // box is a link to rookery on hosts
	}
	code := cli.Run(ctx, &cli.Env{Version: version, Wiring: cli.Wiring{OpenPlatform: openPlatform, NewSecretKey: seal.Generate,
		ServeParts: serveParts}}, args)
	stop()
	os.Exit(code)
}
