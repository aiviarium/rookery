package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hostassets"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/logring"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/upgrade"
)

// serverHubURL is the hub's base URL that a server.json describes, which
// a move tells hosts and a restored server pushes as their primary.
func serverHubURL(c *config.Server) string {
	if c.Install != nil && c.Install.Address != "" {
		a := install.FromSaved(c.Install)
		a.Defaults()
		return a.Network().HubWeb()
	}
	if c.Hub.Edge != nil && c.Hub.Edge.Name != "" {
		return "https://" + c.Hub.Edge.Name
	}
	return ""
}

// serverEdgeURL is the hub's URL on the edge, "" for a server installed
// without one (an earlier release's --private).
func serverEdgeURL(c *config.Server) string {
	if c.Install != nil && c.Install.Address != "" {
		a := install.FromSaved(c.Install)
		a.Defaults()
		if !a.Private || a.EdgeAddress != "" {
			return a.Network().HubWeb()
		}
		return ""
	}
	if c.Hub.Edge != nil && c.Hub.Edge.Name != "" {
		return "https://" + c.Hub.Edge.Name
	}
	return ""
}

// enrolledSecret reads a secret the hub's enrolment stored in Rookery's
// slice from the hub's own files, which the rookery account owns too.
func enrolledSecret(hubDir string) func(name string) ([]byte, bool) {
	return func(name string) ([]byte, bool) {
		if !strings.HasPrefix(name, hubctl.EnrolledPrefix) || strings.ContainsAny(name, "/\\") {
			return nil, false
		}
		b, err := os.ReadFile(filepath.Join(hubDir, "slices", hubctl.SliceID, "secrets", name))
		if err != nil || len(b) == 0 {
			return nil, false
		}
		return b, true
	}
}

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

func runHubConfig(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "hub-config")
	path := fs.String("config", config.ServerFile, "the server's config file, whose hub section the sparrow hub's config comes from")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := config.ReadServer(*path)
	if err != nil {
		return err
	}
	return writeHubConfig(c)
}

// writeHubConfig writes what the sparrow hub starts from: its config, and the code assets it serves for the
// facets that bring them (rookery.hosts.host_clients.assets_served).
func writeHubConfig(c *config.Server) error {
	dir := config.HubDir(c.DataDir)
	if err := c.Hub.WriteSparrowConfig(dir); err != nil {
		return err
	}
	return hostassets.WriteDir(filepath.Join(dir, config.AssetsDirName))
}

func runServe(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "serve")
	path := fs.String("config", config.ServerFile, "the server's config file; with none given and none at the default path, rookery serve runs as a single machine on the local hub")
	if err := parse(fs, args); err != nil {
		return err
	}
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "config" })
	c, err := config.ReadServer(*path)
	var local *localHub
	if !given && errors.Is(err, os.ErrNotExist) {
		if c, local, err = singleServer(e); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	problems := logring.New(200)
	log := slog.New(problems.Handler(logger(e.Stderr, c.Log).Handler()))
	var cred string
	if local == nil {
		if cred, err = config.ReadSecret(c.Hub.Bootstrap.CredentialFile); err != nil {
			return fmt.Errorf("the hub's bootstrap credential: %w", err)
		}
	}
	if e.Wiring.ServePlugins == nil {
		return fmt.Errorf("this build has no plugins")
	}
	serveDir := c.ServeDir()
	if err := os.MkdirAll(serveDir, 0o700); err != nil {
		return fmt.Errorf("rookery serve's directory: %w", err)
	}
	st, err := openStore(ctx, c, log)
	if err != nil {
		return err
	}
	defer st.Close()
	// rookery serve runs as the rookery account; its own uid is that
	// account's, and root is let in anyway.
	uids := []uint32{uint32(os.Getuid())}
	if uid, ok := localsock.AccountUID(); ok {
		uids = append(uids, uid)
	}
	endpoints := func() (*config.Endpoints, error) { return config.ReadEndpoints(config.HubDir(c.DataDir)) }
	if local != nil {
		endpoints = local.endpoints
	}
	o := serve.Options{State: st, Dial: hubclient.Local(endpoints), BootstrapCredential: cred,
		SocketPath: c.Socket(), LocalUIDs: uids, Version: e.Version, Log: log, Problems: problems, Release: release.New(e.Version, "", "")}
	if local != nil {
		local.wire(&o)
		if err := local.serveHostAssets(log); err != nil {
			log.Warn("the local hub serves no host code assets", "err", err)
		}
	}
	if oc := c.Hub.OIDC; oc != nil {
		if o.Hub.IssuerID, err = oc.IssuerID(); err != nil {
			return err
		}
	}
	if err := wirePlatform(ctx, c, st, o.Hub.IssuerID, log, &o); err != nil {
		return err
	}
	if local == nil {
		o.Backup = facet.BackupFor(c, *path)
	}
	o.HubURL = serverHubURL(c)
	if local != nil {
		// The machine's own host dials the local hub where this server
		// does (rookery.topology.single_machine_hosts).
		if eps, err := local.endpoints(); err == nil && len(eps.Web) > 0 {
			o.HubURL = eps.Web[0]
		}
	}
	o.EdgeURL = serverEdgeURL(c)
	if o.EdgeURL != "" && c.Install != nil {
		a := install.FromSaved(c.Install)
		a.Defaults()
		n := a.Network()
		o.EdgeAddress, o.EdgeName = n.Edge, n.HubName
		if n.Relayed() {
			o.RelayStatusFile = config.RelayStatusFile(c.DataDir)
		}
	}
	o.LocalHub = func() (string, error) {
		eps, err := endpoints()
		if err != nil {
			return "", fmt.Errorf("the hub's endpoints: %w", err)
		}
		for _, w := range eps.Web {
			if u, err := url.Parse(w); err == nil && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") {
				return "https://" + u.Host, nil
			}
		}
		return "", errors.New("the hub lists no loopback address")
	}
	o.HubPin = func() (string, error) {
		eps, err := endpoints()
		if err != nil {
			return "", fmt.Errorf("the hub's endpoints: %w", err)
		}
		return eps.Pin, nil
	}
	if local == nil {
		o.Hub.EnrolledSecret = enrolledSecret(config.HubDir(c.DataDir))
	}
	o.RehomeFile = filepath.Join(serveDir, "rehome")
	// With the built-in issuer, rookery serve serves the sign-in and
	// manages its accounts. Without one, rookery.accounts answers
	// unavailable.
	if c.Issuer != nil {
		if err := wireIssuer(ctx, c, st, log, &o); err != nil {
			return err
		}
	}
	o.Docker = c.Install != nil && c.Install.Docker
	wireHubFront(c, log, &o)
	if c.ACME != nil {
		if err := wireACME(c, log, &o); err != nil {
			return err
		}
	}
	if ch := upgrade.DefaultChannel(); filepath.Clean(c.DataDir) == config.DataDir {
		o.Upgrade = &ch
	}
	if c.Release != nil {
		o.ReleaseSource = release.Source{Repo: c.Release.Repo, URL: c.Release.URL}
	}
	if err := e.Wiring.ServePlugins(ctx, st, c, &o); err != nil {
		return err
	}
	return serve.New(o).Run(ctx)
}
