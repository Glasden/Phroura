package helper

import (
	"fmt"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestSessionsCodexFiltering(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "codex")
	for _, tc := range []struct {
		id     string
		fields map[string]any
		keep   bool
	}{
		{"cli", nil, true},
		{"vscode", map[string]any{"source": "vscode"}, true},
		{"null-parent", map[string]any{"parent_thread_id": nil}, true},
		{"empty-parent", map[string]any{"parent_thread_id": ""}, true},
		{"no-source", map[string]any{"source": nil}, true},
		{"subagent", map[string]any{"source": map[string]any{"subagent": "spawn"}}, false},
		{"empty-object", map[string]any{"source": map[string]any{}}, false},
		{"exec", map[string]any{"source": "exec"}, false},
		{"mcp", map[string]any{"source": "mcp"}, false},
		{"parent", map[string]any{"parent_thread_id": "parent-id"}, false},
		{"bad id", nil, false},
		{"missing-cwd", map[string]any{"cwd": ""}, false},
		{"missing-id", map[string]any{"id": "", "session_id": "not-the-id"}, false},
	} {
		sessionFile(t, path.Join(root, "sessions/arbitrary/layout", "rollout-"+tc.id+".jsonl"), codexFixture(t, tc.id, tc.fields), sessionTestTime.Add(time.Hour))
	}
	sessionFile(t, path.Join(root, "sessions/rollout-not-meta.jsonl"), `{"type":"other","payload":{"id":"other","cwd":"/srv"}}`, sessionTestTime)
	sessionFile(t, path.Join(root, "sessions/rollout-first-line.jsonl"), "bad first line\n"+codexFixture(t, "later-meta", nil), sessionTestTime)
	sessionFile(t, path.Join(root, "sessions/not-rollout.jsonl"), codexFixture(t, "wrong-name", nil), sessionTestTime)
	got := listSessionAgent(s, "codex", root, 0, "")
	want := map[string]bool{"cli": true, "vscode": true, "null-parent": true, "empty-parent": true, "no-source": true}
	if len(got) != len(want) {
		t.Fatalf("Codex filtering returned %d sessions, want %d", len(got), len(want))
	}
	for _, r := range got {
		if !want[r.ID] || r.StartedAt != sessionStamp(sessionTestTime) || r.UpdatedAt != sessionStamp(sessionTestTime.Add(time.Hour)) || r.Title != "" {
			t.Fatal("unexpected Codex metadata")
		}
	}
}

func TestSessionsCodexLongMeta(t *testing.T) {
	for _, padding := range []int{20 << 10, 90 << 10, 200 << 10} {
		for _, tc := range []struct {
			name, fields string
			keep         bool
		}{
			{"cli", `,"source":"cli"`, true},
			{"no-source", "", true},
			{"null-parent", `,"parent_thread_id":null`, true},
			{"empty-parent", `,"parent_thread_id":""`, true},
			{"parent", `,"parent_thread_id":"parent"`, false},
			{"subagent", `,"source":{"subagent":{"type":"worker"}}`, false},
			{"exec", `,"source":"exec"`, false},
			{"mcp", `,"source":"mcp"`, false},
		} {
			t.Run(fmt.Sprintf("%d/%s", padding, tc.name), func(t *testing.T) {
				s, home := sessionTestState(t)
				root := path.Join(home, "codex")
				// Preserve the observed ordering: the potentially enormous base
				// instructions follow the metadata rather than map-sorted keys.
				line := `{"timestamp":"2026-10-30T08:00:00Z","type":"session_meta","payload":{"session_id":"ignored","id":"correct-id","timestamp":"2026-10-30T08:00:00Z","cwd":"/srv/project"` + tc.fields + `,"base_instructions":{"text":"` + strings.Repeat("x", padding) + `"}}}` + "\n"
				sessionFile(t, path.Join(root, "sessions/unusual/rollout-long.jsonl"), line, sessionTestTime)
				got := listSessionAgent(s, "codex", root, 0, "")
				if len(got) != 0 && !tc.keep || len(got) != 1 && tc.keep {
					t.Fatalf("long meta filtering: count=%d keep=%v", len(got), tc.keep)
				}
				if tc.keep && (got[0].ID != "correct-id" || got[0].CWD != "/srv/project") {
					t.Fatal("prefix lost id or cwd")
				}
			})
		}
	}
	// Fields beyond the prefix must not be recovered by reading more data.
	s, home := sessionTestState(t)
	root := path.Join(home, "codex")
	line := `{"type":"session_meta","payload":{"base_instructions":{"text":"` + strings.Repeat("x", 200<<10) + `"},"id":"late","cwd":"/srv"}}` + "\n"
	sessionFile(t, path.Join(root, "sessions/rollout-late.jsonl"), line, sessionTestTime)
	if got := listSessionAgent(s, "codex", root, 0, ""); len(got) != 0 {
		t.Fatal("read beyond the metadata prefix")
	}
	// Exactly 64 KiB is still a complete line and uses normal JSON parsing.
	prefix := `{"type":"session_meta","payload":{"base_instructions":{"text":"`
	suffix := `"},"id":"exact","cwd":"/srv"}}`
	line = prefix + strings.Repeat("x", sessionWindow-len(prefix)-len(suffix)) + suffix + "\n"
	sessionFile(t, path.Join(root, "sessions/rollout-exact.jsonl"), line, sessionTestTime)
	if got := listSessionAgent(s, "codex", root, 0, ""); len(got) != 1 || got[0].ID != "exact" {
		t.Fatal("complete 64 KiB metadata line was treated as a partial prefix")
	}
}

func TestSessionsCodexTitles(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "codex")
	for _, id := range []string{"named", "history", "outside", "empty-name"} {
		sessionFile(t, path.Join(root, "sessions", "rollout-"+id+".jsonl"), codexFixture(t, id, nil), sessionTestTime)
	}
	index := sessionJSON(t, map[string]any{"id": "outside", "thread_name": "outside index window"})
	index += strings.Repeat("x", sessionIndexWindow) + "\n{bad}\n"
	index += sessionJSON(t, map[string]any{"id": "named", "thread_name": "old name"})
	index += sessionJSON(t, map[string]any{"id": "named", "thread_name": " \tfinal\n name\u0001 "})
	index += sessionJSON(t, map[string]any{"id": "named"})
	index += sessionJSON(t, map[string]any{"id": "empty-name", "thread_name": ""})
	sessionFile(t, path.Join(root, "session_index.jsonl"), index, sessionTestTime)
	history := sessionJSON(t, map[string]any{"session_id": "outside", "text": "outside history window"})
	history += strings.Repeat("x", sessionIndexWindow) + "\n{bad}\n"
	history += sessionJSON(t, map[string]any{"session_id": "named", "text": "history loses"})
	history += sessionJSON(t, map[string]any{"session_id": "history"})
	history += sessionJSON(t, map[string]any{"session_id": "history", "text": " first\n prompt\t " + strings.Repeat("界", 100)})
	history += sessionJSON(t, map[string]any{"session_id": "history", "text": "later prompt"})
	history += sessionJSON(t, map[string]any{"session_id": "empty-name", "text": "fallback"})
	sessionFile(t, path.Join(root, "history.jsonl"), history, sessionTestTime)
	got := listSessionAgent(s, "codex", root, 0, "")
	want := map[string]string{"named": "final name", "history": proto.SessionTitle("first prompt " + strings.Repeat("界", 100)), "outside": "", "empty-name": "fallback"}
	if len(got) != len(want) {
		t.Fatal("missing Codex sessions")
	}
	for _, r := range got {
		if r.Title != want[r.ID] {
			t.Fatalf("unexpected title for %s", r.ID)
		}
	}
}

func TestSessionsCodexRootDedup(t *testing.T) {
	s, home := sessionTestState(t)
	a, b := path.Join(home, "profiles/a"), path.Join(home, "profiles/b")
	sessionFile(t, path.Join(a, "sessions/rollout-one.jsonl"), codexFixture(t, "same", nil), sessionTestTime)
	sessionFile(t, path.Join(b, "sessions/rollout-two.jsonl"), codexFixture(t, "same", nil), sessionTestTime.Add(time.Hour))
	got := listSessionAgent(s, "codex", path.Join(home, "profiles/*"), 0, "")
	if len(got) != 1 || got[0].Root != b {
		t.Fatal("Codex IDs were not deduplicated across roots")
	}
}

func TestSessionsCodexIndexPartialLine(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "codex")
	sessionFile(t, path.Join(root, "sessions/rollout-test.jsonl"), codexFixture(t, "test-id", nil), sessionTestTime)
	valid := `{"id":"test-id","thread_name":"must be dropped"}` + "\n"
	// The first bytes of the window look like valid JSON, but belong to a
	// truncated malformed line. They must never become a title.
	data := "prefix" + valid + strings.Repeat("\n", sessionIndexWindow-len(valid))
	sessionFile(t, path.Join(root, "session_index.jsonl"), data, sessionTestTime)
	got := listSessionAgent(s, "codex", root, 0, "")
	if len(got) != 1 || got[0].Title != "" {
		t.Fatal("index accepted its truncated first line")
	}
}

func TestSessionsCodexNoTimestamp(t *testing.T) {
	r := codexSession([]byte(codexFixture(t, "test", map[string]any{"timestamp": nil})), sessionTestTime)
	if r.value.StartedAt != sessionStamp(sessionTestTime) {
		t.Fatal("missing timestamp did not fall back to mtime")
	}
	// Parsing malformed lines must not panic or produce a shell-unsafe ID.
	for _, data := range []string{"", "null", "[]", "{}", `{"type":"session_meta","payload":[]}`, `{"type":"session_meta","payload":{"id":3}}`, `{"type":"session_meta","payload":{"id":"test","cwd":"/srv"}}garbage`, `{"type":"session_meta","payload":{"id":"test","cwd":"/srv"}`} {
		if r := codexSession([]byte(data), sessionTestTime); r.value.ID != "" {
			t.Fatal("malformed metadata survived")
		}
	}
}
