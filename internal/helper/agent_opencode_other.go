//go:build !linux

package helper

import "context"

func openCodeRouteCall(context.Context, Env, int, bool) (openCodeRoute, bool) {
	return openCodeRoute{}, false
}

func openCodeConnection(context.Context, Env, openCodeRoute) (*openCodeClient, bool) {
	return nil, false
}
