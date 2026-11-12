package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestChatImageProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.17 ")
	if !ok {
		t.Fatal("missing section")
	}
	section, _, _ = strings.Cut(section, "### 6.18 ")
	params, results := 0, 0
	for line := range strings.Lines(section) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var v any
		switch {
		case strings.HasPrefix(line, `{"subscriptionId":`):
			p := &ChatImageParams{}
			v = p
			if err := json.Unmarshal([]byte(line), p); err != nil || p.Validate() != nil {
				t.Fatalf("invalid image request %s: %v", line, err)
			}
			params++
		case strings.HasPrefix(line, `{"mediaType":`):
			r := &ChatImageResult{}
			v = r
			// The example's data is cut short; the rest of it must hold.
			if err := json.Unmarshal([]byte(line), r); err != nil || !ChatImageType(r.MediaType) || r.From >= r.Size || len(r.Data) == 0 {
				t.Fatalf("invalid image result %s: %v", line, err)
			}
			results++
		default:
			t.Fatalf("unexpected vector %s", line)
		}
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		json.Unmarshal([]byte(line), &a)
		json.Unmarshal(out, &b)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("roundtrip %s => %s", line, out)
		}
	}
	if params != 3 || results != 1 {
		t.Fatalf("got %d requests and %d results, review section coverage", params, results)
	}
}

func TestChatImageValidation(t *testing.T) {
	ok := ChatImageParams{SubscriptionID: "cs_1", Offset: 10, ToolID: "toolu_01", Image: 0}
	if ok.Validate() != nil {
		t.Fatal("valid params rejected")
	}
	user := ChatImageParams{SubscriptionID: "cs_1"}
	if user.Validate() != nil {
		t.Fatal("user image params rejected")
	}
	for name, p := range map[string]ChatImageParams{
		"subscription": {SubscriptionID: "x", ToolID: "t"},
		"offset":       {SubscriptionID: "cs_1", Offset: -1, ToolID: "t"},
		"long tool":    {SubscriptionID: "cs_1", ToolID: strings.Repeat("t", MaxChatToolBytes+1)},
		"image":        {SubscriptionID: "cs_1", ToolID: "t", Image: -1},
		"from":         {SubscriptionID: "cs_1", ToolID: "t", From: -1},
		"far":          {SubscriptionID: "cs_1", ToolID: "t", From: MaxChatImageBytes},
	} {
		if p.Validate() == nil {
			t.Errorf("%s: accepted %+v", name, p)
		}
	}

	whole := ChatImageResult{MediaType: "image/png", Size: 3, Data: []byte{1, 2, 3}}
	if !whole.Valid() {
		t.Fatal("whole image rejected")
	}
	first := ChatImageResult{MediaType: "image/webp", Size: ChatImageChunk + 1, Data: make([]byte, ChatImageChunk)}
	last := ChatImageResult{MediaType: "image/webp", Size: ChatImageChunk + 1, From: ChatImageChunk, Data: []byte{9}}
	if !first.Valid() || !last.Valid() {
		t.Fatal("pieces rejected")
	}
	for name, r := range map[string]ChatImageResult{
		"type":    {MediaType: "image/svg+xml", Size: 1, Data: []byte{1}},
		"upper":   {MediaType: "image/PNG", Size: 1, Data: []byte{1}},
		"empty":   {MediaType: "image/png", Size: 0, Data: []byte{}},
		"large":   {MediaType: "image/png", Size: MaxChatImageBytes + 1, Data: make([]byte, ChatImageChunk)},
		"past":    {MediaType: "image/png", Size: 3, From: 3, Data: []byte{}},
		"short":   {MediaType: "image/png", Size: 3, Data: []byte{1, 2}},
		"too big": {MediaType: "image/png", Size: ChatImageChunk + 2, Data: make([]byte, ChatImageChunk+1)},
	} {
		if r.Valid() {
			t.Errorf("%s: accepted", name)
		}
	}
	if !ChatImageType("IMAGE/JPEG") || ChatImageType("image/bmp") {
		t.Fatal("image types")
	}
}
