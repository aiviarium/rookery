package hosts

import (
	"os"
	"testing"
)

// TestMain gives the add job a small rookery binary to copy to hosts.
func TestMain(m *testing.M) {
	f, err := os.CreateTemp("", "rookery-binary-")
	if err == nil {
		_, _ = f.WriteString("the binary")
		_ = f.Close()
		binary = f.Name()
	}
	code := m.Run()
	if err == nil {
		_ = os.Remove(f.Name())
	}
	os.Exit(code)
}
