package proto

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestTurnsProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.22 ")
	if !ok {
		t.Fatal("missing turns section")
	}
	section, _, ok = strings.Cut(section, "\n---")
	if !ok {
		t.Fatal("missing turns boundary")
	}
	// This section uses [PaneTurns] as a named placeholder and inline JSONC
	// comments. Expand it from the section's actual PaneTurns example.
	var blocks []string
	for _, part := range strings.Split(section, "```jsonc")[1:] {
		block, _, ok := strings.Cut(part, "```")
		if !ok {
			t.Fatal("unterminated JSONC")
		}
		var clean strings.Builder
		quoted, escaped, comment := false, false, false
		for _, r := range block {
			if comment {
				if r == '\n' {
					comment = false
					clean.WriteRune(r)
				}
				continue
			}
			if !quoted && r == '/' {
				comment = true
				continue
			}
			clean.WriteRune(r)
			if escaped {
				escaped = false
				continue
			}
			if quoted && r == '\\' {
				escaped = true
				continue
			}
			if r == '"' {
				quoted = !quoted
			}
		}
		blocks = append(blocks, clean.String())
	}
	if len(blocks) != 3 {
		t.Fatalf("got %d blocks", len(blocks))
	}
	var pane PaneTurns
	if err := json.Unmarshal([]byte(blocks[1]), &pane); err != nil {
		t.Fatal(err)
	}
	if pane.Pane == "" {
		t.Fatal("missing PaneTurns example")
	}
	blocks[0] = strings.ReplaceAll(blocks[0], "PaneTurns", strings.TrimSpace(blocks[1]))
	var vectors []json.RawMessage
	for _, block := range blocks {
		d := json.NewDecoder(strings.NewReader(block))
		for d.More() {
			var raw json.RawMessage
			if err := d.Decode(&raw); err != nil {
				t.Fatal(err)
			}
			vectors = append(vectors, raw)
		}
	}
	values := []any{&TurnsSubscribeParams{}, &TurnsSubscribeResult{}, &struct {
		JSONRPC string             `json:"jsonrpc"`
		Method  string             `json:"method"`
		Params  TurnsChangedParams `json:"params"`
	}{}, &TurnsUnsubscribeParams{}, &TurnsUnsubscribeResult{}, &PaneTurns{}, &Turn{}, &Turn{}, &Turn{}, &Turn{}}
	if len(vectors) != len(values) {
		t.Fatalf("got %d vectors, want %d", len(vectors), len(values))
	}
	for i, v := range values {
		t.Run(string(rune('a'+i)), func(t *testing.T) { checkChatVector(t, vectors[i], v) })
	}
	for _, method := range []string{MethodTurnsSubscribe, MethodTurnsUnsubscribe} {
		if !slices.Contains(ChannelBMethods, method) {
			t.Errorf("missing method %s", method)
		}
	}
	var defaults TurnsSubscribeParams
	if err := json.Unmarshal([]byte(`{}`), &defaults); err != nil || defaults.Steps {
		t.Fatal("steps must default to false")
	}
}
