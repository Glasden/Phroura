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
	"strings"
	"syscall"

	"phroura/internal/proto"
)

const maxOpenCodeMetadata = 8 << 10

func openCodeRouteCall(ctx context.Context, env Env, pid int, withServer bool) (openCodeRoute, bool) {
	var route openCodeRoute
	request := []byte{0}
	if withServer {
		request[0] = 1
	}
	ok := openCodePluginCall(ctx, env, pid, request, &route)
	return route, ok
}

func openCodeSubmitCall(ctx context.Context, env Env, pid int, text string) (openCodeSubmitReply, bool) {
	body, err := json.Marshal(struct {
		Text string `json:"text"`
	}{Text: text})
	if err != nil {
		return openCodeSubmitReply{}, false
	}
	request := make([]byte, 1, len(body)+2)
	request[0] = 2
	request = append(request, body...)
	request = append(request, '\n')
	var reply struct {
		Version   int    `json:"version"`
		Sent      *bool  `json:"sent"`
		SessionID string `json:"sessionID"`
		Reason    string `json:"reason"`
	}
	if !openCodePluginCall(ctx, env, pid, request, &reply) || reply.Version != openCodePluginVersion ||
		reply.Sent == nil || *reply.Sent && !proto.ValidOpenCodeSessionID(reply.SessionID) {
		return openCodeSubmitReply{}, false
	}
	return openCodeSubmitReply{Sent: *reply.Sent, Reason: reply.Reason}, true
}

func dialOpenCodePlugin(ctx context.Context, env Env, pid int) *net.UnixConn {
	home, err := env.homeDir()
	if err != nil || !path.IsAbs(home) || env.Getuid == nil || pid <= 0 {
		return nil
	}
	directory := path.Join(home, ".phroura", "run", "opencode")
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || !processOwnedBy(info, env) {
		return nil
	}
	name := path.Join(directory, strconv.Itoa(pid)+".sock")
	info, err = os.Lstat(name)
	if err != nil || info.Mode().Type() != os.ModeSocket || info.Mode().Perm() != 0600 || !processOwnedBy(info, env) {
		return nil
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", name)
	if err != nil {
		return nil
	}
	unix := conn.(*net.UnixConn)
	if !openCodePeer(unix, pid, env.Getuid()) {
		unix.Close()
		return nil
	}
	return unix
}

func openCodePluginCall(ctx context.Context, env Env, pid int, request []byte, reply any) bool {
	conn := dialOpenCodePlugin(ctx, env, pid)
	if conn == nil {
		return false
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return false
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if ctx.Err() != nil {
		return false
	}
	if _, err := conn.Write(request); err != nil {
		return false
	}
	limit := int64(maxOpenCodeMetadata)
	if request[0] == 3 {
		limit = 400 << 10 // The plugin projects at most 384 KiB of catalog options.
	}
	line, err := bufio.NewReader(io.LimitReader(conn, limit)).ReadBytes('\n')
	return err == nil && json.Unmarshal(line, reply) == nil
}

func openCodePeer(conn *net.UnixConn, pid, uid int) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var matches bool
	err = raw.Control(func(fd uintptr) {
		cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		matches = err == nil && cred.Pid == int32(pid) && cred.Uid == uint32(uid)
	})
	return err == nil && matches
}

func openCodeConnection(ctx context.Context, env Env, route openCodeRoute) (*openCodeClient, bool) {
	if env.ProcRoot == "" || route.ServerPID <= 0 || !strings.HasPrefix(route.ServerVersion, "2.") {
		return nil, false
	}
	proc := path.Join(env.ProcRoot, strconv.Itoa(route.PID))
	data := readSelfStateFile(env, path.Join(proc, "environ"), maxCmdlineSize)
	if len(data) == 0 || data[len(data)-1] != 0 {
		return nil, false
	}
	var home, state, password string
	for item := range strings.SplitSeq(string(data), "\x00") {
		key, value, _ := strings.Cut(item, "=")
		switch key {
		case "HOME":
			home = value
		case "XDG_STATE_HOME":
			state = value
		case "OPENCODE_PASSWORD":
			password = value
		}
	}
	url, explicit := openCodeServerArgument(readArgv(path.Join(proc, "cmdline")))
	if !explicit {
		if !path.IsAbs(state) {
			if !path.IsAbs(home) {
				return nil, false
			}
			state = path.Join(home, ".local", "state")
		}
		f, info, _, err := openChatFile(path.Join(state, "opencode", "service.json"), env)
		if err != nil {
			return nil, false
		}
		defer f.Close()
		if info.Mode().Perm() != 0600 || info.Size() > maxOpenCodeMetadata {
			return nil, false
		}
		registration := struct {
			Version  string `json:"version"`
			PID      int    `json:"pid"`
			URL      string `json:"url"`
			Password string `json:"password"`
		}{}
		b, err := io.ReadAll(io.LimitReader(f, maxOpenCodeMetadata+1))
		if err != nil || len(b) > maxOpenCodeMetadata || json.Unmarshal(b, &registration) != nil ||
			registration.PID != route.ServerPID || registration.Version != route.ServerVersion {
			return nil, false
		}
		url, password = registration.URL, registration.Password
	}
	client, err := newOpenCodeClient(url, password)
	if err != nil {
		return nil, false
	}
	info, err := client.info(ctx)
	if err != nil || info.PID != route.ServerPID || info.Version != route.ServerVersion {
		return nil, false
	}
	return client, true
}

func openCodeServerArgument(argv []string) (string, bool) {
	for i, arg := range argv {
		if i == 0 {
			continue
		}
		if arg == "--" {
			break
		}
		if value, ok := strings.CutPrefix(arg, "--server="); ok {
			return value, true
		}
		if arg == "--server" {
			if i+1 < len(argv) {
				return argv[i+1], true
			}
			return "", true
		}
	}
	return "", false
}
