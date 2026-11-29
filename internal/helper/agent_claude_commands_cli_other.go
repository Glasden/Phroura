//go:build !linux

package helper

import (
	"context"
	"os"
)

func (*cli) keepCommandsReport(context.Context, string, []reportedCommand) {}

func tryLockCommandsDirectory(*os.File) (func(), bool) { return func() {}, false }
