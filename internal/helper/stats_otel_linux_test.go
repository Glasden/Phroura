package helper

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

const statsFixtureToken = "synthetic-stats-token-012345678901234567890"

func statsOTelPayload(t *testing.T) []byte {
	t.Helper()
	stringValue := func(s string) map[string]any { return map[string]any{"stringValue": s} }
	intValue := func(n any) map[string]any { return map[string]any{"intValue": n} }
	type attribute struct {
		Key   string         `json:"key"`
		Value map[string]any `json:"value"`
	}
	event := func(name string, attrs ...attribute) map[string]any {
		start := []attribute{
			{"event.name", stringValue(name)},
			{"event.timestamp", stringValue("2026-11-23T10:00:00.900Z")},
			{"error", stringValue("private-error-corpus")},
			{"prompt", stringValue("private-prompt-corpus")},
		}
		return map[string]any{"attributes": append(start, attrs...), "body": stringValue("private-body-corpus")}
	}
	resource := func(service string, events ...map[string]any) map[string]any {
		return map[string]any{
			"resource": map[string]any{"attributes": []attribute{
				{"service.name", stringValue(service)}, {"user.email", stringValue("private-email-corpus")},
			}},
			"scopeLogs": []any{map[string]any{"logRecords": events}},
		}
	}
	claude := resource("claude-code",
		event("api_request",
			attribute{"session.id", stringValue("claude-fixture")}, attribute{"request_id", stringValue("req_fixture")},
			attribute{"model", stringValue("synthetic-model")}, attribute{"query_source", stringValue("generate_session_title")},
			attribute{"user.account_uuid", stringValue("private-account-corpus")}, attribute{"organization.id", stringValue("private-org-corpus")},
			attribute{"duration_ms", intValue("700")}, attribute{"ttft_ms", intValue(100)},
			attribute{"input_tokens", intValue("7")}, attribute{"cache_creation_tokens", intValue(9)}, attribute{"cache_creation_1h_tokens", intValue(9)},
			attribute{"output_tokens", intValue(5)}, attribute{"cache_read_tokens", intValue("30")},
			attribute{"effort", stringValue("high")}, attribute{"speed", stringValue("fast")},
			attribute{"attempt", intValue(2)}, attribute{"cost_usd_micros", intValue("123")}),
		event("api_error", attribute{"session.id", stringValue("claude-fixture")},
			attribute{"request_id", stringValue("req_fixture")}, attribute{"status_code", stringValue("429")},
			attribute{"attempt", intValue(1)}, attribute{"duration_ms", intValue(50)}, attribute{"input_tokens", intValue(100)}),
		event("tool_result", attribute{"session.id", stringValue("claude-fixture")}),
		event("api_request", attribute{"session.id", stringValue("claude-fixture")},
			attribute{"request_id", stringValue("req_discard")}, attribute{"model", stringValue(statsFixtureToken)}),
	)
	codex := resource("codex",
		event("codex.sse_event", attribute{"conversation.id", stringValue("codex-fixture")},
			attribute{"event.kind", stringValue("response.completed")}, attribute{"input_token_count", intValue("70")},
			attribute{"model", stringValue("synthetic-codex")}, attribute{"model_reasoning_effort", stringValue("high")},
			attribute{"service_tier", stringValue("priority")},
			attribute{"input_tokens", intValue(900)}, attribute{"cached_token_count", intValue(30)},
			attribute{"cache_write_token_count", intValue(5)}, attribute{"reasoning_token_count", intValue(7)},
			attribute{"output_token_count", intValue(11)}, attribute{"ttft_ms", intValue(140)}),
		event("codex.sse_event", attribute{"conversation.id", stringValue("codex-side-fixture")},
			attribute{"event.kind", stringValue("response.completed")}, attribute{"input_token_count", intValue(10)},
			attribute{"model", stringValue("synthetic-codex")}),
		event("codex.sse_event", attribute{"event.kind", stringValue("response.started")}),
		event("codex.turn_ttft", attribute{"conversation.id", stringValue("codex-fixture")}),
		event("api_request", attribute{"session.id", stringValue("claude-fixture")}, attribute{"request_id", stringValue("req_wrong_service")}),
	)
	b, err := json.Marshal(map[string]any{"resourceLogs": []any{claude, codex}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func statsGzip(t *testing.T, b []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	if _, err := z.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestStatsOTelHTTP(t *testing.T) {
	home, dir := statsTestDirectory(t)
	var log []string
	h := statsOTelHandler(statsFixtureToken, writeStatsOTel(context.Background(), dir, func(msg string) { log = append(log, msg) }, new(sync.Once)))
	payload := statsOTelPayload(t)
	testCases := []struct {
		name, method, path, auth, content, encoding string
		body                                        io.Reader
		want                                        int
	}{
		{"path", "POST", "/v1/traces", "yes", "application/json", "", nil, 404},
		{"method", "GET", "/v1/logs", "yes", "application/json", "", nil, 405},
		{"missing auth", "POST", "/v1/logs", "", "application/json", "", nil, 401},
		{"wrong auth", "POST", "/v1/logs", "no", "application/json", "", nil, 401},
		{"type", "POST", "/v1/logs", "yes", "application/x-protobuf", "", nil, 415},
		{"encoding", "POST", "/v1/logs", "yes", "application/json", "br", nil, 415},
		{"length", "POST", "/v1/logs", "yes", "application/json", "", strings.NewReader(strings.Repeat("x", proto.MaxStatsOTelBodyBytes+1)), 413},
		{"stream", "POST", "/v1/logs", "yes", "application/json", "", io.LimitReader(strings.NewReader(strings.Repeat("x", proto.MaxStatsOTelBodyBytes+1)), proto.MaxStatsOTelBodyBytes+1), 413},
		{"inflated", "POST", "/v1/logs", "yes", "application/json", "gzip", bytes.NewReader(statsGzip(t, bytes.Repeat([]byte{'x'}, proto.MaxStatsOTelBodyBytes+1))), 413},
		{"invalid json", "POST", "/v1/logs", "yes", "application/json", "", strings.NewReader("{"), 200},
		{"invalid gzip", "POST", "/v1/logs", "yes", "application/json", "gzip", strings.NewReader("bad gzip"), 200},
		{"accepted", "POST", "/v1/logs", "yes", "application/json; charset=utf-8", "gzip", bytes.NewReader(statsGzip(t, payload)), 200},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, tc.body)
			req.Header.Set("Content-Type", tc.content)
			if tc.auth == "yes" {
				req.Header.Set("Authorization", "Bearer "+statsFixtureToken)
			}
			if tc.auth == "no" {
				req.Header.Set("Authorization", "bearer "+statsFixtureToken)
			}
			if tc.encoding != "" {
				req.Header.Set("Content-Encoding", tc.encoding)
			}
			response := httptest.NewRecorder()
			h.ServeHTTP(response, req)
			if response.Code != tc.want {
				t.Fatalf("status=%d want %d", response.Code, tc.want)
			}
			if tc.want == 200 && (response.Body.String() != "{}" || response.Header().Get("Content-Type") != "application/json") {
				t.Fatalf("success was not an OTLP JSON response")
			}
			if strings.Contains(response.Body.String(), statsFixtureToken) {
				t.Fatal("token leaked in response")
			}
		})
	}
	file := path.Join(home, proto.StatsDir, "otel-2026-11.jsonl")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("private-")) || bytes.Contains(raw, []byte(statsFixtureToken)) ||
		bytes.Contains(raw, []byte("req_wrong_service")) || len(log) != 0 {
		t.Fatal("unexpected attribute or diagnostic persisted")
	}
	rows, err := readStatsLedger(context.Background(), dir, statsOTel, statsFixtureTime.Add(-time.Minute), statsFixtureTime, nil)
	if err != nil || len(rows) != 4 {
		t.Fatalf("OTel row count=%d, err=%v", len(rows), err)
	}
	cl, failure, co := rows[0], rows[1], rows[2]
	if cl.Account != proto.ClaudeStatsAccount("private-account-corpus") || cl.Input != 7 || cl.CacheRead != 30 ||
		cl.CacheWrite1h != 9 || cl.CacheWrite != 0 || cl.Output != 5 || cl.TTFT != 100 || cl.TTFTKind != proto.StatsTTFTMeasured ||
		cl.Start != "2026-11-23T10:00:00.2Z" || cl.AgentCost != 123 || cl.Attempt != 2 || cl.Source != "generate_session_title" {
		t.Fatalf("Claude OTel=%+v", cl)
	}
	if failure.Error == nil || failure.Error.Status != 429 || failure.DurationMs != 50 || failure.Start != "" || failure.Input != 0 {
		t.Fatalf("failure=%+v", failure)
	}
	if co.Input != 40 || co.CacheRead != 30 || co.CacheWrite != 5 || co.Reasoning != 7 || co.Output != 11 ||
		co.ID != "" || co.Agent != proto.AgentCodex || co.TTFT != 140 || co.Effort != "high" || co.Speed != "fast" {
		t.Fatalf("Codex OTel=%+v", co)
	}
	if side := rows[3]; side.Session != "codex-side-fixture" || side.Speed != "" {
		t.Fatalf("Codex-side OTel=%+v", side)
	}
	// Force persistence to fail. Diagnostics must not include the token.
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/logs", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+statsFixtureToken)
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(log) != 1 || strings.Contains(log[0], statsFixtureToken) {
		t.Fatal("persistence failure diagnostic leaked data or was absent")
	}
}

func TestStatsOTelMixedRecords(t *testing.T) {
	makeRecord := func(id, key, value string) string {
		extra := ""
		if key != "" {
			extra = `,{"key":"` + key + `","value":` + value + `}`
		}
		return `{"attributes":[
			{"key":"event.name","value":{"stringValue":"api_request"}},
			{"key":"event.timestamp","value":{"stringValue":"2026-11-23T10:00:00Z"}},
			{"key":"session.id","value":{"stringValue":"fixture"}},
			{"key":"request_id","value":{"stringValue":"` + id + `"}}` + extra + `]}`
	}
	records := []string{
		makeRecord("req_first", "input_tokens", `{"intValue":"8"}`),
		`{"attributes":{}}`,
		makeRecord("req_bad_count", "input_tokens", `{"intValue":"unknown"}`),
		makeRecord("req_bad_attempt", "attempt", `{"intValue":"9223372036854775808"}`),
		makeRecord("req_bad_double", "attempt", `{"doubleValue":9.223372036854776e18}`),
		makeRecord("req_bad_duration", "duration_ms", `{"intValue":9223372036854775808}`),
		makeRecord("req_bad_value", "output_tokens", `[]`),
		makeRecord("req_max_attempt", "attempt", `{"intValue":"9223372036854775807"}`),
	}
	payload := `{"resourceLogs":[{"resource":{"attributes":[
		{"key":"service.name","value":{"stringValue":"claude-code"}}]},
		"scopeLogs":[{"logRecords":[` + strings.Join(records, ",") + `]}]}]}`
	_, dir := statsTestDirectory(t)
	ctx := context.Background()
	h := statsOTelHandler(statsFixtureToken, writeStatsOTel(ctx, dir, func(msg string) { t.Error(msg) }, new(sync.Once)))
	req := httptest.NewRequest(http.MethodPost, "/v1/logs", strings.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+statsFixtureToken)
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	h.ServeHTTP(response, req)
	rows, err := readStatsLedger(ctx, dir, statsOTel, statsFixtureTime.Add(-time.Minute), statsFixtureTime, nil)
	if response.Code != http.StatusOK || err != nil || len(rows) != 2 ||
		rows[0].ID != "req_first" || rows[0].Input != 8 || rows[1].ID != "req_max_attempt" || rows[1].Attempt != 1<<63-1 {
		t.Fatalf("mixed batch status=%d, rows=%+v, err=%v", response.Code, rows, err)
	}
}

func TestStatsOTelMonthlyLimit(t *testing.T) {
	home, dir := statsTestDirectory(t)
	ctx := context.Background()
	month := statsMonthName(statsOTel, statsFixtureTime)
	name := path.Join(home, proto.StatsDir, month)
	archive := statsGzip(t, []byte("{}\n"))
	if err := os.WriteFile(name+".gz", archive, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, nil, 0600); err != nil {
		t.Fatal(err)
	}
	size := int64(statsOTelMonthLimit - len(archive))
	if err := os.Truncate(name, size); err != nil {
		t.Fatal(err)
	}
	lastMonth := statsFixtureTime.AddDate(0, -1, 0)
	rows := []proto.StatsLedgerLine{
		statsTestRow(proto.AgentClaude, "req_fixture", "fixture", statsFixtureTime, 1),
		statsTestRow(proto.AgentClaude, "req_previous_month", "fixture", lastMonth, 1),
	}
	if err := appendStatsLedger(ctx, dir, statsOTel, rows); !errors.Is(err, errStatsOTelMonthLimit) {
		t.Fatalf("cross-month over-limit batch: %v", err)
	}
	if _, err := os.Stat(path.Join(home, proto.StatsDir, statsMonthName(statsOTel, lastMonth))); !os.IsNotExist(err) {
		t.Fatalf("over-limit batch opened the other month for writing: %v", err)
	}
	logs := 0
	h := statsOTelHandler(statsFixtureToken, writeStatsOTel(ctx, dir, func(string) { logs++ }, new(sync.Once)))
	payload := statsOTelPayload(t)
	for range 2 {
		req := httptest.NewRequest(http.MethodPost, "/v1/logs", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+statsFixtureToken)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		h.ServeHTTP(response, req)
		if response.Code != http.StatusOK || response.Body.String() != "{}" {
			t.Fatalf("over-limit batch got HTTP %d", response.Code)
		}
	}
	info, err := os.Stat(name)
	if logs != 1 || err != nil || info.Size() != size {
		t.Fatalf("over-limit batch logs=%d, size changed or stat failed: %v", logs, err)
	}
}

func TestStatsOTelListenerLimit(t *testing.T) {
	tcp, err := listenLoopback(0)
	if err != nil {
		t.Fatal(err)
	}
	listener := &statsOTelListener{Listener: tcp, open: make(chan struct{}, statsOTelMaxConnections), closed: make(chan struct{})}
	defer listener.Close()
	dial := func() {
		t.Helper()
		conn, err := net.DialTimeout("tcp", tcp.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
	}
	for range statsOTelMaxConnections {
		dial()
	}
	var accepted []net.Conn
	for range statsOTelMaxConnections {
		conn, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		accepted = append(accepted, conn)
		t.Cleanup(func() { conn.Close() })
	}
	dial()
	accept := func() <-chan error {
		done := make(chan error, 1)
		go func() {
			conn, err := listener.Accept()
			if conn != nil {
				conn.Close()
			}
			done <- err
		}()
		return done
	}
	next := accept()
	select {
	case err := <-next:
		t.Fatalf("accepted over the connection limit: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	accepted[0].Close()
	accepted[0].Close()
	select {
	case err := <-next:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("queued connection did not get the freed slot")
	}
	dial()
	replacement, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	blocked := accept()
	listener.Close()
	select {
	case err := <-blocked:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("closed listener: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("closing the listener did not wake Accept")
	}
}

func TestStatsOTelReceiverLifecycle(t *testing.T) {
	home, dir := statsTestDirectory(t)
	listener, err := listenLoopback(0)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	if port == 43190 {
		t.Skip("avoiding reserved test port")
	}
	state := &atomic.Pointer[proto.StatsHelloOTel]{}
	s := &serveState{cli: &cli{env: statsTestEnv(home)}}
	r := &statsOTelReceiver{serve: s, dir: dir, state: state}
	defer r.stop()
	name := path.Base(proto.StatsOTelFile)
	config := proto.StatsOTelConfig{Port: port, Token: statsFixtureToken}
	if err := config.Validate(); err != nil {
		t.Fatal("synthetic receiver config is invalid")
	}
	if err := dir.writeJSON(name, config); err != nil {
		t.Fatal(err)
	}
	r.refresh()
	if got := state.Load(); got == nil || got.Listening || got.Port != port || r.retryC == nil {
		t.Fatalf("busy port state=%+v", got)
	}
	r.start()
	logs, err := os.ReadFile(path.Join(home, ".phroura/logs/serve.log"))
	if err != nil || bytes.Count(logs, []byte("could not bind")) != 1 || bytes.Contains(logs, []byte(statsFixtureToken)) {
		t.Fatal("busy port must produce one token-free diagnostic")
	}
	listener.Close()
	r.stopRetry()
	r.start()
	if got := state.Load(); got == nil || !got.Listening || r.pulseC == nil {
		t.Fatalf("listening state=%+v", got)
	}
	if err := os.Remove(path.Join(home, proto.StatsOTelFile)); err != nil {
		t.Fatal(err)
	}
	r.refresh()
	if state.Load() != nil || r.pulseC != nil {
		t.Fatal("receiver stayed configured after file removal")
	}
	b, err := os.ReadFile(path.Join(home, proto.StatsDir, "receiver-2026-11.jsonl"))
	if err != nil || bytes.Count(b, []byte(`"up":true`)) != 1 || bytes.Count(b, []byte(`"up":false`)) != 1 {
		t.Fatalf("coverage lifecycle err=%v", err)
	}
}

func TestStatsOTelReceiverStopsWhileLedgerLocked(t *testing.T) {
	home, dir := statsTestDirectory(t)
	port, err := setupOTelFreePort()
	if err != nil {
		t.Fatal(err)
	}
	state := &atomic.Pointer[proto.StatsHelloOTel]{}
	s := &serveState{cli: &cli{env: statsTestEnv(home)}}
	r := &statsOTelReceiver{serve: s, dir: dir, state: state,
		config: proto.StatsOTelConfig{Port: port, Token: statsFixtureToken}}
	r.start()
	if !state.Load().Listening {
		r.stop()
		t.Fatal("test receiver did not listen")
	}
	addr := r.listener.Addr().String()
	idle, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		r.stop()
		t.Fatal(err)
	}
	defer idle.Close()
	if err := idle.SetDeadline(time.Now().Add(3 * statsOTelCoverageTimeout)); err != nil {
		r.stop()
		t.Fatal(err)
	}
	_, err = fmt.Fprintf(idle, "POST /v1/logs HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nAuthorization: Bearer %s\r\nContent-Length: 2\r\n\r\n{}", addr, statsFixtureToken)
	if err != nil {
		r.stop()
		t.Fatal(err)
	}
	reader := bufio.NewReader(idle)
	response, err := http.ReadResponse(reader, nil)
	if err != nil || response.StatusCode != http.StatusOK {
		r.stop()
		t.Fatalf("could not establish old keep-alive connection: %v", err)
	}
	_, err = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if err != nil {
		r.stop()
		t.Fatal(err)
	}
	held, release, released := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(released)
		if err := dir.locked(context.Background(), func() error {
			close(held)
			<-release
			return nil
		}); err != nil {
			t.Error(err)
		}
	}()
	var done chan struct{}
	t.Cleanup(func() {
		close(release)
		<-released
		if done != nil {
			<-done
		} else {
			r.stop()
		}
	})
	select {
	case <-held:
	case <-time.After(time.Second):
		t.Fatal("test could not hold the ledger lock")
	}
	// A handed-off batch cannot append while the lock is held.
	writes := r.writes
	row := statsTestRow(proto.AgentClaude, "req_locked", "fixture", statsFixtureTime, 1)
	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		writes.append([]proto.StatsLedgerLine{row})
	}()
	done = make(chan struct{})
	go func() {
		defer close(done)
		r.stop()
	}()
	deadline := time.Now().Add(statsOTelCoverageTimeout / 2)
	for {
		conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if err != nil {
			break
		}
		conn.Close()
		if time.Now().After(deadline) {
			t.Fatal("listener stayed open while waiting for the coverage lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := idle.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("old keep-alive connection stayed open: %v", err)
	}
	select {
	case <-writeDone:
	case <-time.After(2 * statsOTelCoverageTimeout):
		t.Fatal("pending write kept waiting for the ledger lock")
	}
	select {
	case <-done:
	case <-time.After(2 * statsOTelCoverageTimeout):
		t.Fatal("receiver stopped only after the ledger lock was released")
	}
	logs, err := os.ReadFile(path.Join(home, ".phroura/logs/serve.log"))
	if err != nil || bytes.Count(logs, []byte("could not write offline coverage")) != 1 {
		t.Fatalf("offline coverage failure should be logged once: %v", err)
	}
}

func TestStatsOTelConfigSizeMatchesSetup(t *testing.T) {
	home, dir := statsTestDirectory(t)
	listener, err := listenLoopback(0)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	state := &atomic.Pointer[proto.StatsHelloOTel]{}
	s := &serveState{cli: &cli{env: statsTestEnv(home)}}
	receiver := &statsOTelReceiver{serve: s, dir: dir, state: state}
	defer receiver.stop()
	config := proto.StatsOTelConfig{Port: listener.Addr().(*net.TCPAddr).Port, Token: statsFixtureToken}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{5 << 10, statsOTelConfigLimit, statsOTelConfigLimit + 1} {
		name := path.Base(proto.StatsOTelFile)
		if err := dir.atomic(name, append(bytes.Clone(data), bytes.Repeat([]byte{' '}, size-len(data))...)); err != nil {
			t.Fatal(err)
		}
		receiver.refresh()
		setupConfig, err := setupOTelConfig(home, false)
		if size <= statsOTelConfigLimit {
			if err != nil || setupConfig != config || state.Load() == nil || state.Load().Port != config.Port {
				t.Fatalf("size %d should be accepted by setup and receiver", size)
			}
		} else if err == nil || state.Load() != nil {
			t.Fatalf("size %d should be rejected by setup and receiver", size)
		}
	}
}
