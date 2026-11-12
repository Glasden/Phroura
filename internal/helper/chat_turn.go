package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"phroura/internal/proto"
)

const maxChatTurnContent = 16 << 20

type chatTurnRecord struct {
	file   *os.File
	size   int64
	reader chatTurnReader
}

func (s *serveState) openChatTurn(agent, record, identity string) (*chatTurnRecord, error) {
	spec, ok := proto.LookupAgent(agent)
	a, supported := lookupAdapter(agent).(chatTurnReader)
	if !ok || !spec.Chat || !supported {
		return nil, proto.Errorf(proto.CodeUnsupported, "agent does not support chat")
	}
	if !a.ChatPath(record) {
		return nil, chatNotFound()
	}
	f, info, actual, err := openChatFile(record, s.cli.env)
	if err != nil {
		return nil, chatNotFound()
	}
	if actual != identity {
		f.Close()
		return nil, chatNotFound()
	}
	return &chatTurnRecord{file: f, size: info.Size(), reader: a}, nil
}

func (r *chatTurnRecord) line(ctx context.Context, change proto.ChatTurnChange) ([]byte, bool) {
	boundary, err := chatBoundary(r.file, change.Offset, r.size)
	if err != nil || !boundary || change.Offset >= r.size {
		return nil, false
	}
	reader := bufio.NewReader(io.NewSectionReader(r.file, change.Offset, min(r.size-change.Offset, proto.MaxChatLineBytes+1)))
	var line []byte
	for {
		if ctx.Err() != nil {
			return nil, false
		}
		part, err := reader.ReadSlice('\n')
		if len(part) > proto.MaxChatLineBytes-len(line) {
			return nil, false
		}
		line = append(line, part...)
		if err == nil {
			return line[:len(line)-1], true
		}
		if err != bufio.ErrBufferFull {
			return nil, false
		}
	}
}

// Open nonblocking before checking the mode, so FIFOs cannot stall serve.
// Unlike git.fileVersions, follow symlinks: tools edit the link's target.
func chatTurnNow(ctx context.Context, name string) (*string, bool) {
	if ctx.Err() != nil {
		return nil, false
	}
	f, err := os.OpenFile(name, readFileFlags, 0)
	if os.IsNotExist(err) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	var b strings.Builder
	reader := io.LimitReader(f, maxChatTurnContent+1)
	buf := make([]byte, 32<<10)
	for {
		if ctx.Err() != nil {
			return nil, false
		}
		n, err := reader.Read(buf)
		b.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
	}
	text := b.String()
	return &text, true
}

func (r *chatTurnRecord) versions(ctx context.Context, file proto.ChatTurnFileSpec) (old, now *string, known bool) {
	now, readable := chatTurnNow(ctx, file.Path)
	if !readable {
		return nil, now, false
	}
	old, known = r.reader.ChatTurnBefore(ctx, func(c proto.ChatTurnChange) ([]byte, bool) { return r.line(ctx, c) }, file, now)
	return old, now, known
}

func chatTurnBinary(s *string) bool {
	// As in git.fileVersions, oversized sides are classified as truncated
	// before inspecting their encoding.
	return s != nil && len(*s) <= maxGitContent && (!utf8.ValidString(*s) || strings.ContainsRune(*s, 0))
}
func chatTurnLarge(s *string, limit int) bool { return s != nil && len(*s) > limit }

func chatTurnStatus(old, now *string, known bool) string {
	switch {
	case !known:
		return proto.ChatTurnUnknown
	case old == nil && now == nil:
		return proto.ChatTurnUnchanged
	case old == nil:
		return proto.ChatTurnAdded
	case now == nil:
		return proto.ChatTurnDeleted
	case !chatTurnLarge(old, maxChatTurnContent) && !chatTurnLarge(now, maxChatTurnContent) && *old == *now:
		return proto.ChatTurnUnchanged
	default:
		return proto.ChatTurnModified
	}
}

func (s *serveState) chatTurnChanges(ctx context.Context, p proto.ChatTurnChangesParams) (any, error) {
	r, err := s.openChatTurn(p.Agent, p.Record, p.File)
	if err != nil {
		return nil, err
	}
	defer r.file.Close()
	result := proto.ChatTurnChangesResult{Files: make([]proto.ChatTurnFileChange, 0, len(p.Files))}
	for _, file := range p.Files {
		old, now, known := r.versions(ctx, file)
		entry := proto.ChatTurnFileChange{Path: file.Path, Status: chatTurnStatus(old, now, known), Binary: chatTurnBinary(old) || chatTurnBinary(now)}
		if known && !entry.Binary && !chatTurnLarge(old, maxGitContent) && !chatTurnLarge(now, maxGitContent) {
			if added, removed, ok := chatTurnCounts(ctx, old, now); ok {
				entry.Additions, entry.Deletions = &added, &removed
			}
		}
		result.Files = append(result.Files, entry)
	}
	return result, nil
}

func (s *serveState) chatTurnFile(ctx context.Context, p proto.ChatTurnFileParams) (any, error) {
	r, err := s.openChatTurn(p.Agent, p.Record, p.File)
	if err != nil {
		return nil, err
	}
	defer r.file.Close()
	old, now, known := r.versions(ctx, proto.ChatTurnFileSpec{Path: p.Path, Changes: p.Changes})
	result := proto.ChatTurnFileResult{Unknown: !known}
	convert := func(text *string) *string {
		if chatTurnLarge(text, maxGitContent) {
			result.Truncated = true
			return nil
		}
		if chatTurnBinary(text) {
			result.Binary = true
			return nil
		}
		return text
	}
	if known {
		result.Old = convert(old)
	}
	result.New = convert(now)
	encoded, _ := json.Marshal(result)
	if len(encoded) > maxGitResultSize {
		result.Old, result.New, result.Truncated = nil, nil, true
	}
	return result, nil
}
