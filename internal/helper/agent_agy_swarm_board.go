package helper

import (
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

const agyBoardTimeLayout = "2006-01-02 15:04:05"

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
	info    os.FileInfo
	lines   agyLineCursor
	anchor  agyBoardAnchor
	partial hash.Hash
	count   int
	last    proto.SwarmPost
}

func (b *agyBoard) poll(ctx context.Context, env Env, name string, enabled bool, onReset func(), onPost func(proto.SwarmPost)) {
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
			b.lines, b.partial = agyLineCursor{offset: b.anchor.end}, nil
		}
	}
	b.info = info
	err = b.lines.read(ctx, f, info.Size(), func(end int64, piece []byte, complete bool) {
		if b.partial == nil {
			b.partial = sha256.New()
		}
		_, _ = b.partial.Write(piece)
		if complete {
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
