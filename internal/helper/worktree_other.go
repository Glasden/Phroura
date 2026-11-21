//go:build !unix

package helper

import "errors"

func worktreeRmdir(string) error {
	return errors.New("unsupported platform")
}
