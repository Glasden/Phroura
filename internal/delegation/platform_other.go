//go:build !unix

package delegation

import (
	"errors"
	"os"
	"os/exec"
)

func lockFile(*os.File, bool) error {
	return errors.New("delegation locks are unsupported on this platform")
}
func lockBusy(error) bool              { return false }
func exclusiveLeaseHeld(*os.File) bool { return false }
func configureProcess(*exec.Cmd) error {
	return errors.New("delegation process groups are unsupported on this platform")
}
func killProcessGroup(*exec.Cmd) {}

func openFactsFile(root *os.Root, filename string) (*os.File, error) { return root.Open(filename) }
