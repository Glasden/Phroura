//go:build !windows

package main

func downloadsDirectory() string { return fallbackDownloadsDirectory() }
