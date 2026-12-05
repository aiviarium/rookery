//go:build !unix

package state

import "os"

// lockFile does nothing: rookery serve runs on Linux alone, and the other
// systems build the program for its CLI.
func lockFile(string) (*os.File, error) { return nil, nil }

func unlockFile(*os.File) {}
