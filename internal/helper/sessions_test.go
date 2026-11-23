package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

var sessionTestTime = time.Date(2026, 10, 30, 8, 0, 0, 0, time.UTC)

func sessionJSON(t *testing.T, value any) string {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func sessionFile(t *testing.T, name, data string, mtime time.Time) {
	t.Helper()
	writeTestFile(t, name, data)
	if err := os.Chtimes(name, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func sessionTestState(t *testing.T) (*serveState, string) {
	t.Helper()
	e := testMethodEnv(t)
	return &serveState{cli: &cli{env: e}}, e.getenv("HOME")
}

func claudeFixture(t *testing.T, cwd string, timestamp time.Time) string {
	t.Helper()
	return sessionJSON(t, map[string]any{"type": "user", "cwd": cwd, "timestamp": sessionStamp(timestamp), "message": map[string]any{"content": "first prompt"}})
}

func codexFixture(t *testing.T, id string, fields map[string]any) string {
	t.Helper()
	payload := map[string]any{"id": id, "cwd": "/srv/project", "timestamp": sessionStamp(sessionTestTime), "source": "cli"}
	for key, value := range fields {
		payload[key] = value
	}
	return sessionJSON(t, map[string]any{"type": "session_meta", "payload": payload})
}

func listSessionAgent(s *serveState, agent, root string, limit int, since string) []proto.AgentSession {
	return s.sessionsList(context.Background(), proto.SessionsListParams{
		Agents: []string{agent}, Roots: map[string][]string{agent: {root}}, Limit: limit, Since: since,
	}).Sessions
}

func TestSessionsClaude(t *testing.T) {
	for _, tc := range []struct {
		name, body, title string
	}{
		{"last ai title", `{"type":"summary","summary":"summary"}` + "\n" + `{"type":"ai-title","aiTitle":"old"}` + "\n" + `{"type":"ai-title","aiTitle":"  final\n\t title\u0001  "}`, "final title"},
		{"summary", `{"type":"summary","summary":"Summary title"}`, "Summary title"},
		{"user string", "", "first prompt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, home := sessionTestState(t)
			root := path.Join(home, ".claude")
			name := path.Join(root, "projects/project/test-id.jsonl")
			data := "broken line\n" + claudeFixture(t, "/srv/project", sessionTestTime) + tc.body + "\n"
			data += sessionJSON(t, map[string]any{"type": "assistant", "cwd": "/other", "timestamp": sessionStamp(sessionTestTime.Add(2 * time.Hour))})
			// Last in file wins, rather than greatest timestamp.
			data += sessionJSON(t, map[string]any{"type": "assistant", "timestamp": sessionStamp(sessionTestTime.Add(time.Hour))})
			data += "{broken}\n"
			sessionFile(t, name, data, sessionTestTime.Add(3*time.Hour))
			got := listSessionAgent(s, proto.AgentClaude, root, 0, "")
			want := proto.AgentSession{Agent: "claude", ID: "test-id", CWD: "/srv/project", Title: tc.title, StartedAt: sessionStamp(sessionTestTime), UpdatedAt: sessionStamp(sessionTestTime.Add(time.Hour)), Root: root, TranscriptPath: name}
			if len(got) != 1 || got[0] != want {
				t.Fatalf("unexpected Claude metadata: count=%d", len(got))
			}
		})
	}
}

func TestSessionsClaudeUserFallback(t *testing.T) {
	for _, content := range []any{
		"  real\n prompt\t" + strings.Repeat("界", 100),
		[]any{map[string]any{"type": "image"}, map[string]any{"type": "text", "text": "  real\n prompt\t" + strings.Repeat("界", 100)}, map[string]any{"type": "text", "text": "ignored second block"}},
	} {
		s, home := sessionTestState(t)
		root := path.Join(home, "claude")
		data := `{"type":"file-history-snapshot","snapshot":{}}` + "\n"
		data += `{"type":"user","cwd":"/srv/project","isMeta":true,"message":{"content":"skip meta"}}` + "\n"
		data += `{"type":"user","isSidechain":true,"message":{"content":"skip sidechain"}}` + "\n"
		data += `{"type":"user","message":{"content":"  <command-name>/clear</command-name>"}}` + "\n"
		data += sessionJSON(t, map[string]any{"type": "user", "message": map[string]any{"content": content}})
		data += `{"type":"user","message":{"content":"later"}}` + "\n"
		sessionFile(t, path.Join(root, "projects/p/valid.jsonl"), data, sessionTestTime)
		got := listSessionAgent(s, proto.AgentClaude, root, 0, "")
		wantTitle := proto.SessionTitle("  real\n prompt\t" + strings.Repeat("界", 100))
		if len(got) != 1 || got[0].Title != wantTitle || got[0].StartedAt != sessionStamp(sessionTestTime) || got[0].UpdatedAt != sessionStamp(sessionTestTime) {
			t.Fatal("user fallback or mtime fallback failed")
		}
	}
}

func TestSessionsClaudeSkippedFiles(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "claude")
	valid := claudeFixture(t, "/srv/project", sessionTestTime)
	for name, body := range map[string]string{
		"projects/p/no-cwd.jsonl":                         `{"type":"user","message":{"content":"no cwd"}}`,
		"projects/p/print-mode.jsonl":                     `{"type":"user","entrypoint":"sdk-cli","cwd":"/srv/project","message":{"content":"from claude -p"}}`,
		"projects/p/bad id.jsonl":                         valid,
		"projects/p/-bad.jsonl":                           valid,
		"projects/p/good/subagents/agent-deep.jsonl":      valid,
		"projects/p/also/deeper/other.jsonl":              valid,
		"projects/p/wrong-extension.txt":                  valid,
		"projects/p/valid.jsonl":                          valid,
		"projects/p/directory.jsonl/nested-session.jsonl": valid,
	} {
		sessionFile(t, path.Join(root, name), body, sessionTestTime)
	}
	if err := os.Symlink(path.Join(root, "projects/p/valid.jsonl"), path.Join(root, "projects/p/symlink.jsonl")); err != nil {
		t.Fatal(err)
	}
	got := listSessionAgent(s, proto.AgentClaude, root, 0, "")
	if len(got) != 1 || got[0].ID != "valid" {
		t.Fatal("unexpected record survived filtering")
	}
}

func TestSessionsClaudeWindows(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "claude")
	head := claudeFixture(t, "/srv/project", sessionTestTime)
	// Neither a middle title, when the tail has one, nor malformed middle bytes may
	// affect parsing.
	body := head + strings.Repeat("x", sessionWindow) + "\n" + `{"type":"ai-title","aiTitle":"middle title"}` + "\n" + strings.Repeat("x", 3*sessionWindow) + "\n"
	body += `{"type":"ai-title","aiTitle":"tail title"}` + "\n" + `{"timestamp":"2026-10-30T09:00:00Z"}` + "\n{bad line}\n"
	sessionFile(t, path.Join(root, "projects/p/large.jsonl"), body, sessionTestTime.Add(2*time.Hour))
	// A complete cwd record only beyond what claudeHead reads is not discovered.
	noCWD := strings.Repeat("x", claudeHeadLimit+100) + "\n" + head + strings.Repeat("x", 3*sessionWindow) + "\n"
	sessionFile(t, path.Join(root, "projects/p/middle-cwd.jsonl"), noCWD, sessionTestTime)
	// A truncated head line may look like valid JSON followed by whitespace.
	truncated := "{}\n" + `{"cwd":"/wrong"}` + strings.Repeat(" ", 3*sessionWindow) + "invalid suffix\n"
	sessionFile(t, path.Join(root, "projects/p/truncated-head.jsonl"), truncated, sessionTestTime)
	got := listSessionAgent(s, proto.AgentClaude, root, 0, "")
	if len(got) != 1 || got[0].Title != "tail title" || got[0].UpdatedAt != "2026-10-30T09:00:00Z" || got[0].StartedAt != sessionStamp(sessionTestTime) {
		t.Fatal("head/tail parsing failed")
	}
	// With no timestamp in the tail, mtime wins over the head's timestamp.
	body = head + strings.Repeat("x", 4*sessionWindow) + "\n" + `{"type":"summary","summary":"tail summary"}` + "\n"
	sessionFile(t, path.Join(root, "projects/p/large.jsonl"), body, sessionTestTime.Add(3*time.Hour))
	got = listSessionAgent(s, proto.AgentClaude, root, 0, "")
	if len(got) != 1 || got[0].Title != "tail summary" || got[0].UpdatedAt != sessionStamp(sessionTestTime.Add(3*time.Hour)) {
		t.Fatal("tail mtime fallback failed")
	}
}

// TestSessionsClaudeHeadTitle: with no title in the tail, as within a long turn, the
// title comes from the transcript's start, and so does a first prompt longer than the
// head, as one with a pasted image is; the user's /rename comes before Claude's title.
func TestSessionsClaudeHeadTitle(t *testing.T) {
	image := map[string]any{"type": "image", "source": map[string]any{"type": "base64", "data": strings.Repeat("A", 2*sessionWindow)}}
	prompt := sessionJSON(t, map[string]any{"type": "user", "cwd": "/srv/project", "timestamp": sessionStamp(sessionTestTime),
		"message": map[string]any{"content": []any{map[string]any{"type": "text", "text": "[Image #1] fix the quota"}, image}}})
	filler := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(sessionJSON(t, map[string]any{"type": "assistant", "message": map[string]any{"content": strings.Repeat("z", sessionWindow/2)}}))
		}
		return b.String()
	}
	tail := sessionJSON(t, map[string]any{"type": "assistant", "timestamp": sessionStamp(sessionTestTime.Add(time.Hour))})
	for _, tc := range []struct{ name, body, title string }{
		{"title after a long prompt", prompt + `{"type":"ai-title","aiTitle":"Quota slots"}` + "\n" + filler(6) + tail, "Quota slots"},
		{"long prompt only", prompt + filler(6) + tail, "[Image #1] fix the quota"},
		{"rename first", prompt + `{"type":"ai-title","aiTitle":"Quota slots"}` + "\n" + `{"type":"custom-title","customTitle":"mine"}` + "\n" + filler(6) + tail, "mine"},
		{"rename in the tail", prompt + `{"type":"ai-title","aiTitle":"old"}` + "\n" + filler(6) + `{"type":"ai-title","aiTitle":"Quota slots"}` + "\n" + `{"type":"custom-title","customTitle":"mine"}` + "\n" + tail, "mine"},
		{"tail title over the head's", prompt + `{"type":"ai-title","aiTitle":"old"}` + "\n" + filler(6) + `{"type":"ai-title","aiTitle":"Quota slots"}` + "\n" + tail, "Quota slots"},
		{"beyond the limit", prompt + filler(2*claudeHeadLimit/sessionWindow+2) + `{"type":"ai-title","aiTitle":"too far"}` + "\n" + filler(6) + tail, "[Image #1] fix the quota"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, home := sessionTestState(t)
			root := path.Join(home, ".claude")
			sessionFile(t, path.Join(root, "projects/p/long.jsonl"), tc.body, sessionTestTime.Add(time.Hour))
			got := listSessionAgent(s, proto.AgentClaude, root, 0, "")
			if len(got) != 1 || got[0].Title != tc.title || got[0].CWD != "/srv/project" || got[0].StartedAt != sessionStamp(sessionTestTime) {
				t.Fatalf("got %+v, want the title %q", got, tc.title)
			}
		})
	}
	// The tail's title, read once, stands while a turn pushes it out of the tail:
	// not the older one the start has.
	s, home := sessionTestState(t)
	root := path.Join(home, ".claude")
	name := path.Join(root, "projects/p/long.jsonl")
	body := prompt + `{"type":"ai-title","aiTitle":"old"}` + "\n" + filler(2*claudeHeadLimit/sessionWindow+2) + `{"type":"ai-title","aiTitle":"Quota slots"}` + "\n" + tail
	sessionFile(t, name, body, sessionTestTime.Add(time.Hour))
	if got := listSessionAgent(s, proto.AgentClaude, root, 0, ""); len(got) != 1 || got[0].Title != "Quota slots" {
		t.Fatalf("got %+v before the turn", got)
	}
	sessionFile(t, name, body+filler(6)+tail, sessionTestTime.Add(2*time.Hour))
	if got := listSessionAgent(s, proto.AgentClaude, root, 0, ""); len(got) != 1 || got[0].Title != "Quota slots" {
		t.Fatalf("got %+v within the turn", got)
	}
	// A new serve has only the start to go by.
	fresh := &serveState{cli: s.cli}
	if got := listSessionAgent(fresh, proto.AgentClaude, root, 0, ""); len(got) != 1 || got[0].Title != "old" {
		t.Fatalf("got %+v from a new serve", got)
	}
}

func TestSessionsRootsAndOrdering(t *testing.T) {
	s, home := sessionTestState(t)
	a, b := path.Join(home, "profiles/a"), path.Join(home, "profiles/b")
	for _, file := range []struct {
		root, id string
		hour     int
	}{{a, "same", 1}, {b, "same", 3}, {a, "older", 0}, {b, "second", 2}} {
		when := sessionTestTime.Add(time.Duration(file.hour) * time.Hour)
		sessionFile(t, path.Join(file.root, "projects/p", file.id+".jsonl"), claudeFixture(t, "/srv/project", when), when)
	}
	// Same ID from another agent remains a distinct conversation.
	sessionFile(t, path.Join(home, "sessions/arbitrary/rollout-same.jsonl"), codexFixture(t, "same", nil), sessionTestTime.Add(4*time.Hour))
	params := proto.SessionsListParams{Roots: map[string][]string{
		"claude": {"~/profiles/*", a + "/./", "~/missing", path.Join(home, "not-dir")},
		"codex":  {"~", home},
	}}
	writeTestFile(t, path.Join(home, "not-dir"), "file")
	got := s.sessionsList(context.Background(), params).Sessions
	if len(got) != 4 || got[0].Agent != "codex" || got[1].ID != "same" || got[1].Root != b || got[2].ID != "second" || got[3].ID != "older" {
		t.Fatal("root expansion, deduplication or sorting failed")
	}
	params.Since = sessionStamp(sessionTestTime.Add(2 * time.Hour))
	params.Limit = 2
	got = s.sessionsList(context.Background(), params).Sessions
	if len(got) != 2 || got[0].Agent != "codex" || got[1].ID != "same" {
		t.Fatal("since/limit failed")
	}
	params.Limit = 1000
	got = s.sessionsList(context.Background(), params).Sessions
	if len(got) != 3 || got[2].ID != "second" {
		t.Fatal("since must include its boundary")
	}
	// Defaults are exercised only under a synthetic HOME.
	sessionFile(t, path.Join(home, ".claude/projects/p/default.jsonl"), claudeFixture(t, "/srv/project", sessionTestTime), sessionTestTime)
	if got := s.sessionsList(context.Background(), proto.SessionsListParams{}).Sessions; len(got) != 1 || got[0].ID != "default" {
		t.Fatal("default roots failed")
	}
}

func TestSessionsReadAvoidance(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "claude")
	for i := 0; i < 3; i++ {
		when := sessionTestTime.Add(time.Duration(i) * time.Hour)
		sessionFile(t, path.Join(root, "projects/p", fmt.Sprintf("id-%d.jsonl", i)), claudeFixture(t, "/srv/project", when), when)
	}
	reads := []string{}
	s.sessions = &sessionCache{files: make(map[string]sessionCacheEntry), onRead: func(name string) { reads = append(reads, path.Base(name)) }}
	got := listSessionAgent(s, "claude", root, 1, "")
	if len(got) != 1 || got[0].ID != "id-2" || !reflect.DeepEqual(reads, []string{"id-2.jsonl"}) {
		t.Fatal("older candidates were read after the limit was satisfied")
	}
	reads = nil
	// New mtime but old updatedAt still needs final since filtering.
	sessionFile(t, path.Join(root, "projects/p/recent-mtime.jsonl"), claudeFixture(t, "/srv/project", sessionTestTime), sessionTestTime.Add(4*time.Hour))
	got = listSessionAgent(s, "claude", root, 1000, sessionStamp(sessionTestTime.Add(2*time.Hour)))
	if len(got) != 1 || got[0].ID != "id-2" || !reflect.DeepEqual(reads, []string{"recent-mtime.jsonl"}) {
		t.Fatal("mtime prefilter or updatedAt filter failed")
	}
}

func TestSessionsResponseSize(t *testing.T) {
	records := make([]sessionRecord, proto.MaxSessionsLimit)
	for i := range records {
		records[i].value = proto.AgentSession{ID: fmt.Sprintf("id-%d", i), CWD: "/" + strings.Repeat("\"<&界", 1000)}
	}
	r := sessionResult(records)
	encoded, err := json.Marshal(r)
	if err != nil || len(encoded) > proto.MaxMessageSize-4096 || len(r.Sessions) == 0 || len(r.Sessions) >= len(records) {
		t.Fatalf("response was not bounded: bytes=%d count=%d err=%v", len(encoded), len(r.Sessions), err)
	}
	for i := range r.Sessions {
		if r.Sessions[i].ID != records[i].value.ID {
			t.Fatal("size truncation did not keep the newest prefix")
		}
	}
	withNext := r
	withNext.Sessions = append(append([]proto.AgentSession{}, r.Sessions...), records[len(r.Sessions)].value)
	next, _ := json.Marshal(withNext)
	if len(next) <= proto.MaxMessageSize-4096 {
		t.Fatal("size truncation removed too many records")
	}
	result, _ := json.Marshal(r)
	var wire bytes.Buffer
	if err := proto.NewWriter(&wire).Write(&proto.Message{ID: json.RawMessage("1"), Result: result}); err != nil {
		t.Fatal("bounded result did not fit an RPC response")
	}
	if wire.Len()-1 > proto.MaxMessageSize-4096 {
		t.Fatal("RPC envelope exceeded the reserved size budget")
	}
}

func TestSessionsServe(t *testing.T) {
	e := testMethodEnv(t)
	home := e.getenv("HOME")
	sentinel := "private-session-title-sentinel"
	sessionFile(t, path.Join(home, ".claude/projects/p/claude-id.jsonl"), claudeFixture(t, "/srv/project", sessionTestTime)+sessionJSON(t, map[string]any{"type": "ai-title", "aiTitle": sentinel}), sessionTestTime)
	sessionFile(t, path.Join(home, ".codex/sessions/nested/rollout-test.jsonl"), codexFixture(t, "codex-id", nil), sessionTestTime.Add(time.Hour))
	p := newServePeer(t, e)
	p.hello(t)
	var got proto.SessionsListResult
	if err := p.call(proto.MethodSessionsList, nil, &got); err != nil || len(got.Sessions) != 2 || got.Sessions[0].ID != "codex-id" || got.Sessions[1].Title != sentinel {
		t.Fatalf("sessions.list did not return synthetic conversations: count=%d err=%v", len(got.Sessions), err)
	}
	for _, params := range []any{
		map[string]any{"limit": "bad"}, proto.SessionsListParams{Limit: 1001}, proto.SessionsListParams{Limit: -1},
		proto.SessionsListParams{Since: "bad"}, proto.SessionsListParams{Agents: []string{"unknown"}},
		proto.SessionsListParams{Roots: map[string][]string{"claude": {"relative"}}},
	} {
		requireCode(t, p.call(proto.MethodSessionsList, params, nil), proto.CodeInvalidParams)
	}
	if strings.Contains(p.logs.String(), sentinel) {
		t.Fatal("session content reached stderr")
	}
	log, err := os.ReadFile(path.Join(home, ".phroura/logs/serve.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if bytes.Contains(log, []byte(sentinel)) {
		t.Fatal("session content reached serve.log")
	}
}

// Only a conversation that nothing but claude -p or the SDK wrote is left out.
func TestSessionsClaudeEntrypoints(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "claude")
	line := func(entrypoint string) string {
		return `{"type":"user","entrypoint":"` + entrypoint + `","cwd":"/srv/project","message":{"content":"a task"}}` + "\n"
	}
	for name, body := range map[string]string{
		"interactive":       line("cli"),
		"resumed-by-script": line("cli") + line("sdk-cli"),
		"came-back-to":      line("sdk-cli") + line("cli"),
		"older-version":     `{"type":"user","cwd":"/srv/project","message":{"content":"a task"}}`,
		"headless":          line("sdk-cli") + line("sdk-cli"),
		"sdk":               line("sdk-ts"),
	} {
		sessionFile(t, path.Join(root, "projects/p/"+name+".jsonl"), body, sessionTestTime)
	}
	var ids []string
	for _, session := range listSessionAgent(s, proto.AgentClaude, root, 0, "") {
		ids = append(ids, session.ID)
	}
	slices.Sort(ids)
	if want := []string{"came-back-to", "interactive", "older-version", "resumed-by-script"}; !slices.Equal(ids, want) {
		t.Fatalf("listed %v, want %v", ids, want)
	}
}
