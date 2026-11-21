//go:build !unix

package helper

import (
	"errors"
	"os"
)

func worktreeRmdir(string) error {
	return errors.New("unsupported platform")
}

func worktreeFdExecDir(_ *os.File, fallback string) string {
	return fallback
}

func worktreeVerifyFdPath(_ *os.File, _ string) error {
	return nil
}
