package helper

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"hash"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	agyBoardTimeLayout   = "2006-01-02 15:04:05"
	agyBoardInitialBytes = 16 << 20
)

var agyBoardKind = regexp.MustCompile(`^[a-z_]{1,32}$`)

func agyParseBoardPost(line []byte, local *time.Location) (proto.SwarmPost, bool) {
	if !agyJSONLine(line) {
		return proto.SwarmPost{}, false
	}
	var row struct {
		Seq   int64
		Agent string
		Kind  json.RawMessage
		Time  json.RawMessage
		Text  json.RawMessage
	}
	if json.Unmarshal(line, &row) != nil {
		return proto.SwarmPost{}, false
	}
	post := proto.SwarmPost{Seq: row.Seq, Agent: row.Agent}
	var kind, rawTime string
	if json.Unmarshal(row.Kind, &kind) == nil && agyBoardKind.MatchString(kind) {
		post.Kind = kind
	}
	if json.Unmarshal(row.Time, &rawTime) == nil {
		if at, err := time.ParseInLocation(agyBoardTimeLayout, rawTime, local); err == nil && at.Format(agyBoardTimeLayout) == rawTime {
			post.Time = proto.ChatAgentTime(at)
		}
	}
	_ = json.Unmarshal(row.Text, &post.Text)
	if !proto.ValidSwarmText(post.Text, len(post.Text)) {
		post.Text = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' && r != '\t' {
				return -1
			}
			return r
		}, post.Text)
	}
	if len(post.Text) > proto.MaxSwarmPostTextBytes {
		end := proto.MaxSwarmPostTextBytes
		for !utf8.RuneStart(post.Text[end]) {
			end--
		}
		post.Text, post.Truncated = strings.Clone(post.Text[:end]), true
	}
	return post, post.Valid()
}

type agyBoardAnchor struct {
	start, end int64
	sum        [sha256.Size]byte
}

func (a agyBoardAnchor) matches(f *os.File) bool {
	if a.start == a.end {
		return true
	}
	h := sha256.New()
	n, err := io.Copy(h, io.NewSectionReader(f, a.start, a.end-a.start))
	return err == nil && n == a.end-a.start && a.sum == [sha256.Size]byte(h.Sum(nil))
}

// Both agents snapshots and board subscriptions use the same parsing and
// reset rules. The snapshot caller only needs the count and last post.
type agyBoard struct {
	info           os.FileInfo
	lines          agyLineCursor
	anchor         agyBoardAnchor
	partial        hash.Hash
	count          int
	skippedPartial bool
	last           proto.SwarmPost
}

func (b *agyBoard) poll(ctx context.Context, env Env, name string, enabled, countPrefix bool, onReset func(), onPost func(proto.SwarmPost)) {
	clear := func() {
		*b = agyBoard{}
		onReset()
	}
	var info os.FileInfo
	if enabled {
		info = agyOwnedFile(env, name)
	}
	if info == nil {
		if b.info != nil {
			clear()
		}
		return
	}
	if b.info != nil && sameSteerFile(b.info, info) {
		return
	}
	f, info, _, err := openChatFile(name, env)
	if err != nil {
		if b.info != nil {
			clear()
		}
		return
	}
	defer f.Close()
	if b.info != nil && (!os.SameFile(b.info, info) || info.Size() < b.info.Size() || !b.anchor.matches(f)) {
		clear()
	} else if b.partial != nil {
		// If a writer edited the unfinished line, reread just that line
		// from the last committed boundary.
		pending := agyBoardAnchor{b.anchor.end, b.lines.offset, [sha256.Size]byte(b.partial.Sum(nil))}
		if !pending.matches(f) {
			b.lines, b.partial = agyLineCursor{offset: b.anchor.end, tooLong: b.skippedPartial}, nil
		}
	}
	if b.info == nil {
		start, partial, err := agyBoardStart(ctx, f, info.Size())
		if err != nil {
			clear()
			return
		}
		if start > 0 && countPrefix {
			b.count, err = agyBoardLineCount(ctx, f, start)
			if err != nil {
				clear()
				return
			}
		}
		b.lines.offset, b.lines.tooLong = start, partial
		b.anchor = agyBoardAnchor{start: start, end: start}
		b.skippedPartial = partial
	}
	b.info = info
	err = b.lines.read(ctx, f, info.Size(), func(end int64, piece []byte, complete bool) {
		if b.partial == nil {
			b.partial = sha256.New()
		}
		_, _ = b.partial.Write(piece)
		if complete {
			if b.skippedPartial && countPrefix {
				b.count++
			}
			b.skippedPartial = false
			b.anchor = agyBoardAnchor{b.anchor.end, end, [sha256.Size]byte(b.partial.Sum(nil))}
			b.partial = nil
		}
		if line, ok := b.lines.appendPart(piece, complete, proto.MaxSwarmLineBytes); ok {
			if post, valid := agyParseBoardPost(line, time.Local); valid {
				b.count++
				b.last = post
				onPost(post)
			}
		}
	})
	if err != nil {
		clear()
	}
}

// Start at the first line boundary inside the tail window. If none exists,
// still skip the prefix of that line when it eventually receives a newline.
func agyBoardStart(ctx context.Context, f *os.File, size int64) (start int64, partial bool, err error) {
	if size <= agyBoardInitialBytes {
		return 0, false, nil
	}
	start = size - agyBoardInitialBytes
	var previous [1]byte
	if _, err := f.ReadAt(previous[:], start-1); err != nil {
		return 0, false, err
	}
	if previous[0] == '\n' {
		return start, false, nil
	}
	r := bufio.NewReader(io.NewSectionReader(f, start, size-start))
	for ctx.Err() == nil {
		piece, err := r.ReadSlice('\n')
		start += int64(len(piece))
		switch err {
		case nil:
			return start, false, nil
		case bufio.ErrBufferFull:
			continue
		case io.EOF:
			return start, true, nil
		default:
			return 0, false, err
		}
	}
	return 0, false, ctx.Err()
}

// The snapshot reports the whole board count. Old lines outside the parse
// window are counted as physical lines, without JSON decoding.
func agyBoardLineCount(ctx context.Context, f *os.File, end int64) (int, error) {
	r := io.NewSectionReader(f, 0, end)
	buf := make([]byte, 64<<10)
	var count int
	for ctx.Err() == nil {
		n, err := r.Read(buf)
		count += bytes.Count(buf[:n], []byte{'\n'})
		if err == io.EOF {
			return count, nil
		}
		if err != nil {
			return 0, err
		}
	}
	return 0, ctx.Err()
}
