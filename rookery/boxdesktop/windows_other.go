//go:build !linux

package boxdesktop

import "context"

// WatchWindows watches a Linux desktop; there is none here.
func (d *Desktop) WatchWindows(context.Context, Reporter) error { return errLinux }

func execStream(context.Context, []string, func(string)) error { return errLinux }
