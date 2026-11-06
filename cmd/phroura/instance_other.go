//go:build !windows

package main

// holdInstanceFile holds nothing: the terminal's only target is Windows, and
// the tests here start no second instance.
func holdInstanceFile(string) (bool, error) { return true, nil }
