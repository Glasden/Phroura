package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"phroura/internal/chana"
	"phroura/internal/conn"
	"phroura/internal/deploy"
	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/ui/view"
)

// These are deliberately fake credentials; never include captured output in
// a failure message, even when this scanner finds one of these fixed values.
var appSentinels = []string{
	"FAKE_CHANNEL_TOKEN_SENTINEL_8f17",
	"FAKE_SECRET_VALUE_SENTINEL_3a26",
	"FAKE_SSH_PASSWORD_SENTINEL_6c42",
	"FAKE_SSH_PRIVATE_KEY_SENTINEL_9d53",
}

type sentinelLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *sentinelLog) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, strings.Split(fmt.Sprintf(format, args...), "\n")...)
}

func (l *sentinelLog) contains(prefix string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range l.lines {
		if strings.Contains(line, prefix) {
			return true
		}
	}
	return false
}

func recordAppSentinels(t *testing.T, a *App, p *fakePlatform) *sentinelLog {
	t.Helper()
	logs := &sentinelLog{}
	a.o.Logf = logs.logf
	// Include shutdown/cleanup messages, after the last asynchronous worker.
	t.Cleanup(func() {
		a.Shutdown()
		a.Teardown(time.Second)
		p.drain()
		checkAppSentinels(t, a, logs)
	})
	return logs
}

func checkAppSentinels(t *testing.T, a *App, logs *sentinelLog, tokens ...string) {
	t.Helper()
	sentinels := append(append([]string(nil), appSentinels...), tokens...)
	check := func(where string, index int, text string) {
		t.Helper()
		for _, sentinel := range sentinels {
			if strings.Contains(text, sentinel) {
				t.Errorf("%s line %d contains a sentinel", where, index)
			}
		}
	}
	logs.mu.Lock()
	lines := append([]string(nil), logs.lines...)
	logs.mu.Unlock()
	for i, line := range lines {
		check("Logf", i, line)
	}
	// JSON includes every string field, including the nested confirmation
	// archived from a request card, without having to enumerate its fields.
	for i, activity := range a.m.Activity {
		b, err := json.Marshal(activity)
		if err != nil {
			t.Fatal("cannot serialize activity for sentinel scan")
		}
		check("Activity", i, string(b))
	}
	for i, notice := range a.m.Notices {
		b, err := json.Marshal(notice)
		if err != nil {
			t.Fatal("cannot serialize notice for sentinel scan")
		}
		check("Notice", i, string(b))
	}
}

// Capture only tokens generated inside this fake SFTP server. No credential
// file or real SSH server is involved; all remote files live in memory.
type sentinelFileWriter struct {
	sftp.FileWriter
	tokens chan string
}

type sentinelFileCommander struct {
	sftp.FileCmder
}

func (w sentinelFileCommander) Filecmd(r *sftp.Request) error {
	// InMemHandler has no OS permissions and rejects chmod. Accept it
	// here: this fixture verifies token privacy, not remote file modes.
	if r.Method == "Setstat" {
		return nil
	}
	return w.FileCmder.Filecmd(r)
}

func (w sentinelFileWriter) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	f, err := w.FileWriter.Filewrite(r)
	if err != nil || !strings.Contains(r.Filepath, proto.TokenName+".tmp-") {
		return f, err
	}
	return sentinelTokenWriter{f, w.tokens}, nil
}

type sentinelTokenWriter struct {
	io.WriterAt
	tokens chan string
}

func (w sentinelTokenWriter) WriteAt(b []byte, offset int64) (int, error) {
	n, err := w.WriterAt.WriteAt(b, offset)
	if err == nil && offset == 0 {
		w.tokens <- string(b[:n])
	}
	return n, err
}

func (w sentinelTokenWriter) Close() error {
	if c, ok := w.WriterAt.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

type sentinelEndpoint struct {
	peer   *ssh.ServerConn
	socket string
}

func sentinelSSH(t *testing.T) (*reconnectSSH, <-chan string, <-chan sentinelEndpoint) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("cannot generate fixture host key")
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal("cannot create fixture signer")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal("cannot listen for fixture SSH")
	}
	s := &reconnectSSH{listener: ln, config: &ssh.ServerConfig{NoClientAuth: true}}
	s.config.AddHostKey(signer)
	tokens := make(chan string, 8)
	endpoints := make(chan sentinelEndpoint, 8)
	files := sftp.InMemHandler()
	files.FilePut = sentinelFileWriter{files.FilePut, tokens}
	files.FileCmd = sentinelFileCommander{files.FileCmd}
	s.wg.Go(func() {
		for {
			transport, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, transport)
			s.mu.Unlock()
			s.wg.Go(func() {
				defer transport.Close()
				peer, channels, requests, err := ssh.NewServerConn(transport, s.config)
				if err != nil {
					return
				}
				defer peer.Close()
				s.wg.Go(func() {
					for req := range requests {
						_ = req.Reply(true, nil)
						if req.Type == "streamlocal-forward@openssh.com" {
							var p struct{ SocketPath string }
							if ssh.Unmarshal(req.Payload, &p) == nil {
								endpoints <- sentinelEndpoint{peer, p.SocketPath}
							}
						}
					}
				})
				for incoming := range channels {
					if incoming.ChannelType() != "session" {
						_ = incoming.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, reqs, err := incoming.Accept()
					if err != nil {
						continue
					}
					s.wg.Go(func() {
						defer ch.Close()
						for req := range reqs {
							_ = req.Reply(true, nil)
							if req.Type == "subsystem" {
								srv := sftp.NewRequestServer(ch, files)
								_ = srv.Serve()
								_ = srv.Close()
								return
							}
						}
					})
				}
			})
		}
	})
	t.Cleanup(func() {
		ln.Close()
		s.drop()
		done := make(chan struct{})
		go func() { s.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("fixture SSH did not stop")
		}
	})
	return s, tokens, endpoints
}

func TestSentinelChannelATokenLifecycle(t *testing.T) {
	s, tokenWrites, endpoints := sentinelSSH(t)
	h := newReconnectApp(t, s.dial)
	logs := recordAppSentinels(t, h.a, h.p)
	h.a.o.RunDir = ".phroura-sentinel/run"
	h.a.Start()
	var tokens []string
	var old *connection
	for cycle := range 2 {
		h.ready(t, old, "one")
		until(t, h.p.drain, func() bool { return h.a.m.ChannelA != view.ChanAPending })
		if h.a.m.ChannelA != view.ChanAReady {
			t.Fatal("channel A setup failed against fixture SFTP")
		}
		var token string
		var endpoint sentinelEndpoint
		select {
		case token = <-tokenWrites:
		case <-time.After(time.Second):
			t.Fatal("channel A did not write its fixture token")
		}
		select {
		case endpoint = <-endpoints:
		case <-time.After(time.Second):
			t.Fatal("channel A did not listen")
		}
		if token == "" || cycle > 0 && token == tokens[0] {
			t.Fatal("fixture token was empty or not rotated")
		}
		tokens = append(tokens, token)
		// Send one refused and one successful hello through the actual
		// forwarded-streamlocal transport and the app's channel options.
		for _, credential := range []string{appSentinels[0], token} {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			type opened struct {
				ch   ssh.Channel
				reqs <-chan *ssh.Request
				err  error
			}
			done := make(chan opened, 1)
			go func() {
				ch, reqs, err := endpoint.peer.OpenChannel("forwarded-streamlocal@openssh.com", ssh.Marshal(struct{ SocketPath, Reserved string }{endpoint.socket, ""}))
				done <- opened{ch, reqs, err}
			}()
			var stream opened
			select {
			case stream = <-done:
			case <-ctx.Done():
				cancel()
				t.Fatal("fixture streamlocal open timed out")
			}
			if stream.err != nil {
				cancel()
				t.Fatal("fixture streamlocal open failed")
			}
			go ssh.DiscardRequests(stream.reqs)
			client := proto.NewConn(stream.ch, proto.ConnOptions{})
			go client.Run()
			err := client.Call(ctx, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: credential, Helper: token}, nil)
			if credential == token && err != nil || credential != token && err == nil {
				t.Error("channel A hello did not enforce fixture authentication")
			}
			if credential == token && err == nil {
				var pending proto.PendingResult
				err = client.Call(ctx, proto.MethodPreviewOpen, proto.PreviewOpenParams{URL: "https://example.com/path?secret=" + appSentinels[1] + "#" + appSentinels[2]}, &pending)
				if err != nil || !pending.Pending {
					t.Error("authenticated preview did not request permission")
				} else {
					until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 1 })
					h.a.do(view.Action{Kind: view.DoDeny, Request: pending.RequestID})
					until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 0 })
				}
			}
			client.Close()
			cancel()
		}
		h.p.drain()
		checkAppSentinels(t, h.a, logs, tokens...)
		if cycle == 0 {
			old = h.a.current
			s.drop()
			until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
			checkAppSentinels(t, h.a, logs, tokens...)
			h.a.do(view.Action{Kind: view.DoRetryConnection})
		}
	}
	h.a.Shutdown()
	h.a.Teardown(time.Second)
	h.p.drain()
	checkAppSentinels(t, h.a, logs, tokens...)
}

func TestSentinelPermissionOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		action  view.ActionKind
		reason  string
		outcome view.RequestOutcome
	}{
		{"allow", view.DoAllow, "", view.OutcomeAllowed},
		{"allow-always", view.DoAllowAlways, "", view.OutcomeAllowed},
		{"deny", view.DoDeny, "", view.OutcomeDenied},
		{"user-cancel", view.DoCancel, "", view.OutcomeUserCancelled},
		{"agent-cancel", 0, "cancelled", view.OutcomeCancelled},
		{"expire", 0, "expired", view.OutcomeExpired},
		{"disconnect", 0, "connection_lost", view.OutcomeDisconnected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			logs := recordAppSentinels(t, h.a, h.p)
			c := permissionConnection(t, h)
			r, finish := testPermission(t, h, "rq_sentinel", "ph-app-1")
			r.Target = "https://user:" + appSentinels[2] + "@example.com/path?token=" + appSentinels[0] + "&secret=" + appSentinels[1] + "#" + appSentinels[3]
			opts := h.a.channelOptions(c)
			opts.OnRequest(r)
			until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 1 })
			// A pending preview intentionally displays the full target for
			// consent. Only its archived copy belongs in the activity stream.
			checkAppSentinels(t, h.a, logs)
			switch tc.reason {
			case "connection_lost":
				h.a.retire(c)
			case "cancelled", "expired":
				finish(chana.Resolution{Decision: chana.Cancel, Reason: tc.reason})
			default:
				h.a.do(view.Action{Kind: tc.action, Request: r.ID})
			}
			until(t, h.p.drain, func() bool { return len(h.a.m.Pending) == 0 })
			if len(h.a.m.Activity) != 1 || h.a.m.Activity[0].Outcome != tc.outcome || h.a.m.Activity[0].Request == nil || h.a.m.Activity[0].Request.Target != "https://example.com/path" {
				t.Fatal("permission outcome or archived target differs")
			}
			// Archiving must not mutate the original pending request.
			if !strings.Contains(r.Target, appSentinels[0]) {
				t.Fatal("archiving changed the original permission target")
			}
			checkAppSentinels(t, h.a, logs)
		})
	}
}

func TestSentinelActivityURLsAndErrors(t *testing.T) {
	h := newHarness(t)
	logs := recordAppSentinels(t, h.a, h.p)
	c := permissionConnection(t, h)
	for _, raw := range []string{
		"https://user:" + appSentinels[2] + "@example.com/path?key=" + appSentinels[1] + "#" + appSentinels[0],
		"https://example.com/path?key=" + appSentinels[1],
		"https://example.com/path#" + appSentinels[3],
		"https://[invalid/" + appSentinels[1],
	} {
		for _, err := range []error{nil, errors.New(strings.Join(appSentinels, " ")), proto.Errorf(proto.CodeLoadFailed, "%s", strings.Join(appSentinels, " ")).With("detail", appSentinels[0])} {
			h.a.channelOptions(c).OnEvent(chana.Event{Method: proto.MethodPreviewOpen, Summary: "preview.open completed",
				Preview: &chana.PreviewEvent{URL: raw}, Err: err})
			h.p.drain()
			checkAppSentinels(t, h.a, logs)
		}
	}
	if len(h.a.m.Activity) != 12 || !logs.contains("channel A:") {
		t.Fatal("event activity or logging path was not exercised")
	}
}

func TestSentinelServerErrorsAndSecretMetadata(t *testing.T) {
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		return deploy.Result{Version: "fixture", Path: "/helper"}, nil
	})
	logs := recordAppSentinels(t, a, p)
	var hellos atomic.Int32
	var failList atomic.Bool
	private := strings.Join(appSentinels, " ")
	serverError := func() error {
		return proto.Errorf(proto.CodeInternalError, "%s", private).With("reason", private).With("detail", map[string]any{"value": private})
	}
	var inputSeen atomic.Bool
	a.o.ServeDial = func(context.Context) (io.ReadWriteCloser, error) {
		client, server := net.Pipe()
		peer := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello, Handler: func(_ context.Context, req *proto.Request) (any, error) {
			switch req.Method {
			case proto.MethodHello:
				if hellos.Add(1) == 1 {
					return nil, serverError()
				}
				return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Tmux: proto.Tool{Available: true}}, nil
			case proto.MethodTmuxSubscribe:
				return proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("one", "/home/u/project", 0)}}, nil
			case proto.MethodPortsSubscribe:
				return proto.PortsSnapshot{}, nil
			case proto.MethodSecretList:
				if failList.Load() {
					return nil, serverError()
				}
				// Unknown value fields must not be projected into the UI.
				return map[string]any{"secrets": []any{map[string]any{"scope": "one", "name": "FAKE_SECRET_NAME", "why": "test metadata", "value": appSentinels[1]}}}, nil
			case proto.MethodTmuxNewSession:
				var params proto.TmuxNewSessionParams
				if err := req.Decode(&params); err != nil {
					return nil, err
				}
				inputSeen.Store(strings.Contains(params.Input, appSentinels[1]))
				return nil, serverError()
			case proto.MethodSessionsList, proto.MethodSecretDelete, proto.MethodTmuxKillSession, proto.MethodTmuxRename:
				return nil, serverError()
			}
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}})
		go peer.Run()
		return client, nil
	}
	a.m.Host.State = view.ConnConnected
	a.deployHelper(c)
	until(t, p.drain, func() bool {
		return a.m.Settings.Secrets.State == view.SecretsReady && a.hasRow("one") && logs.contains("sessions.list failed") && hellos.Load() >= 2
	})
	if !logs.contains("channel B state") || len(a.m.Settings.Secrets.List) != 1 || a.m.Settings.Secrets.List[0].Name != "FAKE_SECRET_NAME" {
		t.Fatal("serve error or allowed secret metadata was not exercised")
	}
	checkAppSentinels(t, a, logs)
	b, err := json.Marshal(a.m.Settings.Secrets)
	if err != nil || strings.Contains(string(b), appSentinels[1]) {
		t.Fatal("secret value entered settings metadata")
	}
	// The launch command is a local setting that can contain credentials.
	// Exercise its actual forwarding and failure path, never local config.
	a.m.Settings.Agents[0].Command = "env FAKE_KEY=" + appSentinels[1] + " claude"
	a.do(view.Action{Kind: view.DoNewSession, Project: "project", Dir: "/home/u/project", Agent: proto.AgentClaude})
	until(t, p.drain, func() bool {
		return inputSeen.Load() && logs.contains("new session failed") && !a.creating["ph-project-1"]
	})
	a.do(view.Action{Kind: view.DoRenameSession, Session: "one", Name: "renamed"})
	until(t, p.drain, func() bool { return logs.contains("rename session failed") && len(a.m.Notices) >= 2 })
	a.do(view.Action{Kind: view.DoCloseSession, Session: "one"})
	until(t, p.drain, func() bool { return logs.contains("close session failed") && len(a.m.Notices) >= 3 })
	a.do(view.Action{Kind: view.DoSecretDelete, Session: "one", Name: "FAKE_SECRET_NAME"})
	until(t, p.drain, func() bool {
		return logs.contains("secret delete failed") && a.m.Settings.Secrets.State == view.SecretsReady
	})
	failList.Store(true)
	a.do(view.Action{Kind: view.DoSecretsLoad})
	until(t, p.drain, func() bool { return a.m.Settings.Secrets.State == view.SecretsFailed })
	checkAppSentinels(t, a, logs)
}

func TestSentinelConnectionAndReconnect(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	logs := recordAppSentinels(t, h.a, h.p)
	h.a.Start()
	h.ready(t, nil, "one")
	until(t, h.p.drain, func() bool { return h.a.m.ChannelA == view.ChanAUnavailable })
	checkAppSentinels(t, h.a, logs)
	old := h.a.current
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	h.ready(t, old, "one")
	until(t, h.p.drain, func() bool { return h.a.m.ChannelA == view.ChanAUnavailable })
	checkAppSentinels(t, h.a, logs)
	if !logs.contains("channel A setup failed") || h.deploy.Load() != 2 {
		t.Fatal("channel A setup and reconnection paths were not exercised")
	}
	h.a.Shutdown()
	h.a.Teardown(time.Second)
	h.p.drain()
	// Inject diagnostics from authentication and private-key failure paths
	// into the same state callback used by the real connection manager.
	a := New(Options{Host: "fixture", Platform: h.p, Logf: logs.logf})
	for _, err := range []error{
		&sshx.AuthenticationError{Err: errors.New(appSentinels[2])},
		&sshx.HandshakeError{Err: errors.New(appSentinels[3])},
		errors.New(appSentinels[0]),
	} {
		a.onState(conn.State{Kind: conn.Disconnected, Reason: conn.Failure, Err: err})
		checkAppSentinels(t, a, logs)
	}
}

func TestSentinelInputStubs(t *testing.T) {
	for _, method := range []string{"secret.request", "file.pick"} {
		t.Run(method, func(t *testing.T) {
			t.Skip("channel A dispatch has no handler for " + method + "; app has no private-input submission path to exercise")
		})
	}
}
