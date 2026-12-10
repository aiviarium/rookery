package data

import "testing"

// The rest of this package's checks are the conformance suite in
// package data_test: one set of checks, named by the spec's rules, that
// every backend runs (storage.conformance.one_suite).

func TestKeyOf(t *testing.T) {
	for name, want := range map[string]string{
		"Kestrel": "KEST", "Kestrel Web Console": "KWC", "A": "AX", "42": "S42", "": "SX",
		"ox": "OX", "Über Planung": "BP", "one two three four five": "OTTF",
	} {
		if got := KeyOf(name); got != want {
			t.Errorf("KeyOf(%q) = %q, want %q", name, got, want)
		}
		if err := checkKey(KeyOf(name)); err != nil {
			t.Errorf("KeyOf(%q): %v", name, err)
		}
	}
}
