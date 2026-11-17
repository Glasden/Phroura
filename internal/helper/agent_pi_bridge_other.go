//go:build !linux

package helper

import "context"

func piBridgeCall(context.Context, Env, int, piBridgeRequest) (piBridgeResponse, bool) {
	return piBridgeResponse{}, false
}
