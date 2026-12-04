// Package race says whether the race detector is on, for the tests of
// embedded Nebula.
package race

import "testing"

// SkipNebula skips a test that runs embedded Nebula when the race detector
// is on. Nebula 1.12.0 reads a handshake's packet store without its lock
// when it logs a finished handshake (handshake_manager.go:1069), and the
// detector reports it in some runs. `make test` runs these tests again
// without the detector, by the names in the Makefile's NEBULA_RUN.
func SkipNebula(t testing.TB) {
	t.Helper()
	if Enabled {
		t.Skip("embedded Nebula 1.12.0 has a data race in its handshake log; run without -race")
	}
}
