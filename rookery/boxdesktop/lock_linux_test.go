//go:build linux

package boxdesktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLockFallsBackWhenPrimaryIsNotWritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dir := t.TempDir()
	ro := filepath.Join(dir, "readonly")
	if err := os.Mkdir(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(ro, 0o755) }()
	fallback := filepath.Join(dir, "fallback")
	folder, release, err := lockWith(filepath.Join(ro, "1001"), fallback)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if folder != fallback {
		t.Errorf("locked %s", folder)
	}
	if _, err := os.Stat(filepath.Join(fallback, "desktop.lock")); err != nil {
		t.Error(err)
	}
	if st, _ := os.Stat(fallback); st.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestFolderUsesTheRuntimeDirectory(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/7")
	if Folder() != "/run/user/7" {
		t.Error(Folder())
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	if Folder() != fallbackFolder() {
		t.Error(Folder())
	}
}
