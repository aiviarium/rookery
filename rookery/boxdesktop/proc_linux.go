//go:build linux

package boxdesktop

import "syscall"

// signalStop asks a recording to stop and write its file.
func signalStop(pid int) error { return syscall.Kill(pid, syscall.SIGINT) }

// pidAlive says whether a process still runs.
func pidAlive(pid int) bool { return syscall.Kill(pid, 0) == nil }
