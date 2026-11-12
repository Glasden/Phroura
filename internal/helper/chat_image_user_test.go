package helper

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func chatImageJSON(t *testing.T, value any) []byte {
	t.Helper()
	line, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func claudeUserImageRecord(t *testing.T, content any) []byte {
	t.Helper()
	return chatImageJSON(t, map[string]any{"type": "user", "message": map[string]any{"content": content}})
}

func claudeUserImageBlock(data []byte) map[string]any {
	return map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "IMAGE/PNG", "data": base64.StdEncoding.EncodeToString(data)}}
}

func codexUserImageRecord(t *testing.T, content any) []byte {
	t.Helper()
	return chatImageJSON(t, map[string]any{"type": "event_msg", "payload": map[string]any{"type": "item_completed", "item": map[string]any{"type": "UserMessage", "content": content}}})
}

func userImageCount(t *testing.T, a chatReader, line []byte) int {
	t.Helper()
	rows, _, _ := a.ChatRecord(line)
	for _, row := range rows {
		if row.Kind == proto.ChatKindUser {
			return row.Images
		}
	}
	return 0
}

func requireUserImage(t *testing.T, a chatImageReader, line []byte, image int, want []byte, code int) {
	t.Helper()
	r, err := a.ChatUserImage(context.Background(), line, image, 0)
	if code != 0 {
		requireCode(t, err, code)
		return
	}
	if err != nil || !r.Valid() || r.MediaType != "image/png" || !bytes.Equal(r.Data, want) {
		t.Fatalf("image %d: incorrect image chunk or error %v", image, err)
	}
}

func TestChatImageClaudeUser(t *testing.T) {
	first, second := []byte{1, 2, 3}, []byte{4, 5, 6}
	tool := map[string]any{"type": "tool_result", "tool_use_id": "x", "content": []any{claudeUserImageBlock([]byte{9})}}
	for _, tc := range []struct {
		name    string
		content any
		want    [][]byte
		codes   []int
	}{
		{"two", []any{claudeUserImageBlock(first), claudeUserImageBlock(second)}, [][]byte{first, second}, []int{0, 0}},
		{"url occupies index", []any{map[string]any{"type": "image", "source": map[string]any{"type": "url", "url": "https://invalid.example/private"}}, claudeUserImageBlock(second)}, [][]byte{nil, second}, []int{proto.CodeNotFound, 0}},
		{"nested tool image", []any{tool, claudeUserImageBlock(first), tool, claudeUserImageBlock(second)}, [][]byte{first, second}, []int{0, 0}},
		{"tool only", []any{tool}, nil, nil},
		{"string", "hello", nil, nil},
		{"malformed source", []any{map[string]any{"type": "image", "source": 7}, claudeUserImageBlock(second)}, [][]byte{nil, second}, []int{proto.CodeNotFound, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := claudeUserImageRecord(t, tc.content)
			count := userImageCount(t, claudeAgent{}, line)
			if count != len(tc.want) {
				t.Fatalf("user row counts %d, want %d", count, len(tc.want))
			}
			for i := range count {
				requireUserImage(t, claudeAgent{}, line, i, tc.want[i], tc.codes[i])
			}
			requireUserImage(t, claudeAgent{}, line, count, nil, proto.CodeNotFound)
		})
	}
	line := bytes.Replace(claudeUserImageRecord(t, []any{claudeUserImageBlock(first)}), []byte(`"type":"user"`), []byte(`"type":"assistant"`), 1)
	requireUserImage(t, claudeAgent{}, line, 0, nil, proto.CodeNotFound)
}

// A prompt queued while Claude worked comes as an attachment record, whose row
// counts its images as a user record's do.
func TestChatImageClaudeQueuedPrompt(t *testing.T) {
	first, second := []byte{1, 2, 3}, []byte{4, 5, 6}
	queued := func(mode string, prompt any) []byte {
		return chatImageJSON(t, map[string]any{"type": "attachment", "attachment": map[string]any{
			"type": "queued_command", "commandMode": mode, "prompt": prompt}})
	}
	prompt := []any{map[string]any{"type": "text", "text": "look"}, claudeUserImageBlock(first), claudeUserImageBlock(second)}
	line := queued("prompt", prompt)
	if count := userImageCount(t, claudeAgent{}, line); count != 2 {
		t.Fatalf("queued prompt counts %d images, want 2", count)
	}
	requireUserImage(t, claudeAgent{}, line, 0, first, 0)
	requireUserImage(t, claudeAgent{}, line, 1, second, 0)
	requireUserImage(t, claudeAgent{}, line, 2, nil, proto.CodeNotFound)
	requireUserImage(t, claudeAgent{}, queued("prompt", "text only"), 0, nil, proto.CodeNotFound)
	requireUserImage(t, claudeAgent{}, queued("bash", prompt), 0, nil, proto.CodeNotFound)
	other := chatImageJSON(t, map[string]any{"type": "attachment", "attachment": map[string]any{"type": "edited_text_file", "prompt": prompt}})
	requireUserImage(t, claudeAgent{}, other, 0, nil, proto.CodeNotFound)
}

func TestChatImageClaudeUserBudget(t *testing.T) {
	// Nested tool results consume the same budget used by user row parsing.
	nested := make([]any, proto.MaxChatLineBlocks-3)
	for i := range nested {
		nested[i] = map[string]any{"type": "text", "text": "x"}
	}
	content := []any{
		claudeUserImageBlock([]byte{1}),
		map[string]any{"type": "tool_result", "tool_use_id": "x", "content": nested},
		claudeUserImageBlock([]byte{2}),
		claudeUserImageBlock([]byte{3}),
	}
	line := claudeUserImageRecord(t, content)
	if got := userImageCount(t, claudeAgent{}, line); got != 2 {
		t.Fatalf("user row counts %d, want 2", got)
	}
	requireUserImage(t, claudeAgent{}, line, 0, []byte{1}, 0)
	requireUserImage(t, claudeAgent{}, line, 1, []byte{2}, 0)
	requireUserImage(t, claudeAgent{}, line, 2, nil, proto.CodeNotFound)
}

var chatTestPNGHeader = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

func chatImageTestFile(t *testing.T, data []byte) string {
	t.Helper()
	name := path.Join(t.TempDir(), "private-image-sentinel.png")
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func codexDataImage(data []byte) map[string]any {
	return map[string]any{"type": "image", "image_url": "data:IMAGE/PNG;base64," + base64.StdEncoding.EncodeToString(data)}
}

func TestChatImageCodexUser(t *testing.T) {
	first, second := []byte{1, 2, 3}, []byte{4, 5, 6}
	localFirst := append(bytes.Clone(chatTestPNGHeader), 7)
	localSecond := append(bytes.Clone(chatTestPNGHeader), 8)
	firstPath, secondPath := chatImageTestFile(t, localFirst), chatImageTestFile(t, localSecond)
	for _, tc := range []struct {
		name string
		line []byte
	}{
		{"completed", codexUserImageRecord(t, []any{codexDataImage(first), map[string]any{"type": "local_image", "path": firstPath}, codexDataImage(second), map[string]any{"type": "local_image", "path": secondPath}})},
		{"legacy", chatImageJSON(t, map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "images": []any{nil, codexDataImage(first)["image_url"], 42, codexDataImage(second)["image_url"]}, "local_images": []any{false, firstPath, secondPath}}})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := [][]byte{first, localFirst, second, localSecond}
			if tc.name == "legacy" {
				want = [][]byte{first, second, localFirst, localSecond}
			}
			if count := userImageCount(t, codexAgent{}, tc.line); count != len(want) {
				t.Fatalf("user row counts %d, want %d", count, len(want))
			}
			for i := range want {
				requireUserImage(t, codexAgent{}, tc.line, i, want[i], 0)
			}
			requireUserImage(t, codexAgent{}, tc.line, len(want), nil, proto.CodeNotFound)
		})
	}
	for _, tc := range []struct {
		name string
		line []byte
	}{
		{"remote", codexUserImageRecord(t, []any{map[string]any{"type": "image", "image_url": "https://invalid.example/private"}, codexDataImage(second)})},
		{"missing url", codexUserImageRecord(t, []any{map[string]any{"type": "image"}, codexDataImage(second)})},
		{"bad path type", codexUserImageRecord(t, []any{map[string]any{"type": "local_image", "path": 42}, codexDataImage(second)})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if userImageCount(t, codexAgent{}, tc.line) != 2 {
				t.Fatal("malformed image did not occupy an index")
			}
			requireUserImage(t, codexAgent{}, tc.line, 0, nil, proto.CodeNotFound)
			requireUserImage(t, codexAgent{}, tc.line, 1, second, 0)
		})
	}
	for _, line := range [][]byte{
		[]byte(`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"image","image_url":"data:image/png;base64,AQID"}]}}}`),
		[]byte(`{"type":"response_item","payload":{"type":"user_message","images":["data:image/png;base64,AQID"]}}`),
		[]byte(`{"type":"event_msg","payload":{"type":"agent_message","images":["data:image/png;base64,AQID"]}}`),
	} {
		requireUserImage(t, codexAgent{}, line, 0, nil, proto.CodeNotFound)
	}
}

func TestChatImageCodexUserBudget(t *testing.T) {
	content, images := make([]any, proto.MaxChatLineBlocks+1), make([]any, proto.MaxChatLineBlocks-1)
	for i := range content {
		content[i] = codexDataImage([]byte{1})
	}
	for i := range images {
		images[i] = nil // Non-string values still consume the traversal budget.
	}
	images = append(images, codexDataImage([]byte{1})["image_url"])
	for _, tc := range []struct {
		name  string
		line  []byte
		count int
	}{
		{"completed", codexUserImageRecord(t, content), proto.MaxChatLineBlocks},
		{"legacy shared", chatImageJSON(t, map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "images": images, "local_images": []any{"/missing"}}}), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := userImageCount(t, codexAgent{}, tc.line); got != tc.count {
				t.Fatalf("row counts %d, want %d", got, tc.count)
			}
			for i := range tc.count {
				requireUserImage(t, codexAgent{}, tc.line, i, []byte{1}, 0)
			}
			requireUserImage(t, codexAgent{}, tc.line, tc.count, nil, proto.CodeNotFound)
		})
	}
}

func TestChatImageLocalErrors(t *testing.T) {
	unknown := chatImageTestFile(t, []byte("private-image-sentinel"))
	empty := chatImageTestFile(t, nil)
	large := chatImageTestFile(t, chatTestPNGHeader)
	if err := os.Truncate(large, proto.MaxChatImageBytes+1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file string
		code       int
	}{
		{"relative", "private-image-sentinel.png", proto.CodeNotFound},
		{"unclean", "/a/../private-image-sentinel.png", proto.CodeNotFound},
		{"control", "/private-image-sentinel\n.png", proto.CodeNotFound},
		{"long", "/" + strings.Repeat("x", 4096), proto.CodeNotFound},
		{"directory", t.TempDir(), proto.CodeNotFound},
		{"missing", path.Join(t.TempDir(), "private-image-sentinel"), proto.CodeNotFound},
		{"empty", empty, proto.CodeNotFound},
		{"large", large, proto.CodeTooLarge},
		{"unknown", unknown, proto.CodeUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := codexUserImageRecord(t, []any{map[string]any{"type": "local_image", "path": tc.file}})
			r, err := (codexAgent{}).ChatUserImage(context.Background(), line, 0, 0)
			requireCode(t, err, tc.code)
			if r.Data != nil || strings.Contains(err.Message, "sentinel") || strings.Contains(err.Message, tc.file) {
				t.Fatal("error exposes private image information")
			}
		})
	}
	_, err := chatLocalImage(context.Background(), "/invalid-\xff", 0)
	requireCode(t, err, proto.CodeNotFound)
}

func TestChatImageLocalTypesAndChunks(t *testing.T) {
	for _, tc := range []struct {
		name, media string
		data        []byte
	}{
		{"png", "image/png", chatTestPNGHeader},
		{"jpeg", "image/jpeg", []byte{0xff, 0xd8, 0xff}},
		{"gif87", "image/gif", []byte("GIF87a")},
		{"gif89", "image/gif", []byte("GIF89a")},
		{"webp", "image/webp", []byte("RIFF1234WEBP")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := chatLocalImage(context.Background(), chatImageTestFile(t, tc.data), 0)
			if err != nil || !r.Valid() || r.MediaType != tc.media || !bytes.Equal(r.Data, tc.data) {
				t.Fatalf("signature read: %v", err)
			}
		})
	}
	data := make([]byte, 2*proto.ChatImageChunk+17)
	seed := uint32(1)
	for i := range data {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		data[i] = byte(seed)
	}
	copy(data, chatTestPNGHeader)
	name := chatImageTestFile(t, data)
	line := append(codexUserImageRecord(t, []any{map[string]any{"type": "local_image", "path": name}}), '\n')
	s, _ := imageTestState(t, codexAgent{}, line)
	var joined []byte
	for len(joined) < len(data) {
		result, err := s.chatImage(context.Background(), proto.ChatImageParams{SubscriptionID: "cs_image", From: int64(len(joined))})
		if err != nil {
			t.Fatal(err)
		}
		r := result.(proto.ChatImageResult)
		if !r.Valid() || r.MediaType != "image/png" || r.Size != int64(len(data)) || r.From != int64(len(joined)) {
			t.Fatal("invalid local image chunk")
		}
		joined = append(joined, r.Data...)
	}
	if !bytes.Equal(joined, data) {
		t.Fatal("local chunks differ")
	}
	_, err := s.chatImage(context.Background(), proto.ChatImageParams{SubscriptionID: "cs_image", From: int64(len(data))})
	requireCode(t, err, proto.CodeInvalidParams)
	// Each call must open the current file rather than cache the first read.
	if err := os.WriteFile(name, chatTestPNGHeader, 0600); err != nil {
		t.Fatal(err)
	}
	result, readErr := s.chatImage(context.Background(), proto.ChatImageParams{SubscriptionID: "cs_image"})
	if readErr != nil || result.(proto.ChatImageResult).Size != int64(len(chatTestPNGHeader)) {
		t.Fatalf("local image cached: %v", readErr)
	}
}

func TestChatImageUserDecodeAndCancellation(t *testing.T) {
	for _, a := range []chatImageReader{claudeAgent{}, codexAgent{}} {
		for _, tc := range []struct {
			name, media, encoded string
			code                 int
		}{
			{"bad base64", "image/png", "!!!!", proto.CodeNotFound},
			{"empty", "image/png", "", proto.CodeNotFound},
			{"unsupported", "image/svg+xml", "AQID", proto.CodeUnsupported},
		} {
			t.Run(a.Kind()+"/"+tc.name, func(t *testing.T) {
				var line []byte
				if a.Kind() == proto.AgentClaude {
					line = claudeUserImageRecord(t, []any{map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": tc.media, "data": tc.encoded}}})
				} else {
					line = codexUserImageRecord(t, []any{map[string]any{"type": "image", "image_url": "data:" + tc.media + ";base64," + tc.encoded}})
				}
				requireUserImage(t, a, line, 0, nil, tc.code)
			})
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := a.ChatUserImage(ctx, nil, 0, 0)
		requireCode(t, err, proto.CodeNotFound)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := chatLocalImage(ctx, chatImageTestFile(t, chatTestPNGHeader), 0)
	requireCode(t, err, proto.CodeNotFound)
}
