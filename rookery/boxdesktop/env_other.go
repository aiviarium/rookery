//go:build !linux

package boxdesktop

// EnterEnvironment does nothing off Linux.
func EnterEnvironment([]string) {}
