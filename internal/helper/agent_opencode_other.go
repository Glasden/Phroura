//go:build !linux

package helper

import "context"

func openCodePluginCall(context.Context, Env, int, []byte, any) bool { return false }

func openCodeRouteCall(context.Context, Env, int, bool) (openCodeRoute, bool) {
	return openCodeRoute{}, false
}

func openCodeSubmitCall(context.Context, Env, int, string) (openCodeSubmitReply, bool) {
	return openCodeSubmitReply{}, false
}

func openCodeConnection(context.Context, Env, openCodeRoute) (*openCodeClient, bool) {
	return nil, false
}
