package helper

import (
	"context"
	"strings"

	"phroura/internal/proto"
)

// paneModelReader is an agent whose model settings, while no record tells them, show on
// its screen alone: chat.models reads them by pane, and chat.model reads them back after
// a switch (ADR-0082).
type paneModelReader interface {
	// paneChatModels is the catalog of the agent process pid.
	paneChatModels(ctx context.Context, env Env, pid int) []proto.ChatModelOption
	// paneChatModel is the model of models the screen shows, nil when it shows none.
	paneChatModel(pane chatReadyPane, models []proto.ChatModelOption) *proto.ChatModelSelection
}

// paneChatModels reads the catalog from the process's own configuration directory.
func (codexAgent) paneChatModels(ctx context.Context, env Env, pid int) []proto.ChatModelOption {
	return codexAgent{}.ChatModelOptions(ctx, env, pid, codexProcessConfig(env, pid))
}

// paneChatModel reads the status line under the empty composer.
func (codexAgent) paneChatModel(pane chatReadyPane, models []proto.ChatModelOption) *proto.ChatModelSelection {
	return codexPaneModel(pane, models)
}

func codexPaneModel(pane chatReadyPane, models []proto.ChatModelOption) *proto.ChatModelSelection {
	if len(models) == 0 || !pane.cursorVisible || !(codexAgent{}).EmptyChatComposer(pane.rows, pane.cols, pane.cursorX, pane.cursorY) {
		return nil
	}
	if screen := pane.plainScreen(); screen != nil {
		return codexStatusModel(screen.rows, pane.cursorY, models)
	}
	return nil
}

// Codex puts its status in the first nonblank row below the empty composer.
// Only the first status item can identify the current model, effort and speed.
func codexStatusModel(plain []string, cursorY int, models []proto.ChatModelOption) *proto.ChatModelSelection {
	if cursorY < 0 || cursorY >= len(plain) {
		return nil
	}
	below := plain[cursorY+1:]
	var status string
	for _, row := range below[:min(3, len(below))] {
		if status = strings.TrimSpace(row); status != "" {
			break
		}
	}
	item, _, _ := strings.Cut(status, " · ")
	split := strings.LastIndexByte(item, ' ')
	if split <= 0 {
		return nil
	}
	speed := proto.ChatSpeedStandard
	switch item[split+1:] {
	case "fast":
		speed = proto.ChatSpeedPriority
	case "ultrafast":
		speed = proto.ChatSpeedUltrafast
	case "flex":
		speed = ""
	}
	if speed != proto.ChatSpeedStandard {
		item = item[:split]
		split = strings.LastIndexByte(item, ' ')
	}
	if split <= 0 || !proto.ValidCodexChatEffort(item[split+1:]) {
		return nil
	}
	name, effort := item[:split], item[split+1:]
	for _, model := range models {
		if name != model.Name && name != model.ID {
			continue
		}
		selection := &proto.ChatModelSelection{ID: model.ID, Name: model.Name, Effort: effort, Speed: speed}
		if selection.ValidCodex() {
			return selection
		}
	}
	return nil
}
