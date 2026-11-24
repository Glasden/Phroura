package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func statsFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata", "stats", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

var statsFixtureTime = time.Date(2026, 11, 23, 10, 1, 0, 0, time.UTC)

func statsExtractFixture(t *testing.T, data []byte, record statsTranscript, cursor statsExtractCursor, now, modified time.Time, limit int64) (statsExtraction, statsExtractCursor) {
	t.Helper()
	name := path.Join(t.TempDir(), "record.jsonl")
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, modified, modified); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	out, next, err := extractStats(context.Background(), f, info, record, cursor, now, limit, true)
	if err != nil {
		t.Fatal(err)
	}
	return out, next
}

func TestStatsExtractClaude(t *testing.T) {
	data := statsFixture(t, "claude")
	record := statsClaudeTranscript("/fixture/projects/project/session-fixture.jsonl")
	now := statsFixtureTime
	out, next := statsExtractFixture(t, data, record, statsExtractCursor{}, now, now, proto.MaxStatsScanFileBytes)
	if len(out.Requests) != 4 || next.Offset != int64(len(data)) {
		t.Fatalf("requests=%+v, next offset %d", out.Requests, next.Offset)
	}
	first, tool, text, failure := out.Requests[0], out.Requests[1], out.Requests[2], out.Requests[3]
	if first.ID != "req_1" || first.Session != record.Session || first.Source != "main" || first.Model != "claude-fixture" ||
		first.Effort != "high" || first.Start != "2026-11-23T10:00:02Z" || first.End != "2026-11-23T10:00:05Z" ||
		first.TTFT != 1500 || first.TTFTKind != proto.StatsTTFTDerived || first.CWD != "/synthetic/project" || first.Speed != "fast" ||
		first.StatsTokenCounts != (proto.StatsTokenCounts{Input: 3, CacheRead: 161, CacheWrite5m: 29, CacheWrite1h: 37, Output: 22, Reasoning: 7, WebSearch: 2}) {
		t.Fatalf("first=%+v", first)
	}
	if tool.TTFT != 1800 || tool.End != "2026-11-23T10:00:09.5Z" || tool.Source != "sdk" || tool.CacheWrite != 40 || text.TTFT != 0 || text.Source != "subagent" {
		t.Fatalf("tool=%+v, text=%+v", tool, text)
	}
	if failure.ID != "err:fixture-failure" || failure.Error == nil || failure.Error.Status != 429 ||
		failure.Error.Type != "rate_limit" || failure.ErrorMessage != "failedfixture" || failure.Input != 0 {
		t.Fatalf("failure=%+v", failure)
	}
	if len(out.Turns) != 1 || out.Turns[0].N != 1 || out.Turns[0].Text != "fixtureprompt" ||
		len(out.Compactions) != 1 || out.Compactions[0].Pre != 1000 || out.Compactions[0].Post != 100 ||
		out.Live == nil || out.Live.Model != "claude-fixture" || out.Live.Start != "2026-11-23T10:00:16Z" {
		t.Fatalf("session metadata=%+v", out)
	}
	sub := statsClaudeTranscript("/fixture/session-fixture/subagents/workflows/unit/agent-worker.jsonl")
	child, _ := statsExtractFixture(t, data, sub, statsExtractCursor{}, now, now, proto.MaxStatsScanFileBytes)
	if got := child.Requests[1]; got.Subagent != "worker" || got.Session != "agent-worker" || got.Parent != "session-fixture" || got.Source != "subagent" {
		t.Fatalf("subagent=%+v", got)
	}
}

func TestStatsClaudeResumeAndLive(t *testing.T) {
	data := statsFixture(t, "claude")
	first := bytes.Index(data, []byte(`{"type":"assistant"`))
	second := bytes.Index(data, []byte(`{"type":"assistant","isVirtual"`))
	now := statsFixtureTime
	r := statsClaudeTranscript("/fixture/stats-session.jsonl")
	out, cursor := statsExtractFixture(t, data[:second], r, statsExtractCursor{}, now, now, proto.MaxStatsScanFileBytes)
	if len(out.Requests) != 0 || out.Pending == nil || out.Pending.ID != "req_1" || out.Live != nil || cursor.Offset != int64(first) {
		t.Fatalf("pending=%+v, out=%+v, offset=%d", out.Pending, out, cursor.Offset)
	}
	quiet, _ := statsExtractFixture(t, data[:second], r, cursor, now.Add(10*time.Minute), now, proto.MaxStatsScanFileBytes)
	if len(quiet.Requests) != 1 || quiet.Pending != nil {
		t.Fatalf("quiet=%+v", quiet)
	}
	out, cursor = statsExtractFixture(t, data, r, cursor, now, now, int64(second-first))
	if cursor.Offset != int64(first) || cursor.Claude.Carry == nil {
		t.Fatalf("bounded cursor=%+v", cursor)
	}
	out, cursor = statsExtractFixture(t, data, r, cursor, now, now, proto.MaxStatsScanFileBytes)
	if len(out.Requests) != 4 || out.Requests[0].Output != 22 || len(out.Turns) != 0 || cursor.Offset != int64(len(data)) {
		t.Fatalf("resumed=%+v, offset=%d", out, cursor.Offset)
	}
	expired, _ := statsExtractFixture(t, data, r, cursor, now.Add(10*time.Minute), now, proto.MaxStatsScanFileBytes)
	if expired.Live != nil || len(expired.Requests) != 0 {
		t.Fatalf("expired=%+v", expired)
	}
}

func TestStatsExtractCodex(t *testing.T) {
	data := statsFixture(t, "codex")
	now := statsFixtureTime
	record := statsTranscript{Agent: proto.AgentCodex}
	split := bytes.Index(data, []byte(`{"type":"response_item","timestamp":"2026-11-23T10:00:07Z"`))
	first, cursor := statsExtractFixture(t, data, record, statsExtractCursor{}, now, now, int64(split+10))
	if len(first.Requests) != 1 || first.Requests[0].Speed != "" || first.Requests[0].TTFT != 0 ||
		len(first.Turns) != 1 || first.Turns[0].Text != "syntheticinput" || first.Window != 256000 || cursor.Offset != int64(split) {
		t.Fatalf("first=%+v", first)
	}
	wire, err := json.Marshal(cursor)
	if err != nil {
		t.Fatal(err)
	}
	var saved statsExtractCursor
	if err := json.Unmarshal(wire, &saved); err != nil {
		t.Fatal(err)
	}
	second, cursor := statsExtractFixture(t, data, record, saved, now, now, proto.MaxStatsScanFileBytes)
	if len(second.Requests) != 2 || len(second.Compactions) != 1 || second.Window != 256000 || cursor.Offset != int64(len(data)) {
		t.Fatalf("second=%+v, offset=%d", second, cursor.Offset)
	}
	r := second.Requests[0]
	if r.ID != "resp_2" || r.Start != "2026-11-23T10:00:07Z" || r.Model != "fixture-two" || r.Effort != "high" || r.Speed != "fast" || r.TTFT != 0 {
		t.Fatalf("second request=%+v", r)
	}
	r = second.Requests[1]
	if r.ID != "resp_1" || r.Source != "exec" || r.Start != "2026-11-23T10:00:04Z" || r.TTFT != 660 || r.TTFTKind != proto.StatsTTFTTurn ||
		r.Model != "fixture-one" || r.Effort != "low" || r.Speed != "" || r.Input != 70 || r.CacheRead != 30 || r.CacheWrite != 12 ||
		r.Output != 20 || r.Reasoning != 10 || len(r.Account) != proto.UsageAccountLen || r.CWD != "/synthetic/codex" {
		t.Fatalf("TTFT revision=%+v", r)
	}
}

func TestStatsExtractCodexServiceTier(t *testing.T) {
	const settings = `{"type":"event_msg","timestamp":"2026-11-24T03:23:05.071Z","payload":{"type":"thread_settings_applied","thread_settings":`
	const usage = `{"type":"token_usage_record","timestamp":"2026-11-24T03:23:05.157Z","payload":{"session_id":"codex-fixture","response_id":"resp_mock_2","usage":{"input_tokens":10,"output_tokens":5}}}` + "\n"
	for _, tc := range []struct {
		settings, speed string
	}{
		{`{"service_tier":"ultrafast"}`, "ultrafast"},
		{`{"service_tier":"default"}`, "standard"},
		{`{"service_tier":"flex"}`, "flex"},
		{`{"service_tier":"future_tier"}`, "future_tier"},
		{`{"service_tier":"bad-tier"}`, ""},
		{`{"service_tier":7}`, ""},
		{`{}`, ""},
	} {
		t.Run(tc.settings, func(t *testing.T) {
			data := settings + `{"service_tier":"priority"}}}` + "\n" + settings + tc.settings + "}}\n" + usage
			now := statsFixtureTime.AddDate(0, 0, 1)
			out, _ := statsExtractFixture(t, []byte(data), statsTranscript{Agent: proto.AgentCodex},
				statsExtractCursor{}, now, now, proto.MaxStatsScanFileBytes)
			if len(out.Requests) != 1 || out.Requests[0].Speed != tc.speed {
				t.Fatalf("requests=%+v, want speed %q", out.Requests, tc.speed)
			}
		})
	}
}

func TestStatsExtractAgyAndLineBounds(t *testing.T) {
	data := statsFixture(t, "agy")
	record := statsAgyTranscript("/fixture/agy-fixture/.system_generated/logs/transcript_full.jsonl", "/synthetic/agy")
	now := statsFixtureTime
	big := strings.Repeat("x", proto.MaxStatsScanLineBytes+1)
	content := append([]byte(big+"\n"), data...)
	cut := int64(len(big))
	first, cursor := statsExtractFixture(t, content, record, statsExtractCursor{}, now, now, cut)
	if cursor.Offset != cut || !cursor.Skipping || len(first.Requests) != 0 {
		t.Fatalf("big-line cursor=%+v", cursor)
	}
	out, cursor := statsExtractFixture(t, content[:len(content)-1], record, cursor, now, now, proto.MaxStatsScanFileBytes)
	if len(out.Turns) != 1 || len(out.Requests) != 0 {
		t.Fatalf("partial=%+v", out)
	}
	out, _ = statsExtractFixture(t, content, record, cursor, now, now, proto.MaxStatsScanFileBytes)
	if len(out.Requests) != 1 {
		t.Fatalf("out=%+v", out)
	}
	r := out.Requests[0]
	if r.ID != "agy-fixture:1" || r.Start != "" || r.End != "2026-11-23T10:00:01Z" || r.Input != 6 || r.CacheRead != 40 || r.Output != 4 ||
		r.CWD != "/synthetic/agy" || r.Model != "agy-fixture" || r.Source != "main" {
		t.Fatalf("agy=%+v", r)
	}
	sub := []byte(`{"step_index":0,"type":"SYSTEM_MESSAGE","created_at":"2026-11-23T10:00:00Z"}` + "\n")
	out, _ = statsExtractFixture(t, append(sub, data...), record, statsExtractCursor{}, now, now, proto.MaxStatsScanFileBytes)
	if len(out.Requests) != 1 || out.Requests[0].Source != "subagent" {
		t.Fatalf("agy child=%+v", out)
	}
}
