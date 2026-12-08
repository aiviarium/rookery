//go:build unix

package cli

import "syscall"

// execProgram replaces this process with program.
func execProgram(program string, argv, env []string) error { return syscall.Exec(program, argv, env) }
