//go:build linux

package boxdesktop

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

func fallbackFolder() string { return fmt.Sprintf("/tmp/rookery-%d", os.Getuid()) }

// Folder holds the desktop lock and the pause marker: the runtime
// directory, or /tmp/rookery-UID without one.
func Folder() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return dir
	}
	return fallbackFolder()
}

// lockAt holds the desktop lock of a folder, making it (mode 0700) first.
func lockAt(folder string) (func(), error) {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(folder, "desktop.lock"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o666)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// lockWith takes the lock in primary, or in fallback when primary is not
// writable.
func lockWith(primary, fallback string) (string, func(), error) {
	release, err := lockAt(primary)
	if err == nil {
		return primary, release, nil
	}
	if !errors.Is(err, fs.ErrPermission) || fallback == primary {
		return "", nil, err
	}
	release, err = lockAt(fallback)
	if err != nil {
		return "", nil, err
	}
	return fallback, release, nil
}

func lockDesktop() (string, func(), error) { return lockWith(Folder(), fallbackFolder()) }
