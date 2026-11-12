//go:build linux

package helper

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"sort"
	"strconv"
	"testing"

	"phroura/internal/proto"
)

const chatTurnCodexID = "exec-00000000-0000-4000-a000-000000000009"

func chatTurnCodexLine(changes map[string]any, status string) string {
	b, _ := json.Marshal(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "item_completed", "item": map[string]any{"type": "FileChange", "id": chatTurnCodexID, "status": status, "changes": changes}}})
	return string(b) + "\n"
}

func TestChatTurnCodexChainsServe(t *testing.T) {
	for _, kind := range []string{"add update update", "update update", "outside edit", "delete", "move", "move only", "not completed", "first not completed", "missing change", "wrong key", "missing after", "bad tool id", "missing delete content"} {
		t.Run(kind, func(t *testing.T) {
			name := path.Join(t.TempDir(), "file")
			update := func(old, new string) map[string]any {
				return map[string]any{"type": "update", "unified_diff": "@@ -1 +1 @@\n-" + old + "\n+" + new + "\n"}
			}
			entries := []map[string]any{update("a", "b"), update("b", "c")}
			now, want := "c\n", "a\n"
			expected := proto.ChatTurnModified
			switch kind {
			case "add update update":
				entries = append([]map[string]any{{"type": "add", "content": "a\n"}}, entries...)
				expected = proto.ChatTurnAdded
			case "outside edit":
				now = "elsewhere\n"
				expected = proto.ChatTurnUnknown
			case "delete":
				entries = []map[string]any{{"type": "delete", "content": "a\n"}}
				expected = proto.ChatTurnDeleted
			case "move", "move only":
				entry := update("a", "c")
				if kind == "move only" {
					entry["unified_diff"] = ""
					want = now
					expected = proto.ChatTurnUnchanged
				}
				entry["move_path"] = name
				entries = []map[string]any{entry}
			case "not completed", "first not completed", "missing change", "wrong key", "missing after", "bad tool id":
				expected = proto.ChatTurnUnknown
			case "missing delete content":
				entries = []map[string]any{{"type": "delete"}}
				expected = proto.ChatTurnUnknown
			}
			if kind != "delete" && kind != "missing after" {
				writeTestFile(t, name, now)
			}
			data := ""
			changes := []proto.ChatTurnChange{}
			for i, entry := range entries {
				key := name
				if kind == "move" || kind == "move only" || kind == "wrong key" {
					key = name + ".old"
				}
				status := "completed"
				if kind == "not completed" || kind == "first not completed" && i == 0 {
					status = "failed"
				}
				changes = append(changes, proto.ChatTurnChange{Offset: int64(len(data)), ToolID: chatTurnCodexID + ":0"})
				data += chatTurnCodexLine(map[string]any{key: entry}, status)
			}
			if kind == "missing change" {
				changes[0].Offset = 1
			}
			if kind == "bad tool id" {
				changes[0].ToolID = chatTurnCodexID + ":1"
			}
			peer, p := chatTurnPeer(t, "codex", data, name)
			p.Changes = changes
			file, change := chatTurnGet(t, peer, p)
			if change.Status != expected {
				t.Fatalf("status=%s want %s", change.Status, expected)
			}
			if expected == proto.ChatTurnUnknown {
				if !file.Unknown || file.Old != nil || change.Additions != nil {
					t.Fatal("failed chain not unknown")
				}
			} else {
				if file.Unknown || kind == "add update update" && file.Old != nil || kind != "add update update" && (file.Old == nil || *file.Old != want) {
					t.Fatal("wrong reconstructed before side")
				}
				if change.Additions == nil || change.Deletions == nil {
					t.Fatal("counts omitted")
				}
			}
			if peer.logs.String() != "" {
				t.Fatal("Codex content produced diagnostics")
			}
		})
	}
}

func TestChatTurnCodexFixtureServe(t *testing.T) {
	data, err := os.ReadFile("testdata/chat/codex-cards.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	data = bytes.ReplaceAll(data, []byte("/workspace"), []byte(root))
	line := bytes.SplitN(data, []byte{'\n'}, 2)[0]
	var record struct {
		Payload struct {
			Item struct {
				Changes map[string]json.RawMessage `json:"changes"`
			} `json:"item"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(line, &record); err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for key := range record.Payload.Item.Changes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	peer, p := chatTurnPeer(t, "codex", string(data), path.Join(root, "a"))
	for _, tc := range []struct{ key, name, now, old, status string }{
		{"a", "a", "one\ntwo\n", "", proto.ChatTurnAdded},
		{"b", "b", "", "x\ny", proto.ChatTurnDeleted},
		{"c", "renamed", "new\n", "old\n", proto.ChatTurnModified},
		{"d", "d", "new\nsame\n", "old\nsame\n", proto.ChatTurnModified},
	} {
		t.Run(tc.key, func(t *testing.T) {
			p.Path = path.Join(root, tc.name)
			if tc.status != proto.ChatTurnDeleted {
				writeTestFile(t, p.Path, tc.now)
			}
			ordinal := sort.SearchStrings(keys, path.Join(root, tc.key))
			p.Changes = []proto.ChatTurnChange{{ToolID: chatTurnCodexID + ":" + strconv.Itoa(ordinal)}}
			file, change := chatTurnGet(t, peer, p)
			if file.Unknown || change.Status != tc.status || tc.status == proto.ChatTurnAdded && file.Old != nil || tc.status != proto.ChatTurnAdded && (file.Old == nil || *file.Old != tc.old) {
				t.Fatal("fixture FileChange not reconstructed")
			}
		})
	}
}
