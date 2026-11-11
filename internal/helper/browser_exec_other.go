//go:build !unix

package helper

import "errors"

// execProgram is unix-only: the helper runs on Linux servers (§7.9).
func execProgram(string, []string, []string) error {
	return errors.New("not supported on this system")
}
