package config

import (
	"path/filepath"
	"testing"
)

func TestStateFileIsInTheServeDirectory(t *testing.T) {
	if got, want := StateFile("/srv/rookery"), filepath.Join(ServeDir("/srv/rookery"), "rookery.db"); got != want {
		t.Fatalf("StateFile = %s, want %s", got, want)
	}
}
