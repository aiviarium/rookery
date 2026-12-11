package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// A single-machine install (rookery.topology.shape.single_machine) is
// `rookery serve` with no server.json, on the local hub `sparrow hub` runs
// with no configuration. It keeps its state in one directory, directly in
// it: rookery.db, blobs/, seal.key.

// SingleStateDir is a single-machine install's state directory:
// $XDG_STATE_HOME/rookery, else ~/.local/state/rookery.
func SingleStateDir() (string, error) {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "rookery"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("no state directory: %w (set XDG_STATE_HOME or HOME)", err)
	}
	return filepath.Join(home, ".local", "state", "rookery"), nil
}

// Single is the Server of a single-machine install whose state is in dir.
func Single(dir string) *Server {
	return &Server{DataDir: dir, SecretKeyFile: filepath.Join(dir, "seal.key"), Single: true}
}

// LocalHubDir is the state directory of Sparrow's local hub: $SPARROW_HUB_DIR,
// else sparrow/hub in the state directory, as the sparrow program finds it.
func LocalHubDir() string {
	if d := os.Getenv("SPARROW_HUB_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "sparrow", "hub")
	}
	if home, err := os.UserHomeDir(); err == nil && runtime.GOOS == "linux" {
		return filepath.Join(home, ".local", "state", "sparrow", "hub")
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "sparrow", "hub")
}

// RunningFile is the descriptor a running local hub writes in its state
// directory.
const RunningFile = "running.json"

// LocalHubFile is the configuration of the local hub in its state directory,
// the static file Sparrow made at its first start.
const LocalHubFile = "hub.json"

// ErrNoLocalHub says no local hub runs.
var ErrNoLocalHub = errors.New(`no hub: start one with "sparrow hub"`)

// LocalHub is a running local hub: where it is reached, the pin of its
// certificate and the key of its administrator.
type LocalHub struct {
	Endpoints
	// WebSocketURL is the endpoint the administrator's key is signed for.
	WebSocketURL string
	// KeyFile is the file of the administrator's key.
	KeyFile string
}

// ReadLocalHub reads the descriptor of the local hub in dir (LocalHubDir).
// It returns ErrNoLocalHub when there is none.
func ReadLocalHub(dir string) (*LocalHub, error) {
	b, err := os.ReadFile(filepath.Join(dir, RunningFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoLocalHub
	}
	if err != nil {
		return nil, err
	}
	var d struct {
		WebSocket string `json:"websocket"`
		Key       string `json:"key"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("%s: %w", RunningFile, err)
	}
	e, err := ParseEndpoints(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", RunningFile, err)
	}
	if d.WebSocket == "" || d.Key == "" {
		return nil, fmt.Errorf("%s names no endpoint or no key", RunningFile)
	}
	return &LocalHub{Endpoints: *e, WebSocketURL: d.WebSocket, KeyFile: d.Key}, nil
}
