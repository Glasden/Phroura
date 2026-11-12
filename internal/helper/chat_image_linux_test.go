//go:build linux

package helper

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"syscall"
	"testing"

	"phroura/internal/proto"
)

func TestChatImageServe(t *testing.T) {
	line := imageRecord(t, "claude", "IMAGE/PNG", []byte{1, 2, 3})
	name := chatTestFile(t, string(line)+"\n")
	peer := newServePeer(t, testMethodEnv(t))
	peer.hello(t)
	event := chatSubscribeTest(t, peer, name, 10)
	if len(event.Rows) != 1 || event.Rows[0].Images != 1 {
		t.Fatal("subscription lost image count")
	}
	params := proto.ChatImageParams{SubscriptionID: "cs_test", ToolID: "tool_image"}
	var result proto.ChatImageResult
	if err := peer.call(proto.MethodChatImage, params, &result); err != nil {
		t.Fatal(err)
	}
	if !result.Valid() || !bytes.Equal(result.Data, []byte{1, 2, 3}) {
		t.Fatal("incorrect serve image")
	}
	// Re-read the opened transcript each time; no image cache or path lookup.
	replacement := imageRecord(t, "claude", "image/png", []byte{4, 5, 6})
	if err := os.WriteFile(name, append(replacement, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := peer.call(proto.MethodChatImage, params, &result); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(result.Data, []byte{4, 5, 6}) {
		t.Fatal("image was cached")
	}
	for _, tc := range []struct {
		params any
		code   int
	}{
		{proto.ChatImageParams{SubscriptionID: "cs_missing", ToolID: "tool_image"}, proto.CodeNotFound},
		{proto.ChatImageParams{SubscriptionID: "cs_test", ToolID: "missing"}, proto.CodeNotFound},
		{proto.ChatImageParams{SubscriptionID: "cs_test", ToolID: "tool_image", Image: 1}, proto.CodeNotFound},
		{proto.ChatImageParams{SubscriptionID: "cs_test", ToolID: "tool_image", Offset: 1}, proto.CodeInvalidParams},
		{proto.ChatImageParams{SubscriptionID: "cs_test", ToolID: "tool_image", From: 3}, proto.CodeInvalidParams},
		{proto.ChatImageParams{SubscriptionID: "cs_test", ToolID: "tool_image", From: -1}, proto.CodeInvalidParams},
		{proto.ChatImageParams{SubscriptionID: "cs_test", ToolID: "tool_image", Image: -1}, proto.CodeInvalidParams},
		{map[string]any{"subscriptionId": "cs_test", "toolId": "tool_image", "offset": "secret-sentinel"}, proto.CodeInvalidParams},
	} {
		err := peer.call(proto.MethodChatImage, tc.params, nil)
		requireCode(t, err, tc.code)
	}
	replacement = imageRecord(t, "claude", "image/svg+xml", []byte("private-image-sentinel"))
	if err := os.WriteFile(name, append(replacement, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	requireCode(t, peer.call(proto.MethodChatImage, params, nil), proto.CodeUnsupported)
	replacement = bytes.ReplaceAll(imageRecord(t, "claude", "image/png", []byte{1, 2, 3}), []byte("AQID"), []byte("!!!!"))
	if err := os.WriteFile(name, append(replacement, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	requireCode(t, peer.call(proto.MethodChatImage, params, nil), proto.CodeNotFound)
	if err := peer.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
		t.Fatal(err)
	}
	requireCode(t, peer.call(proto.MethodChatImage, params, nil), proto.CodeNotFound)
	if peer.logs.String() != "" {
		t.Fatal("image requests produced diagnostics")
	}
	// Result JSON uses standard base64 and carries no source record fields.
	encoded, _ := json.Marshal(result)
	if !bytes.Contains(encoded, []byte(`"data":"BAUG"`)) {
		t.Fatal("incorrect result JSON")
	}
}

func TestChatImageServeUser(t *testing.T) {
	line := claudeUserImageRecord(t, []any{claudeUserImageBlock([]byte{1, 2, 3}), claudeUserImageBlock([]byte{4, 5, 6})})
	name := chatTestFile(t, string(line)+"\n")
	peer := newServePeer(t, testMethodEnv(t))
	peer.hello(t)
	event := chatSubscribeTest(t, peer, name, 10)
	if len(event.Rows) != 1 || event.Rows[0].Kind != proto.ChatKindUser || event.Rows[0].Images != 2 {
		t.Fatal("subscription lost user images")
	}
	for i, want := range [][]byte{{1, 2, 3}, {4, 5, 6}} {
		// Use raw JSON fields to explicitly exercise an omitted toolId.
		params := map[string]any{"subscriptionId": "cs_test", "offset": event.Rows[0].Offset, "image": i}
		var result proto.ChatImageResult
		if err := peer.call(proto.MethodChatImage, params, &result); err != nil {
			t.Fatal(err)
		}
		if !result.Valid() || !bytes.Equal(result.Data, want) {
			t.Fatal("incorrect serve user image")
		}
	}
	params := proto.ChatImageParams{SubscriptionID: "cs_test", Offset: event.Rows[0].Offset, Image: 2}
	requireCode(t, peer.call(proto.MethodChatImage, params, nil), proto.CodeNotFound)
	if err := peer.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
		t.Fatal(err)
	}
	if peer.logs.String() != "" {
		t.Fatal("user image requests produced diagnostics")
	}
}

func TestChatImageLocalSymlinkAndFIFO(t *testing.T) {
	name := chatImageTestFile(t, chatTestPNGHeader)
	link := path.Join(t.TempDir(), "link.png")
	if err := os.Symlink(name, link); err != nil {
		t.Fatal(err)
	}
	line := codexUserImageRecord(t, []any{map[string]any{"type": "local_image", "path": link}})
	requireUserImage(t, codexAgent{}, line, 0, chatTestPNGHeader, 0)
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	requireUserImage(t, codexAgent{}, line, 0, nil, proto.CodeNotFound)
	fifo := path.Join(t.TempDir(), "image.fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	line = codexUserImageRecord(t, []any{map[string]any{"type": "local_image", "path": fifo}})
	requireUserImage(t, codexAgent{}, line, 0, nil, proto.CodeNotFound)
}
