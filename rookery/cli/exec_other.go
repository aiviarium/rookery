//go:build !unix

package cli

import "errors"

// execProgram replaces this process with program, which only Unix does.
func execProgram(string, []string, []string) error {
	return errors.New("replacing the process needs Unix")
}
