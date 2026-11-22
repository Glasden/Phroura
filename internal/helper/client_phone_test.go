package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

const phoneRequestID = "rq_0123456789abcdef0123456789abcdef"

func newFakePhone(t *testing.T, opts fakeOpts) *fakeTerminal {
	t.Helper()
	return newFakeEndpoint(t, opts, phoneClientSocketName, phoneClientTokenName)
}

func withPhone(env Env, phone *fakeTerminal) Env {
	getenv := env.Getenv
	env.Getenv = func(key string) string {
		if key == phoneClientSocketEnv {
			return phone.sock
		}
		if getenv != nil {
			return getenv(key)
		}
		return ""
	}
	return env
}

func phoneCallMethods(f *fakeTerminal) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	methods := make([]string, 0, len(f.calls))
	for _, call := range f.calls {
		methods = append(methods, call.method)
	}
	return methods
}

func TestPhoneCLIFallback(t *testing.T) {
	for _, scenario := range []string{"default", "override", "closed hello", "silent hello", "auth refused", "absent both", "non-spawn command"} {
		t.Run(scenario, func(t *testing.T) {
			phone := newFakePhone(t, fakeOpts{noToken: scenario == "absent both", handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				if req.Method != proto.MethodAgentPresets {
					t.Errorf("unexpected phone method %s", req.Method)
				}
				return delegateCLIPresets(), nil
			}})
			env := testEnv(map[string]string{"HOME": phone.home})
			switch scenario {
			case "override":
				env = withPhone(testEnv(map[string]string{"HOME": t.TempDir()}), phone)
			case "closed hello", "silent hello", "auth refused":
				if scenario == "silent hello" {
					old := second
					second = 10 * time.Millisecond
					t.Cleanup(func() { second = old })
				}
				opts := fakeOpts{hangUp: scenario == "closed hello", silent: scenario == "silent hello"}
				if scenario == "auth refused" {
					opts.fileToken = randomToken(t)
				}
				desktop := newFakeTerminal(t, opts)
				env = withPhone(desktop.env(), phone)
			}
			args := []string{"presets", "--json"}
			if scenario == "non-spawn command" {
				args = []string{"ping"}
			}
			code, out, stderr := phone.runIn(t, env, args...)
			switch scenario {
			case "auth refused":
				if code != proto.ExitNotConnected || !strings.Contains(stderr, "unauthorized") || len(phoneCallMethods(phone)) != 0 {
					t.Fatalf("auth response = %d %q", code, stderr)
				}
			case "absent both", "non-spawn command":
				if code != proto.ExitNotConnected || out != "" || stderr != "phroura: not connected\n" || phone.cliConns(t) != 0 {
					t.Fatalf("unavailable response = %d %q %q", code, out, stderr)
				}
			default:
				if code != proto.ExitOK || stderr != "" || !strings.Contains(out, `"name":"impl"`) ||
					!slices.Equal(phoneCallMethods(phone), []string{proto.MethodAgentPresets}) {
					t.Fatalf("phone response = %d %q %q", code, out, stderr)
				}
			}
		})
	}
}

func TestPhoneCLISandboxDoesNotFallback(t *testing.T) {
	phone := newFakePhone(t, fakeOpts{})
	c := &cli{env: withPhone(testEnv(nil), phone)}
	s, err := c.fallbackToPhone(nil, dialError(os.NewSyscallError("connect", syscall.EPERM)))
	if s != nil || !errors.Is(err, errBlocked) || phone.cliConns(t) != 0 {
		t.Fatal("EPERM attempted to use the phone")
	}
}

func TestPhoneCLIWaitAndCancel(t *testing.T) {
	for _, tc := range []struct {
		command, method string
	}{
		{"wait", proto.MethodRequestWait},
		{"cancel", proto.MethodRequestCancel},
	} {
		for _, desktopResult := range []string{"success", "not found", "not connected", "neither found", "phone unavailable"} {
			t.Run(tc.command+"/"+desktopResult, func(t *testing.T) {
				desktopAsked := make(chan struct{})
				desktop := newFakeTerminal(t, fakeOpts{noToken: desktopResult == "not connected", handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
					if req.Method != tc.method {
						t.Errorf("unexpected desktop method %s", req.Method)
					}
					close(desktopAsked)
					if desktopResult == "success" {
						return map[string]string{"side": "desktop"}, nil
					}
					return nil, proto.Errorf(proto.CodeNotFound, "desktop does not have request")
				}})
				phone := newFakePhone(t, fakeOpts{noToken: desktopResult == "phone unavailable", handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
					if desktopResult != "not connected" {
						select {
						case <-desktopAsked:
						default:
							t.Error("phone was asked before desktop")
						}
					}
					var p proto.RequestCancelParams
					if req.Method != tc.method || req.Decode(&p) != nil || p.RequestID != phoneRequestID {
						t.Errorf("unexpected phone RPC %s", req.Method)
					}
					if desktopResult == "neither found" {
						return nil, proto.Errorf(proto.CodeNotFound, "phone does not have request")
					}
					return map[string]string{"side": "phone"}, nil
				}})
				code, out, stderr := phone.runIn(t, withPhone(desktop.env(), phone), tc.command, phoneRequestID, "--json")
				switch desktopResult {
				case "success":
					if code != 0 || out != "{\"side\":\"desktop\"}\n" || stderr != "" || len(phoneCallMethods(phone)) != 0 {
						t.Fatalf("desktop result = %d %q %q", code, out, stderr)
					}
				case "neither found", "phone unavailable":
					want := "phone does not have request"
					if desktopResult == "phone unavailable" {
						want = "desktop does not have request"
					}
					if code != proto.ExitNotFound || out != "" || !strings.Contains(stderr, want) {
						t.Fatalf("missing result = %d %q %q", code, out, stderr)
					}
				default:
					if code != 0 || out != "{\"side\":\"phone\"}\n" || stderr != "" {
						t.Fatalf("phone result = %d %q %q", code, out, stderr)
					}
				}
			})
		}
	}
}

func TestPhoneCLIResumesOfferedRequest(t *testing.T) {
	for _, command := range []string{"spawn", "wait"} {
		for _, mode := range []string{"offered", "not offered", "different ID", "desktop answered"} {
			t.Run(command+"/"+mode, func(t *testing.T) {
				desktop := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, conn *proto.Conn) (any, error) {
					req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: phoneRequestID, Method: proto.MethodAgentSpawn})
					if mode != "not offered" {
						id := phoneRequestID
						if mode == "different ID" {
							id = "rq_ffffffffffffffffffffffffffffffff"
						}
						req.Notify(proto.NotifyRequestOffered, proto.RequestOfferedParams{RequestID: id})
					}
					if mode == "desktop answered" {
						return nil, proto.Errorf(proto.CodeDenied, "desktop decided")
					}
					conn.Close()
					return nil, proto.ErrClosed
				}})
				phone := newFakePhone(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
					var p proto.RequestWaitParams
					if req.Method != proto.MethodRequestWait || req.Decode(&p) != nil || p.RequestID != phoneRequestID || p.Seconds() > 60 {
						t.Errorf("unexpected followup %s %s", req.Method, req.Params)
					}
					return nil, proto.Errorf(proto.CodeDenied, "phone decided")
				}})
				args := []string{"spawn", "codex", "--preset", "impl", "--name", "child", "--prompt", "work"}
				if command == "wait" {
					args = []string{"wait", phoneRequestID}
				}
				code, out, stderr := phone.runIn(t, withPhone(desktop.env(), phone), args...)
				switch mode {
				case "offered":
					if code != proto.ExitDenied || out != "" || !strings.Contains(stderr, "phone decided") ||
						!strings.Contains(stderr, "phroura: the card is on the phone too ("+phoneRequestID+")") ||
						strings.Contains(stderr, "connection lost") || !slices.Equal(phoneCallMethods(phone), []string{proto.MethodRequestWait}) {
						t.Fatalf("followup = %d %q %q", code, out, stderr)
					}
				case "desktop answered":
					if code != proto.ExitDenied || !strings.Contains(stderr, "desktop decided") || len(phoneCallMethods(phone)) != 0 {
						t.Fatalf("desktop result = %d %q %q", code, out, stderr)
					}
				default:
					if code != proto.ExitError || !strings.Contains(stderr, "connection lost") || len(phoneCallMethods(phone)) != 0 ||
						strings.Contains(stderr, "card is on the phone") {
						t.Fatalf("ordinary failure = %d %q %q", code, out, stderr)
					}
				}
			})
		}
	}
}

func TestPhoneCLIProgressAndRedaction(t *testing.T) {
	token := randomToken(t)
	var phone *fakeTerminal
	ready := make(chan struct{})
	phone = newFakePhone(t, fakeOpts{
		fileToken: token,
		hello: func(_ context.Context, _ *proto.Request, p proto.HelloParams) (any, error) {
			<-ready
			if p.Token != token {
				t.Error("wrong phone token in hello")
			}
			// Exercise redaction by the token already sent in hello.
			if err := os.Remove(phoneClientTokenPath(phone.sock)); err != nil {
				t.Error(err)
			}
			return proto.HelloResult{Protocol: proto.Version}, nil
		},
		handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			switch req.Method {
			case proto.MethodAgentPresets:
				result := delegateCLIPresets()
				result.Presets[0].Description = token
				return result, nil
			case proto.MethodAgentSpawn:
				req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: phoneRequestID, Method: proto.MethodAgentSpawn})
				return nil, proto.Errorf(proto.CodeDenied, "echo %s", token)
			case proto.MethodRequestWait:
				req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: token, Method: proto.MethodAgentSpawn})
				return map[string]string{"echo": token}, nil
			}
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		},
	})
	close(ready)
	env := withPhone(testEnv(map[string]string{"HOME": t.TempDir()}), phone)
	for _, tc := range []struct {
		args []string
		code int
		line string
	}{
		{[]string{"presets", "--json"}, 0, ""},
		{[]string{"spawn", "codex", "--preset", "impl", "--name", "child", "--prompt", "work"}, proto.ExitDenied, "waiting for user on the phone (" + phoneRequestID + ")"},
		{[]string{"wait", "--json"}, 0, "waiting for user on the phone ([redacted])"},
	} {
		if err := os.WriteFile(phoneClientTokenPath(phone.sock), []byte(token), 0600); err != nil {
			t.Fatal(err)
		}
		code, out, stderr := phone.runIn(t, env, tc.args...)
		if code != tc.code || !strings.Contains(stderr, tc.line) || !strings.Contains(out+stderr, "[redacted]") {
			t.Fatalf("CLI = %d %q %q", code, out, stderr)
		}
	}
}

func TestPhoneCLIDelegation(t *testing.T) {
	for _, command := range []string{"delegate", "send"} {
		t.Run(command, func(t *testing.T) {
			env := delegateCLIEnv(t)
			briefText := "name: card\npreset: impl\n---\nDo the work.\n"
			if command == "send" {
				briefText = "Continue the work.\n"
				m := delegateCLIMeta(env, 31, "card")
				delegateCLIWriteMeta(t, env, m, "STATUS: done")
			}
			brief := delegateCLIBrief(t, env, "card.md", briefText)
			phone := newFakePhone(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				if req.Method == proto.MethodAgentPresets {
					return delegateCLIPresets(), nil
				}
				var p proto.AgentSpawnParams
				if req.Method != proto.MethodAgentSpawn || json.Unmarshal(req.Params, &p) != nil || len(p.Children) != 1 ||
					p.Children[0].Name != "card" || command == "send" && p.Children[0].Round != 2 {
					t.Errorf("unexpected phone method %s", req.Method)
				}
				req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: phoneRequestID, Method: proto.MethodAgentSpawn})
				return proto.PendingResult{Pending: true, RequestID: phoneRequestID}, nil
			}})
			args := []string{"delegate", brief}
			wantMethods := []string{proto.MethodAgentPresets, proto.MethodAgentSpawn}
			if command == "send" {
				args = []string{"send", "card", brief}
				wantMethods = []string{proto.MethodAgentSpawn}
			}
			code, out, stderr := phone.runIn(t, withPhone(env, phone), args...)
			if code != proto.ExitPending || !strings.Contains(out, "pending "+phoneRequestID) ||
				!strings.Contains(stderr, "waiting for the user's approval (codex/impl) on the phone; if this command is killed: phroura wait "+phoneRequestID) ||
				!slices.Equal(phoneCallMethods(phone), wantMethods) {
				t.Fatalf("delegation = %d %q %q", code, out, stderr)
			}
		})
	}
}

func TestPhoneCLIDelegationContinuesOfferedCard(t *testing.T) {
	env := delegateCLIEnv(t)
	brief := delegateCLIBrief(t, env, "card.md", "name: card\npreset: impl\n---\nDo the work.\n")
	desktop := newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, conn *proto.Conn) (any, error) {
		if req.Method == proto.MethodAgentPresets {
			return delegateCLIPresets(), nil
		}
		if req.Method != proto.MethodAgentSpawn {
			t.Errorf("unexpected desktop RPC %s", req.Method)
		}
		req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: phoneRequestID, Method: proto.MethodAgentSpawn})
		req.Notify(proto.NotifyRequestOffered, proto.RequestOfferedParams{RequestID: phoneRequestID})
		conn.Close()
		return nil, proto.ErrClosed
	}})
	phone := newFakePhone(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		var p proto.RequestWaitParams
		if req.Method != proto.MethodRequestWait || req.Decode(&p) != nil || p.RequestID != phoneRequestID {
			t.Errorf("unexpected phone RPC %s %s", req.Method, req.Params)
		}
		return proto.PendingResult{Pending: true, RequestID: phoneRequestID}, nil
	}})
	env = withPhone(delegateCLITerminalEnv(env, desktop), phone)
	code, out, stderr := phone.runIn(t, env, "delegate", brief)
	if code != proto.ExitPending || !strings.Contains(out, "pending "+phoneRequestID) ||
		!strings.Contains(stderr, "phroura: the card is on the phone too ("+phoneRequestID+")") ||
		!slices.Equal(phoneCallMethods(desktop), []string{proto.MethodAgentPresets, proto.MethodAgentSpawn}) ||
		!slices.Equal(phoneCallMethods(phone), []string{proto.MethodRequestWait}) {
		t.Fatalf("delegation = %d %q %q", code, out, stderr)
	}
}
