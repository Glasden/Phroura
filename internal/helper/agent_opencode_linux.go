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
)

const maxOpenCodeRoute = 8 << 10

func openCodeRouteCall(ctx context.Context, env Env, pid int, withServer bool) (openCodeRoute, bool) {
	var route openCodeRoute
	home, err := env.homeDir()
	if err != nil || !path.IsAbs(home) || env.Getuid == nil || pid <= 0 {
		return route, false
	}
	directory := path.Join(home, ".phroura", "run", "opencode")
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || !processOwnedBy(info, env) {
		return route, false
	}
	name := path.Join(directory, strconv.Itoa(pid)+".sock")
	info, err = os.Lstat(name)
	if err != nil || info.Mode().Type() != os.ModeSocket || info.Mode().Perm() != 0600 || !processOwnedBy(info, env) {
		return route, false
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", name)
	if err != nil {
		return route, false
	}
	defer conn.Close()
	if !openCodePeer(conn.(*net.UnixConn), pid, env.Getuid()) {
		return route, false
	}
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return route, false
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	request := []byte{0}
	if withServer {
		request[0] = 1
	}
	if _, err := conn.Write(request); err != nil {
		return route, false
	}
	line, err := bufio.NewReader(io.LimitReader(conn, maxOpenCodeRoute)).ReadBytes('\n')
	if err != nil || json.Unmarshal(line, &route) != nil {
		return route, false
	}
	return route, true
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
		if info.Mode().Perm() != 0600 || info.Size() > maxOpenCodeRoute {
			return nil, false
		}
		registration := struct {
			Version  string `json:"version"`
			PID      int    `json:"pid"`
			URL      string `json:"url"`
			Password string `json:"password"`
		}{}
		b, err := io.ReadAll(io.LimitReader(f, maxOpenCodeRoute+1))
		if err != nil || len(b) > maxOpenCodeRoute || json.Unmarshal(b, &registration) != nil ||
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
