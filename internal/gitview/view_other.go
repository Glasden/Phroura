//go:build !linux

package gitview

import "os"

func ownedByCurrentUser(os.FileInfo) bool  { return false }
func realDirectory(string) (string, error) { return "", os.ErrInvalid }
func bootID() string                       { return "" }
func pidNamespace() uint64                 { return 0 }
func processGone(int) bool                 { return false }
func writeNewFile(string, []byte) error    { return os.ErrInvalid }
func openHEAD(string) (*os.File, error)    { return nil, os.ErrInvalid }
