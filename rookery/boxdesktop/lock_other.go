//go:build !linux

package boxdesktop

import "errors"

var errLinux = errors.New("box desktop runs on a Linux host")

// Folder is where the lock would be; there is none off Linux.
func Folder() string { return "" }

func lockDesktop() (string, func(), error) { return "", nil, errLinux }
