package helper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"

	"phroura/internal/proto"
)

func chatImageMissing() *proto.Error {
	return proto.Errorf(proto.CodeNotFound, "chat image does not exist")
}
func chatImageTooLarge() *proto.Error {
	return proto.Errorf(proto.CodeTooLarge, "chat image exceeds size limit")
}

func (s *serveState) chatImage(ctx context.Context, p proto.ChatImageParams) (any, error) {
	s.pruneChats()
	c := s.chats[p.SubscriptionID]
	if c == nil {
		return nil, chatNotFound()
	}
	select {
	case <-c.closed:
		return nil, chatNotFound()
	default:
	}
	f := c.record()
	if f == nil {
		return nil, chatNotFound()
	}
	info, err := f.Stat()
	if err != nil {
		return nil, chatNotFound()
	}
	boundary, err := chatBoundary(f, p.Offset, info.Size())
	if err != nil {
		return nil, chatNotFound()
	}
	if !boundary || p.Offset >= info.Size() {
		return nil, proto.Errorf(proto.CodeInvalidParams, "invalid chat image position")
	}
	// ReadAt via SectionReader leaves the subscription worker's cursor alone.
	reader := bufio.NewReader(io.NewSectionReader(f, p.Offset, proto.MaxChatLineBytes+1))
	var line []byte
	for {
		if ctx.Err() != nil {
			return nil, chatImageMissing()
		}
		part, readErr := reader.ReadSlice('\n')
		if len(part) > proto.MaxChatLineBytes-len(line) {
			return nil, chatImageTooLarge()
		}
		line = append(line, part...)
		if readErr == nil {
			break
		}
		if readErr != bufio.ErrBufferFull {
			return nil, chatImageMissing()
		}
	}
	adapter, ok := c.reader.(chatImageReader)
	if !ok {
		return nil, chatImageMissing()
	}
	mediaType, data, imageErr := adapter.ChatImage(bytes.TrimSuffix(line, []byte{'\n'}), p.ToolID, p.Image)
	if imageErr != nil {
		return nil, imageErr
	}
	size := int64(len(data))
	if p.From < 0 || p.From >= size {
		return nil, proto.Errorf(proto.CodeInvalidParams, "invalid chat image range")
	}
	result := proto.ChatImageResult{MediaType: mediaType, Size: size, From: p.From, Data: data[p.From:min(p.From+proto.ChatImageChunk, size)]}
	if !result.Valid() {
		return nil, chatImageMissing()
	}
	return result, nil
}

// Decode through a bounded reader, so even direct adapter calls cannot allocate
// more than the image limit. Never propagate decoder diagnostics.
func decodeChatImage(mediaType, encoded string) (string, []byte, *proto.Error) {
	mediaType = strings.ToLower(mediaType)
	if !proto.ChatImageType(mediaType) {
		return "", nil, proto.Errorf(proto.CodeUnsupported, "unsupported chat image type")
	}
	data, err := io.ReadAll(io.LimitReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)), proto.MaxChatImageBytes+1))
	if len(data) > proto.MaxChatImageBytes {
		return "", nil, chatImageTooLarge()
	}
	if err != nil || len(data) == 0 {
		return "", nil, chatImageMissing()
	}
	return mediaType, data, nil
}

type claudeChatImage struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

func claudeChatImageSource(raw json.RawMessage) (claudeChatImage, bool) {
	var block struct {
		Type   string          `json:"type"`
		Source json.RawMessage `json:"source"`
	}
	var source claudeChatImage
	if json.Unmarshal(raw, &block) != nil || block.Type != "image" {
		return source, false
	}
	// Count based only on the source's type, independently of malformed data.
	var header struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(block.Source, &header) != nil || header.Type != "base64" {
		return source, false
	}
	_ = json.Unmarshal(block.Source, &source)
	return source, true
}

func (claudeAgent) ChatImage(line []byte, toolID string, image int) (string, []byte, *proto.Error) {
	var record struct {
		Type    string          `json:"type"`
		Message json.RawMessage `json:"message"`
	}
	if json.Unmarshal(line, &record) != nil || record.Type != "user" {
		return "", nil, chatImageMissing()
	}
	content, ok := claudeChatMessage(record.Message)
	if !ok {
		return "", nil, chatImageMissing()
	}
	var selected claudeChatImage
	found := false
	budget := &claudeChatBudget{}
	budget.walk(content, func(kind string, raw json.RawMessage) {
		if kind != "tool_result" {
			return
		}
		var result struct {
			ID      string          `json:"tool_use_id"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(raw, &result) != nil {
			return
		}
		budget.walk(result.Content, func(kind string, raw json.RawMessage) {
			if source, ok := claudeChatImageSource(raw); ok && result.ID == toolID {
				if image == 0 && !found {
					selected, found = source, true
				}
				image--
			}
		})
	})
	if !found {
		return "", nil, chatImageMissing()
	}
	return decodeChatImage(selected.MediaType, selected.Data)
}

func codexChatImageURL(raw json.RawMessage) (string, bool) {
	var block struct {
		Type string `json:"type"`
		URL  string `json:"image_url"`
	}
	if json.Unmarshal(raw, &block) != nil || block.Type != "input_image" || !strings.HasPrefix(block.URL, "data:") {
		return "", false
	}
	return block.URL, true
}

func (codexAgent) ChatImage(line []byte, toolID string, image int) (string, []byte, *proto.Error) {
	var record struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(line, &record) != nil || record.Type != "response_item" {
		return "", nil, chatImageMissing()
	}
	var result struct {
		Type   string          `json:"type"`
		ID     string          `json:"call_id"`
		Output json.RawMessage `json:"output"`
	}
	if json.Unmarshal(record.Payload, &result) != nil || result.ID != toolID || (result.Type != "function_call_output" && result.Type != "custom_tool_call_output") {
		return "", nil, chatImageMissing()
	}
	selected := ""
	budget := proto.MaxChatLineBlocks
	codexChatArray(result.Output, &budget, func(raw json.RawMessage) {
		if value, ok := codexChatImageURL(raw); ok {
			if image == 0 {
				selected = value
			}
			image--
		}
	})
	if selected == "" {
		return "", nil, chatImageMissing()
	}
	header, encoded, ok := strings.Cut(selected[len("data:"):], ";base64,")
	if !ok {
		return "", nil, chatImageMissing()
	}
	return decodeChatImage(header, encoded)
}
