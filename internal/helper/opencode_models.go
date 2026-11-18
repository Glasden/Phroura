package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

type openCodeModelRef struct {
	ProviderID string `json:"providerID"`
	ID         string `json:"id"`
	Variant    string `json:"variant,omitempty"`
}

func (m openCodeModelRef) matches(current *proto.ChatModelSelection) bool {
	// OpenCode 2.3 stores an explicit reset as "default", while the TUI
	// reports the same choice without a variant.
	variant := m.Variant
	if variant == "default" {
		variant = ""
	}
	if current == nil {
		return false
	}
	provider, model, ok := strings.Cut(current.ID, "/")
	return ok && m.ProviderID == provider && m.ID == model && variant == current.Effort
}

func (c *openCodeClient) switchModel(ctx context.Context, sessionID string, model openCodeModelRef) error {
	route, err := openCodeSessionRoute(sessionID)
	if err != nil {
		return err
	}
	body, err := json.Marshal(struct {
		Model openCodeModelRef `json:"model"`
	}{model})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, openCodeTimeout)
	defer cancel()
	resp, err := c.request(ctx, http.MethodPost, route+"/model", nil, bytes.NewReader(body), "application/json", http.StatusNoContent)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

type openCodeModelRequest struct {
	SessionID   string `json:"sessionID,omitempty"`
	CurrentOnly bool   `json:"currentOnly,omitempty"`
	Binding     string `json:"binding,omitempty"`
	Model       string `json:"model,omitempty"`
	Effort      string `json:"effort,omitempty"`
	NativeMenu  bool   `json:"nativeMenu,omitempty"`
}

func openCodeModelCall(ctx context.Context, env Env, pid int, opcode byte, request openCodeModelRequest, response any) bool {
	body, err := json.Marshal(request)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, openCodeTargetTimeout)
	defer cancel()
	wire := append([]byte{opcode}, body...)
	return openCodePluginCall(ctx, env, pid, append(wire, '\n'), response)
}

func openCodeModelsUnavailable(reason string) proto.ChatModelsResult {
	return proto.ChatModelsResult{Models: []proto.ChatModelOption{}, Reason: reason}
}

// The prompt may have a local, unsubmitted selection. Native input commits
// that selection, while an API prompt uses the server's persisted model.
func (s *serveState) openCodeModelSnapshot(ctx context.Context, pane openCodePane, id string, currentOnly bool) proto.ChatModelsResult {
	var reply struct {
		Version int `json:"version"`
		proto.ChatModelsResult
	}
	request := openCodeModelRequest{SessionID: id, CurrentOnly: currentOnly}
	if !pane.modelBridge || !openCodeModelCall(ctx, s.cli.env, pane.tuiPID, 3, request, &reply) || reply.Version != openCodePluginVersion {
		return openCodeModelsUnavailable(proto.ChatReasonUnknown)
	}
	if reply.Reason == proto.ChatReasonChanged {
		return openCodeModelsUnavailable(reply.Reason)
	}
	if reply.Reason != "" || !reply.ValidLive() || currentOnly && len(reply.Models) != 0 {
		return openCodeModelsUnavailable(proto.ChatReasonUnknown)
	}
	if id != "" {
		session, err := pane.client.session(ctx, id)
		if err != nil {
			return openCodeModelsUnavailable(proto.ChatReasonUnknown)
		}
		if !session.Model.matches(reply.Current) {
			// Still tell the TUI's selection: a client can adopt it (ADR-0080).
			reply.Reason = proto.ChatReasonModelConflict
		}
	}
	return reply.ChatModelsResult
}

func (openCodeAgent) liveChatModels(ctx context.Context, s *serveState, p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
	pane, reason, err := s.boundOpenCodePane(ctx, p.Session, p.AgentSessionID, p.AgentPID, true)
	if err != nil || reason != "" {
		return openCodeModelsUnavailable(reason), err
	}
	return s.openCodeModelSnapshot(ctx, pane, p.AgentSessionID, p.CurrentOnly), nil
}

func (openCodeAgent) liveChatModel(ctx context.Context, s *serveState, p proto.ChatModelParams) (proto.ChatModelResult, error) {
	initial, lock, busy, err := s.beginChatAction(ctx, p.Session)
	if err != nil {
		return proto.ChatModelResult{}, err
	}
	if busy {
		return proto.ChatModelResult{Reason: proto.ChatReasonBusy}, nil
	}
	defer lock.Close()
	pane, reason, err := s.boundOpenCodePane(ctx, p.Session, p.AgentSessionID, p.AgentPID, false)
	if err != nil || reason != "" {
		return proto.ChatModelResult{Reason: reason}, err
	}
	if initial.paneID != pane.paneID || initial.pid != pane.panePID {
		return proto.ChatModelResult{Reason: proto.ChatReasonChanged}, nil
	}
	if pane.state != proto.StateIdle {
		if pane.state == proto.StateRunning || pane.state == proto.StateWaiting {
			return proto.ChatModelResult{Reason: pane.state}, nil
		}
		return proto.ChatModelResult{Reason: proto.ChatReasonUnknown}, nil
	}
	if p.AgentPID > 0 {
		return s.openCodePluginModel(ctx, pane, p), nil
	}
	active, err := pane.client.active(ctx, p.AgentSessionID)
	if err != nil {
		return proto.ChatModelResult{Reason: proto.ChatReasonUnknown}, nil
	}
	if active {
		return proto.ChatModelResult{Reason: proto.ChatReadyRunning}, nil
	}
	// The light read first: adopting needs no catalog, which can still be
	// loading in the TUI.
	before := s.openCodeModelSnapshot(ctx, pane, p.AgentSessionID, true)
	adopt := before.Reason == proto.ChatReasonModelConflict
	if !adopt && before.Reason == "" {
		before = s.openCodeModelSnapshot(ctx, pane, p.AgentSessionID, false)
	}
	if adopt {
		// The TUI's staged selection is the one target both sides can reach:
		// writing it to the session adopts the choice made in the terminal.
		if before.Current == nil || before.Current.ID != p.Model || before.Current.Effort != p.Effort {
			return proto.ChatModelResult{Reason: proto.ChatReasonModelConflict}, nil
		}
	} else if before.Reason != "" {
		return proto.ChatModelResult{Reason: before.Reason}, nil
	}
	// The TUI's own selection needs no place in the catalog, which tells at
	// most 32 variants a model.
	if before.Binding != p.Binding || !adopt && !slices.ContainsFunc(before.Models, func(m proto.ChatModelOption) bool {
		return m.ID == p.Model && (p.Effort == "" || slices.Contains(m.Efforts, p.Effort))
	}) {
		return proto.ChatModelResult{Reason: proto.ChatReasonChanged}, nil
	}
	provider, model, _ := strings.Cut(p.Model, "/")
	target := openCodeModelRef{ProviderID: provider, ID: model, Variant: p.Effort}
	latest, reason := s.checkOpenCodePane(ctx, p.Session, pane, p.AgentSessionID, false)
	if reason != "" {
		return proto.ChatModelResult{Reason: reason}, nil
	}
	if latest.State != proto.StateIdle {
		return proto.ChatModelResult{Reason: latest.State}, nil
	}
	if err := pane.client.switchModel(ctx, p.AgentSessionID, target); err != nil {
		return proto.ChatModelResult{Reason: proto.ChatReasonUnknown}, nil
	}
	if before.Current.ID == p.Model {
		// A TUI can retain a matching local model selection after a native
		// turn. For a variant change the plugin can bring that selection
		// along, provided both the old binding and the new durable value match.
		saved, err := pane.client.session(ctx, p.AgentSessionID)
		if err != nil {
			return proto.ChatModelResult{Reason: proto.ChatReasonUnknown}, nil
		}
		if !saved.Model.matches(&proto.ChatModelSelection{ID: p.Model, Effort: p.Effort}) {
			return proto.ChatModelResult{Reason: proto.ChatReasonChanged}, nil
		}
		_ = s.openCodePluginModel(ctx, pane, p)
	}
	// The server answered 204. Allow the TUI to consume its selection event.
	// Read both values again; a pending TUI draft can outlive that event.
	verify, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for {
		after := s.openCodeModelSnapshot(verify, pane, p.AgentSessionID, true)
		if after.Reason == "" && target.matches(after.Current) {
			if _, reason := s.checkOpenCodePane(ctx, p.Session, pane, p.AgentSessionID, false); reason != "" {
				return proto.ChatModelResult{Reason: reason}, nil
			}
			return proto.ChatModelResult{Sent: true, Current: after.Current}, nil
		}
		if after.Reason != proto.ChatReasonModelConflict {
			reason := after.Reason
			if reason == "" {
				reason = proto.ChatReasonChanged
			}
			return proto.ChatModelResult{Reason: reason}, nil
		}
		select {
		case <-verify.Done():
			return proto.ChatModelResult{Reason: proto.ChatReasonModelConflict}, nil
		case <-time.After(40 * time.Millisecond):
		}
	}
}

func (s *serveState) openCodePluginModel(ctx context.Context, pane openCodePane, p proto.ChatModelParams) proto.ChatModelResult {
	req := openCodeModelRequest{SessionID: p.AgentSessionID, CurrentOnly: true, Binding: p.Binding, Model: p.Model, Effort: p.Effort, NativeMenu: p.NativeMenu}
	var reply struct {
		Version int                       `json:"version"`
		Sent    bool                      `json:"sent"`
		Current *proto.ChatModelSelection `json:"current"`
		Reason  string                    `json:"reason"`
	}
	if !pane.modelBridge || !openCodeModelCall(ctx, s.cli.env, pane.tuiPID, 4, req, &reply) || reply.Version != openCodePluginVersion {
		return proto.ChatModelResult{Reason: proto.ChatReasonUnknown}
	}
	if !reply.Sent && reply.Reason == proto.ChatReasonChanged {
		return proto.ChatModelResult{Reason: reply.Reason}
	}
	if !reply.Sent || reply.Reason != "" {
		return proto.ChatModelResult{Reason: proto.ChatReasonUnknown}
	}
	if p.NativeMenu {
		return proto.ChatModelResult{Sent: true}
	}
	if !reply.Current.Valid() || reply.Current.ID != p.Model || reply.Current.Effort != p.Effort {
		return proto.ChatModelResult{Reason: proto.ChatReasonUnknown}
	}
	return proto.ChatModelResult{Sent: true, Current: reply.Current}
}
