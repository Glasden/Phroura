package helper

import (
	"bytes"
	"context"
	_ "embed"
	"path"
	"strings"
	"time"

	"phroura/internal/proto"
)

type openCodeAgent struct{}

func (openCodeAgent) Kind() string { return proto.AgentOpenCode }

func (openCodeAgent) MatchProcess(comm, _ string) bool {
	// The npm launcher is a Node process that spawns the actual binary.
	// The plugin socket belongs to the native child, not that launcher.
	switch comm {
	case "opencode", "opencode2", ".opencode", ".opencode2":
		return true
	}
	return false
}

func (openCodeAgent) SharedProcess(argv []string) bool {
	// Tools inherit the OpenCode server's environment. An explicit forwarder
	// or local background service can host sessions from several panes.
	for i, arg := range argv {
		if i == 0 {
			continue
		}
		if arg == "--" {
			break
		}
		if arg == "serve" {
			return true
		}
	}
	return false
}

//go:embed agentdocs/opencode-tui.js
var openCodeTUIPlugin []byte

const openCodePluginPath = "plugins/phroura/tui.js"

func (openCodeAgent) SetupTargets(_ string, _ setupEnv) []setupTarget {
	return []setupTarget{{
		Kind: proto.SetupHooks, Name: openCodePluginPath, DeleteFile: true,
		Missing: openCodeTUIPlugin, Transform: setupOpenCodePlugin,
	}}
}

func setupOpenCodePlugin(old []byte) ([]byte, error) {
	marker, _, _ := bytes.Cut(openCodeTUIPlugin, []byte{'\n'})
	first, _, _ := bytes.Cut(old, []byte{'\n'})
	if !bytes.Equal(bytes.TrimSuffix(first, []byte{'\r'}), marker) {
		return nil, setupConflict(proto.SetupMessageOpenCodeConflict)
	}
	return openCodeTUIPlugin, nil
}

const (
	openCodePluginVersion = 1
	openCodeRouteTimeout  = 120 * time.Millisecond
	openCodeTargetTimeout = 2 * time.Second
	openCodeSubmitTimeout = 3 * time.Second
	// openCodeRouteGrace covers a TUI that misses a route read, busy drawing a
	// reply or briefly descheduled: snapshots keep what it last said rather than
	// tell the terminal it left its conversation. A TUI that answers with no
	// session (its home screen) is taken at its word at once.
	openCodeRouteGrace = 5 * time.Second
)

type openCodeRoute struct {
	Version       int    `json:"version"`
	PID           int    `json:"pid"`
	Pane          string `json:"pane"`
	Tmux          string `json:"tmux"`
	SessionID     string `json:"sessionID"`
	State         string `json:"state"`
	ServerPID     int    `json:"serverPID"`
	ServerVersion string `json:"serverVersion"`
	ModelBridge   bool   `json:"modelBridge"`
}

type openCodeSubmitReply struct {
	Sent   bool
	Reason string
}

type openCodePane struct {
	paneID      string
	panePID     int
	state       string
	client      *openCodeClient
	tuiPID      int
	modelBridge bool
}

func (openCodeAgent) ReadPaneState(ctx context.Context, env Env, cache *agentStateCache, pid int, pane, socket string) (state, sessionID string) {
	key, now := agentPaneKey{pid, pane}, env.now()
	route, ok := readOpenCodeRoute(ctx, env, pid, pane, socket, false, openCodeRouteTimeout)
	if !ok {
		last, recent := cache.recentPane(key, now, openCodeRouteGrace)
		if !recent {
			return "", ""
		}
		return last.state, last.sessionID
	}
	cache.rememberPane(key, route.State, route.SessionID, now)
	return route.State, route.SessionID
}

// openCodePane resolves the foreground TUI's active session on its actual
// server. The same directory and even the same server may host many sessions.
// Copy-mode stops a send or an interrupt, but not read, which types nothing
// into the pane: a Chat opened after scrolling the terminal still reads.
func (s *serveState) openCodePane(ctx context.Context, tmuxSession, expectedID string, read bool) (openCodePane, string, error) {
	return s.boundOpenCodePane(ctx, tmuxSession, expectedID, 0, read)
}

func (s *serveState) boundOpenCodePane(ctx context.Context, tmuxSession, expectedID string, homePID int, read bool) (openCodePane, string, error) {
	var target openCodePane
	pane, err := s.captureChatActionPane(ctx, tmuxSession, false, true)
	if err != nil {
		return target, "", chatActionError(err)
	}
	if read {
		pane.inMode = false
	}
	pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, proto.AgentOpenCode)
	if err != nil || reason != "" {
		return target, reason, chatActionMaybeError(err)
	}
	// For a default tmux socket, %pane and the kernel-verified TUI PID
	// identify the target. An explicit socket can be checked as well.
	ctx, cancel := context.WithTimeout(ctx, openCodeTargetTimeout)
	defer cancel()
	if homePID != 0 && homePID != pid {
		return target, proto.ChatReasonChanged, nil
	}
	route, ok := readOpenCodeRoute(ctx, s.cli.env, pid, pane.paneID, s.tmux.socket, homePID == 0, openCodeTargetTimeout)
	if !ok {
		return target, proto.ChatReasonUnknown, nil
	}
	var client *openCodeClient
	if homePID != 0 {
		if route.SessionID != "" || route.State != proto.StateIdle {
			return target, proto.ChatReasonChanged, nil
		}
	} else {
		if route.SessionID == "" || expectedID != "" && expectedID != route.SessionID {
			return target, proto.ChatReasonConversation, nil
		}
		client, ok = openCodeConnection(ctx, s.cli.env, route)
		if !ok {
			return target, proto.ChatReasonUnknown, nil
		}
	}
	target = openCodePane{paneID: pane.paneID, panePID: pane.pid, tuiPID: pid, client: client}
	last, reason := s.checkOpenCodePane(ctx, tmuxSession, target, route.SessionID, read)
	target.state, target.modelBridge = last.State, last.ModelBridge
	return target, reason, nil
}

// The foreground or route may change while waiting for the server.
func (s *serveState) checkOpenCodePane(ctx context.Context, tmuxSession string, target openCodePane, sessionID string, read bool) (openCodeRoute, string) {
	latest, err := s.captureChatActionPane(ctx, tmuxSession, false, true)
	if err != nil || latest.paneID != target.paneID || latest.pid != target.panePID {
		return openCodeRoute{}, proto.ChatReasonChanged
	}
	if read {
		latest.inMode = false
	}
	currentPID, reason, err := chatReadyForeground(s.cli.env.ProcRoot, latest, proto.AgentOpenCode)
	if err != nil || reason != "" || currentPID != target.tuiPID {
		return openCodeRoute{}, proto.ChatReasonChanged
	}
	last, ok := readOpenCodeRoute(ctx, s.cli.env, target.tuiPID, target.paneID, s.tmux.socket, false, openCodeTargetTimeout)
	if !ok {
		return openCodeRoute{}, proto.ChatReasonUnknown
	}
	if last.SessionID != sessionID {
		return openCodeRoute{}, proto.ChatReasonConversation
	}
	return last, ""
}

// openCodeFirst sends the first message from the TUI's home screen, where there is
// no session yet: the plugin types it into the focused prompt and submits it, so the
// TUI starts the session with its own agent and model (ADR-0076). want is the TUI
// process whose self-report the client went by. It is sent only when the plugin saw
// the route turn into the session the submit created.
func (s *serveState) openCodeFirst(ctx context.Context, tmuxSession string, want int, text string) (proto.ChatSendResult, error) {
	var zero proto.ChatSendResult
	initial, lock, busy, err := s.beginChatAction(ctx, tmuxSession)
	if err != nil {
		return zero, err
	}
	if busy {
		return proto.ChatSendResult{Reason: proto.ChatReasonBusy}, nil
	}
	defer lock.Close()
	pane, err := s.captureChatActionPane(ctx, tmuxSession, false, true)
	if err != nil {
		return zero, chatActionError(err)
	}
	pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, proto.AgentOpenCode)
	if err != nil || reason != "" {
		return proto.ChatSendResult{Reason: reason}, chatActionMaybeError(err)
	}
	changed := proto.ChatSendResult{Reason: proto.ChatReasonChanged}
	unknown := proto.ChatSendResult{Reason: proto.ChatReasonUnknown}
	if initial.paneID != pane.paneID || initial.pid != pane.pid || pid != want {
		// Another pane, or another TUI in this one, than the one that allowed it.
		return changed, nil
	}
	route, ok := readOpenCodeRoute(ctx, s.cli.env, pid, pane.paneID, s.tmux.socket, false, openCodeTargetTimeout)
	if !ok {
		return unknown, nil
	}
	if route.SessionID != "" || route.State != proto.StateIdle {
		return changed, nil
	}
	latest, err := s.captureChatActionPane(ctx, tmuxSession, false, true)
	if err != nil || latest.paneID != pane.paneID || latest.pid != pane.pid {
		return changed, nil
	}
	currentPID, reason, err := chatReadyForeground(s.cli.env.ProcRoot, latest, proto.AgentOpenCode)
	if err != nil || reason != "" || currentPID != pid {
		return changed, nil
	}
	ctx, cancel := context.WithTimeout(ctx, openCodeSubmitTimeout)
	defer cancel()
	reply, ok := openCodeSubmitCall(ctx, s.cli.env, pid, text)
	if !ok {
		return unknown, nil
	}
	if reply.Sent {
		s.recordChatInput(initial.pid)
		return proto.ChatSendResult{Sent: true}, nil
	}
	if reply.Reason == proto.ChatReasonChanged {
		return changed, nil
	}
	return unknown, nil
}

func readOpenCodeRoute(ctx context.Context, env Env, pid int, pane, tmuxSocket string, withServer bool, limit time.Duration) (openCodeRoute, bool) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	route, ok := openCodeRouteCall(ctx, env, pid, withServer)
	if !ok || route.Version != openCodePluginVersion || route.PID != pid || route.Pane != pane ||
		!path.IsAbs(route.Tmux) || tmuxSocket != "" && route.Tmux != tmuxSocket {
		return openCodeRoute{}, false
	}
	if route.SessionID == "" {
		return route, route.State == "" || route.State == proto.StateIdle
	}
	if !proto.ValidAgentSessionID(route.SessionID) || !strings.HasPrefix(route.SessionID, "ses_") {
		return openCodeRoute{}, false
	}
	switch route.State {
	case proto.StateIdle, proto.StateRunning, proto.StateWaiting:
		return route, true
	default:
		return openCodeRoute{}, false
	}
}
