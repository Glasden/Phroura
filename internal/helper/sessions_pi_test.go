package helper

import (
	"context"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const piFixtureID = "01a19c9d-1766-75ab-a86b-f21ddd0dc837"

func piFixture(t *testing.T) string {
	t.Helper()
	// Captured from pi 0.85.1; only cwd, responseId and call IDs were sanitized.
	data, err := os.ReadFile("testdata/pi/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSessionsPi(t *testing.T) {
	fixture := piFixture(t)
	var withoutInfo []string
	for _, line := range strings.Split(fixture, "\n") {
		if !strings.Contains(line, `"type":"session_info"`) {
			withoutInfo = append(withoutInfo, line)
		}
	}
	for _, tc := range []struct {
		name, body, title, updated string
		skip                       bool
	}{
		{"real fixture", fixture, "fixture demo", "2026-11-02T14:15:07.23Z", false},
		{"user fallback", strings.Join(withoutInfo, "\n"), "Use the bash tool to run ls, then answer in one short sentence what files you sa", "2026-11-02T14:15:07.23Z", false},
		{"wrong header", strings.Replace(fixture, `"type":"session"`, `"type":"message"`, 1), "", "", true},
		{"tail name", fixture + `{"type":"session_info","timestamp":"2026-11-02T14:16:00Z","name":"  final\n name\u0001 "}` + "\n" + `{"type":"session_info","name":""}` + "\n", "final name", "2026-11-02T14:16:00Z", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, home := sessionTestState(t)
			root := path.Join(home, ".pi/agent")
			name := path.Join(root, "sessions/--home-u-proj--/2026-11-02T14-15-03-270Z_"+piFixtureID+".jsonl")
			sessionFile(t, name, tc.body, sessionTime("2026-11-02T15:00:00Z"))
			got := listSessionAgent(s, proto.AgentPi, root, 0, "")
			if tc.skip {
				if len(got) != 0 {
					t.Fatal("invalid header survived")
				}
				return
			}
			want := proto.AgentSession{Agent: proto.AgentPi, ID: piFixtureID, CWD: "/home/u/proj", Title: tc.title,
				StartedAt: "2026-11-02T14:15:03.27Z", UpdatedAt: tc.updated, Root: root, TranscriptPath: name}
			if len(got) != 1 || got[0] != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestSessionsPiDiscoveryAndCache(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, ".pi/agent")
	fixture := piFixture(t)
	valid := path.Join(root, "sessions/project/arbitrary name.jsonl")
	bad := path.Join(root, "sessions/project/bad.jsonl")
	for name, body := range map[string]string{
		valid:                                    fixture,
		bad:                                      "bad first line\n" + fixture,
		path.Join(root, "sessions/direct.jsonl"): fixture,
		path.Join(root, "sessions/project/deeper/deep.jsonl"): fixture,
		path.Join(root, "sessions/project/wrong.txt"):         fixture,
	} {
		sessionFile(t, name, body, sessionTestTime)
	}
	if err := os.Symlink(valid, path.Join(root, "sessions/project/link.jsonl")); err != nil {
		t.Fatal(err)
	}
	reads := map[string]int{}
	s.sessions = &sessionCache{files: map[string]sessionCacheEntry{}, onRead: func(name string) { reads[name]++ }}
	for range 2 {
		got := listSessionAgent(s, proto.AgentPi, root, 0, "")
		if len(got) != 1 || got[0].TranscriptPath != valid || got[0].ID != piFixtureID {
			t.Fatalf("wrong discovery: %+v", got)
		}
	}
	if len(reads) != 2 || reads[valid] != 1 || reads[bad] != 1 {
		t.Fatal("discovery or cached skip changed reads", reads)
	}
	sessionFile(t, bad, strings.Replace(fixture, piFixtureID, "repaired", 1), sessionTestTime.Add(time.Hour))
	if got := listSessionAgent(s, proto.AgentPi, root, 0, ""); len(got) != 2 || reads[bad] != 2 || reads[valid] != 1 {
		t.Fatal("repaired file was not reread", got, reads)
	}
	// The shared scan still filters by mtime and stops before older candidates.
	reads = map[string]int{}
	s.sessions.files = map[string]sessionCacheEntry{}
	if got := listSessionAgent(s, proto.AgentPi, root, 1, sessionStamp(sessionTestTime.Add(time.Minute))); len(got) != 1 || got[0].ID != "repaired" || reads[bad] != 1 || len(reads) != 1 {
		t.Fatal("mtime prefilter or early stop changed", got, reads)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := s.sessionsList(ctx, proto.SessionsListParams{Agents: []string{proto.AgentPi}, Roots: map[string][]string{proto.AgentPi: {root}}}); len(got.Sessions) != 0 || len(reads) != 1 {
		t.Fatal("cancelled scan performed I/O")
	}
}

func TestSessionsPiWindows(t *testing.T) {
	header := `{"type":"session","id":"pi-id","cwd":"/home/u/proj","timestamp":"2026-11-02T14:15:03Z"}` + "\n"
	prompt := `{"type":"message","message":{"role":"user","content":[{"type":"image"},{"type":"text","text":" first\n prompt\t "},{"type":"text","text":"ignore second block"}]}}` + "\n"
	headName := `{"type":"session_info","name":"head name"}` + "\n"
	padding := strings.Repeat("x", 4*sessionWindow) + "\n"
	mtime := sessionTime("2026-11-02T15:00:00Z")
	for _, tc := range []struct{ name, body, title, updated string }{
		{"tail wins", header + headName + prompt + padding + `{"type":"session_info","name":"tail old"}` + "\n" + `{"type":"session_info","name":"tail new","timestamp":"2026-11-02T14:30:00Z"}` + "\n" + `{"timestamp":"2026-11-02T14:20:00Z"}` + "\n{bad}\n" + `{"timestamp":"bad"}` + "\n", "tail new", "2026-11-02T14:20:00Z"},
		{"head fallback", header + headName + prompt + padding + "{bad}\n", "head name", sessionStamp(mtime)},
		{"prompt fallback", header + prompt + `{"type":"message","message":{"role":"user","content":[{"type":"text","text":"later user"}]}}` + "\n" + padding, "first prompt", sessionStamp(mtime)},
		{"partial head line", header + `{"type":"session_info","name":"must be dropped"}` + strings.Repeat(" ", 3*sessionWindow) + "invalid suffix\n", "", sessionStamp(mtime)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, home := sessionTestState(t)
			root := path.Join(home, ".pi/agent")
			sessionFile(t, path.Join(root, "sessions/project/test.jsonl"), tc.body, mtime)
			got := listSessionAgent(s, proto.AgentPi, root, 0, "")
			if len(got) != 1 || got[0].ID != "pi-id" || got[0].Title != tc.title || got[0].StartedAt != "2026-11-02T14:15:03Z" || got[0].UpdatedAt != tc.updated {
				t.Fatalf("window parsing = %+v", got)
			}
		})
	}
	for _, invalid := range []string{
		"", "null\n" + header, "bad\n" + header,
		strings.Replace(header, `"id":"pi-id"`, `"id":"bad id"`, 1),
		strings.Replace(header, `"cwd":"/home/u/proj"`, `"cwd":"relative"`, 1),
		strings.Replace(header, `"id":"pi-id",`, "", 1),
		strings.Replace(header, `"cwd":"/home/u/proj",`, "", 1),
	} {
		if got := piSession([]byte(invalid), []byte(invalid), mtime); got.value.ID != "" {
			t.Fatalf("invalid first record survived: %+v", got)
		}
	}
}
