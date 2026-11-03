package sshx

import (
	"context"
	"net"
	"os"
	"strings"
	"syscall"
)

func defaultAgentPath() string { return `\\.\pipe\openssh-ssh-agent` }

func openAgent(ctx context.Context, path string) (agentTransport, error) {
	lower := strings.ToLower(path)
	if !strings.HasPrefix(lower, `\\.\pipe\`) && !strings.HasPrefix(lower, "//./pipe/") {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", path)
	}
	// Go's runtime poller handles overlapped pipe handles: deadlines and
	// Close then interrupt reads just as they do for a socket.
	type result struct {
		file *os.File
		err  error
	}
	ch := make(chan result)
	go func() {
		file, err := os.OpenFile(path, os.O_RDWR|syscall.FILE_FLAG_OVERLAPPED, 0)
		select {
		case ch <- result{file, err}:
		case <-ctx.Done():
			if file != nil {
				file.Close()
			}
		}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		return r.file, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
