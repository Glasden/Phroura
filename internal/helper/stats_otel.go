package helper

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

const statsOTelTimeout = 10 * time.Second

func statsTokenMatches(got, want string) bool {
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

func statsOTelHandler(token string, write func([]proto.StatsLedgerLine)) http.HandlerFunc {
	const limit = proto.MaxStatsOTelBodyBytes
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/v1/logs":
			w.WriteHeader(http.StatusNotFound)
			return
		case r.Method != http.MethodPost:
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		header := r.Header.Values("Authorization")
		if len(header) != 1 || !statsTokenMatches(header[0], "Bearer "+token) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		encoding := strings.ToLower(r.Header.Get("Content-Encoding"))
		if err != nil || len(r.Header.Values("Content-Type")) != 1 || media != "application/json" ||
			len(r.Header.Values("Content-Encoding")) > 1 || encoding != "" && encoding != "gzip" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		if r.ContentLength > limit {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
		if len(b) > limit {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		if err == nil && encoding == "gzip" {
			var z *gzip.Reader
			if z, err = gzip.NewReader(bytes.NewReader(b)); err == nil {
				b, err = io.ReadAll(io.LimitReader(z, limit+1))
				z.Close()
				if len(b) > limit {
					w.WriteHeader(http.StatusRequestEntityTooLarge)
					return
				}
			}
		}
		if err == nil {
			rows := parseStatsOTel(b)
			// Even an allowed attribute can accidentally contain the shared
			// token. Drop such a row rather than persist the supplied value.
			safe := rows[:0]
			for _, row := range rows {
				wire, err := json.Marshal(row)
				if err == nil && !bytes.Contains(wire, []byte(token)) {
					safe = append(safe, row)
				}
			}
			if len(safe) > 0 {
				write(safe)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}
}

type statsOTelAttribute struct {
	Key, Value json.RawMessage
}

type statsOTelValue struct {
	String  json.RawMessage `json:"stringValue"`
	Int     json.RawMessage `json:"intValue"`
	Double  json.RawMessage `json:"doubleValue"`
	Bool    json.RawMessage `json:"boolValue"`
	invalid bool
}

type statsOTelAttrs struct {
	values    map[string]statsOTelValue
	badNumber bool
}

func statsOTelAttributeMap(values []statsOTelAttribute) statsOTelAttrs {
	m := statsOTelAttrs{values: make(map[string]statsOTelValue, len(values))}
	for _, a := range values {
		var key string
		var value statsOTelValue
		if json.Unmarshal(a.Key, &key) == nil && key != "" {
			value.invalid = json.Unmarshal(a.Value, &value) != nil
			m.values[key] = value
		}
	}
	return m
}

func (m statsOTelAttrs) string(name string) string {
	var s string
	_ = json.Unmarshal(m.values[name].String, &s)
	return s
}

func (m *statsOTelAttrs) integer(name string) (int64, bool) {
	value, present := m.values[name]
	if !present {
		return 0, false
	}
	n, ok := value.integer()
	if !ok {
		m.badNumber = true
		return 0, false
	}
	return n, true
}

func (value statsOTelValue) integer() (int64, bool) {
	if value.invalid {
		return 0, false
	}
	s := string(bytes.TrimSpace(value.Int))
	switch {
	case strings.HasPrefix(s, "\""):
		if json.Unmarshal(value.Int, &s) != nil {
			return 0, false
		}
	case s != "":
		// intValue may also come as an unquoted integer.
	case len(value.String) > 0:
		if json.Unmarshal(value.String, &s) != nil {
			return 0, false
		}
	case len(value.Double) > 0:
		s = string(value.Double)
		if !strings.ContainsAny(s, ".eE") {
			break
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.Trunc(v) != v || v <= math.MinInt64 || v >= -float64(math.MinInt64) {
			return 0, false
		}
		return int64(v), true
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

func (m *statsOTelAttrs) count(name string) int64 {
	n, _ := m.integer(name)
	return n
}

func parseStatsOTel(data []byte) []proto.StatsLedgerLine {
	var logs struct {
		ResourceLogs []struct {
			Resource  struct{ Attributes []statsOTelAttribute }
			ScopeLogs []struct {
				LogRecords []json.RawMessage
			}
		}
	}
	if json.Unmarshal(data, &logs) != nil {
		return nil
	}
	var rows []proto.StatsLedgerLine
	for _, resource := range logs.ResourceLogs {
		service := statsOTelAttributeMap(resource.Resource.Attributes).string("service.name")
		for _, scope := range resource.ScopeLogs {
			for _, record := range scope.LogRecords {
				var log struct{ Attributes []statsOTelAttribute }
				if json.Unmarshal(record, &log) != nil {
					continue
				}
				a := statsOTelAttributeMap(log.Attributes)
				row, ok := statsOTelRow(service, a)
				if ok && row.Validate() == nil {
					rows = append(rows, row)
				}
			}
		}
	}
	return rows
}

// statsClaudeOTelSpeed reads the speed of Claude Code's api_request: it writes
// "normal" there for what the records' usage.speed calls "standard" (§6.35).
func statsClaudeOTelSpeed(speed string) string {
	if speed == "normal" {
		return "standard"
	}
	if statsSpeedFormat.MatchString(speed) {
		return speed
	}
	return ""
}

func statsOTelRow(service string, a statsOTelAttrs) (proto.StatsLedgerLine, bool) {
	t, err := time.Parse(time.RFC3339Nano, a.string("event.timestamp"))
	if err != nil {
		return proto.StatsLedgerLine{}, false
	}
	row := proto.StatsLedgerLine{StatsRequestData: proto.StatsRequestData{
		Model: statsModel(a.string("model")),
		End:   statsStamp(t, time.Millisecond),
	}}
	event := a.string("event.name")
	switch {
	case service == "claude-code" && (event == "api_request" || event == "api_error"):
		row.Agent, row.Session, row.ID = (claudeAgent{}).Kind(), a.string("session.id"), a.string("request_id")
		row.Source = statsClaudeSource(a.string("query_source"))
		row.Attempt = a.count("attempt")
		if event == "api_error" {
			row.Error = &proto.StatsLedgerError{}
			if status := a.count("status_code"); status >= 100 && status <= 599 {
				row.Error.Status = int(status)
			}
			row.DurationMs = a.count("duration_ms")
			return row, !a.badNumber
		}
		row.StatsTokenCounts = proto.StatsTokenCounts{
			Input: a.count("input_tokens"), Output: a.count("output_tokens"), CacheRead: a.count("cache_read_tokens"),
			CacheWrite5m: a.count("cache_creation_5m_tokens"), CacheWrite1h: a.count("cache_creation_1h_tokens"),
		}
		cacheWrite := a.count("cache_creation_tokens")
		_, has5m := a.values["cache_creation_5m_tokens"]
		_, has1h := a.values["cache_creation_1h_tokens"]
		if !has5m && !has1h {
			row.CacheWrite = cacheWrite
		}
		row.Account = proto.ClaudeStatsAccount(a.string("user.account_uuid"))
		row.AgentCost = a.count("cost_usd_micros")
		row.Speed = statsClaudeOTelSpeed(a.string("speed"))
		row.Effort = a.string("effort")
	case event == "codex.sse_event" && a.string("event.kind") == "response.completed":
		row.Agent, row.Session = (codexAgent{}).Kind(), a.string("conversation.id")
		row.Effort = a.string("model_reasoning_effort")
		row.Speed = statsCodexSpeed(a.string("service_tier"))
		u := statsCodexUsage{
			Input: a.count("input_token_count"), Cached: a.count("cached_token_count"), Written: a.count("cache_write_token_count"),
			Output: a.count("output_token_count"), Reasoning: a.count("reasoning_token_count"),
		}
		row.StatsTokenCounts = u.counts()
	default:
		return row, false
	}
	if !proto.ValidAgentChatEffort(row.Agent, row.Effort) {
		row.Effort = ""
	}
	if n, ok := a.integer("duration_ms"); ok && n >= 0 && n <= int64((1<<63-1)/time.Millisecond) {
		row.Start = statsStamp(t.Add(-time.Duration(n)*time.Millisecond), time.Millisecond)
	}
	if n := a.count("ttft_ms"); n > 0 {
		row.TTFT, row.TTFTKind = n, proto.StatsTTFTMeasured
	}
	return row, !a.badNumber
}

func writeStatsOTel(ctx context.Context, dir *statsDirectory, log func(string), limitLogged *sync.Once) func([]proto.StatsLedgerLine) {
	return func(rows []proto.StatsLedgerLine) {
		writeCtx, cancel := context.WithTimeout(ctx, statsOTelTimeout)
		defer cancel()
		err := appendStatsLedger(writeCtx, dir, statsOTel, rows)
		switch {
		case errors.Is(err, errStatsOTelMonthLimit):
			limitLogged.Do(func() { log("stats receiver dropped a batch at the monthly ledger size limit") })
		case err != nil && ctx.Err() == nil:
			log("stats receiver could not write ledger rows")
		}
	}
}
