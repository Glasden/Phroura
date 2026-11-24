package helper

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"

	"phroura/internal/proto"
)

// agySystemPrefix starts the first line of a subagent's or a swarm member's
// record (§6.7: the keys come in this order, compared as a prefix).
var agySystemPrefix = regexp.MustCompile(`^\{"step_index":[0-9]+,"source":"[A-Z_]+","type":"SYSTEM_MESSAGE"`)

// ChatSubagentRecord reads the head of the record only: a main record's first
// line can be a huge request.
func (a agyAgent) ChatSubagentRecord(f *os.File) (chatReader, bool) {
	child, ready := agySubagentHead(f)
	if !child {
		return nil, ready
	}
	return agySubagentChat{agent: a}, true
}

// ChatMainRecord: agy shares a path layout between main and child records. A
// missing record can still have delegations, but an unfinished head or a child's
// record must not publish that conversation's snapshots.
func (agyAgent) ChatMainRecord(env Env, record string) bool {
	f, _, _, err := openChatFile(record, env)
	if err != nil {
		return errors.Is(err, errChatMissing)
	}
	defer f.Close()
	child, ready := agySubagentHead(f)
	return ready && !child
}

func agySubagentHead(f *os.File) (child, ready bool) {
	var head [256]byte
	n, _ := f.ReadAt(head[:], 0)
	prefix := head[:n]
	child = agySystemPrefix.Match(prefix)
	return child, child || agyUserPrefix.Match(prefix) || n == len(head) || bytes.IndexByte(prefix, '\n') >= 0
}

// Keep the record's capabilities without exposing the main reader's snapshots.
type agySubagentChat struct {
	agent agyAgent
}

func (a agySubagentChat) Kind() string              { return a.agent.Kind() }
func (a agySubagentChat) ChatPath(name string) bool { return a.agent.ChatPath(name) }

func (a agySubagentChat) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	return a.ChatRecordAtPath("", line)
}

func (agySubagentChat) ChatRecordAtPath(record string, line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	return agyChatRows(line, record, true), nil, nil
}

func (a agySubagentChat) ChatRecordTime(line []byte) string {
	return a.agent.ChatRecordTime(line)
}

func (a agySubagentChat) ChatStep(line []byte) (int64, bool, bool) {
	return a.agent.ChatStep(line)
}

func (a agySubagentChat) ChatContext(line []byte) *proto.ChatContext {
	return a.agent.ChatContext(line)
}

func (a agySubagentChat) ChatServeMeta(record string, f *os.File) func(context.Context, *serveState, string) *proto.ChatMeta {
	return a.agent.ChatServeMeta(record, f)
}

func (a agySubagentChat) ChatTurnBefore(ctx context.Context, record *chatTurnRecord, file proto.ChatTurnFileSpec, now *string) (*string, bool) {
	return a.agent.ChatTurnBefore(ctx, record, file, now)
}

func (a agySubagentChat) ChatImage(line []byte, toolID string, image int) (string, []byte, *proto.Error) {
	return a.agent.ChatImage(line, toolID, image)
}

func (a agySubagentChat) ChatUserImage(ctx context.Context, line []byte, image int, from int64) (proto.ChatImageResult, *proto.Error) {
	return a.agent.ChatUserImage(ctx, line, image, from)
}

func (a agySubagentChat) ChatToolFileImage(ctx context.Context, env Env, record string, line []byte, toolID string, image int, from int64) (proto.ChatImageResult, *proto.Error) {
	return a.agent.ChatToolFileImage(ctx, env, record, line, toolID, image, from)
}
