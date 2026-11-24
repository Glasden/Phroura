package helper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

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
	f, recordReader := c.record()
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
	// A line a later /rewind took back is not on the branch the Chat shows (agy,
	// ADR-0106): its images are gone with it.
	if validity, err := c.recordValidity(ctx, f, info.Size()); err != nil || !validity.valid(p.Offset) {
		return nil, chatImageMissing()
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
	adapter, ok := recordReader.(chatImageReader)
	if !ok {
		return nil, chatImageMissing()
	}
	line = bytes.TrimSuffix(line, []byte{'\n'})
	var result proto.ChatImageResult
	var imageErr *proto.Error
	if p.ToolID == "" {
		result, imageErr = adapter.ChatUserImage(ctx, line, p.Image, p.From)
	} else if files, ok := recordReader.(chatToolFileImageReader); ok {
		result, imageErr = files.ChatToolFileImage(ctx, s.cli.env, c.path, line, p.ToolID, p.Image, p.From)
	} else {
		var mediaType string
		var data []byte
		mediaType, data, imageErr = adapter.ChatImage(line, p.ToolID, p.Image)
		if imageErr == nil {
			result, imageErr = chatImageBytes(mediaType, data, p.From)
		}
	}
	if imageErr != nil {
		return nil, imageErr
	}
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
	return decodeChatImageURL(selected)
}

func decodeChatImageURL(value string) (string, []byte, *proto.Error) {
	if !strings.HasPrefix(value, "data:") {
		return "", nil, chatImageMissing()
	}
	header, encoded, ok := strings.Cut(value[len("data:"):], ";base64,")
	if !ok {
		return "", nil, chatImageMissing()
	}
	return decodeChatImage(header, encoded)
}

func chatImageBytes(mediaType string, data []byte, from int64) (proto.ChatImageResult, *proto.Error) {
	size := int64(len(data))
	if from < 0 || from >= size {
		return proto.ChatImageResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid chat image range")
	}
	return proto.ChatImageResult{MediaType: mediaType, Size: size, From: from, Data: data[from:min(from+proto.ChatImageChunk, size)]}, nil
}

func (claudeAgent) ChatUserImage(ctx context.Context, line []byte, image int, from int64) (proto.ChatImageResult, *proto.Error) {
	var record struct {
		Type       string          `json:"type"`
		Message    json.RawMessage `json:"message"`
		Attachment json.RawMessage `json:"attachment"`
	}
	if ctx.Err() != nil || json.Unmarshal(line, &record) != nil {
		return proto.ChatImageResult{}, chatImageMissing()
	}
	var content json.RawMessage
	switch record.Type {
	case "user":
		var ok bool
		if content, ok = claudeChatMessage(record.Message); !ok {
			return proto.ChatImageResult{}, chatImageMissing()
		}
	case "attachment":
		// A prompt queued while Claude worked, read as ClaudeChatRecord reads it.
		var a struct {
			Type        string          `json:"type"`
			CommandMode string          `json:"commandMode"`
			Prompt      json.RawMessage `json:"prompt"`
		}
		if json.Unmarshal(record.Attachment, &a) != nil || a.Type != "queued_command" ||
			a.CommandMode != "prompt" && a.CommandMode != "task-notification" {
			return proto.ChatImageResult{}, chatImageMissing()
		}
		content = a.Prompt
	default:
		return proto.ChatImageResult{}, chatImageMissing()
	}
	var selected claudeChatImage
	found := false
	budget := &claudeChatBudget{}
	budget.walk(content, func(kind string, raw json.RawMessage) {
		switch kind {
		case "image":
			if image == 0 {
				selected, found = claudeChatImageSource(raw)
			}
			image--
		case "tool_result":
			// Match claudeChatUserContent's shared budget, including nested
			// tool-result blocks, without counting them as user images. A queued
			// prompt's walk there takes no tool results, nor does this one.
			if record.Type != "user" {
				return
			}
			var block struct {
				ToolUseID string          `json:"tool_use_id"`
				IsError   bool            `json:"is_error"`
				Content   json.RawMessage `json:"content"`
			}
			if json.Unmarshal(raw, &block) == nil {
				claudeChatResult(block.Content, budget)
			}
		}
	})
	if !found {
		return proto.ChatImageResult{}, chatImageMissing()
	}
	mediaType, data, err := decodeChatImage(selected.MediaType, selected.Data)
	if err != nil {
		return proto.ChatImageResult{}, err
	}
	return chatImageBytes(mediaType, data, from)
}

func (codexAgent) ChatUserImage(ctx context.Context, line []byte, image int, from int64) (proto.ChatImageResult, *proto.Error) {
	var record struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	}
	if ctx.Err() != nil || json.Unmarshal(line, &record) != nil || record.Type != "event_msg" {
		return proto.ChatImageResult{}, chatImageMissing()
	}
	var event struct {
		Type        string          `json:"type"`
		Item        json.RawMessage `json:"item"`
		Images      json.RawMessage `json:"images"`
		LocalImages json.RawMessage `json:"local_images"`
	}
	if json.Unmarshal(record.Payload, &event) != nil {
		return proto.ChatImageResult{}, chatImageMissing()
	}
	selected, local := "", false
	budget := proto.MaxChatLineBlocks
	switch event.Type {
	case "item_completed":
		var item struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(event.Item, &item) != nil || item.Type != "UserMessage" {
			return proto.ChatImageResult{}, chatImageMissing()
		}
		codexChatArray(item.Content, &budget, func(raw json.RawMessage) {
			// Match codexChatContent's header parsing even when image fields
			// are malformed: every recognized image block occupies an index.
			var block struct {
				Type     string          `json:"type"`
				Text     string          `json:"text"`
				Elements json.RawMessage `json:"text_elements"`
			}
			if json.Unmarshal(raw, &block) != nil || (block.Type != "image" && block.Type != "local_image") {
				return
			}
			if image == 0 {
				var source struct {
					URL  string `json:"image_url"`
					Path string `json:"path"`
				}
				if json.Unmarshal(raw, &source) == nil {
					local = block.Type == "local_image"
					if local {
						selected = source.Path
					} else {
						selected = source.URL
					}
				}
			}
			image--
		})
	case "user_message":
		visit := func(isLocal bool) func(json.RawMessage) {
			return func(raw json.RawMessage) {
				if len(raw) == 0 || raw[0] != '"' {
					return
				}
				if image == 0 {
					_ = json.Unmarshal(raw, &selected)
					local = isLocal
				}
				image--
			}
		}
		codexChatArray(event.Images, &budget, visit(false))
		codexChatArray(event.LocalImages, &budget, visit(true))
	default:
		return proto.ChatImageResult{}, chatImageMissing()
	}
	if local {
		return chatLocalImage(ctx, selected, from)
	}
	mediaType, data, err := decodeChatImageURL(selected)
	if err != nil {
		return proto.ChatImageResult{}, err
	}
	return chatImageBytes(mediaType, data, from)
}

// Read only a signature and the requested chunk. Never return filesystem errors:
// their text can expose the private path carried in the transcript.
func chatLocalImage(ctx context.Context, name string, from int64) (proto.ChatImageResult, *proto.Error) {
	missing := proto.ChatImageResult{}
	if ctx.Err() != nil || len(name) == 0 || len(name) > 4096 || !utf8.ValidString(name) ||
		!strings.HasPrefix(name, "/") || path.Clean(name) != name || strings.ContainsFunc(name, unicode.IsControl) {
		return missing, chatImageMissing()
	}
	before, err := os.Stat(name)
	if err != nil || !before.Mode().IsRegular() {
		return missing, chatImageMissing()
	}
	f, err := os.OpenFile(name, readFileFlags, 0)
	if err != nil {
		return missing, chatImageMissing()
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) || info.Size() == 0 {
		return missing, chatImageMissing()
	}
	return chatFileImageChunk(ctx, f, info.Size(), from)
}

func chatFileImageChunk(ctx context.Context, f *os.File, size, from int64) (proto.ChatImageResult, *proto.Error) {
	missing := proto.ChatImageResult{}
	if size > proto.MaxChatImageBytes {
		return missing, chatImageTooLarge()
	}
	if size == 0 {
		return missing, proto.Errorf(proto.CodeUnsupported, "unsupported chat image type")
	}
	if from < 0 || from >= size {
		return missing, proto.Errorf(proto.CodeInvalidParams, "invalid chat image range")
	}
	if ctx.Err() != nil {
		return missing, chatImageMissing()
	}
	var header [12]byte
	n, err := f.ReadAt(header[:min(int64(len(header)), size)], 0)
	if err != nil {
		return missing, chatImageMissing()
	}
	mediaType := ""
	switch {
	case n >= 8 && bytes.Equal(header[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		mediaType = "image/png"
	case n >= 3 && bytes.Equal(header[:3], []byte{0xff, 0xd8, 0xff}):
		mediaType = "image/jpeg"
	case n >= 6 && (string(header[:6]) == "GIF87a" || string(header[:6]) == "GIF89a"):
		mediaType = "image/gif"
	case n >= 12 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WEBP":
		mediaType = "image/webp"
	default:
		return missing, proto.Errorf(proto.CodeUnsupported, "unsupported chat image type")
	}
	data := make([]byte, min(proto.ChatImageChunk, size-from))
	if ctx.Err() != nil {
		return missing, chatImageMissing()
	}
	if _, err := f.ReadAt(data, from); err != nil {
		return missing, chatImageMissing()
	}
	return proto.ChatImageResult{MediaType: mediaType, Size: size, From: from, Data: data}, nil
}
