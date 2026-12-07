package cli

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/install"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/logring"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
	"github.com/aiviarium/rookery/rookery/migrateidentity"
	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/serve"
	"github.com/aiviarium/rookery/rookery/state"
	"github.com/aiviarium/rookery/rookery/upgrade"
	"github.com/aiviarium/rookery/rookery/webbuild"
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
	return c.Hub.WriteSparrowConfig(config.HubDir(c.DataDir))
}

func runServe(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "serve")
	path := fs.String("config", config.ServerFile, "the server's config file")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := config.ReadServer(*path)
	if err != nil {
		return err
	}
	problems := logring.New(200)
	log := slog.New(problems.Handler(logger(e.Stderr, c.Log).Handler()))
	cred, err := config.ReadSecret(c.Hub.Bootstrap.CredentialFile)
	if err != nil {
		return fmt.Errorf("the hub's bootstrap credential: %w", err)
	}
	if e.Wiring.ServePlugins == nil {
		return fmt.Errorf("this build has no plugins")
	}
	warnIgnored(log, c)
	serveDir := config.ServeDir(c.DataDir)
	if err := os.MkdirAll(serveDir, 0o700); err != nil {
		return fmt.Errorf("rookery serve's directory: %w", err)
	}
	st, err := state.OpenFile(ctx, config.StateFile(c.DataDir), c.SecretKeyFile, log)
	if err != nil {
		return fmt.Errorf("cannot open the state %s: %w", config.StateFile(c.DataDir), err)
	}
	defer st.Close()
	// rookery serve runs as the rookery account; its own uid is that
	// account's, and root is let in anyway.
	uids := []uint32{uint32(os.Getuid())}
	if uid, ok := localsock.AccountUID(); ok {
		uids = append(uids, uid)
	}
	o := serve.Options{State: st, Dial: hubclient.Local(config.HubDir(c.DataDir)), BootstrapCredential: cred,
		SocketPath: c.Socket(), LocalUIDs: uids, Version: e.Version, Log: log, Problems: problems, Release: release.New(e.Version, "", "")}
	if oc := c.Hub.OIDC; oc != nil {
		if o.Hub.IssuerID, err = oc.IssuerID(); err != nil {
			return err
		}
	}
	o.Backup = facet.BackupFor(c, *path)
	o.HubURL = serverHubURL(c)
	o.EdgeURL = serverEdgeURL(c)
	if o.EdgeURL != "" && c.Install != nil {
		a := install.FromSaved(c.Install)
		a.Mesh = c.Mesh != nil
		a.Defaults()
		n := a.Network()
		o.EdgeAddress, o.EdgeName = n.Edge, n.HubName
		if n.Relayed() {
			o.RelayStatusFile = config.RelayStatusFile(c.DataDir)
		}
	}
	o.LocalHub = func() (string, error) {
		eps, err := config.ReadEndpoints(config.HubDir(c.DataDir))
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
	hubDir := config.HubDir(c.DataDir)
	o.HubPin = func() (string, error) {
		eps, err := config.ReadEndpoints(hubDir)
		if err != nil {
			return "", fmt.Errorf("the hub's endpoints: %w", err)
		}
		return eps.Pin, nil
	}
	o.Hub.EnrolledSecret = enrolledSecret(hubDir)
	o.RehomeFile = filepath.Join(config.ServeDir(c.DataDir), "rehome")
	// With the built-in issuer, rookery serve serves the sign-in and
	// manages its accounts. With another provider, rookery.accounts
	// answers unavailable.
	if c.Issuer != nil || c.LegacyIdentity() {
		o.MigrationResult = func() (rk.Values, error) { return migrateidentity.KeptValues(migrateInvites(c)) }
	}
	switch {
	case c.Issuer != nil:
		if err := wireIssuer(ctx, c, st, log, &o); err != nil {
			return err
		}
	case c.LegacyIdentity():
		// A server of an earlier release keeps its identity stack until an
		// administrator moves it off: a fault in what the move needs is a
		// warning, not a reason to stop the server.
		o.IdentityStack = true
		if err := wireMove(c, st, log, &o); err != nil {
			log.Warn("moving off the identity stack of an earlier release is not possible: "+err.Error(), "err", err)
		}
	}
	wireHubFront(c, log, &o)
	if c.ACME != nil {
		if err := wireACME(c, log, &o); err != nil {
			return err
		}
	}
	o.Web, o.WebDir = &webbuild.Store{Dir: config.WebBuildsDir(config.HubDir(c.DataDir))}, c.Hub.WebDir
	if ch := upgrade.DefaultChannel(); filepath.Clean(c.DataDir) == config.DataDir {
		o.Upgrade = &ch
	}
	if c.Release != nil {
		o.ReleaseSource = release.Source{Repo: c.Release.Repo, URL: c.Release.URL}
	}
	if c.Mesh != nil {
		if o.Mesh, err = meshOptions(c); err != nil {
			return err
		}
	}
	if err := e.Wiring.ServePlugins(ctx, st, c, &o); err != nil {
		return err
	}
	return serve.New(o).Run(ctx)
}

// warnIgnored says which fields of server.json rookery serve no longer
// reads, so an old file is not mistaken for one that works.
func warnIgnored(log *slog.Logger, c *config.Server) {
	for _, name := range c.Ignored {
		if name == "zitadel" {
			log.Warn("server.json still names the identity stack of an earlier release: it runs on as the provider hub.oidc names, and rookery.accounts answers unavailable while it does")
			continue
		}
		log.Warn("server.json " + name + " is ignored: rookery serve keeps its state in a file and runs none of the platform's parts")
	}
}

// meshOptions turn server.json's mesh into the authority's configuration.
func meshOptions(c *config.Server) (*serve.MeshOptions, error) {
	m := c.Mesh
	network, err := netip.ParsePrefix(m.Network)
	if err != nil {
		return nil, fmt.Errorf("server.json mesh.network: %w", err)
	}
	var lhs []nebcfg.Lighthouse
	for _, l := range m.Lighthouses {
		lhs = append(lhs, nebcfg.Lighthouse{Overlay: l.Overlay, Public: l.Public})
	}
	var tlsCA []byte
	if m.TLSCAFile != "" {
		if tlsCA, err = os.ReadFile(m.TLSCAFile); err != nil {
			return nil, fmt.Errorf("the mesh's TLS CA: %w", err)
		}
	}
	hubDir := config.HubDir(c.DataDir)
	cfg := authority.Config{Network: network, Lighthouses: lhs, HubPort: m.HubPort, MTU: m.MTU, TLSCA: tlsCA,
		Import: authority.ImportFiles{OnlineCert: config.MeshOnlineCert, OfflineCert: config.MeshOfflineCert,
			OnlineKey: filepath.Join(config.ServeDir(c.DataDir), config.MeshOnlineKeyFile)},
		Hub: func() (authority.HubAccess, error) {
			eps, err := config.ReadEndpoints(hubDir)
			if err != nil {
				return authority.HubAccess{}, err
			}
			pin, err := hex.DecodeString(eps.Pin)
			if err != nil {
				return authority.HubAccess{}, err
			}
			a := authority.HubAccess{Pin: pin}
			if len(eps.WebTransport) > 0 {
				a.URL = eps.WebTransport[0]
			}
			if len(eps.WebSocket) > 0 {
				a.WebSocketURL = eps.WebSocket[0]
			}
			return a, nil
		}}
	if o := c.Hub.OIDC; o != nil {
		cfg.Identity = &authority.Identity{Issuer: o.Issuer, ClientID: o.ClientID}
	}
	return &serve.MeshOptions{Config: cfg, BlocklistFile: m.BlocklistFile}, nil
}
