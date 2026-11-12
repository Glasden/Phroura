package helper

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	maxUsageTail = 1 << 20
	maxUsageFile = 4 << 10
)

type usageRecord struct {
	Home   string             `json:"home"`
	At     string             `json:"at"`
	Limits []proto.UsageLimit `json:"limits"`
}

func usageObject(raw json.RawMessage) map[string]json.RawMessage {
	var object map[string]json.RawMessage
	_ = json.Unmarshal(raw, &object)
	return object
}

// Null, strings, missing fields and overflowing numbers never become zero usage.
func usagePercentage(raw json.RawMessage) (float64, bool) {
	var used *float64
	if json.Unmarshal(raw, &used) != nil || used == nil || math.IsNaN(*used) || math.IsInf(*used, 0) || *used < 0 {
		return 0, false
	}
	return min(*used, 100), true
}

func usageWindow(raw json.RawMessage, window int, usedKey string) (proto.UsageLimit, bool) {
	fields := usageObject(raw)
	used, ok := usagePercentage(fields[usedKey])
	var reset int64
	if !ok || json.Unmarshal(fields["resets_at"], &reset) != nil || reset <= 0 {
		return proto.UsageLimit{}, false
	}
	l := proto.UsageLimit{Window: window, Used: used, ResetsAt: proto.UsageTime(time.Unix(reset, 0))}
	return l, l.Valid()
}

// usageRead gathers what each agent's adapter reads (§6.19): Agents' order,
// each agent's by configuration directory, at most MaxUsageEntries.
func (s *serveState) usageRead(ctx context.Context, p proto.UsageReadParams) proto.UsageReadResult {
	usage := []proto.AgentUsage{}
	for _, r := range capable[usageReader]() {
		if ctx.Err() != nil {
			break
		}
		usage = append(usage, r.ReadUsage(ctx, s.cli, p.Records)...)
	}
	slices.SortFunc(usage, func(a, b proto.AgentUsage) int {
		return cmp.Or(cmp.Compare(slices.Index(proto.UsageAgents, a.Agent), slices.Index(proto.UsageAgents, b.Agent)), strings.Compare(a.Home, b.Home))
	})
	if len(usage) > proto.MaxUsageEntries {
		usage = usage[:proto.MaxUsageEntries]
	}
	return proto.UsageReadResult{Usage: usage}
}

// readUsageTail gives match the lines of the last maxUsageTail bytes of a
// record, the last first, until it finds the usage in one. name is
// untrusted: openChatFile opens only a regular file, without following a
// last symbolic link.
func (c *cli) readUsageTail(ctx context.Context, name string, match func(line []byte, mtime time.Time) (proto.AgentUsage, bool)) (proto.AgentUsage, bool) {
	f, info, _, err := openChatFile(name, c.env)
	if err != nil {
		return proto.AgentUsage{}, false
	}
	defer f.Close()
	start := max(int64(0), info.Size()-maxUsageTail)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return proto.AgentUsage{}, false
	}
	tail, err := io.ReadAll(io.LimitReader(f, maxUsageTail))
	if err != nil {
		return proto.AgentUsage{}, false
	}
	if start > 0 {
		_, tail, _ = bytes.Cut(tail, []byte("\n"))
	}
	for len(tail) > 0 && ctx.Err() == nil {
		i := bytes.LastIndexByte(tail, '\n')
		line := tail[i+1:]
		if i < 0 {
			tail = nil
		} else {
			tail = tail[:i]
		}
		if u, ok := match(line, info.ModTime()); ok {
			return u, true
		}
	}
	return proto.AgentUsage{}, false
}
