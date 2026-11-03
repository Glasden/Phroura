//go:build !windows

package main

import "github.com/egoist/mygo"

func downloadsDirectory() string { return fallbackDownloadsDirectory() }

func (p *platform) OpenLocal(localPath string) error { return mygo.Shell.OpenPath(localPath) }
