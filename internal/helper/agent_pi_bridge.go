package helper

import (
	"context"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	piBridgeVersion = 1
	piStateTimeout  = 150 * time.Millisecond
	piSendTimeout   = 4 * time.Second
)

type piBridgeRequest struct {
	Version        int     `json:"version"`
	Op             string  `json:"op"`
	Pane           string  `json:"pane,omitempty"`
	SessionID      string  `json:"sessionId,omitempty"`
	Generation     string  `json:"generation,omitempty"`
	Leaf           *string `json:"leaf,omitempty"`
	Text           string  `json:"text,omitempty"`
	TranscriptPath string  `json:"transcriptPath,omitempty"`
	CurrentOnly    bool    `json:"currentOnly,omitempty"`
	Binding        string  `json:"binding,omitempty"`
	Model          string  `json:"model,omitempty"`
	Effort         string  `json:"effort,omitempty"`
}

type piBridgeResponse struct {
	Version        int                       `json:"version"`
	PID            int                       `json:"pid"`
	Pane           string                    `json:"pane"`
	State          string                    `json:"state"`
	SessionID      string                    `json:"sessionId"`
	TranscriptPath string                    `json:"transcriptPath"`
	Leaf           *string                   `json:"leaf"`
	Generation     string                    `json:"generation"`
	Draft          bool                      `json:"draft"`
	Sent           bool                      `json:"sent"`
	Reason         string                    `json:"reason"`
	Models         []proto.ChatModelOption   `json:"models"`
	Current        *proto.ChatModelSelection `json:"current"`
	Binding        string                    `json:"binding"`
}

func piState(ctx context.Context, env Env, pid int, pane string) (piBridgeResponse, bool) {
	ctx, cancel := context.WithTimeout(ctx, piStateTimeout)
	defer cancel()
	state, ok := piBridgeCall(ctx, env, pid, piBridgeRequest{Version: piBridgeVersion, Op: "state", Pane: pane})
	paneNumber, hasPrefix := strings.CutPrefix(state.Pane, "%")
	_, validPane := chatReadyDecimal(paneNumber)
	if !ok || state.PID != pid || !hasPrefix || !validPane || pane != "" && state.Pane != pane ||
		!proto.ValidAgentSessionID(state.SessionID) || !proto.ValidAgentSessionID(state.Generation) ||
		state.Leaf == nil || *state.Leaf != "" && !proto.ValidAgentSessionID(*state.Leaf) ||
		!piChatPath(state.TranscriptPath) {
		return piBridgeResponse{}, false
	}
	switch state.State {
	case proto.StateIdle, proto.StateRunning, proto.StateWaiting:
		return state, true
	}
	return piBridgeResponse{}, false
}

func piChatPath(record string) bool {
	spec, _ := proto.LookupAgent(proto.AgentPi)
	return spec.TranscriptRoot(record) != ""
}

func (piAgent) ReadSelfState(env Env, pid int, _ *agentStateCache) (state, sessionID, transcriptPath, waiting string) {
	status, ok := piState(context.Background(), env, pid, "")
	if !ok {
		return "", "", "", ""
	}
	// The extension waits only while one of pi's ui_prompt dialogs is open,
	// the question the hooks report for it (appendix B).
	if status.State == proto.StateWaiting {
		waiting = proto.AgentWaitingQuestion
	}
	return status.State, status.SessionID, status.TranscriptPath, waiting
}

func (piAgent) ChatDirectReady(ctx context.Context, env Env, pid int, pane string) string {
	state, ok := piState(ctx, env, pid, pane)
	return piSendState(state, ok)
}

func piSendState(state piBridgeResponse, ok bool) string {
	if !ok {
		return proto.ChatReasonUnknown
	}
	switch state.State {
	case proto.StateRunning:
		return proto.ChatReadyRunning
	case proto.StateWaiting:
		return proto.ChatReadyWaiting
	}
	if state.Draft {
		return proto.ChatReadyDraft
	}
	return ""
}

func (piAgent) ChatDirectSend(ctx context.Context, env Env, pid int, pane, record, text string) proto.ChatSendResult {
	if !piChatPath(record) {
		return proto.ChatSendResult{Reason: proto.ChatReasonConversation}
	}
	state, ok := piState(ctx, env, pid, pane)
	if ok && record != state.TranscriptPath {
		return proto.ChatSendResult{Reason: proto.ChatReasonConversation}
	}
	if reason := piSendState(state, ok); reason != "" {
		return proto.ChatSendResult{Reason: reason}
	}
	ctx, cancel := context.WithTimeout(ctx, piSendTimeout)
	defer cancel()
	result, ok := piBridgeCall(ctx, env, pid, piBridgeRequest{
		Version: piBridgeVersion, Op: "send", Pane: pane, SessionID: state.SessionID,
		Generation: state.Generation, Leaf: state.Leaf, Text: text,
	})
	if ok && result.Sent && result.Reason == "" {
		return proto.ChatSendResult{Sent: true}
	}
	if ok && !result.Sent {
		switch result.Reason {
		case proto.ChatReadyRunning, proto.ChatReadyWaiting, proto.ChatReadyDraft, proto.ChatReasonBusy, proto.ChatReasonConversation:
			return proto.ChatSendResult{Reason: result.Reason}
		}
	}
	return proto.ChatSendResult{Reason: proto.ChatReasonUnknown}
}

func (s *serveState) piChatLeaf(ctx context.Context, session, record string) (string, bool) {
	pane, err := s.captureChatActionPane(ctx, session, false, true)
	if err != nil {
		return "", false
	}
	// Copy-mode prevents a send, but the active branch can still be read.
	pane.inMode = false
	pid, reason, err := chatReadyForeground(s.cli.env.ProcRoot, pane, proto.AgentPi)
	if err != nil || reason != "" {
		return "", false
	}
	state, ok := piState(ctx, s.cli.env, pid, pane.paneID)
	if !ok || state.TranscriptPath != record {
		return "", false
	}
	return *state.Leaf, true
}
