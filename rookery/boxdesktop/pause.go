package boxdesktop

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// SetPaused sets or clears the marker that makes the tools that act on
// the desktop refuse, for a person to take over.
func (d *Desktop) SetPaused(on bool) error {
	folder, release, err := d.Lock()
	if err != nil {
		return err
	}
	defer release()
	marker := filepath.Join(folder, paused)
	if on {
		f, err := os.OpenFile(marker, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		return f.Close()
	}
	if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
