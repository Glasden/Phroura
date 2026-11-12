//go:build linux

package helper

import (
	"bytes"
	"encoding/json"
	"os"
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
