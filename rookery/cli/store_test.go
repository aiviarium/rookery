package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/config"
)

// rookery.setup.upgrade.no_earlier_store
func TestRefuseEarlierStore(t *testing.T) {
	data := t.TempDir()
	if err := refuseEarlierStore(data); err != nil {
		t.Fatalf("an empty data directory: %v", err)
	}
	if err := os.MkdirAll(config.ServeDir(data), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.StoreFile(data), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := refuseEarlierStore(data); err != nil {
		t.Fatalf("this release's store: %v", err)
	}
	if err := os.WriteFile(filepath.Join(config.ServeDir(data), "rookery.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := refuseEarlierStore(data)
	if err == nil || !strings.Contains(err.Error(), "install the server afresh") || !strings.Contains(err.Error(), "enrol its hosts again") {
		t.Fatalf("an earlier store: %v", err)
	}
}
