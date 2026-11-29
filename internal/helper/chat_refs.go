package helper

import (
	"encoding/json"
	"slices"

	"phroura/internal/proto"
)

func appendChatRowInvoke(invokes []proto.ChatInvoke, invoke proto.ChatInvoke) []proto.ChatInvoke {
	if len(invokes) == proto.MaxChatRowInvokes || !invoke.Valid() || slices.Contains(invokes, invoke) {
		return invokes
	}
	return append(invokes, invoke)
}

func appendChatRowFile(files []string, file string) []string {
	if len(files) == proto.MaxChatRowFiles || !proto.ValidChatRowFile(file) || slices.Contains(files, file) {
		return files
	}
	return append(files, file)
}

func limitChatRowFileRefs(row *proto.ChatRow) {
	// Escaped paths can exceed the wire limit even without the row text.
	// Skip encoding ordinary paths, leaving room for the other user fields.
	bytes := 0
	for _, file := range row.Files {
		bytes += len(file)*6 + 3
	}
	if bytes <= proto.MaxChatRowBytes-(8<<10) {
		return
	}
	base := *row
	base.Text, base.Files, base.Truncated = "", nil, true
	encoded, _ := json.Marshal(base)
	// Leave room for the assigned position and for the shared text limiter.
	remaining := proto.MaxChatRowBytes - len(encoded) - 1024
	for i, file := range row.Files {
		encoded, _ := json.Marshal(file)
		remaining -= len(encoded) + 1
		if remaining < 0 {
			row.Files = row.Files[:i:i]
			row.Truncated = true
			return
		}
	}
}
