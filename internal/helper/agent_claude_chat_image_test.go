package helper

import (
	"encoding/json"
	"testing"

	"phroura/internal/proto"
)

func TestClaudeChatImagePasteIDs(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
		ids              any
		images           int
	}{
		{"one", "[Image #3]SCRIPT hi s03", "SCRIPT hi s03", []int{3}, 1},
		{"two", "[Image #4] [Image #5]SCRIPT hi s08", "SCRIPT hi s08", []int{4, 5}, 2},
		{"only image", "[Image #7]", "", []int{7}, 1},
		{"unknown", "[Image #7]hi", "[Image #7]hi", []int{1}, 1},
		{"stop at unknown", "[Image #3] [Image #7]hi", "[Image #7]hi", []int{3}, 2},
		{"middle", "look [Image #1] here", "look [Image #1] here", []int{1}, 1},
		{"end", "hello [Image #1]", "hello [Image #1]", []int{1}, 1},
		{"no ids", "[Image #1]hi", "[Image #1]hi", nil, 1},
		{"no image blocks", "[Image #1]hi", "[Image #1]hi", []int{1}, 0},
		{"one space only", "[Image #1]  hi", " hi", []int{1}, 1},
		{"bad ids", "[Image #1]hi", "[Image #1]hi", "bad", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := []any{map[string]any{"type": "text", "text": tc.text}}
			for range tc.images {
				content = append(content, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": "redacted"}})
			}
			record := map[string]any{"type": "user", "origin": map[string]any{"kind": "human"}, "message": map[string]any{"role": "user", "content": content}}
			if tc.ids != nil {
				record["imagePasteIds"] = tc.ids
			}
			line, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			rows := (claudeAgent{}).ChatRows(line)
			if len(rows) != 1 || rows[0].Kind != proto.ChatKindUser || rows[0].Text != tc.want || rows[0].Images != tc.images {
				t.Fatalf("rows %+v", rows)
			}
		})
	}
}
