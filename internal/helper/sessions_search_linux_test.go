package helper

import (
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestSessionsSearchPaginationAndDiscovery(t *testing.T) {
	env := testMethodEnv(t)
	home, _ := env.homeDir()
	claude := path.Join(home, ".claude")
	profile := path.Join(home, ".claude-profiles/work")
	codex := path.Join(home, ".codex")
	agy := path.Join(home, ".gemini")
	stamp := sessionTestTime
	older := stamp.Add(-time.Hour)
	newer := stamp.Add(time.Hour)
	// The bounds and order use file mtime even when the displayed timestamp
	// differs. This record has five hits in one JSONL record.
	group := `{"type":"assistant","message":{"content":[{"type":"text","text":"needle one"},{"type":"text","text":"needle two"},{"type":"text","text":"needle three"},{"type":"text","text":"needle four"},{"type":"text","text":"needle five"}]}}` + "\n"
	claudeHeader := claudeFixture(t, "/srv/project", stamp.Add(-24*time.Hour))
	name := path.Join(claude, "projects/p/shared.jsonl")
	sessionFile(t, name, claudeHeader+group+`{"type":"ai-title","aiTitle":"Claude title"}`+"\n", stamp)
	sessionFile(t, path.Join(profile, "projects/p/shared.jsonl"), claudeFixture(t, "/srv/old", newer)+chatUserLine("needle duplicate"), older)
	sessionFile(t, path.Join(claude, "projects/p/too-old.jsonl"), claudeHeader+chatUserLine("needle too old"), older)
	sessionFile(t, path.Join(claude, "projects/p/too-new.jsonl"), claudeHeader+chatUserLine("needle too new"), newer)
	sessionFile(t, path.Join(claude, "projects/p/b/sdk-child.jsonl"), claudeHeader+chatUserLine("needle nested"), stamp)
	sessionFile(t, path.Join(claude, "projects/p/sdk.jsonl"), strings.Replace(claudeHeader, `{"cwd"`, `{"entrypoint":"sdk-cli","cwd"`, 1)+"\n", stamp)

	codexLine := `{"type":"event_msg","payload":{"type":"user_message","message":"needle Codex"}}` + "\n"
	sessionFile(t, path.Join(codex, "sessions/rollout-real.jsonl"), codexFixture(t, "codex-id", nil)+codexLine, stamp)
	sessionFile(t, path.Join(codex, "sessions/rollout-exec.jsonl"), codexFixture(t, "exec-id", map[string]any{"source": "exec"})+codexLine, stamp)
	sessionFile(t, path.Join(codex, "session_index.jsonl"), `{"id":"codex-id","thread_name":"Codex title"}`+"\n", stamp)

	agyPath := agyTranscript(agy, agySessionsTestID)
	sessionFile(t, agyPath, agyTestFirst("needle agy"), stamp.Add(time.Minute))
	sessionFile(t, path.Join(agy, "antigravity-cli/cache/conversation_metadata.json"), agyTestMetadata(t, agySessionsTestID, "file:///srv/agy", "agy title", ""), stamp)

	peer := newServePeer(t, env)
	peer.hello(t)
	p := proto.SessionsSearchParams{
		Text: "needle", Since: sessionStamp(stamp), Before: sessionStamp(newer), Limit: 1,
		Roots: map[string][]string{proto.AgentClaude: {"~/.claude", "~/.claude-profiles/*"}},
	}
	call := func(p proto.SessionsSearchParams) proto.SessionsSearchResult {
		t.Helper()
		var result proto.SessionsSearchResult
		if err := peer.call(proto.MethodSessionsSearch, p, &result); err != nil || result.Conversations == nil {
			t.Fatalf("search result %+v, err %v", result, err)
		}
		return result
	}
	first := call(p)
	// The agy record is the newest: the first page stops after it.
	if first.Next == "" || len(first.Conversations) != 1 || first.Reached != sessionStamp(stamp.Add(time.Minute)) {
		t.Fatalf("first page = %+v", first)
	}
	if c := first.Conversations[0]; c.Agent != proto.AgentAgy || c.ID != agySessionsTestID || c.Title != "agy title" ||
		c.CWD != "/srv/agy" || c.TranscriptPath != agyPath || c.More || len(c.Hits) != 1 {
		t.Fatalf("agy result = %+v", c)
	}
	p.Cursor = first.Next
	second := call(p)
	if second.Next == "" || len(second.Conversations) != 1 || second.Reached != sessionStamp(stamp) {
		t.Fatalf("second page = %+v", second)
	}
	if c := second.Conversations[0]; c.Agent != proto.AgentClaude || c.ID != "shared" || c.Title != "Claude title" ||
		c.TranscriptPath != name || c.UpdatedAt != sessionStamp(stamp.Add(-24*time.Hour)) || !c.More || len(c.Hits) != 3 {
		t.Fatalf("Claude result = %+v", c)
	} else {
		for i, h := range c.Hits {
			if h.Offset != int64(len(claudeHeader)) || h.Index != 4-i {
				t.Fatalf("Claude hit ordering = %+v", c.Hits)
			}
		}
	}
	p.Cursor = second.Next
	third := call(p)
	if third.Next != "" || third.Reached != "" || len(third.Conversations) != 1 {
		t.Fatalf("third page = %+v", third)
	}
	if c := third.Conversations[0]; c.Agent != proto.AgentCodex || c.ID != "codex-id" ||
		c.Title != "Codex title" || c.More || len(c.Hits) != 1 {
		t.Fatalf("Codex result = %+v", c)
	}

	for _, invalid := range []proto.SessionsSearchParams{
		{Text: p.Text, Cursor: "not-issued"},
		{Text: "changed", Since: p.Since, Before: p.Before, Limit: p.Limit, Roots: p.Roots, Cursor: first.Next},
		{Text: p.Text, Since: p.Since, Before: p.Before, Limit: 2, Roots: p.Roots, Cursor: first.Next},
		{Text: p.Text, Agents: []string{proto.AgentPi}},
	} {
		requireCode(t, peer.call(proto.MethodSessionsSearch, invalid, nil), proto.CodeInvalidParams)
	}
	another := newServePeer(t, env)
	another.hello(t)
	requireCode(t, another.call(proto.MethodSessionsSearch, p, nil), proto.CodeInvalidParams)

	p.Cursor, p.Since, p.Before, p.Limit = "", "", sessionStamp(stamp), 0
	earlier := call(p)
	if earlier.Next != "" || len(earlier.Conversations) != 1 || earlier.Conversations[0].ID != "too-old" {
		t.Fatalf("earlier interval = %+v", earlier)
	}
	p.Text = "nothing found"
	if empty := call(p); empty.Next != "" || len(empty.Conversations) != 0 {
		t.Fatalf("empty result = %+v", empty)
	}
}

func TestSessionsSearchTimeBetweenConversations(t *testing.T) {
	s, home := sessionTestState(t)
	line := claudeFixture(t, "/srv/project", sessionTestTime)
	root := path.Join(home, ".claude", "projects", "p")
	sessionFile(t, path.Join(root, "a.jsonl"), line, sessionTestTime)
	sessionFile(t, path.Join(root, "b.jsonl"), line, sessionTestTime)
	s.chatSearchLimits.time = time.Millisecond
	var calls int
	s.chatSearchLimits.now = func() time.Time {
		calls++
		if calls == 2 {
			return sessionTestTime.Add(time.Millisecond)
		}
		return sessionTestTime
	}
	peer := newSearchTestPeer(t, s)
	p := proto.SessionsSearchParams{Text: "not found"}
	var result proto.SessionsSearchResult
	if err := peer.call(proto.MethodSessionsSearch, p, &result); err != nil ||
		result.Next == "" || result.Reached != sessionStamp(sessionTestTime) || result.Conversations == nil || len(result.Conversations) != 0 {
		t.Fatalf("timed page = %+v, %v", result, err)
	}
	p.Cursor = result.Next
	result = proto.SessionsSearchResult{}
	if err := peer.call(proto.MethodSessionsSearch, p, &result); err != nil ||
		result.Next != "" || result.Reached != "" || result.Conversations == nil || len(result.Conversations) != 0 {
		t.Fatalf("terminal page = %+v, %v", result, err)
	}
}
