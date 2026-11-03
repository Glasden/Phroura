package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestDisplayCLIParametersAndResults(t *testing.T) {
	dir := t.TempDir()
	shot := proto.PreviewScreenshotResult{Path: "/shots/shot.png", Width: 2560, Height: 1600, Scale: 2, URL: "http://localhost:5173/"}
	tunnel := proto.TunnelOpenResult{ID: "tn_2", RemoteHost: "localhost", RemotePort: 8000, LocalPort: 8000, Created: true, Warnings: []string{}}
	picked := proto.FilePickResult{RequestID: "rq_8", Files: []proto.PickedFile{{Name: "design.png", Path: "/uploads/design.png", Size: 482133}, {Name: "other.jpg", Path: "/uploads/other.jpg", Size: 2}}}
	for _, tc := range []struct {
		name   string
		args   []string
		stdin  string
		method string
		params any
		result any
		out    string
	}{
		{"shot latest", []string{"screenshot"}, "", proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{Wait: 60}, shot, "saved /shots/shot.png (2560x1600 @2x)\n"},
		{"shot preview", []string{"screenshot", "pv_3", "--delay", "0", "--out", "shots/a.png", "--wait", "0"}, "", proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: "pv_3", DelayMs: intPointer(0), Out: path.Join(dir, "shots/a.png")}, shot, "saved /shots/shot.png (2560x1600 @2x)\n"},
		{"shot port", []string{"screenshot", ":5173", "--out", "~/a.png", "--delay=10000"}, "", proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{URL: "http://localhost:5173/", Out: path.Join(dir, "a.png"), DelayMs: intPointer(10000), Wait: 60}, shot, "saved /shots/shot.png (2560x1600 @2x)\n"},
		{"shot url", []string{"screenshot", "https://example.com"}, "", proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{URL: "https://example.com/", Wait: 60}, proto.PreviewScreenshotResult{Path: "/shots/a.png", Width: 900, Height: 600, Scale: 1.5}, "saved /shots/a.png (900x600 @1.5x)\n"},
		{"tunnel open", []string{"tunnel", "open", "8000"}, "", proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 8000, Wait: 60}, tunnel, "tunnel tn_2: local 8000 -> remote localhost:8000\n"},
		{"tunnel options", []string{"tunnel", "open", "8000", "--local=18000", "--host=LOCALHOST.", "--wait=0"}, "", proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 8000, LocalPort: 18000, RemoteHost: "LOCALHOST."}, tunnel, "tunnel tn_2: local 8000 -> remote localhost:8000\n"},
		{"tunnel IPv6", []string{"tunnel", "open", "8000", "--host=::1"}, "", proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 8000, RemoteHost: "::1", Wait: 60}, proto.TunnelOpenResult{ID: "tn_2", RemoteHost: "::1", RemotePort: 8000, LocalPort: 8000, Warnings: []string{}}, "tunnel tn_2: local 8000 -> remote [::1]:8000 (reused)\n"},
		{"tunnel list", []string{"tunnel", "list"}, "", proto.MethodTunnelList, proto.TunnelListParams{}, proto.TunnelListResult{Tunnels: []proto.TunnelEntry{}}, "no tunnels\n"},
		{"tunnel close id", []string{"tunnel", "close", "tn_2"}, "", proto.MethodTunnelClose, proto.TunnelCloseParams{ID: "tn_2", Wait: 60}, proto.TunnelCloseResult{ID: "tn_2"}, "closed tn_2\n"},
		{"tunnel close port", []string{"tunnel", "close", "8000", "--wait=0"}, "", proto.MethodTunnelClose, proto.TunnelCloseParams{RemotePort: 8000}, proto.TunnelCloseResult{ID: "tn_2"}, "closed tn_2\n"},
		{"pick defaults", []string{"pick", "--why", "design"}, "", proto.MethodFilePick, proto.FilePickParams{Why: "design", Wait: 60}, picked, "uploaded /uploads/design.png (482133 bytes)\nuploaded /uploads/other.jpg (2 bytes)\n"},
		{"pick options", []string{"pick", "--why=design", "--multiple", "--accept", " png, .jpg ,C++ ", "--dest", ".", "--wait=0"}, "", proto.MethodFilePick, proto.FilePickParams{Why: "design", Multiple: true, Accept: []string{".png", ".jpg", ".C++"}, Dest: dir}, picked, "uploaded /uploads/design.png (482133 bytes)\nuploaded /uploads/other.jpg (2 bytes)\n"},
		{"pick home", []string{"pick", "--why=design", "--dest=~"}, "", proto.MethodFilePick, proto.FilePickParams{Why: "design", Dest: dir, Wait: 60}, picked, "uploaded /uploads/design.png (482133 bytes)\nuploaded /uploads/other.jpg (2 bytes)\n"},
		{"copy argument", []string{"copy", "你好🌍", "--label", "text"}, "ignored", proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "你好🌍", Label: "text"}, proto.ClipboardWriteResult{}, "copied 3 characters to the clipboard\n"},
		{"copy wait", []string{"copy", "你好🌍", "--wait", "30"}, "", proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "你好🌍", Wait: 30}, proto.ClipboardWriteResult{}, "copied 3 characters to the clipboard\n"},
		{"copy max wait", []string{"copy", "你好🌍", "--wait=600"}, "", proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "你好🌍", Wait: 600}, proto.ClipboardWriteResult{}, "copied 3 characters to the clipboard\n"},
		{"copy stdin", []string{"copy"}, "hello\r\n\n", proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "hello\r\n\n"}, proto.ClipboardWriteResult{}, "copied 8 characters to the clipboard\n"},
		{"copy limit", []string{"copy"}, strings.Repeat("a", proto.MaxClipboardBytes), proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: strings.Repeat("a", proto.MaxClipboardBytes)}, proto.ClipboardWriteResult{}, fmt.Sprintf("copied %d characters to the clipboard\n", proto.MaxClipboardBytes)},
		{"notify defaults", []string{"notify", "task", "done"}, "", proto.MethodNotify, proto.NotifyParams{Body: "task done"}, proto.NotifyResult{Shown: "system"}, "notified (system)\n"},
		{"notify options", []string{"notify", "task failed", "--title=build", "--level=error"}, "", proto.MethodNotify, proto.NotifyParams{Body: "task failed", Title: "build", Level: "error"}, proto.NotifyResult{Shown: "inapp"}, "notified (inapp)\n"},
		{"notify suppressed", []string{"notify", "done", "--level=success"}, "", proto.MethodNotify, proto.NotifyParams{Body: "done", Level: "success"}, proto.NotifyResult{Shown: "suppressed"}, "notified (suppressed)\n"},
		{"notify warning", []string{"notify", "warning", "--level=warning"}, "", proto.MethodNotify, proto.NotifyParams{Body: "warning", Level: "warning"}, proto.NotifyResult{Shown: "system"}, "notified (system)\n"},
		{"notify info", []string{"notify", "info", "--level=info"}, "", proto.MethodNotify, proto.NotifyParams{Body: "info", Level: "info"}, proto.NotifyResult{Shown: "system"}, "notified (system)\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) { return tc.result, nil }})
			env := f.env()
			env.Getwd = func() (string, error) { return dir, nil }
			getenv := env.Getenv
			env.Getenv = func(key string) string {
				if key == "HOME" {
					return dir
				}
				return getenv(key)
			}
			for _, asJSON := range []bool{false, true} {
				env.Stdin = strings.NewReader(tc.stdin)
				args := append([]string(nil), tc.args...)
				want := tc.out
				if asJSON {
					args = append(args, "--json")
					b, err := json.Marshal(tc.result)
					if err != nil {
						t.Fatal(err)
					}
					want = string(b) + "\n"
				}
				code, out, stderr := f.runIn(t, env, args...)
				if code != 0 || out != want || stderr != "" {
					t.Fatalf("json=%v: %d %q %q, want %q", asJSON, code, out, stderr, want)
				}
				got := f.lastCall(t)
				wantParams, _ := json.Marshal(tc.params)
				var before, after any
				json.Unmarshal(wantParams, &before)
				json.Unmarshal(got.params, &after)
				if got.method != tc.method || !reflect.DeepEqual(before, after) {
					t.Fatalf("wire %s %s, want %s %s", got.method, got.params, tc.method, wantParams)
				}
			}
		})
	}
}

func TestDisplayCLILocalValidationNeverConnects(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{})
	dir := t.TempDir()
	if err := os.WriteFile(path.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env := f.env()
	env.Getwd = func() (string, error) { return dir, nil }
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"screenshot", "a", "b"}, 2},
		{[]string{"screenshot", "pv_bad"}, 2},
		{[]string{"screenshot", "pv_1234567890123456789"}, 2},
		{[]string{"screenshot", "ftp://localhost/"}, 2},
		{[]string{"screenshot", "--delay=-1"}, 2},
		{[]string{"screenshot", "--delay=10001"}, 2},
		{[]string{"screenshot", "--delay=1.5"}, 2},
		{[]string{"screenshot", "--delay="}, 2},
		{[]string{"screenshot", "--out=a.jpg"}, 2},
		{[]string{"screenshot", "--out="}, 2},
		{[]string{"screenshot", "--wait=601"}, 2},
		{[]string{"tunnel"}, 2},
		{[]string{"tunnel", "unknown"}, 2},
		{[]string{"tunnel", "open"}, 2},
		{[]string{"tunnel", "open", "0"}, 2},
		{[]string{"tunnel", "open", "65536"}, 2},
		{[]string{"tunnel", "open", "+80"}, 2},
		{[]string{"tunnel", "open", "8000", "--local=0"}, 2},
		{[]string{"tunnel", "open", "8000", "--local=65536"}, 2},
		{[]string{"tunnel", "open", "8000", "--host=localhost:80"}, 2},
		{[]string{"tunnel", "open", "8000", "--host="}, 2},
		{[]string{"tunnel", "open", "8000", "--host=[::1]"}, 2},
		{[]string{"tunnel", "open", "8000", "--wait=-1"}, 2},
		{[]string{"tunnel", "list", "extra"}, 2},
		{[]string{"tunnel", "list", "--wait=1"}, 2},
		{[]string{"tunnel", "close", "tn_bad"}, 2},
		{[]string{"tunnel", "close", "tn_1234567890123456789"}, 2},
		{[]string{"tunnel", "close", "0"}, 2},
		{[]string{"tunnel", "close", "65536"}, 2},
		{[]string{"tunnel", "close", "tn_1", "extra"}, 2},
		{[]string{"tunnel", "close", "tn_1", "--wait=601"}, 2},
		{[]string{"pick"}, 2},
		{[]string{"pick", "extra", "--why=x"}, 2},
		{[]string{"pick", "--why= "}, 2},
		{[]string{"pick", "--why=" + strings.Repeat("x", 501)}, 2},
		{[]string{"pick", "--why=x", "--accept=png,,jpg"}, 2},
		{[]string{"pick", "--why=x", "--accept=*.png"}, 2},
		{[]string{"pick", "--why=x", "--accept=" + strings.Repeat("png,", 20) + "jpg"}, 2},
		{[]string{"pick", "--why=x", "--dest=missing"}, 6},
		{[]string{"pick", "--why=x", "--dest=file"}, 2},
		{[]string{"pick", "--why=x", "--dest="}, 2},
		{[]string{"pick", "--why=x", "--wait=601"}, 2},
		{[]string{"copy", "a", "b"}, 2},
		{[]string{"copy", ""}, 2},
		{[]string{"copy", "\xff"}, 2},
		{[]string{"copy", "x", "--label=" + strings.Repeat("x", 101)}, 2},
		{[]string{"copy", "x", "--wait=-1"}, 2},
		{[]string{"copy", "x", "--wait=601"}, 2},
		{[]string{"copy", "x", "--wait=invalid"}, 2},
		{[]string{"copy", "x", "--wait=1.5"}, 2},
		{[]string{"copy", "x", "--wait="}, 2},
		{[]string{"copy", "x", "--wait"}, 2},
		{[]string{"copy", "x", "--wait=999999999999999999999"}, 2},
		{[]string{"copy", strings.Repeat("x", proto.MaxClipboardBytes+1)}, 2},
		{[]string{"copy", strings.Repeat("\x01", proto.MaxClipboardBytes)}, 1},
		{[]string{"notify"}, 2},
		{[]string{"notify", " "}, 2},
		{[]string{"notify", "x", "--level=bad"}, 2},
		{[]string{"notify", "x", "--level="}, 2},
		{[]string{"notify", "x", "--title= "}, 2},
		{[]string{"notify", "x", "--title=" + strings.Repeat("x", 101)}, 2},
		{[]string{"notify", strings.Repeat("x", 1001)}, 2},
		{[]string{"notify", "\xff"}, 2},
	} {
		code, out, stderr := f.runIn(t, env, tc.args...)
		if code != tc.code || out != "" || stderr == "" {
			t.Fatalf("%s: %d %q %q", tc.args[0], code, out, stderr)
		}
		if tc.args[0] == "copy" && tc.code == 1 && !strings.Contains(stderr, "too_large") {
			t.Fatalf("encoded limit: %q", stderr)
		}
		if tc.args[0] == "copy" && tc.code == 2 && !strings.Contains(stderr, "phroura: usage:") {
			t.Fatalf("copy usage: %q", stderr)
		}
		if tc.code == 6 && !strings.Contains(stderr, "not_found") {
			t.Fatalf("missing directory: %q", stderr)
		}
	}
	for _, stdin := range []io.Reader{nil, strings.NewReader(""), strings.NewReader("\xff"), strings.NewReader(strings.Repeat("x", proto.MaxClipboardBytes+1))} {
		env.Stdin = stdin
		code, _, stderr := f.runIn(t, env, "copy")
		if code != 2 || stderr == "" {
			t.Fatalf("copy stdin: %d %q", code, stderr)
		}
	}
	if n := f.cliConns(t); n != 0 {
		t.Fatalf("invalid/local request opened %d sockets", n)
	}
}

func TestDisplayCLIHelp(t *testing.T) {
	for _, command := range [][]string{{"screenshot"}, {"tunnel"}, {"tunnel", "open"}, {"tunnel", "list"}, {"tunnel", "close"}, {"pick"}, {"copy"}, {"notify"}} {
		for _, flag := range []string{"-h", "--help"} {
			args := append(append([]string(nil), command...), flag)
			code, out, stderr := runCLI(t, Env{}, args...)
			if code != 0 || !strings.Contains(out, "usage: phroura "+strings.Join(command, " ")) || stderr != "" {
				t.Fatalf("%v: %d %q %q", args, code, out, stderr)
			}
			if command[0] == "copy" && (!strings.Contains(out, "[--wait S]") || !strings.Contains(out, "copy card") || !strings.Contains(out, "clicks Copy")) {
				t.Fatalf("copy help: %q", out)
			}
		}
		code, _, stderr := runCLI(t, Env{}, append(append([]string(nil), command...), "--unknown")...)
		if code != 2 || stderr == "" {
			t.Fatalf("unknown flag %v: %d %q", command, code, stderr)
		}
	}
}

func TestDisplayCLIPendingAndErrors(t *testing.T) {
	for _, command := range [][]string{{"screenshot"}, {"tunnel", "open", "8000"}, {"tunnel", "list"}, {"tunnel", "close", "tn_1"}, {"pick", "--why=x"}, {"copy", "你好🌍"}, {"copy", "你好🌍", "--wait=0"}, {"copy", "你好🌍", "--wait", "30"}, {"notify", "done"}} {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			for _, asJSON := range []bool{false, true} {
				f := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, r *proto.Request, _ *proto.Conn) (any, error) {
					if err := r.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: "rq_display", Method: r.Method, Kind: proto.RequestConfirm}); err != nil {
						return nil, err
					}
					return proto.PendingResult{Pending: true, RequestID: "rq_display"}, nil
				}})
				args := append([]string(nil), command...)
				want := "pending rq_display — run: phroura wait rq_display\n"
				wantCode := proto.ExitPending
				wantStderr := "phroura: waiting for user (rq_display). If this command is killed by a timeout, run: phroura wait rq_display\n"
				if command[0] == "copy" {
					wantCode = proto.ExitOK
					want = "offered 3 characters on a copy card (rq_display); the user copies them with a click\n"
					if len(command) < 4 {
						wantStderr = ""
					}
				}
				if asJSON {
					args = append(args, "--json")
					want = "{\"pending\":true,\"requestId\":\"rq_display\"}\n"
				}
				code, out, stderr := f.run(t, args...)
				if code != wantCode || out != want || stderr != wantStderr {
					t.Fatalf("json=%v: %d %q %q", asJSON, code, out, stderr)
				}
				if command[0] == "copy" {
					var p struct {
						Wait *int `json:"wait"`
					}
					wait := 0
					if len(command) == 4 {
						wait = 30
					}
					if err := json.Unmarshal(f.lastCall(t).params, &p); err != nil || p.Wait == nil || *p.Wait != wait {
						t.Fatalf("copy wait parameter: %+v, %v; want %d", p, err, wait)
					}
				}
			}
			f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
				return nil, proto.Errorf(proto.CodeDenied, "request denied")
			}})
			code, out, stderr := f.run(t, command...)
			if code != 4 || out != "" || stderr != "phroura: denied: request denied\n" {
				t.Fatalf("denied: %d %q %q", code, out, stderr)
			}
		})
	}
}

func TestTunnelOutputAndWaitResults(t *testing.T) {
	session := "ph-web\nFAKE\r\t\x1b[31m\u202e\u2066\u2028\u2029"
	for _, tc := range []struct {
		result any
		out    string
		stderr string
	}{
		{proto.PreviewScreenshotResult{Path: "/shot.png", Width: 120, Height: 80, Scale: 1.5}, "saved /shot.png (120x80 @1.5x)\n", ""},
		{proto.FilePickResult{RequestID: "rq_8", Files: []proto.PickedFile{{Path: "/design.png", Size: 12}}}, "uploaded /design.png (12 bytes)\n", ""},
		{proto.FilePickResult{RequestID: "rq_8", Files: []proto.PickedFile{}}, "", ""},
		{proto.DiffOpenResult{Files: 5}, "opened changes in phroura (5 files)\n", ""},
		{proto.TunnelOpenResult{ID: "tn_2", RemoteHost: "::1", RemotePort: 8000, LocalPort: 18000, Warnings: []string{"first", "second"}}, "tunnel tn_2: local 18000 -> remote [::1]:8000 (reused)\n", "phroura: warning: first\nphroura: warning: second\n"},
		{proto.TunnelCloseResult{ID: "tn_2"}, "closed tn_2\n", ""},
		{proto.NotifyResult{Shown: proto.ShownSystem}, "notified (system)\n", ""},
		{struct{}{}, "done\n", ""},
		{json.RawMessage(`{"future":true}`), "{\"future\":true}\n", ""},
		{json.RawMessage(`{"previewId":123}`), "{\"previewId\":123}\n", ""},
		{json.RawMessage(`{"files":[1]}`), "{\"files\":[1]}\n", ""},
		{json.RawMessage(`{"files":null}`), "{\"files\":null}\n", ""},
		{json.RawMessage(`{"path":"/x","width":"future"}`), "{\"path\":\"/x\",\"width\":\"future\"}\n", ""},
		{json.RawMessage(`{"id":"future"}`), "{\"id\":\"future\"}\n", ""},
		{proto.TunnelListResult{Tunnels: []proto.TunnelEntry{
			{ID: "tn_2", RemoteHost: "localhost", RemotePort: 8000, LocalPort: 8000, CreatedBy: "agent", Session: &session, Connections: 1},
			{ID: "tn_3", RemoteHost: "::1", RemotePort: 5432, LocalPort: 15432, CreatedBy: "user", Connections: 0},
			{ID: "tn_4", RemoteHost: "10.0.3.12", RemotePort: 8080, LocalPort: 8080, CreatedBy: "auto", Connections: 2},
		}}, "tn_2  local 8000 -> localhost:8000  agent ph-web�FAKE���[31m����  1 connection\ntn_3  local 15432 -> [::1]:5432  user  0 connections\ntn_4  local 8080 -> 10.0.3.12:8080  auto  2 connections\n", ""},
	} {
		t.Run(fmt.Sprintf("%T/%s", tc.result, tc.out), func(t *testing.T) {
			f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) { return tc.result, nil }})
			commands := [][]string{{"wait", "rq_8"}}
			switch tc.result.(type) {
			case proto.TunnelOpenResult:
				commands = append(commands, []string{"tunnel", "open", "8000"})
			case proto.TunnelListResult:
				commands = append(commands, []string{"tunnel", "list"})
			}
			for _, command := range commands {
				code, out, stderr := f.run(t, command...)
				if code != 0 || out != tc.out || stderr != tc.stderr {
					t.Fatalf("%v: %d %q %q; want %q %q", command, code, out, stderr, tc.out, tc.stderr)
				}
				code, out, stderr = f.run(t, append(command, "--json")...)
				b, _ := json.Marshal(tc.result)
				if code != 0 || out != string(b)+"\n" || stderr != "" {
					t.Fatalf("json: %d %q %q", code, out, stderr)
				}
			}
		})
	}
}

type failingClipboardReader struct{}

func (failingClipboardReader) Read([]byte) (int, error) {
	return 0, errors.New("sensitive clipboard sentinel")
}

func TestCopyStdinReadBoundAndError(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{})
	env := f.env()
	text := strings.NewReader(strings.Repeat("x", proto.MaxClipboardBytes+10))
	env.Stdin = text
	code, _, stderr := f.runIn(t, env, "copy")
	if code != 2 || text.Len() != 9 || strings.Contains(stderr, "xxxxx") {
		t.Fatalf("read limit: %d, unread %d, %q", code, text.Len(), stderr)
	}
	env.Stdin = failingClipboardReader{}
	code, out, stderr := f.runIn(t, env, "copy")
	if code != 1 || out != "" || stderr != "phroura: cannot read stdin\n" {
		t.Fatalf("read error: %d %q %q", code, out, stderr)
	}
	if n := f.cliConns(t); n != 0 {
		t.Fatalf("invalid stdin opened %d sockets", n)
	}
}

func TestCopyEncodedMessageBoundary(t *testing.T) {
	// Six bytes per escaped control character. Leave exactly enough room for
	// the JSON-RPC envelope, not just the params object (§4.1).
	const envelope = `{"jsonrpc":"2.0","id":1,"method":"clipboard.write","params":{"text":"","wait":0}}`
	available := proto.MaxMessageSize - len(envelope)
	text := strings.Repeat("\x01", available/6) + strings.Repeat("a", available%6)
	for _, extra := range []string{"", "a"} {
		f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
			return proto.ClipboardWriteResult{}, nil
		}})
		env := f.env()
		env.Stdin = strings.NewReader(text + extra)
		code, out, stderr := f.runIn(t, env, "copy")
		if extra == "" {
			want := fmt.Sprintf("copied %d characters to the clipboard\n", len(text))
			if code != 0 || out != want || stderr != "" {
				t.Fatalf("exactly 1 MiB: %d %q %q", code, out, stderr)
			}
		} else {
			if code != 1 || out != "" || !strings.Contains(stderr, "too_large") {
				t.Fatalf("one byte over 1 MiB: %d %q %q", code, out, stderr)
			}
			if n := f.cliConns(t); n != 0 {
				t.Fatalf("oversize request opened %d sockets", n)
			}
		}
	}
}

func TestDisplayTimeoutBudget(t *testing.T) {
	old := second
	second = 25 * time.Millisecond
	t.Cleanup(func() { second = old })
	for _, tc := range []struct {
		args []string
		secs int
	}{
		{[]string{"screenshot"}, pingTimeout + shotBaseTimeout + 1 + 60},
		// An 18 s capture of a slow page is within it.
		{[]string{"screenshot", "pv_3", "--delay=0", "--wait=0"}, pingTimeout + shotBaseTimeout},
		{[]string{"screenshot", "5173", "--delay=10000", "--wait=2"}, pingTimeout + shotBaseTimeout + 10 + 2 + previewBaseTimeout},
		{[]string{"copy", "text"}, pingTimeout},
		{[]string{"copy", "text", "--wait", "30"}, pingTimeout + 30},
	} {
		f := newFakeTerminal(t, fakeOpts{handle: func(ctx context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}})
		code, out, stderr := f.run(t, tc.args...)
		want := fmt.Sprintf("phroura: timeout: no answer from phroura within %d s\n", tc.secs)
		if code != 1 || out != "" || stderr != want {
			t.Fatalf("%v: %d %q %q, want %q", tc.args, code, out, stderr, want)
		}
	}
}
