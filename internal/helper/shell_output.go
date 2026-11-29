package helper

import (
	"io"
	"sync"
	"unicode/utf8"

	"phroura/internal/proto"
)

type shellOutput struct {
	mu         sync.Mutex
	head       []byte // valid UTF-8
	headRaw    int64
	tail       []byte // original bytes, including any invalid UTF-8
	tailFrom   int
	tailSize   int // UTF-8 bytes after replacing invalid bytes
	bytes      int64
	tailEscape shellEscapeState // escape state just before the first retained tail byte
}

type shellOutputSnapshot struct {
	head, tail     string
	tailForForward string
	bytes, omitted int64
}

func (o *shellOutput) read(r io.Reader) {
	var buf [32 << 10]byte
	var pending int
	for {
		n, err := r.Read(buf[pending:])
		data := buf[:pending+n]
		used := o.consume(data, err != nil)
		pending = copy(buf[:], data[used:])
		if err != nil {
			return
		}
	}
}

// The head budget and omission count use original bytes. The tail fits its
// single snapshot even after UTF-8 replacement. Keep partial runes for the
// next read or EOF.
func (o *shellOutput) consume(data []byte, end bool) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	used, tailAt := 0, -1
	for used < len(data) && (end || utf8.FullRune(data[used:])) {
		r, size := utf8.DecodeRune(data[used:])
		if tailAt == -1 && len(o.tail) == 0 && o.headRaw+int64(size) <= proto.ShellHeadBytes {
			o.head = utf8.AppendRune(o.head, r)
			o.headRaw += int64(size)
			o.tailEscape.advance(data[used : used+size])
		} else {
			if tailAt == -1 {
				tailAt = used
			}
			o.tailSize += utf8.RuneLen(r)
		}
		used += size
	}
	o.bytes += int64(used)
	if tailAt != -1 {
		o.tail = append(o.tail, data[tailAt:used]...)
		for o.tailSize > proto.ShellTailBytes {
			r, size := utf8.DecodeRune(o.tail[o.tailFrom:])
			o.tailEscape.advance(o.tail[o.tailFrom : o.tailFrom+size])
			o.tailFrom += size
			o.tailSize -= utf8.RuneLen(r)
		}
		if o.tailFrom >= proto.ShellTailBytes {
			o.tail = o.tail[:copy(o.tail, o.tail[o.tailFrom:])]
			o.tailFrom = 0
		}
	}
	return used
}

func shellChunk(s string) string {
	n := min(len(s), proto.ShellEventBytes)
	for n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (o *shellOutput) headChunk(sent int) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	head := o.head[sent:]
	// Copy at most one event, even when the entire head is waiting.
	return shellChunk(string(head[:min(len(head), proto.ShellEventBytes+1)]))
}

func (o *shellOutput) tailUpdate(sent int, lastBytes int64) (tail string, omitted, total int64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if sent != len(o.head) || len(o.tail) == 0 || o.bytes == lastBytes {
		return "", 0, lastBytes
	}
	raw, omitted := o.tailSnapshot()
	tail = normalizedShellBytes(raw)
	return tail, omitted, o.bytes
}

func (o *shellOutput) snapshot() shellOutputSnapshot {
	o.mu.Lock()
	defer o.mu.Unlock()
	raw, omitted := o.tailSnapshot()
	tail := normalizedShellBytes(raw)
	forward := tail
	if omitted > 0 && o.tailEscape != shellEscapeNone {
		state := o.tailEscape
		for len(raw) != 0 && state != shellEscapeNone && state.consume(raw[0]) {
			raw = raw[1:]
		}
		forward = normalizedShellBytes(raw)
	}
	return shellOutputSnapshot{head: string(o.head), tail: tail, tailForForward: forward, bytes: o.bytes, omitted: omitted}
}

// Call under mu. The tail covers only the part of the stream past the head.
func (o *shellOutput) tailSnapshot() ([]byte, int64) {
	raw := o.tail[o.tailFrom:]
	return raw, o.bytes - o.headRaw - int64(len(raw))
}

func normalizedShellBytes(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	return string([]rune(string(raw)))
}

// Track the escape sequences recognized by textsafe.Reading across omitted
// bytes. The retained text itself is still cleaned by textsafe.Reading.
type shellEscapeState uint8

const (
	shellEscapeNone shellEscapeState = iota
	shellEscapeStart
	shellEscapeCSI
	shellEscapeOSC
	shellEscapeOSCStart
)

func (s *shellEscapeState) advance(data []byte) {
	for _, b := range data {
		s.consume(b)
	}
}

func (s *shellEscapeState) consume(b byte) bool {
	switch *s {
	case shellEscapeStart:
		switch b {
		case '[':
			*s = shellEscapeCSI
			return true
		case ']':
			*s = shellEscapeOSC
			return true
		}
	case shellEscapeCSI:
		if b >= 0x20 && b <= 0x3f {
			return true
		}
		if b >= 0x40 && b <= 0x7e {
			*s = shellEscapeNone
			return true
		}
	case shellEscapeOSC, shellEscapeOSCStart:
		switch {
		case b == 0x07 || *s == shellEscapeOSCStart && b == '\\':
			*s = shellEscapeNone
		case b == 0x1b:
			*s = shellEscapeOSCStart
		default:
			*s = shellEscapeOSC
		}
		return true
	}
	*s = shellEscapeNone
	if b == 0x1b {
		*s = shellEscapeStart
		return true
	}
	return false
}
