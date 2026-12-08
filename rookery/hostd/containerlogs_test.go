package hostd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A container host's log leaves out the kernel's and the audit log, which
// are the machine's it runs on (mono#240).
func TestContainerLogsAreItsOwn(t *testing.T) {
	if got := ownTransports(false); got != nil {
		t.Errorf("a machine's log is narrowed: %v", got)
	}
	got := strings.Join(ownTransports(true), " ")
	if strings.Contains(got, "kernel") || strings.Contains(got, "audit") || !strings.Contains(got, "_TRANSPORT=journal") {
		t.Errorf("a container's matches: %s", got)
	}
	dir := t.TempDir()
	old := containerFile
	t.Cleanup(func() { containerFile = old })
	containerFile = filepath.Join(dir, "container")
	if inContainer() {
		t.Error("a host without the file is a container")
	}
	if err := os.WriteFile(containerFile, []byte("docker\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !inContainer() {
		t.Error("a host with the file is not a container")
	}
}
