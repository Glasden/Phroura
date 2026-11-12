package helper

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func imageFixture(t *testing.T, name string) [][]byte {
	t.Helper()
	data, err := os.ReadFile("testdata/chat/" + name + ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Split(bytes.TrimSpace(data), []byte{'\n'})
}

func TestChatToolImagesFixtures(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		reader   chatImageReader
		lines    [][]byte
		text     string
	}{
		{"claude", "toolu_image", claudeAgent{}, imageFixture(t, "claude-tool-images"), "Image read\n[image]\n[image]\n[image]"},
		{"codex", "call_image", codexAgent{}, imageFixture(t, "codex-cards")[3:], "Script completed\nImage read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, line := range tc.lines {
				rows, _, _ := tc.reader.ChatRecord(line)
				if len(rows) != 1 || rows[0].Kind != proto.ChatKindToolResult || rows[0].Images != 2 || rows[0].Text != tc.text {
					t.Fatalf("incorrect image count/text: %+v", rows)
				}
				var previous []byte
				for i := 0; i < 2; i++ {
					media, data, err := tc.reader.ChatImage(line, tc.id, i)
					if err != nil || media != "image/png" {
						t.Fatalf("image %d: %s %v", i, media, err)
					}
					decoded, decodeErr := png.Decode(bytes.NewReader(data))
					if decodeErr != nil || decoded.Bounds().Dx() != 1 || decoded.Bounds().Dy() != 1 {
						t.Fatalf("fixture is not a 1x1 PNG: %v", decodeErr)
					}
					if i == 1 && !bytes.Equal(previous, data) {
						t.Fatal("image order changed")
					}
					previous = data
				}
				_, _, err := tc.reader.ChatImage(line, tc.id, 2)
				requireCode(t, err, proto.CodeNotFound)
				_, _, err = tc.reader.ChatImage(line, "missing", 0)
				requireCode(t, err, proto.CodeNotFound)
			}
		})
	}
}

func imageRecord(t *testing.T, agent, media string, data []byte) []byte {
	t.Helper()
	encoded := base64.StdEncoding.EncodeToString(data)
	var record any
	if agent == "claude" {
		record = map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "tool_image", "content": []any{map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": media, "data": encoded}}}}}}}
	} else {
		record = map[string]any{"type": "response_item", "payload": map[string]any{"type": "custom_tool_call_output", "call_id": "tool_image", "output": []any{map[string]any{"type": "input_image", "image_url": "data:" + media + ";base64," + encoded}}}}
	}
	line, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func TestChatImageDecodeErrors(t *testing.T) {
	for _, a := range []chatImageReader{claudeAgent{}, codexAgent{}} {
		for _, tc := range []struct {
			name, media string
			data        []byte
			code        int
		}{
			{"unsupported", "image/svg+xml", []byte("private-image-sentinel"), proto.CodeUnsupported},
			{"empty", "image/png", nil, proto.CodeNotFound},
			{"too large", "image/png", bytes.Repeat([]byte{0}, proto.MaxChatImageBytes+1), proto.CodeTooLarge},
		} {
			t.Run(a.Kind()+"/"+tc.name, func(t *testing.T) {
				_, _, err := a.ChatImage(imageRecord(t, a.Kind(), tc.media, tc.data), "tool_image", 0)
				requireCode(t, err, tc.code)
				if strings.Contains(err.Message, "sentinel") {
					t.Fatal("error contains image contents")
				}
			})
		}
		line := imageRecord(t, a.Kind(), "image/png", []byte{1, 2, 3})
		line = bytes.Replace(line, []byte("AQID"), []byte("!!!!"), 1)
		_, _, err := a.ChatImage(line, "tool_image", 0)
		requireCode(t, err, proto.CodeNotFound)
	}
	_, _, err := (codexAgent{}).ChatImage([]byte(`{"type":"response_item","payload":{"type":"function_call_output","call_id":"x","output":[{"type":"input_image","image_url":"data:image/png,AAAA"}]}}`), "x", 0)
	requireCode(t, err, proto.CodeNotFound)
}

func imageTestState(t *testing.T, a chatReader, data []byte) (*serveState, *chatSubscription) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "chat-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if _, err = f.Write(data); err != nil {
		t.Fatal(err)
	}
	c := &chatSubscription{closed: make(chan struct{}), done: make(chan struct{}), file: f, reader: a}
	return &serveState{chats: map[string]*chatSubscription{"cs_image": c}}, c
}

func TestChatImageRangesAndLookup(t *testing.T) {
	line := append(imageRecord(t, "claude", "image/png", []byte{1, 2, 3}), '\n')
	for _, tc := range []struct {
		name string
		p    proto.ChatImageParams
		code int
	}{
		{"success", proto.ChatImageParams{SubscriptionID: "cs_image", ToolID: "tool_image"}, 0},
		{"missing subscription", proto.ChatImageParams{SubscriptionID: "cs_missing", ToolID: "tool_image"}, proto.CodeNotFound},
		{"not boundary", proto.ChatImageParams{SubscriptionID: "cs_image", ToolID: "tool_image", Offset: 1}, proto.CodeInvalidParams},
		{"eof", proto.ChatImageParams{SubscriptionID: "cs_image", ToolID: "tool_image", Offset: int64(len(line))}, proto.CodeInvalidParams},
		{"missing tool", proto.ChatImageParams{SubscriptionID: "cs_image", ToolID: "missing"}, proto.CodeNotFound},
		{"missing image", proto.ChatImageParams{SubscriptionID: "cs_image", ToolID: "tool_image", Image: 1}, proto.CodeNotFound},
		{"from eof", proto.ChatImageParams{SubscriptionID: "cs_image", ToolID: "tool_image", From: 3}, proto.CodeInvalidParams},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := imageTestState(t, claudeAgent{}, line)
			result, err := s.chatImage(context.Background(), tc.p)
			if tc.code != 0 {
				requireCode(t, err, tc.code)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			r := result.(proto.ChatImageResult)
			if !r.Valid() || !bytes.Equal(r.Data, []byte{1, 2, 3}) {
				t.Fatal("incorrect image result")
			}
		})
	}
	for _, tc := range []struct {
		name string
		data []byte
		code int
	}{
		{"unfinished", bytes.TrimSuffix(line, []byte{'\n'}), proto.CodeNotFound},
		{"large line", bytes.Repeat([]byte{' '}, proto.MaxChatLineBytes+1), proto.CodeTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := imageTestState(t, claudeAgent{}, tc.data)
			_, err := s.chatImage(context.Background(), proto.ChatImageParams{SubscriptionID: "cs_image", ToolID: "tool_image"})
			requireCode(t, err, tc.code)
		})
	}
	for _, state := range []string{"waiting", "closed", "done"} {
		t.Run(state, func(t *testing.T) {
			s, c := imageTestState(t, claudeAgent{}, line)
			switch state {
			case "waiting":
				c.file = nil
			case "closed":
				close(c.closed)
			case "done":
				close(c.done)
			}
			_, err := s.chatImage(context.Background(), proto.ChatImageParams{SubscriptionID: "cs_image", ToolID: "tool_image"})
			requireCode(t, err, proto.CodeNotFound)
		})
	}
}

func TestChatImageChunks(t *testing.T) {
	// Generate a real PNG with enough deterministic pixel entropy to need two chunks.
	im := image.NewNRGBA(image.Rect(0, 0, 384, 384))
	seed := uint32(1)
	for i := range im.Pix {
		seed ^= seed << 13
		seed ^= seed >> 17
		seed ^= seed << 5
		im.Pix[i] = byte(seed)
	}
	var original bytes.Buffer
	if err := png.Encode(&original, im); err != nil {
		t.Fatal(err)
	}
	if original.Len() <= proto.ChatImageChunk || original.Len() > 2*proto.ChatImageChunk {
		t.Fatalf("unexpected PNG size %d", original.Len())
	}
	for _, a := range []chatImageReader{claudeAgent{}, codexAgent{}} {
		t.Run(a.Kind(), func(t *testing.T) {
			prefix := []byte("{}\n")
			line := append(prefix, imageRecord(t, a.Kind(), "IMAGE/PNG", original.Bytes())...)
			line = append(line, '\n')
			s, c := imageTestState(t, a, line)
			c.file.Seek(2, 0)
			var joined []byte
			for len(joined) < original.Len() {
				result, err := s.chatImage(context.Background(), proto.ChatImageParams{SubscriptionID: "cs_image", Offset: int64(len(prefix)), ToolID: "tool_image", From: int64(len(joined))})
				if err != nil {
					t.Fatal(err)
				}
				r := result.(proto.ChatImageResult)
				if !r.Valid() || r.MediaType != "image/png" || r.Size != int64(original.Len()) {
					t.Fatal("invalid chunk")
				}
				joined = append(joined, r.Data...)
			}
			if !bytes.Equal(joined, original.Bytes()) {
				t.Fatal("chunk bytes differ")
			}
			pos, _ := c.file.Seek(0, 1)
			if pos != 2 {
				t.Fatal("image read moved subscription cursor")
			}
		})
	}
}
