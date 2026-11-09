//go:build !unix

package helper

import (
	"context"
	"errors"
	"os"
)

func delegateCheckLock(context.Context, *os.Root) (func(), error) {
	return nil, errors.New("delegation check locks are unsupported on this platform")
}
