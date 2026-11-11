//go:build unix

package helper

import "syscall"

// execProgram replaces the process with program (§7.9).
func execProgram(program string, argv, env []string) error {
	return syscall.Exec(program, argv, env)
}
