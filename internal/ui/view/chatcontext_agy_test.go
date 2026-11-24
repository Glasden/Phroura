package view

import (
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// TestChatRingNoWindowHint: without a window, the ring's tooltip says where to turn
// on what reports it: Claude's status line or plugin, agy's status line (ADR-0090
// §4); an agent whose window comes otherwise gets no hint.
func TestChatRingNoWindowHint(t *testing.T) {
	tx := locales.In("en")
	r := chatRing{used: 12000, usedKnown: true}
	has := func(agent, part string) bool {
		return slices.ContainsFunc(chatRingWords(tx, "en", r, agent), func(l string) bool { return strings.Contains(l, part) })
	}
	if !has(proto.AgentClaude, "Phroura plugin for Claude") {
		t.Fatal("Claude's hint is gone")
	}
	if !has(proto.AgentAgy, "status line for "+AgentInfoOf(proto.AgentAgy).Name) || has(proto.AgentAgy, "plugin") {
		t.Fatalf("agy's hint: %q", chatRingWords(tx, "en", r, proto.AgentAgy))
	}
	if has(proto.AgentCodex, "status line") {
		t.Fatal("Codex got a status line hint")
	}
}
