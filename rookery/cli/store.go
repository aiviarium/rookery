package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/store"
)

// openStore opens rookery serve's store: the Postgres database server.json
// names, else the SQLite file in the data directory. It refuses a data
// directory that holds the store of a release before the one backend
// (rookery.setup.upgrade.no_earlier_store).
func openStore(ctx context.Context, c *config.Server, log *slog.Logger) (*store.Store, error) {
	if !c.Single {
		if err := refuseEarlierStore(c.DataDir); err != nil {
			return nil, err
		}
	}
	key, err := seal.LoadKey(c.SecretKeyFile)
	if err != nil {
		return nil, fmt.Errorf("the store's sealing key: %w", err)
	}
	url, err := c.DatabaseURL()
	if err != nil {
		return nil, err
	}
	path := c.StoreFile()
	st, err := store.Open(ctx, store.Options{Postgres: url, Path: path, Key: key, Log: log})
	if err != nil {
		if url != "" {
			return nil, fmt.Errorf("cannot open the store in the database server.json names: %w", err)
		}
		return nil, fmt.Errorf("cannot open the store %s: %w", path, err)
	}
	return st, nil
}

// refuseEarlierStore fails when the data directory holds an earlier
// release's store, which this release doesn't read and doesn't carry over.
func refuseEarlierStore(data string) error {
	old := config.EarlierStoreFile(data)
	switch _, err := os.Stat(old); {
	case err == nil:
		return fmt.Errorf("%s is the store of a release before this one, which this release can't read: install the server afresh with a new data directory and enrol its hosts again", old)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("checking for an earlier store: %w", err)
	}
}
