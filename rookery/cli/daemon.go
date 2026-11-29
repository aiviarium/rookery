package cli

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubdial"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/mesh/authority"
	"github.com/aiviarium/rookery/rookery/mesh/nebcfg"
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
	o := serve.Options{Platform: p, Dial: hubdial.FromDataDir(hc.DataDir), BootstrapCredential: cred,
		SocketPath: socket, LocalUIDs: uids, Version: e.Version, PlatformFacets: e.Wiring.PlatformFacets, Log: log}
	if c.Mesh != nil {
		if o.Mesh, err = meshOptions(c.Mesh, hc); err != nil {
			return err
		}
	}
	if e.Wiring.ServeParts != nil {
		if err := e.Wiring.ServeParts(ctx, p, &c, hc, &o); err != nil {
			return err
		}
	}
	return serve.New(o).Run(ctx)
}

// meshOptions turn server.json's mesh into the authority's configuration.
func meshOptions(m *config.ServerMesh, hc *hubserver.Config) (*serve.MeshOptions, error) {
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
	cfg := authority.Config{Network: network, Lighthouses: lhs, HubPort: m.HubPort, MTU: m.MTU, TLSCA: tlsCA,
		Import: authority.ImportFiles{OnlineCert: m.OnlineCert, OnlineKey: m.OnlineKey, OfflineCert: m.OfflineCert},
		Hub: func() (authority.HubAccess, error) {
			eps, err := hubserver.ReadEndpoints(hc.DataDir)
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
	if hc.OIDC != nil {
		cfg.Identity = &authority.Identity{Issuer: hc.OIDC.Issuer, ClientID: hc.OIDC.ClientID}
	}
	return &serve.MeshOptions{Config: cfg, BlocklistFile: m.BlocklistFile}, nil
}
