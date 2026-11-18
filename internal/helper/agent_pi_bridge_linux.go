package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"syscall"
	"unicode/utf8"
)

const maxPiBridgeReply = 32 << 10

func piBridgeCall(ctx context.Context, env Env, pid int, request piBridgeRequest) (piBridgeResponse, bool) {
	var response piBridgeResponse
	home, err := env.homeDir()
	if err != nil || !path.IsAbs(home) || pid <= 0 || env.Getuid == nil || env.ProcRoot == "" {
		return response, false
	}
	dir := path.Join(home, ".phroura", "run", "pi")
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || !processOwnedBy(info, env) {
		return response, false
	}
	name := path.Join(dir, strconv.Itoa(pid)+".sock")
	info, err = os.Lstat(name)
	if err != nil || info.Mode().Type() != os.ModeSocket || info.Mode().Perm() != 0600 || !processOwnedBy(info, env) {
		return response, false
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", name)
	if err != nil {
		return response, false
	}
	defer conn.Close()
	if !piBridgePeer(conn.(*net.UnixConn), pid, env.Getuid()) {
		return response, false
	}
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return response, false
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if ctx.Err() != nil || json.NewEncoder(conn).Encode(request) != nil {
		return response, false
	}
	limit := int64(maxPiBridgeReply)
	if request.Op == "models" && !request.CurrentOnly {
		limit = 256 << 10
	}
	line, err := bufio.NewReader(io.LimitReader(conn, limit)).ReadBytes('\n')
	if err != nil || !utf8.Valid(line) || json.Unmarshal(line, &response) != nil || response.Version != piBridgeVersion {
		return piBridgeResponse{}, false
	}
	return response, true
}

func piBridgePeer(conn *net.UnixConn, pid, uid int) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var matches bool
	err = raw.Control(func(fd uintptr) {
		cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		matches = err == nil && int(cred.Pid) == pid && int(cred.Uid) == uid
	})
	return err == nil && matches
}
