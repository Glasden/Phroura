package helper

import (
	"context"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"glaterm/internal/proto"
)

func TestSessionsCache(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "codex")
	transcript := path.Join(root, "sessions/rollout-test.jsonl")
	bad := path.Join(root, "sessions/rollout-bad.jsonl")
	index := path.Join(root, "session_index.jsonl")
	history := path.Join(root, "history.jsonl")
	sessionFile(t, transcript, codexFixture(t, "test", nil), sessionTestTime)
	sessionFile(t, bad, "bad first line\n", sessionTestTime)
	sessionFile(t, index, `{"id":"test","thread_name":"name"}`+"\n", sessionTestTime)
	sessionFile(t, history, `{"session_id":"test","text":"prompt"}`+"\n", sessionTestTime)
	reads := make(map[string]int)
	s.sessions = &sessionCache{files: make(map[string]sessionCacheEntry), onRead: func(name string) { reads[name]++ }}
	params := proto.SessionsListParams{Agents: []string{"codex"}, Roots: map[string][]string{"codex": {root, root}}}
	first := s.sessionsList(context.Background(), params)
	second := s.sessionsList(context.Background(), params)
	if !reflect.DeepEqual(first, second) || len(first.Sessions) != 1 || first.Sessions[0].Title != "name" {
		t.Fatal("cache changed results")
	}
	for _, name := range []string{transcript, bad, index, history} {
		if reads[name] != 1 {
			t.Fatalf("file was not cached: %s read %d times", path.Base(name), reads[name])
		}
	}
	// Same length, new mtime invalidates an index without rereading transcripts.
	sessionFile(t, index, `{"id":"test","thread_name":"next"}`+"\n", sessionTestTime.Add(time.Hour))
	third := s.sessionsList(context.Background(), params)
	if third.Sessions[0].Title != "next" || reads[index] != 2 || reads[transcript] != 1 || reads[history] != 1 {
		t.Fatal("index mtime cache invalidation failed")
	}
	// Same mtime, different size invalidates a formerly skipped transcript.
	sessionFile(t, bad, codexFixture(t, "repaired", nil), sessionTestTime)
	if got := s.sessionsList(context.Background(), params); len(got.Sessions) != 2 || reads[bad] != 2 {
		t.Fatal("size cache invalidation failed")
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	s.sessionsList(context.Background(), params)
	if _, exists := s.sessions.files[bad]; exists {
		t.Fatal("deleted transcript remained cached")
	}
	params.Roots["codex"] = nil
	s.sessionsList(context.Background(), params)
	if len(s.sessions.files) != 0 {
		t.Fatal("paths absent from this scan remained cached")
	}
}

func TestSessionsClaudeCache(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "claude")
	name := path.Join(root, "projects/p/test.jsonl")
	sessionFile(t, name, claudeFixture(t, "/srv/first", sessionTestTime), sessionTestTime)
	reads := 0
	s.sessions = &sessionCache{files: make(map[string]sessionCacheEntry), onRead: func(string) { reads++ }}
	listSessionAgent(s, "claude", root, 0, "")
	listSessionAgent(s, "claude", root, 0, "")
	if reads != 1 {
		t.Fatal("unchanged Claude transcript reread")
	}
	sessionFile(t, name, claudeFixture(t, "/srv/other", sessionTestTime), sessionTestTime.Add(time.Hour))
	got := listSessionAgent(s, "claude", root, 0, "")
	if reads != 2 || len(got) != 1 || got[0].CWD != "/srv/other" {
		t.Fatal("Claude cache did not invalidate on mtime")
	}
}

func TestSessionsCancellation(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "claude")
	for i := 0; i < 3; i++ {
		when := sessionTestTime.Add(time.Duration(i) * time.Hour)
		sessionFile(t, path.Join(root, "projects/p", fmt.Sprintf("id-%d.jsonl", i)), claudeFixture(t, "/srv/project", when), when)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reads := 0
	s.sessions = &sessionCache{files: make(map[string]sessionCacheEntry), onRead: func(string) {
		reads++
		if reads == 2 {
			cancel()
		}
	}}
	params := proto.SessionsListParams{Agents: []string{"claude"}, Roots: map[string][]string{"claude": {root}}}
	got := s.sessionsList(ctx, params)
	if len(got.Sessions) != 1 || got.Sessions[0].ID != "id-2" || reads != 2 {
		t.Fatal("cancellation did not preserve already parsed results")
	}
	if len(s.sessions.files) != 1 {
		t.Fatal("cancelled parse entered cache")
	}
	got = s.sessionsList(ctx, params)
	if got.Sessions == nil || len(got.Sessions) != 0 || reads != 2 {
		t.Fatal("already cancelled call performed I/O")
	}
	deadline, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	if got := s.sessionsList(deadline, params); len(got.Sessions) != 0 || reads != 2 {
		t.Fatal("expired deadline performed I/O")
	}
}

func TestSessionsScanBounds(t *testing.T) {
	s, home := sessionTestState(t)
	root := path.Join(home, "codex")
	within := path.Join(root, "sessions", strings.Repeat("d/", sessionMaxDepth))
	beyond := path.Join(within, "deeper")
	sessionFile(t, path.Join(within, "rollout-within.jsonl"), codexFixture(t, "within", nil), sessionTestTime)
	sessionFile(t, path.Join(beyond, "rollout-beyond.jsonl"), codexFixture(t, "beyond", nil), sessionTestTime)
	if got := listSessionAgent(s, "codex", root, 0, ""); len(got) != 1 || got[0].ID != "within" {
		t.Fatal("recursive discovery exceeded the depth bound")
	}
	// Exercise the entry budget without creating 100,000 files.
	scan := sessionScan{ctx: context.Background(), cache: s.sessions, seen: make(map[string]bool), entries: sessionMaxEntries - 1}
	visited := 0
	scan.readDir(within, func(os.DirEntry) { visited++ })
	scan.readDir(within, func(os.DirEntry) { visited++ })
	if visited != 1 || scan.entries != sessionMaxEntries {
		t.Fatal("directory entry budget was exceeded")
	}
	info, err := os.Stat(path.Join(within, "rollout-within.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(within)
	if err != nil {
		t.Fatal(err)
	}
	var file os.DirEntry
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			file = entry
		}
	}
	scan.candidates = make([]sessionCandidate, sessionMaxCandidates)
	scan.addCandidate(path.Join(within, "rollout-within.jsonl"), root, "codex", file, time.Time{})
	if len(scan.candidates) != sessionMaxCandidates {
		t.Fatal("candidate budget was exceeded")
	}
	s.sessions.files = make(map[string]sessionCacheEntry)
	for i := 0; i < sessionMaxCache+1; i++ {
		scan.store(path.Join(home, fmt.Sprintf("cache-%d", i)), info, sessionCacheEntry{})
	}
	if len(s.sessions.files) != sessionMaxCache {
		t.Fatal("cache exceeded its bound")
	}
}

func TestSessionsRootExpansion(t *testing.T) {
	_, home := sessionTestState(t)
	for _, dir := range []string{"profiles/alt1/root", "profiles/alt2/root", "profiles/skip/root"} {
		if err := os.MkdirAll(path.Join(home, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	scan := sessionScan{ctx: context.Background(), cache: &sessionCache{files: make(map[string]sessionCacheEntry)}}
	got := scan.expandRoots("~/profiles/alt*/r*", home)
	want := map[string]bool{path.Join(home, "profiles/alt1/root"): true, path.Join(home, "profiles/alt2/root"): true}
	if len(got) != 2 || !want[got[0]] || !want[got[1]] {
		t.Fatal("segment-wise wildcard expansion failed")
	}
	if got := scan.expandRoots("~", home); len(got) != 1 || got[0] != home {
		t.Fatal("bare tilde expansion failed")
	}
	if got := scan.expandRoots("~", ""); len(got) != 0 {
		t.Fatal("missing home expanded a relative path")
	}
	if got := scan.expandRoots("~/profiles/[*/root", home); len(got) != 0 {
		t.Fatal("invalid path.Match pattern expanded")
	}
	if err := os.Symlink(path.Join(home, "profiles/alt1"), path.Join(home, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, pattern := range []string{"~/alias/root", "~/ali*/root"} {
		if got := scan.expandRoots(pattern, home); len(got) != 1 || got[0] != path.Join(home, "alias/root") {
			t.Fatal("configured symlink root was not expanded")
		}
	}
	// Bound the number of roots produced by an otherwise valid pattern.
	for i := 0; i < sessionMaxRoots+1; i++ {
		if err := os.MkdirAll(path.Join(home, "many", fmt.Sprintf("r-%d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if got := scan.expandRoots(path.Join(home, "many/*"), home); len(got) != sessionMaxRoots {
		t.Fatal("root expansion exceeded its bound")
	}
}
