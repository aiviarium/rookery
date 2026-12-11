package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/aiviarium/sparrow/go/keyauth"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostassets"
	"github.com/aiviarium/rookery/rookery/serve"
)

// localHub is the local hub a single-machine install runs on
// (rookery.topology.single_machine_hub): the descriptor Sparrow's `sparrow
// hub` keeps, and its administrator's key.
type localHub struct {
	dir string
	key *keyauth.Key
	// ws is the endpoint the hub had when this server started.
	ws string
}

// singleServer is the config of a single-machine install: its state
// directory and sealing key made if they are not there, and the local hub
// it runs on. There is no state kept without a hub to run on.
func singleServer(e *Env) (*config.Server, *localHub, error) {
	l := &localHub{dir: config.LocalHubDir()}
	d, err := config.ReadLocalHub(l.dir)
	if err != nil {
		return nil, nil, err
	}
	l.ws = d.WebSocketURL
	if l.key, err = keyauth.Load(d.KeyFile); err != nil {
		return nil, nil, fmt.Errorf("the local hub administrator's key: %w", err)
	}
	dir, err := config.SingleStateDir()
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("rookery's state directory: %w", err)
	}
	c := config.Single(dir)
	if e.Wiring.NewSecretKey == nil {
		return nil, nil, errors.New("this build makes no sealing key")
	}
	if err := keepFile(c.SecretKeyFile, e.Wiring.NewSecretKey()+"\n"); err != nil {
		return nil, nil, fmt.Errorf("the sealing key: %w", err)
	}
	return c, l, nil
}

// keepFile writes a file readable by its owner only, unless it is there.
func keepFile(path, content string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// endpoints are where the local hub is now, read at each use so a hub that
// restarted is found.
func (l *localHub) endpoints() (*config.Endpoints, error) {
	d, err := config.ReadLocalHub(l.dir)
	if err != nil {
		return nil, err
	}
	return &d.Endpoints, nil
}

// serveHostAssets has the local hub serve the code assets of hosts
// (rookery.hosts.host_clients.assets_served_single): it writes them into the
// hub's assetsDir, and adds the assets folder of the hub's directory to
// hub.json where that names none, which the hub reads when it next starts. The
// file is Sparrow's, so nothing else in it changes.
func (l *localHub) serveHostAssets(log *slog.Logger) error {
	path := filepath.Join(l.dir, config.LocalHubFile)
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var c map[string]json.RawMessage
	if err := json.Unmarshal(b, &c); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var named string
	if raw, ok := c["assetsDir"]; ok {
		if err := json.Unmarshal(raw, &named); err != nil {
			return fmt.Errorf("%s: assetsDir: %w", path, err)
		}
	}
	if named != "" && !filepath.IsAbs(named) {
		log.Warn("the local hub's assetsDir is a relative path, so the host code assets are not written for it", "assetsDir", named)
		return nil
	}
	dir := cmp.Or(named, filepath.Join(l.dir, config.AssetsDirName))
	if err := hostassets.WriteDir(dir); err != nil {
		return err
	}
	if named != "" {
		return nil
	}
	if c["assetsDir"], err = json.Marshal(dir); err != nil {
		return err
	}
	if err := config.Write(path, c, 0o600); err != nil {
		return err
	}
	log.Warn("the local hub serves the host code assets from its next start: its hub.json named no assetsDir", "assetsDir", dir)
	return nil
}

// wire has the server take the hub over with the administrator's key, and
// count that key's holder as Rookery's one administrator.
func (l *localHub) wire(o *serve.Options) {
	o.Single = true
	o.Hub.Administrator = l.key.Principal()
	o.Hub.BootstrapAuth = func() *wire.Auth {
		ws := l.ws
		if d, err := config.ReadLocalHub(l.dir); err == nil {
			ws = d.WebSocketURL
		}
		return l.key.Auth(keyauth.Audience(ws), time.Now())
	}
}
