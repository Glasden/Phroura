package chana

import (
	"bytes"
	"context"
	"net"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/helper"
	"phroura/internal/proto"
)

// Real helper CLI and channel A exchange NDJSON over a private Unix socket.
// No sshd, credentials, home configuration or external HTTP request is used.
func TestPreviewCLIConfirmation(t *testing.T) {
	dir, err := os.MkdirTemp("", "ph-permission-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := path.Join(dir, "phroura.sock")
	if err := os.WriteFile(path.Join(dir, proto.TokenName), []byte(testToken), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	cards := make(chan PendingRequest, 8)
	host := hostFunc(func(context.Context, string, string) ([]string, error) { return nil, nil })
	a := newChannel(Options{Previewer: host, OnRequest: func(r PendingRequest) { cards <- r }}, testToken)
	a.start(l)
	defer a.Close()
	env := helper.Env{Getenv: func(key string) string {
		if key == proto.SocketEnv {
			return sock
		}
		return ""
	}, Getwd: func() (string, error) { return "/srv/app", nil }, Getppid: func() int { return 7 }}
	run := func(args ...string) (int, string, string) {
		var out, stderr bytes.Buffer
		code := helper.Run(env, args, &out, &stderr)
		return code, out.String(), stderr.String()
	}
	code, out, stderr := run("preview", "http://example.com", "--wait", "0")
	r := receiveCard(t, cards)
	if code != 5 || !strings.Contains(out, "pending "+r.ID) || !strings.Contains(stderr, "waiting for user ("+r.ID+")") {
		t.Fatalf("CLI pending %d %q %q", code, out, stderr)
	}
	if calls, _ := host.snapshot(); len(calls) != 0 {
		t.Fatal("CLI preview loaded before approval")
	}
	if !r.Decide(Allow) {
		t.Fatal("approval failed")
	}
	code, out, stderr = run("wait", r.ID, "--timeout", "1")
	if code != 0 || !strings.Contains(out, "opened http://example.com/ in phroura (pv_") || strings.Contains(out, "tunnel") || stderr != "" {
		t.Fatalf("CLI wait %d %q %q", code, out, stderr)
	}
	code, _, _ = run("preview", "http://example.com", "--wait", "0")
	r = receiveCard(t, cards)
	if code != 5 {
		t.Fatal("second CLI preview")
	}
	code, _, _ = run("cancel")
	if code != 0 {
		t.Fatal("cancel without ID")
	}
	code, _, _ = run("wait", r.ID)
	if code != 4 {
		t.Fatal("cancelled result")
	}
}
