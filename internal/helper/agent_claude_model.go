package helper

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"phroura/internal/proto"
)

// Keep malformed fields independent: a bad name must not discard a valid ID.
func claudeChatModel(m proto.ChatModel) *proto.ChatModel {
	if !(proto.ChatModel{ID: m.ID}).Valid() {
		m.ID = ""
	}
	if !(proto.ChatModel{Name: m.Name}).Valid() {
		m.Name = ""
	}
	if !proto.ValidAgentChatEffort(proto.AgentClaude, m.Effort) {
		m.Effort = ""
	}
	if !proto.ValidAgentChatSpeed(proto.AgentClaude, m.Speed) {
		m.Speed = ""
	}
	if m.Window < 0 || m.Window > proto.MaxChatContextTokens {
		m.Window = 0
	}
	if !m.Valid() {
		return nil
	}
	return &m
}

func claudeModelText(raw json.RawMessage) string {
	if !utf8.Valid(raw) {
		return ""
	}
	text, _ := claudeChatString(raw)
	return text
}

func claudeRequestModel(raw json.RawMessage) *proto.ChatModel {
	var params *struct {
		Model        json.RawMessage `json:"model"`
		OutputConfig json.RawMessage `json:"output_config"`
		Speed        json.RawMessage `json:"speed"`
	}
	if json.Unmarshal(raw, &params) != nil || params == nil {
		return nil
	}
	var config struct {
		Effort json.RawMessage `json:"effort"`
	}
	// An invalid output_config does not discard the model ID.
	_ = json.Unmarshal(params.OutputConfig, &config)
	model := proto.ChatModel{ID: claudeModelText(params.Model), Effort: claudeModelText(config.Effort)}
	if params.Speed == nil {
		model.Speed = proto.ChatSpeedStandard
	} else if claudeModelText(params.Speed) == proto.ChatSpeedFast {
		model.Speed = proto.ChatSpeedFast
	}
	return claudeChatModel(model)
}

func claudeAttachmentModel(kind string, raw json.RawMessage) *proto.ChatModel {
	switch kind {
	case "ultra_effort_enter", "ultra_effort_exit":
		on := kind == "ultra_effort_enter"
		return &proto.ChatModel{Ultracode: &on}
	case "model":
		var attachment struct {
			Identity json.RawMessage `json:"identity"`
		}
		if json.Unmarshal(raw, &attachment) != nil {
			return nil
		}
		var identity struct {
			ID   json.RawMessage `json:"modelId"`
			Name json.RawMessage `json:"marketingName"`
		}
		if json.Unmarshal(attachment.Identity, &identity) != nil {
			return nil
		}
		return claudeChatModel(proto.ChatModel{ID: claudeModelText(identity.ID), Name: claudeModelText(identity.Name)})
	}
	return nil
}

func claudeCommandModel(text string) *proto.ChatModel {
	body, ok := claudeTag(text, "local-command-stdout")
	if !ok {
		return nil
	}
	body = strings.TrimSpace(stripClaudeCommandCSI(body))
	fastBody := strings.TrimSpace(strings.TrimPrefix(body, "↯"))
	var model proto.ChatModel
	level := func(text string) string {
		if i := strings.IndexAny(text, " (:"); i >= 0 {
			text = text[:i]
		}
		return text
	}
	switch {
	case strings.HasPrefix(body, "Set model to `"):
		if name, _, ok := strings.Cut(strings.TrimPrefix(body, "Set model to `"), "`"); ok {
			model.Name = name
			switch {
			case strings.HasSuffix(body, " · Fast mode ON"):
				model.Speed = proto.ChatSpeedFast
			case strings.HasSuffix(body, " · Fast mode OFF"):
				model.Speed = proto.ChatSpeedStandard
			}
		}
	case strings.HasPrefix(fastBody, "Fast mode ON"):
		model.Speed = proto.ChatSpeedFast
		if _, rest, ok := strings.Cut(fastBody, " · model set to `"); ok {
			if name, _, ok := strings.Cut(rest, "`"); ok {
				model.Name = name
			}
		}
	case strings.HasPrefix(fastBody, "Fast mode OFF"):
		model.Speed = proto.ChatSpeedStandard
	case strings.HasPrefix(body, "Set effort level to "):
		model.Effort = level(strings.TrimPrefix(body, "Set effort level to "))
		if strings.Contains(body, " · Ultracode off") {
			on := false
			model.Ultracode = &on
		} else if strings.Contains(body, " · Ultracode on") {
			on := true
			model.Ultracode = &on
		}
	case strings.HasPrefix(body, "Effort level set to auto"), strings.HasPrefix(body, "Effort set to auto"):
		model.Effort = proto.ChatEffortAuto
	case strings.HasPrefix(body, "Kept effort level as "):
		model.Effort = level(strings.TrimPrefix(body, "Kept effort level as "))
	case strings.HasPrefix(body, "Ultracode on (this session only)"):
		on := true
		model.Ultracode = &on
	case strings.HasPrefix(body, "Ultracode off."):
		on := false
		model.Ultracode = &on
	}
	return claudeChatModel(model)
}

// Strip complete ANSI CSI sequences before matching local command output.
func stripClaudeCommandCSI(text string) string {
	const csi = "\x1b["
	if !strings.Contains(text, csi) {
		return text
	}
	var clean strings.Builder
	for {
		before, rest, ok := strings.Cut(text, csi)
		if !ok {
			clean.WriteString(before)
			return clean.String()
		}
		clean.WriteString(before)
		end := 0
		for end < len(rest) && (rest[end] < 0x40 || rest[end] > 0x7e) {
			end++
		}
		if end == len(rest) {
			clean.WriteString(csi)
			clean.WriteString(rest)
			return clean.String()
		}
		text = rest[end+1:]
	}
}
