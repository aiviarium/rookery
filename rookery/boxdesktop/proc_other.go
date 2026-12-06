//go:build !linux

package boxdesktop

// signalStop cannot stop a recording off Linux.
func signalStop(int) error { return errLinux }

// pidAlive answers false off Linux, which has no recordings.
func pidAlive(int) bool { return false }
