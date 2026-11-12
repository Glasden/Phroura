package proto

import "strings"

// Limits of chat.image (§6.17, ADR-0039): an image is at most
// MaxChatImageBytes decoded, and comes in pieces of at most ChatImageChunk
// bytes, whose base64 keeps a result under §4.1's limit.
const (
	MaxChatImageBytes = 20 << 20
	ChatImageChunk    = 512 << 10
)

// MethodChatImage takes an image a tool result or user message carries (§6.17).
const MethodChatImage = "chat.image"

// ChatImageParams name an image by its row offset, optional toolId, image index,
// and where in it the piece starts. An empty toolId selects a user message.
type ChatImageParams struct {
	SubscriptionID string `json:"subscriptionId"`
	Offset         int64  `json:"offset"`
	ToolID         string `json:"toolId,omitempty"`
	Image          int    `json:"image"`
	From           int64  `json:"from,omitempty"`
}

func (p *ChatImageParams) Validate() *Error {
	if !chatID.MatchString(p.SubscriptionID) || p.Offset < 0 || len(p.ToolID) > MaxChatToolBytes ||
		p.Image < 0 || p.From < 0 || p.From >= MaxChatImageBytes {
		return Errorf(CodeInvalidParams, "invalid chat image parameters")
	}
	return nil
}

// ChatImageResult is a piece of an image: Data holds its bytes from From, at
// most ChatImageChunk of Size; JSON writes it as standard base64.
type ChatImageResult struct {
	MediaType string `json:"mediaType"`
	Size      int64  `json:"size"`
	From      int64  `json:"from"`
	Data      []byte `json:"data"`
}

// Valid says that the piece is one serve may send: a type the terminal
// decodes, within the limits, from inside the image, as long as it can be.
func (r *ChatImageResult) Valid() bool {
	if !ChatImageType(r.MediaType) || r.MediaType != strings.ToLower(r.MediaType) ||
		r.Size <= 0 || r.Size > MaxChatImageBytes || r.From < 0 || r.From >= r.Size {
		return false
	}
	return int64(len(r.Data)) == min(r.Size-r.From, ChatImageChunk)
}

// ChatImageType says that a media type is one chat.image serves, in any case.
func ChatImageType(t string) bool {
	switch strings.ToLower(t) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}
