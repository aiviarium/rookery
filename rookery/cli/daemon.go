package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubdial"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/serve"
)

func logger(w io.Writer, level string) *slog.Logger {
	l := slog.LevelInfo
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: l}))
}

func runHub(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "hub")
	path := fs.String("config", config.HubFile, "the hub's config file")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := hubserver.LoadConfig(*path)
	if err != nil {
		return err
	}
	return hubserver.Run(ctx, c, logger(e.Stderr, c.Log), nil)
}

func runServe(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "serve")
	path := fs.String("config", config.ServerFile, "rookery serve's config file")
	if err := parse(fs, args); err != nil {
		return err
	}
	var c config.Server
	if err := config.Read(*path, &c); err != nil {
		return err
	}
	log := logger(e.Stderr, c.Log)
	hc, err := hubserver.LoadConfig(c.HubConfig)
	if err != nil {
		return fmt.Errorf("the hub's config: %w", err)
	}
	cred, err := hubserver.ReadSecretFile(hc.Bootstrap.CredentialFile)
	if err != nil {
		return fmt.Errorf("the hub's bootstrap credential: %w", err)
	}
	dbURL, err := hubserver.ReadSecretFile(c.DatabaseURLFile)
	if err != nil {
		return fmt.Errorf("the database URL: %w", err)
	}
	if e.Wiring.OpenPlatform == nil {
		return fmt.Errorf("this build has no platform")
	}
	p, err := e.Wiring.OpenPlatform(ctx, dbURL, c.SecretKeyFile, log)
	if err != nil {
		return fmt.Errorf("cannot open the database: %w; is the rookery-postgres container running (`docker ps`)?", err)
	}
	defer p.Close()
	// rookery serve runs as the rookery account; its own uid is that
	// account's, and root is let in anyway.
	uids := []uint32{uint32(os.Getuid())}
	if uid, ok := localsock.AccountUID(); ok {
		uids = append(uids, uid)
	}
	socket := c.Socket
	if socket == "" {
		socket = config.SocketPath
	}
	s := serve.New(serve.Options{Platform: p, Dial: hubdial.FromDataDir(hc.DataDir), BootstrapCredential: cred,
		SocketPath: socket, LocalUIDs: uids, Version: e.Version, PlatformFacets: e.Wiring.PlatformFacets, Log: log})
	return s.Run(ctx)
}
