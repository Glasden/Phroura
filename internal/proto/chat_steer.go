package proto

import (
	"path"
	"unicode/utf8"
)

// Sending while the agent runs, into its TUI's own send queue (ADR-0098).
const (
	// ChatSendParams.Running and ChatQueueItem.When: a step is taken into the
	// running turn after the current tool call; a turn starts after this one ends.
	ChatRunningStep = "step"
	ChatRunningTurn = "turn"

	// More refusal reasons (§6.20, §6.34).
	ChatReasonKeys    = "keys"    // the process does not take the submit chord
	ChatReasonRestart = "restart" // Codex started before the chord was written
	ChatReasonEmpty   = "empty"   // nothing to send now or withdraw

	// PaneAgent.Steer (§6.5).
	SteerReady   = "ready"
	SteerRestart = "restart"
	SteerSetup   = "setup"

	// MaxChatQueueItems and MaxChatQueueTextBytes bound chat.rows' queue (§6.13).
	MaxChatQueueItems     = 32
	MaxChatQueueTextBytes = 4096
	maxChatQueueWhenBytes = 16
)

// The keys setup writes (§7.6 keys, appendix B) and serve presses.
const (
	ClaudeKeysContext   = "Chat"
	ClaudeSteerKey      = "ctrl+x ctrl+y"
	ClaudeSteerAction   = "chat:queueSubmit"
	ClaudeSendNowKey    = "ctrl+x ctrl+s"
	ClaudeSendNowAction = "chat:sendNow"
	CodexSubmitKey      = "ctrl-x ctrl-y"
	CodexQueueKey       = "ctrl-x ctrl-t"
	CodexSubmitDefault  = "enter"
	CodexQueueDefault   = "tab"
)

// ValidSteer reports whether s is a PaneAgent.Steer value, "" included.
func ValidSteer(s string) bool {
	switch s {
	case "", SteerReady, SteerRestart, SteerSetup:
		return true
	}
	return false
}

// ChatQueueParams addresses the TUI's send queue of a session's pane (§6.34):
// chat.sendNow and chat.withdraw.
type ChatQueueParams struct {
	Session        string `json:"session"`
	Agent          string `json:"agent"`
	TranscriptPath string `json:"transcriptPath,omitempty"`
}

func (p *ChatQueueParams) Validate() *Error {
	if !validTarget(p.Session) || p.TranscriptPath != "" && !validChatTranscript(p.TranscriptPath) {
		return Errorf(CodeInvalidParams, "invalid chat queue parameters")
	}
	return nil
}

// validChatTranscript is a clean absolute transcript path (§6.20).
func validChatTranscript(p string) bool {
	return validAbsolutePath(p) && path.Clean(p) == p
}

type (
	ChatSendNowParams  = ChatQueueParams
	ChatWithdrawParams = ChatQueueParams
)

// ChatWithdrawResult holds what was pulled back, oldest first (§6.34). Left
// says that the last of them is still in the TUI's input box.
type ChatWithdrawResult struct {
	Withdrawn []string `json:"withdrawn"`
	Left      bool     `json:"left,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

// ChatQueue is what the TUI has not yet delivered to the model (§6.13).
type ChatQueue struct {
	Items   []ChatQueueItem `json:"items"`
	SendNow bool            `json:"sendNow,omitempty"`
}

type ChatQueueItem struct {
	Text string `json:"text"`
	// When is ChatRunningStep or ChatRunningTurn; clients show others as a step.
	When         string `json:"when"`
	Withdrawable bool   `json:"withdrawable,omitempty"`
	Truncated    bool   `json:"truncated,omitempty"`
}

func (q ChatQueue) Valid() bool {
	if q.Items == nil || len(q.Items) > MaxChatQueueItems {
		return false
	}
	for _, item := range q.Items {
		if !utf8.ValidString(item.Text) || len(item.Text) > MaxChatQueueTextBytes || !validQueueWhen(item.When) {
			return false
		}
	}
	return true
}

func validQueueWhen(when string) bool {
	if when == "" || len(when) > maxChatQueueWhenBytes {
		return false
	}
	for i := 0; i < len(when); i++ {
		if when[i] < 'a' || when[i] > 'z' {
			return false
		}
	}
	return true
}
