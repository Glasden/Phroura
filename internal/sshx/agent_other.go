//go:build !windows

package sshx

import (
	"context"
	"net"
)

func defaultAgentPath() string { return "" }

func openAgent(ctx context.Context, path string) (agentTransport, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, "unix", path)
}
