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
	maxUsageTail            = 1 << 20
	maxUsageFile            = 4 << 10
	maxStatuslineUsageFiles = 64 // per agent
)

type usageRecord struct {
	Home   string             `json:"home"`
	At     string             `json:"at"`
	Limits []proto.UsageLimit `json:"limits"`
}

// The Linux helper has the private file operations for statusline usage.
type statuslineUsageStore interface {
	writeUsageForAgent(ctx context.Context, agent string, record usageRecord, session string)
	readUsageForAgent(ctx context.Context, agent string) []proto.AgentUsage
}

type usageAccountReader interface {
	ReadUsageAccount(env Env, home string) string
}

func (c *cli) writeStatuslineUsage(ctx context.Context, agent string, record usageRecord, session string) {
	if usage, ok := any(c).(statuslineUsageStore); ok {
		usage.writeUsageForAgent(ctx, agent, record, session)
	}
}

// usageNamesToken reports the live token of the socket at sock in one of
// names, which go into a file's name or content under run/usage.
func usageNamesToken(sock string, names ...string) bool {
	if sock == "" {
		return false
	}
	token, err := readToken(tokenPath(sock))
	if err != nil {
		return false
	}
	token = strings.ToLower(token)
	return slices.ContainsFunc(names, func(n string) bool { return strings.Contains(strings.ToLower(n), token) })
}

// keepProbedUsage keeps what asking an agent told (§6.33, ADR-0114) as its
// status line would have told it, for usage.read to give the status bar:
// the first group's limits, merged by window, of no session.
func (c *cli) keepProbedUsage(ctx context.Context, u proto.AgentUsage) {
	spec, _ := proto.LookupAgent(u.Agent)
	if !spec.Usage || len(u.Limits) == 0 || !proto.ValidUsagePath(u.Home) || ctx.Err() != nil {
		return
	}
	sock, _ := socketPath(c.env)
	if usageNamesToken(sock, u.Home) {
		return
	}
	c.writeStatuslineUsage(ctx, u.Agent, usageRecord{Home: u.Home, At: u.At, Limits: u.Limits}, "")
}

func (c *cli) readStatuslineUsage(ctx context.Context, agent string) []proto.AgentUsage {
	if usage, ok := any(c).(statuslineUsageStore); ok {
		return usage.readUsageForAgent(ctx, agent)
	}
	return nil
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
	for i := range usage {
		if ctx.Err() != nil {
			break
		}
		if reader, ok := lookupAdapter(usage[i].Agent).(usageAccountReader); ok {
			usage[i].Account = reader.ReadUsageAccount(s.cli.env, usage[i].Home)
		}
	}
	return proto.UsageReadResult{Usage: usage}
}

// readUsageTail gives match the lines of the last maxUsageTail bytes of a
// record of size bytes, the last first, until it finds the usage in one.
func readUsageTail(ctx context.Context, f io.ReaderAt, size int64, match func(line []byte) (proto.AgentUsage, bool)) (proto.AgentUsage, bool) {
	start := max(int64(0), size-maxUsageTail)
	tail, err := io.ReadAll(io.NewSectionReader(f, start, maxUsageTail))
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
		if u, ok := match(line); ok {
			return u, true
		}
	}
	return proto.AgentUsage{}, false
}
