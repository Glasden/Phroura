package helper

import (
	"context"
	"errors"
	"net"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestChatSearchAdapterFixtures(t *testing.T) {
	for _, tc := range []struct {
		agent, relative, fixture, query, kind string
	}{
		{proto.AgentClaude, "projects/p/chat.jsonl", "chat/claude-turn.jsonl", "updated successfully", proto.ChatKindToolResult},
		{proto.AgentCodex, "sessions/2026/11/09/rollout-test.jsonl", "chat/codex-paginated.jsonl", "commentary before tool", proto.ChatKindText},
		{proto.AgentAgy, "antigravity-cli/brain/123e4567-e89b-12d3-a456-426614174000/.system_generated/logs/transcript_full.jsonl", "agy/afterclear.jsonl", "OK-AFTER-CLEAR", proto.ChatKindText},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			raw, err := os.ReadFile(path.Join("testdata", tc.fixture))
			if err != nil {
				t.Fatal(err)
			}
			name := path.Join(t.TempDir(), tc.relative)
			writeTestFile(t, name, string(raw))
			peer := newServePeer(t, testMethodEnv(t))
			peer.hello(t)
			sub := proto.ChatSubscribeParams{SubscriptionID: "cs_fixture", Agent: tc.agent, Path: name}
			if err := peer.call(proto.MethodChatSubscribe, sub, nil); err != nil {
				t.Fatal(err)
			}
			reset := chatEvent(t, peer)
			p := proto.ChatSearchParams{SubscriptionID: sub.SubscriptionID, Text: tc.query, Scope: proto.ChatSearchAll}
			var result proto.ChatSearchResult
			if err := peer.call(proto.MethodChatSearch, p, &result); err != nil || result.End != reset.End || result.Start != 0 ||
				!slices.ContainsFunc(result.Hits, func(h proto.ChatSearchHit) bool {
					return h.Kind == tc.kind && strings.EqualFold(h.Match, tc.query) && h.At != "" &&
						slices.ContainsFunc(reset.Rows, func(row proto.ChatRow) bool {
							return row.Offset == h.Offset && row.Index == h.Index && row.Kind == h.Kind
						})
				}) {
				t.Fatalf("search result %+v, err %v", result, err)
			}
		})
	}
}

func TestChatSearchScopeExcerptAndPaging(t *testing.T) {
	old := chatUserLine(strings.Repeat("界", 45) + " \n\t" + "nEeDlE  \n\u00a0" + strings.Repeat("好", 85))
	group := `{"type":"assistant","thinkingDurationMs":80,"message":{"content":[{"type":"text","text":"needle needle"},{"type":"thinking","thinking":"needle"},{"type":"tool_use","id":"call","name":"Bash","input":{"description":"title NEEDLE","command":"summary needle"}},{"type":"text","text":"last needle"}]}}` + "\n"
	resultLine := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call","content":"result needle"}]}}` + "\n"
	notice := `{"type":"system","subtype":"informational","content":"notice needle"}` + "\n"
	name := chatTestFile(t, old+group+resultLine+notice+strings.TrimSuffix(chatUserLine("incomplete needle"), "\n"))
	peer := newServePeer(t, testMethodEnv(t))
	peer.hello(t)
	reset := chatSubscribeTest(t, peer, name, 20)
	p := proto.ChatSearchParams{SubscriptionID: "cs_test", Text: "needle"}
	query := func() proto.ChatSearchResult {
		t.Helper()
		var result proto.ChatSearchResult
		if err := peer.call(proto.MethodChatSearch, p, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	got := query()
	if got.Start != 0 || got.End != reset.End || len(got.Hits) != 4 {
		t.Fatalf("conversation search = %+v", got)
	}
	for i, want := range []int{3, 1, 0} {
		if h := got.Hits[i]; h.Index != want || h.Offset != int64(len(old)) || h.Kind != proto.ChatKindText {
			t.Fatalf("group hit %d = %+v", i, h)
		}
	}
	h := got.Hits[3]
	if h.Offset != 0 || h.Match != "nEeDlE" || h.Before != "…"+strings.Repeat("界", 37)+" " || h.After != " "+strings.Repeat("好", 76)+"…" {
		t.Fatalf("excerpt = %+v", h)
	}
	p.Scope = proto.ChatSearchAll
	p.MaxHits = 3
	got = query()
	groupEnd := int64(len(old + group))
	if got.Start != groupEnd || len(got.Hits) != 1 || got.Hits[0].Kind != proto.ChatKindToolResult || got.Hits[0].Tool != "" {
		t.Fatalf("whole-record limit = %+v", got)
	}
	p.Before = &got.Start
	got = query()
	if got.Start != int64(len(old)) || got.End != groupEnd || len(got.Hits) != 3 {
		t.Fatalf("oversized first record = %+v", got)
	}
	if h := got.Hits[1]; h.Tool != "Bash" || h.Kind != proto.ChatKindToolUse || h.Before != "title " || h.Match != "NEEDLE" {
		t.Fatalf("tool field order = %+v", h)
	}
	p.Before = &got.Start
	got = query()
	if got.Start != 0 || got.End != int64(len(old)) || len(got.Hits) != 1 {
		t.Fatalf("last page = %+v", got)
	}
	p.Before = &got.Start
	if got := query(); got.Start != 0 || got.End != 0 || got.Hits == nil || len(got.Hits) != 0 {
		t.Fatalf("zero position = %+v", got)
	}
	for _, bad := range []int64{1, reset.End + 1, reset.End + 1024} {
		p.Before = &bad
		requireCode(t, peer.call(proto.MethodChatSearch, p, nil), proto.CodeInvalidParams)
	}
}

func TestChatSearchPrefilterAndLimitedRows(t *testing.T) {
	claudeText := func(text string) string {
		return sessionJSON(t, map[string]any{
			"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}},
		})
	}
	for _, tc := range []struct {
		reader chatReader
		raw    string
		query  string
		match  string
	}{
		{claudeAgent{}, claudeText(`MiXeD"Query\path<end`), `mixed"query\path<end`, `MiXeD"Query\path<end`},
		{claudeAgent{}, claudeText("before With  Space after"), "with  space", "With Space"},
		{claudeAgent{}, claudeText("before With Space after"), "with  space", ""},
		{claudeAgent{}, claudeText("一段中文"), "段中", "段中"},
		{claudeAgent{}, claudeText("MiXeD"), "mixed", "MiXeD"},
		{claudeAgent{}, claudeText("Kelvin ſign"), "kelvin sign", "Kelvin ſign"},
		{claudeAgent{}, claudeText("first second"), "first\u00a0second", ""},
		{claudeAgent{}, claudeText("first\u00a0second"), "first\u00a0second", "first second"},
		{claudeAgent{}, `{"type":"assistant","message":{"content":[{"type":"text","text":"\u6bb5\u4e2d"}]}}` + "\n", "段中", "段中"},
		{claudeAgent{}, `{"type":"assistant","message":{"content":[{"type":"text","text":"A\/B"}]}}` + "\n", "a/b", "A/B"},
		{claudeAgent{}, `{"type":"user","message":{"content":[{"type":"text","text":"joined"},{"type":"text","text":"query"}]}}` + "\n", "joinedquery", "joinedquery"},
		{claudeAgent{}, `{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"image"}]}]}}` + "\n", "[image]", "[image]"},
		{codexAgent{}, `{"type":"response_item","payload":{"type":"function_call","call_id":"c","name":"exec_command","arguments":"{\"cmd\":\"\\u006dixed\"}"}}` + "\n", "mixed", "mixed"},
		{codexAgent{}, `{"type":"event_msg","payload":{"type":"agent_message","message":"\u006dixed"}}` + "\n", "mixed", "mixed"},
		{codexAgent{}, `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"joined"},{"type":"Text","text":"query"}]}}}` + "\n", "joinedquery", "joinedquery"},
		{agyAgent{}, `{"type":"PLANNER_RESPONSE","content":"\u4e2d\u6587"}` + "\n", "中文", "中文"},
		{agyAgent{}, `{"type":"PLANNER_RESPONSE","TOOL_CALLſ":[{"name":"tool","args":{"query":"value"}}]}` + "\n", "query: value", "query: value"},
		{claudeAgent{}, claudeText(strings.Repeat("x", proto.MaxChatTextBytes) + "hiddenneedle"), "hiddenneedle", ""},
		{claudeAgent{}, claudeText(strings.Repeat("<", 100<<10) + "hiddenneedle"), "hiddenneedle", ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			f := openSearchTestFile(t, tc.raw)
			s := newTranscriptSearch(f, tc.reader, tc.query, proto.ChatSearchAll)
			got, err := s.transcript(context.Background(), int64(len(tc.raw)), 5, 0, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			if tc.match == "" {
				if len(got.Hits) != 0 {
					t.Fatalf("unexpected hits: %d", len(got.Hits))
				}
			} else if len(got.Hits) != 1 || got.Hits[0].Match != tc.match {
				t.Fatalf("hits = %+v, want %q", got.Hits, tc.match)
			}
		})
	}
}

func TestChatSearchScanBudgets(t *testing.T) {
	line := chatUserLine("six")
	data := strings.Repeat(line, 4)
	for _, kind := range []string{"bytes", "time"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := sessionTestState(t)
			file := openSearchTestFile(t, data)
			installSearchTestChat(s, file, claudeAgent{})
			if kind == "bytes" {
				s.chatSearchLimits.bytes = int64(len(line) + 1)
			} else {
				s.chatSearchLimits.time = time.Millisecond
				var calls int
				s.chatSearchLimits.now = func() time.Time {
					calls++
					if calls == 3 {
						return sessionTestTime.Add(time.Millisecond)
					}
					return sessionTestTime
				}
			}
			peer := newSearchTestPeer(t, s)
			p := proto.ChatSearchParams{SubscriptionID: "cs_search", Text: "not present"}
			var got proto.ChatSearchResult
			if err := peer.call(proto.MethodChatSearch, p, &got); err != nil || got.End != int64(len(data)) ||
				got.Start != int64(3*len(line)) || got.Hits == nil || len(got.Hits) != 0 {
				t.Fatalf("first search = %+v, err %v", got, err)
			}
			p.Before = &got.Start
			if err := peer.call(proto.MethodChatSearch, p, &got); err != nil || got.End != int64(3*len(line)) || got.Start >= got.End {
				t.Fatalf("next search = %+v, err %v", got, err)
			}
		})
	}
}

func TestChatSearchMissingAndUnsupported(t *testing.T) {
	s, _ := sessionTestState(t)
	c := installSearchTestChat(s, nil, claudeAgent{})
	s.chats["cs_pi"] = &chatSubscription{reader: piAgent{}}
	s.chats["cs_open"] = &chatSubscription{openCode: &openCodeChat{}}
	peer := newSearchTestPeer(t, s)
	p := proto.ChatSearchParams{SubscriptionID: "cs_search", Text: "query"}
	var result proto.ChatSearchResult
	if err := peer.call(proto.MethodChatSearch, p, &result); err != nil || result.Start != 0 || result.End != 0 || result.Hits == nil || len(result.Hits) != 0 {
		t.Fatal(result, err)
	}
	var next proto.ChatHistoryResult
	zero := int64(0)
	if err := peer.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: p.SubscriptionID, After: &zero}, &next); err != nil ||
		next.End == nil || *next.End != 0 || next.Rows == nil || len(next.Rows) != 0 {
		t.Fatal(next, err)
	}
	for _, id := range []string{"cs_pi", "cs_open"} {
		p.SubscriptionID = id
		requireCode(t, peer.call(proto.MethodChatSearch, p, nil), proto.CodeUnsupported)
		requireCode(t, peer.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: id, After: &zero}, nil), proto.CodeUnsupported)
	}
	close(c.closed)
	p.SubscriptionID = "cs_search"
	requireCode(t, peer.call(proto.MethodChatSearch, p, nil), proto.CodeNotFound)
	p.SubscriptionID = "cs_unknown"
	requireCode(t, peer.call(proto.MethodChatSearch, p, nil), proto.CodeNotFound)
}

func TestChatSearchCancelAndDeferredReplies(t *testing.T) {
	for _, cancelBy := range []string{"chat", "unsubscribe", "sessions"} {
		t.Run(cancelBy, func(t *testing.T) {
			s, _ := sessionTestState(t)
			installSearchTestChat(s, openSearchTestFile(t, chatUserLine("needle")), claudeAgent{})
			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			var calls atomic.Int32
			s.chatSearchLimits.now = func() time.Time {
				if calls.Add(1) == 1 {
					close(started)
					<-release
				}
				return sessionTestTime
			}
			peer := newSearchTestPeer(t, s)
			defer once.Do(func() { close(release) })
			method := proto.MethodChatSearch
			var params any = proto.ChatSearchParams{SubscriptionID: "cs_search", Text: "needle"}
			if cancelBy == "sessions" {
				method = proto.MethodSessionsSearch
				params = proto.SessionsSearchParams{Text: "needle"}
			}
			answer := make(chan error, 1)
			go func() { answer <- peer.call(method, params, nil) }()
			select {
			case <-started:
			case <-peer.ctx.Done():
				t.Fatal("search did not start")
			}
			if err := peer.call(proto.MethodLaunchGet, nil, nil); err != nil {
				t.Fatalf("later request could not complete: %v", err)
			}
			select {
			case err := <-answer:
				t.Fatalf("search returned before release: %v", err)
			default:
			}
			if cancelBy == "unsubscribe" {
				if err := peer.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_search"}, nil); err != nil {
					t.Fatal(err)
				}
			} else if err := peer.call(method, params, nil); err != nil {
				t.Fatal(err)
			}
			once.Do(func() { close(release) })
			select {
			case err := <-answer:
				requireCode(t, err, proto.CodeCancelled)
			case <-peer.ctx.Done():
				t.Fatal("cancelled search did not reply")
			}
		})
	}
}

func TestChatSearchConnectionClose(t *testing.T) {
	s, _ := sessionTestState(t)
	installSearchTestChat(s, openSearchTestFile(t, chatUserLine("needle")), claudeAgent{})
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s.chatSearchLimits.now = sync.OnceValue(func() time.Time {
		close(started)
		<-release
		return sessionTestTime
	})
	peer := newSearchTestPeer(t, s)
	defer once.Do(func() { close(release) })
	answer := make(chan error, 1)
	go func() {
		answer <- peer.call(proto.MethodChatSearch, proto.ChatSearchParams{SubscriptionID: "cs_search", Text: "needle"}, nil)
	}()
	select {
	case <-started:
	case <-peer.ctx.Done():
		t.Fatal("search did not start")
	}
	peer.conn.Close()
	once.Do(func() { close(release) })
	select {
	case err := <-answer:
		if !errors.Is(err, proto.ErrClosed) {
			t.Fatal(err)
		}
	case <-peer.ctx.Done():
		t.Fatal("closed search call did not return")
	}
	done := make(chan struct{})
	go func() { s.workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-peer.ctx.Done():
		t.Fatal("search worker remained active after disconnect")
	}
}

func newSearchTestPeer(t *testing.T, state *serveState) *servePeer {
	t.Helper()
	server, client := net.Pipe()
	serveConn := proto.NewConn(server, proto.ConnOptions{Handler: state.handle})
	conn := proto.NewConn(client, proto.ConnOptions{})
	serveDone, clientDone := make(chan struct{}), make(chan struct{})
	go func() { serveConn.Run(); close(serveDone) }()
	go func() { conn.Run(); close(clientDone) }()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	t.Cleanup(func() {
		cancel()
		conn.Close()
		<-clientDone
		<-serveDone
		state.mu.Lock()
		state.closed = true
		state.mu.Unlock()
		state.workers.Wait()
	})
	return &servePeer{conn: conn, ctx: ctx}
}

func openSearchTestFile(t *testing.T, data string) *os.File {
	t.Helper()
	name := path.Join(t.TempDir(), "transcript.jsonl")
	writeTestFile(t, name, data)
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func installSearchTestChat(s *serveState, f *os.File, reader chatReader) *chatSubscription {
	c := &chatSubscription{reader: reader, file: f, closed: make(chan struct{}), done: make(chan struct{})}
	c.cancel = func() {
		close(c.closed)
		close(c.done)
	}
	s.chats = map[string]*chatSubscription{"cs_search": c}
	return c
}

func TestChatHistoryAfterPages(t *testing.T) {
	first := chatUserLine("first")
	hidden := `{"type":"mode","padding":"` + strings.Repeat("x", 1<<20) + `"}` + "\n"
	middle := `{"type":"assistant","message":{"content":[{"type":"text","text":"second"},{"type":"text","text":"third"}]}}` + "\n"
	last := chatUserLine("fourth")
	incomplete := strings.TrimSuffix(chatUserLine("not yet"), "\n")
	file := chatTestFile(t, first+strings.Repeat(hidden, 8)+middle+last+incomplete)
	peer := newServePeer(t, testMethodEnv(t))
	peer.hello(t)
	tail := chatSubscribeTest(t, peer, file, 10)
	ctx := peer.ctx

	call := func(start int64) proto.ChatHistoryResult {
		t.Helper()
		p := proto.ChatHistoryParams{SubscriptionID: "cs_test", After: &start, MaxRows: 1}
		var result proto.ChatHistoryResult
		if err := peer.conn.Call(ctx, proto.MethodChatHistory, p, &result); err != nil || result.Start != start || result.End == nil || result.Rows == nil {
			t.Fatalf("forward from %d = %+v, %v", start, result, err)
		}
		return result
	}
	midOffset := int64(len(first) + 8*len(hidden))
	var backward proto.ChatHistoryResult
	if err := peer.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: int64(len(first))}, &backward); err != nil ||
		backward.Start != 0 || backward.End != nil || len(backward.Rows) != 1 {
		t.Fatal(backward, err)
	}
	foundFirst := call(0)
	if *foundFirst.End != int64(len(first)) || !reflect.DeepEqual(foundFirst.Rows, backward.Rows) {
		t.Fatal(foundFirst)
	}
	empty := call(*foundFirst.End)
	if *empty.End != midOffset || len(empty.Rows) != 0 {
		t.Fatalf("empty advancing page = %+v", empty)
	}
	page := call(*empty.End)
	if len(page.Rows) != 2 || page.Rows[0].Index != 0 || page.Rows[1].Index != 1 || *page.End != midOffset+int64(len(middle)) {
		t.Fatalf("whole record = %+v", page)
	}
	lastPage := call(*page.End)
	if *lastPage.End != tail.End || len(lastPage.Rows) != 1 {
		t.Fatal(lastPage)
	}
	joined := append(append(backward.Rows, page.Rows...), lastPage.Rows...)
	if len(joined) != 4 || len(tail.Rows) != 3 || !reflect.DeepEqual(joined[1:], tail.Rows) {
		t.Fatalf("joined pages = %+v, subscription tail = %+v", joined, tail.Rows)
	}
	if atEnd := call(tail.End); *atEnd.End != atEnd.Start || len(atEnd.Rows) != 0 {
		t.Fatal(atEnd)
	}
	for _, invalid := range []int64{1, tail.End + 1, tail.End + int64(len(incomplete))} {
		requireCode(t, peer.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", After: &invalid}, nil), proto.CodeInvalidParams)
	}
	requireCode(t, peer.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", After: &tail.End, Before: 1}, nil), proto.CodeInvalidParams)
}

func TestChatHistoryAfterPayloadLimit(t *testing.T) {
	line := chatUserLine(strings.Repeat("x", proto.MaxChatTextBytes))
	data := strings.Repeat(line, 3)
	file := openSearchTestFile(t, data)
	read := func(start int64) proto.ChatHistoryResult {
		t.Helper()
		page, err := chatHistoryForward(context.Background(), file, claudeAgent{}, start, int64(len(data)), 10)
		if err != nil || page.End == nil || chatRowsSize(page.Rows) > proto.MaxChatRowsBytes {
			t.Fatalf("invalid page at %d: end %v, rows %d, error %v", start, page.End, len(page.Rows), err)
		}
		return page
	}
	first := read(0)
	if *first.End != int64(2*len(line)) || len(first.Rows) != 2 {
		t.Fatalf("first end %d, rows %d", *first.End, len(first.Rows))
	}
	last := read(*first.End)
	if *last.End != int64(len(data)) || len(last.Rows) != 1 || last.Rows[0].Offset != *first.End {
		t.Fatalf("last end %d, rows %d", *last.End, len(last.Rows))
	}
}
