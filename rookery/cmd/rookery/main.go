// Command rookery is the Rookery CLI, server installer, hub and server
// (package cli). This is the one place the domain meets the platform's
// implementation.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/api/plugindef"
	"github.com/aiviarium/rookery/platform/exthost"
	"github.com/aiviarium/rookery/platform/plugins"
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

// evaluatePlugin evaluates the plugin in dir in the sandbox, with the
// extension host's bundle extracted under the user's cache folder.
func evaluatePlugin(ctx context.Context, dir string) (*plugindef.Manifest, *plugindef.Definition, error) {
	bun, err := exthost.FindBun()
	if err != nil {
		return nil, nil, err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, err
	}
	return plugins.Sandbox{Bun: bun, Dir: filepath.Join(cache, "rookery", "sandbox"), Unjailed: plugins.UnjailedFromEnv()}.Read(ctx, abs)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	args := os.Args[1:]
	if filepath.Base(os.Args[0]) == "box" {
		args = append([]string{"box"}, args...) // box is a link to rookery on hosts
	}
	code := cli.Run(ctx, &cli.Env{Version: version, Wiring: cli.Wiring{OpenPlatform: openPlatform, NewSecretKey: seal.Generate,
		ServeParts: serveParts, EvaluatePlugin: evaluatePlugin}}, args)
	stop()
	os.Exit(code)
}
