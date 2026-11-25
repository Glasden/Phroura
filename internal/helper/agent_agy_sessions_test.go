package helper

import (
	"fmt"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const agySessionsTestID = "aaaaaaaa-0000-4000-8000-000000000001"

func agyTestFirst(content string) string {
	return `{"step_index":42,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-11-16T10:00:00Z","content":"<USER_REQUEST>\n` + content + `\n</USER_REQUEST>\n<ADDITIONAL_METADATA>hidden</ADDITIONAL_METADATA>"}` + "\n"
}

func agyTestMetadata(t *testing.T, id, uri, title, preview string) string {
	t.Helper()
	return sessionJSON(t, map[string]any{"conversations": map[string]any{id: map[string]any{"summary": map[string]any{"WorkspaceURIs": []string{uri}, "Title": title, "Preview": preview}}}})
}

func TestAgySessionsIndexes(t *testing.T) {
	for _, tc := range []struct{ name, metadata, last, history, cwd, title string }{
		{name: "metadata wins", metadata: "file:///srv/a%20b", last: "/last", history: "/history", cwd: "/srv/a b", title: "Title"},
		{name: "last fallback", metadata: "https:///wrong", last: "/last", history: "/history", cwd: "/last", title: "Title"},
		{name: "relative URI", metadata: "file://relative/path", history: "/history", cwd: "/history", title: "Title"},
		{name: "invalid escape", metadata: "file:///bad%zz", last: "/last", cwd: "/last", title: "Title"},
		{name: "preview", metadata: "file:///srv", cwd: "/srv", title: "Preview"},
		{name: "user fallback", metadata: "file:///srv", cwd: "/srv", title: "First prompt"},
		{name: "missing metadata", history: "/history", cwd: "/history", title: "First prompt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, home := sessionTestState(t)
			root := path.Join(home, "config")
			sessionFile(t, agyTranscript(root, agySessionsTestID), agyTestFirst("First prompt"), sessionTestTime)
			title, preview := "Title", "Preview"
			if tc.name == "preview" {
				title = ""
			}
			if tc.name == "user fallback" {
				title, preview = "", ""
			}
			if tc.metadata != "" {
				sessionFile(t, path.Join(root, "antigravity-cli/cache/conversation_metadata.json"), agyTestMetadata(t, agySessionsTestID, tc.metadata, title, preview), sessionTestTime)
			}
			if tc.last != "" {
				sessionFile(t, path.Join(root, "antigravity-cli/cache/last_conversations.json"), sessionJSON(t, map[string]string{tc.last: agySessionsTestID}), sessionTestTime)
			}
			if tc.history != "" {
				history := sessionJSON(t, map[string]string{"conversationId": agySessionsTestID, "workspace": "/old"}) + "{bad}\n" + sessionJSON(t, map[string]string{"conversationId": agySessionsTestID, "workspace": tc.history})
				sessionFile(t, path.Join(root, "antigravity-cli/history.jsonl"), history, sessionTestTime)
			}
			got := listSessionAgent(s, proto.AgentAgy, root, 0, "")
			if len(got) != 1 {
				t.Fatalf("sessions=%+v", got)
			}
			r := got[0]
			if r.ID != agySessionsTestID || r.CWD != tc.cwd || r.Title != tc.title || r.StartedAt != "2026-11-16T10:00:00Z" || r.UpdatedAt != sessionStamp(sessionTestTime) || r.TranscriptPath != agyTranscript(root, agySessionsTestID) {
				t.Fatalf("session=%+v", r)
			}
		})
	}
}

func TestAgySessionsCache(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "config")
	parent := agyTranscript(root, agySessionsTestID)
	childID := "bbbbbbbb-0000-4000-8000-000000000002"
	child := agyTranscript(root, childID)
	missingID := "cccccccc-0000-4000-8000-000000000003"
	missing := agyTranscript(root, missingID)
	sessionFile(t, parent, agyTestFirst("parent"), sessionTestTime)
	sessionFile(t, child, `{"step_index":0,"source":"SYSTEM","type":"SYSTEM_MESSAGE"}`+"\n", sessionTestTime)
	sessionFile(t, missing, agyTestFirst("later"), sessionTestTime)
	meta := path.Join(root, "antigravity-cli/cache/conversation_metadata.json")
	last := path.Join(root, "antigravity-cli/cache/last_conversations.json")
	history := path.Join(root, "antigravity-cli/history.jsonl")
	sessionFile(t, meta, agyTestMetadata(t, agySessionsTestID, "file:///project", "", ""), sessionTestTime)
	sessionFile(t, last, "{}", sessionTestTime)
	sessionFile(t, history, "{}\n", sessionTestTime)
	// Initialize the cache, then observe actual file reads independently of stats.
	s.sessions = &sessionCache{files: make(map[string]sessionCacheEntry)}
	reads := make(map[string]int)
	s.sessions.onRead = func(name string) { reads[name]++ }
	got := listSessionAgent(s, proto.AgentAgy, root, 0, "")
	if len(got) != 1 || got[0].Title != "parent" {
		t.Fatal("first listing", got)
	}
	for _, name := range []string{parent, child, missing, meta, last, history} {
		if reads[name] != 1 {
			t.Fatalf("read count %s: %d", name, reads[name])
		}
	}
	if _, ok := s.sessions.files[missing]; ok {
		t.Fatal("missing cwd cached")
	}
	got = listSessionAgent(s, proto.AgentAgy, root, 0, "")
	if len(got) != 1 || reads[parent] != 1 || reads[child] != 1 || reads[missing] != 2 || reads[meta] != 1 || reads[last] != 1 || reads[history] != 1 {
		t.Fatal("cache reads", reads)
	}
	sessionFile(t, last, sessionJSON(t, map[string]string{"/new": missingID}), sessionTestTime.Add(time.Second))
	got = listSessionAgent(s, proto.AgentAgy, root, 0, "")
	if len(got) != 2 || reads[last] != 2 || reads[missing] != 3 {
		t.Fatal("missing cwd retry", got, reads)
	}
	listSessionAgent(s, proto.AgentAgy, root, 0, "")
	if reads[missing] != 3 {
		t.Fatal("recovered record not cached")
	}
	// A changed transcript is reparsed and still uses the retained file indexes.
	sessionFile(t, parent, agyTestFirst("new title"), sessionTestTime.Add(time.Second))
	got = listSessionAgent(s, proto.AgentAgy, root, 0, "")
	if got[0].Title != "new title" || reads[parent] != 2 || reads[meta] != 1 {
		t.Fatal("changed transcript", got, reads)
	}
}

func TestAgySessionsBoundsAndFiltering(t *testing.T) {
	for _, data := range []string{"{bad}", strings.Repeat(" ", agyMetadataLimit) + "{}"} {
		t.Run(fmt.Sprint(len(data)), func(t *testing.T) {
			s, home := sessionTestState(t)
			root := path.Join(home, "config")
			sessionFile(t, agyTranscript(root, agySessionsTestID), agyTestFirst("fallback"), sessionTestTime)
			sessionFile(t, path.Join(root, "antigravity-cli/cache/conversation_metadata.json"), data, sessionTestTime)
			sessionFile(t, path.Join(root, "antigravity-cli/cache/last_conversations.json"), "{bad", sessionTestTime)
			history := sessionJSON(t, map[string]string{"conversationId": agySessionsTestID, "workspace": "/outside-window"}) + strings.Repeat("x", sessionIndexWindow) + "\n" + sessionJSON(t, map[string]string{"conversationId": agySessionsTestID, "workspace": "/tail"})
			sessionFile(t, path.Join(root, "antigravity-cli/history.jsonl"), history, sessionTestTime)
			got := listSessionAgent(s, proto.AgentAgy, root, 0, "")
			if len(got) != 1 || got[0].CWD != "/tail" || got[0].Title != "fallback" {
				t.Fatal("index bounds fallback", got)
			}
		})
	}
	s, home := sessionTestState(t)
	root := path.Join(home, "config")
	sessionFile(t, path.Join(root, "antigravity-cli/cache/last_conversations.json"), sessionJSON(t, map[string]string{"/srv": agySessionsTestID}), sessionTestTime)
	for _, first := range []string{`{"source":"USER_EXPLICIT","step_index":0,"type":"USER_INPUT"}`, `{"step_index":0,"source":"SYSTEM","type":"USER_INPUT"}`, `{"step_index":0,"source":"USER_EXPLICIT","type":"SYSTEM_MESSAGE"}`, "bad\n" + agyTestFirst("later")} {
		sessionFile(t, agyTranscript(root, agySessionsTestID), first, sessionTestTime)
		if got := listSessionAgent(s, proto.AgentAgy, root, 0, ""); len(got) != 0 {
			t.Fatal("bad prefix accepted")
		}
	}
	// A user request larger than the read window still identifies a main/fork
	// session and keeps its leading title and creation time.
	sessionFile(t, agyTranscript(root, agySessionsTestID), agyTestFirst("long title "+strings.Repeat("x", 3*sessionWindow)), sessionTestTime)
	got := listSessionAgent(s, proto.AgentAgy, root, 0, "")
	if len(got) != 1 || !strings.HasPrefix(got[0].Title, "long title") || got[0].StartedAt != "2026-11-16T10:00:00Z" {
		t.Fatal("long first line", got)
	}
	for _, id := range []string{strings.ToUpper(agySessionsTestID), "not-a-uuid"} {
		sessionFile(t, path.Join(root, "antigravity-cli/brain", id, ".system_generated/logs/transcript_full.jsonl"), agyTestFirst("invalid"), sessionTestTime)
	}
	if got := listSessionAgent(s, proto.AgentAgy, root, 0, ""); len(got) != 1 {
		t.Fatal("invalid ID candidates", got)
	}
	// Discovery must not follow symlink records.
	linkID := "dddddddd-0000-4000-8000-000000000004"
	link := agyTranscript(root, linkID)
	if err := os.MkdirAll(path.Dir(link), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(agyTranscript(root, agySessionsTestID), link); err != nil {
		t.Fatal(err)
	}
	if got := listSessionAgent(s, proto.AgentAgy, root, 0, ""); len(got) != 1 {
		t.Fatal("symlink record", got)
	}
}

// A workflow's agent starts with a user request too; agy ends it with a fixed
// sentence (ADR-0110). Only a complete request in the head window is skipped.
func TestAgySessionsSkipWorkflowAgents(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "config")
	agentID, longID := "eeeeeeee-0000-4000-8000-000000000005", "ffffffff-0000-4000-8000-000000000006"
	sessionFile(t, path.Join(root, "antigravity-cli/cache/last_conversations.json"), sessionJSON(t, map[string]string{"/srv": agySessionsTestID, "/a": agentID, "/b": longID}), sessionTestTime)
	sessionFile(t, agyTranscript(root, agySessionsTestID), agyTestFirst("Mention the finish tool.\\n\\nWhen you are done, call the finish tool with your result. Thanks"), sessionTestTime)
	sessionFile(t, agyTranscript(root, agentID), agyTestFirst("Read src/add.py and return its function signature line only.\\n\\nWhen you are done, call the finish tool with your result."), sessionTestTime)
	sessionFile(t, agyTranscript(root, longID), agyTestFirst(strings.Repeat("x", 2*sessionWindow)+"\\n\\nWhen you are done, call the finish tool with your result."), sessionTestTime)
	s.sessions = &sessionCache{files: make(map[string]sessionCacheEntry)}
	reads := make(map[string]int)
	s.sessions.onRead = func(name string) { reads[name]++ }
	for range 2 {
		got := listSessionAgent(s, proto.AgentAgy, root, 0, "")
		ids := make([]string, 0, len(got))
		for _, r := range got {
			ids = append(ids, r.ID)
		}
		if len(got) != 2 || strings.Contains(strings.Join(ids, " "), agentID) {
			t.Fatalf("sessions %v", ids)
		}
	}
	if reads[agyTranscript(root, agentID)] != 1 {
		t.Fatal("a workflow agent is remembered, not read again", reads)
	}
	// Remembered even without a cwd in the indexes.
	orphan := "abababab-0000-4000-8000-000000000007"
	sessionFile(t, agyTranscript(root, orphan), agyTestFirst("Do it.\\n\\nWhen you are done, call the finish tool with your result."), sessionTestTime)
	listSessionAgent(s, proto.AgentAgy, root, 0, "")
	if _, ok := s.sessions.files[agyTranscript(root, orphan)]; !ok {
		t.Fatal("workflow agent without a cwd not cached")
	}
}

func TestAgyAnnotationTitle(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`title:"Go Overview"`, "Go Overview"},
		{`title:"Agy Chat UI 完善建议" plan_execute:true`, "Agy Chat UI 完善建议"},
		{`plan_execute:true  title:  "spaced"`, "spaced"},
		{"title:\n\"next line\"\n", "next line"},
		{`title:"\"q\" \\ \t\x41\101é"`, "\"q\" \\ \tAAé"},
		{`# title:"comment"` + "\n" + `title:"after"`, "after"},
		{`note:"title:\"inside\"" title:"outer"`, "outer"},
		{`meta { title:"nested" } title:"top"`, "top"},
		{`meta < title:"nested" >`, ""},
		{`subtitle:"no"`, ""},
		{`title_text:"no"`, ""},
		{`title {}`, ""},
		{`title:'single'`, ""},
		{`title:"open`, ""},
		{"title:\"line\nbreak\"", ""},
		{`title:"bad \q escape"`, ""},
		{"", ""},
	} {
		if got := agyAnnotationTitle([]byte(tc.in)); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The annotation is where agy writes a conversation's title at once, its renames
// too; the metadata index waits for agy to start again.
func TestAgySessionsAnnotationTitles(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "config")
	record := agyTranscript(root, agySessionsTestID)
	sessionFile(t, record, agyTestFirst("First prompt"), sessionTestTime)
	sessionFile(t, path.Join(root, "antigravity-cli/cache/conversation_metadata.json"), agyTestMetadata(t, agySessionsTestID, "file:///srv", "Index title", "Preview"), sessionTestTime)
	annotations := path.Join(root, "antigravity-cli/annotations")
	note := path.Join(annotations, agySessionsTestID+".pbtxt")
	others := []string{path.Join(annotations, "not-an-id.pbtxt"), path.Join(annotations, agySessionsTestID+".txt")}
	for _, name := range others {
		sessionFile(t, name, `title:"wrong"`, sessionTestTime)
	}
	s.sessions = &sessionCache{files: make(map[string]sessionCacheEntry)}
	reads := make(map[string]int)
	s.sessions.onRead = func(name string) { reads[name]++ }
	title := func() string {
		t.Helper()
		got := listSessionAgent(s, proto.AgentAgy, root, 0, "")
		if len(got) != 1 {
			t.Fatalf("sessions=%+v", got)
		}
		return got[0].Title
	}
	if got := title(); got != "Index title" {
		t.Fatal("without an annotation", got)
	}
	sessionFile(t, note, `title:"Go Overview" plan_execute:true`, sessionTestTime)
	if got := title(); got != "Go Overview" {
		t.Fatal("annotation", got)
	}
	// A rename rewrites the annotation alone: the next listing has it, without
	// reading the transcript again.
	sessionFile(t, note, `title:"协程 \"说明\" \\ 测试"`, sessionTestTime.Add(time.Second))
	if got := title(); got != "协程 \"说明\" \\ 测试" || reads[record] != 1 {
		t.Fatal("rename", got, reads)
	}
	before := reads[note]
	if got := title(); got != "协程 \"说明\" \\ 测试" || reads[note] != before {
		t.Fatal("unchanged annotation read again", got, reads)
	}
	// An annotation without a title it can read leaves the other sources.
	sessionFile(t, note, "plan_execute:true", sessionTestTime.Add(2*time.Second))
	if got := title(); got != "Index title" {
		t.Fatal("annotation without a title", got)
	}
	sessionFile(t, note, `title:"`+strings.Repeat("x", agyAnnotationLimit)+`"`, sessionTestTime.Add(3*time.Second))
	if got := title(); got != "Index title" {
		t.Fatal("oversized annotation", got)
	}
	for _, name := range append(others, note) {
		if reads[name] != 0 && name != note {
			t.Fatal("read", name)
		}
	}
	if reads[note] != before+1 {
		t.Fatal("oversized annotation read", reads[note], before)
	}
}
