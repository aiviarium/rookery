package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/aiviarium/sparrow/go/keyauth"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/config"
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
