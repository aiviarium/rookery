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

	"github.com/aiviarium/rookery/rookery/exthost"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/pluginmanager"
	"github.com/aiviarium/rookery/rookery/seal"

	"github.com/aiviarium/rookery/rookery/cli"
)

// version and commit are set at link time with -X main.version=… and
// -X main.commit=….
var (
	version = "dev"
	commit  string
)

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
	return pluginmanager.Sandbox{Bun: bun, Dir: filepath.Join(cache, "rookery", "sandbox")}.Read(ctx, abs)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	args := os.Args[1:]
	if filepath.Base(os.Args[0]) == "box" {
		args = append([]string{"box"}, args...) // box is a link to rookery on hosts
	}
	code := cli.Run(ctx, &cli.Env{Version: version, Commit: commit, Wiring: cli.Wiring{NewSecretKey: seal.Generate,
		ServePlugins: servePlugins, EvaluatePlugin: evaluatePlugin}}, args)
	stop()
	os.Exit(code)
}
