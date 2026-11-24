package helper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	agyAgentFileLimit      = 64 << 10
	agyRecordTailLimit     = 1 << 20
	agyAgentDirectoryLimit = 1000
)

func agyAgentDirectory(name string) []os.DirEntry {
	dir, err := openDirectory(name)
	if err != nil {
		return nil
	}
	defer dir.Close()
	var entries []os.DirEntry
	for len(entries) < agyAgentDirectoryLimit {
		batch, err := dir.ReadDir(min(64, agyAgentDirectoryLimit-len(entries)))
		entries = append(entries, batch...)
		if err != nil || len(batch) == 0 {
			break
		}
	}
	return entries
}

func agyOwnedFile(env Env, name string) os.FileInfo {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !processOwnedBy(info, env) {
		return nil
	}
	return info
}

func agyCachedFile[T any](c *agyAgentsCache, env Env, name string, read func() T) (T, os.FileInfo) {
	c.seen[name] = true
	info := agyOwnedFile(env, name)
	if info == nil {
		delete(c.files, name)
		var zero T
		return zero, nil
	}
	if cached, ok := c.files[name]; ok && sameSteerFile(info, cached.info) {
		return cached.value.(T), info
	}
	value := read()
	c.files[name] = chatAgentsFile{info: info, value: value}
	return value, info
}

func agyReadObject[T any](env Env, name string, limit int64) (out T) {
	data := readSelfStateFile(env, name, limit)
	if !utf8.Valid(data) || json.Unmarshal(data, &out) != nil {
		var zero T
		return zero
	}
	return out
}

func agySys(brain, id string) string {
	return path.Join(brain, id, ".system_generated")
}

func agyRecordPath(brain, id string) string {
	return path.Join(agySys(brain, id), "logs", "transcript_full.jsonl")
}

type agyRecordHead struct {
	kind string
	at   time.Time
}

func agyReadFirstRecord(f *os.File, size int64) agyRecordHead {
	line, err := bufio.NewReader(io.NewSectionReader(f, 0, min(size, proto.MaxChatLineBytes+1))).ReadBytes('\n')
	if err != nil {
		return agyRecordHead{}
	}
	return agyRecordHeader(line)
}

func agyRecordHeader(line []byte) agyRecordHead {
	var fields struct {
		Kind string `json:"type"`
		At   string `json:"created_at"`
	}
	// A bad timestamp does not change whether this is a main transcript.
	if !utf8.Valid(line) || !json.Valid(line) {
		return agyRecordHead{}
	}
	_ = json.Unmarshal(line, &fields)
	at, _ := time.Parse(time.RFC3339Nano, fields.At)
	return agyRecordHead{kind: fields.Kind, at: at}
}

type agyRecordTail struct {
	at           time.Time
	mtime        time.Time
	kind         string
	model        string
	finalReply   bool
	waitComplete bool
}

func (r agyRecordTail) idle() bool { return r.finalReply || r.waitComplete }

func agyReadRecordTail(f *os.File, info os.FileInfo) agyRecordTail {
	var out agyRecordTail
	out.mtime = info.ModTime()
	size := info.Size()
	begin := max(int64(0), size-agyRecordTailLimit)
	tail := make([]byte, size-begin)
	if _, err := f.ReadAt(tail, begin); err != nil {
		return out
	}
	// A record is only complete after its newline is present. Drop the
	// leading fragment too when the window starts inside the file.
	end := bytes.LastIndexByte(tail, '\n')
	if begin > 0 {
		first := bytes.IndexByte(tail, '\n')
		if first == end {
			return out
		}
		tail, begin, end = tail[first+1:], begin+int64(first+1), end-first-1
	}
	modelStart := max(int64(0), size-agyAgentFileLimit)
	results := make(map[int64]string)
	var planner *agyTailStep
	canWait := true
	for end >= 0 {
		start := bytes.LastIndexByte(tail[:end], '\n') + 1
		line := tail[start:end]
		end = start - 1
		var row agyTailStep
		if !agyJSONLine(line) || json.Unmarshal(line, &row) != nil || row.Kind == "" {
			continue
		}
		if out.kind == "" {
			out.kind = row.Kind
			out.at, _ = time.Parse(time.RFC3339Nano, row.At)
			out.finalReply = row.Kind == "PLANNER_RESPONSE" && len(row.Calls) == 0
			canWait = row.Kind == "GENERIC" || row.Kind == "PLANNER_RESPONSE" && len(row.Calls) > 0
		}
		if out.model == "" && begin+int64(start) >= modelStart && row.Kind == "PLANNER_RESPONSE" {
			out.model = row.Model
		}
		if canWait {
			switch {
			case row.Kind == "GENERIC":
				if row.Step != nil && *row.Step >= 0 {
					if _, exists := results[*row.Step]; !exists {
						results[*row.Step] = row.Status
					}
				}
			case row.Kind == "PLANNER_RESPONSE" && planner == nil && len(row.Calls) > 0 && row.Step != nil && *row.Step >= 0:
				planner = &row
			default:
				canWait = false
			}
		}
		if !canWait && (out.model != "" || begin+int64(start) < modelStart) {
			break
		}
	}
	if planner != nil {
		out.waitComplete = agyCompletedWait(*planner.Step, len(planner.Calls), results, func(i int) bool {
			return planner.Calls[i].Name == "swarm_wait"
		})
	}
	return out
}

type agyTailStep struct {
	Kind   string `json:"type"`
	Step   *int64 `json:"step_index"`
	At     string `json:"created_at"`
	Model  string `json:"model"`
	Status string `json:"status"`
	Calls  []struct {
		Name string `json:"name"`
	} `json:"tool_calls"`
}

func agyCompletedWait(step int64, count int, results map[int64]string, isWait func(int) bool) bool {
	if count == 0 || step > math.MaxInt64-int64(count) {
		return false
	}
	done := false
	for i := range count {
		status, written := results[step+1+int64(i)]
		if !written {
			return false
		}
		if isWait(i) && status == "DONE" {
			done = true
		}
	}
	return done
}

// agyLineCursor reads complete lines without reopening unchanged files or
// rereading a growing partial line. An oversized line is consumed in chunks.
type agyLineCursor struct {
	offset  int64
	line    []byte
	tooLong bool
}

func (c *agyLineCursor) read(ctx context.Context, f *os.File, end int64, visit func(end int64, piece []byte, complete bool)) error {
	reader := bufio.NewReader(io.NewSectionReader(f, c.offset, end-c.offset))
	for c.offset < end && ctx.Err() == nil {
		piece, err := reader.ReadSlice('\n')
		c.offset += int64(len(piece))
		visit(c.offset, piece, err == nil)
		if err != nil && err != bufio.ErrBufferFull && err != io.EOF {
			return err
		}
		if len(piece) == 0 {
			break
		}
	}
	return ctx.Err()
}

// appendPart is also used by the board, which hashes even skipped lines.
func (c *agyLineCursor) appendPart(piece []byte, complete bool, limit int) ([]byte, bool) {
	if complete {
		piece = piece[:len(piece)-1]
	}
	if !c.tooLong {
		if len(piece) > limit-len(c.line) {
			c.tooLong = true
			c.line = nil
		} else {
			c.line = append(c.line, piece...)
		}
	}
	if !complete {
		return nil, false
	}
	line, ok := c.line, !c.tooLong
	c.line, c.tooLong = c.line[:0], false
	return line, ok
}

func agyFirstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSuffix(line, "\r")
}

func agyJSONLine(line []byte) bool {
	line = bytes.TrimSpace(line)
	return len(line) > 0 && line[0] == '{' && utf8.Valid(line)
}
