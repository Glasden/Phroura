//go:build !unix

package helper

import (
	"context"
	"errors"
)

func delegateCheckLock(context.Context, string) (func(), error) {
	return nil, errors.New("delegation check locks are unsupported on this platform")
}
