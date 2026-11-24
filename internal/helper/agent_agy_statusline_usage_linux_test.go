package helper

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestAgyStatuslineUsageOfflineAndRead(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{noToken: true})
	env := hookEnv(f)
	config := path.Join(f.home, ".gemini")
	dir := path.Join(f.home, ".phroura/run/usage")
	const quota = `{"gemini-5h":{"remaining_fraction":1,"reset_time":"2026-11-12T09:41:22Z"},
		"gemini-weekly":{"remaining_fraction":0.875,"reset_time":"2026-11-18T10:14:39Z"}}`
	input := func(id, quota string) []byte {
		return []byte(fmt.Sprintf(`{"conversation_id":%q,"agent_state":"unknown","quota":%s}`, id, quota))
	}
	for _, b := range [][]byte{
		input("bad", quota),
		input(agyStatuslineID, strings.ReplaceAll(quota, "gemini-", "3p-")),
	} {
		runAgyStatusline(t, f, b)
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatal("invalid id or third-party quota created cache")
		}
	}
	runAgyStatusline(t, f, input(agyStatuslineID, quota))
	if statuslineConnections(f) != 0 {
		t.Fatal("writing quota connected")
	}

	sum := sha256.Sum256([]byte(config))
	name := path.Join(dir, fmt.Sprintf("agy-%x", sum[:8]))
	session := path.Join(dir, "agy-session-"+agyStatuslineID)
	for file, mode := range map[string]os.FileMode{dir: 0700, name: 0600, session: 0600} {
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("unexpected mode for %s: %v", path.Base(file), err)
		}
	}
	c := &cli{env: env}
	writeTestFile(t, path.Join(f.home, ".codex/sessions/2026/11/12/rollout-2026-11-12T09-00-00-0199.jsonl"),
		`{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"window_minutes":300,"used_percent":3,"resets_at":1794556800}}}}`)
	c.reportUsage(context.Background(), []byte(usageClaudeInput))
	s := serveState{cli: c}
	params := proto.UsageReadParams{Records: []string{path.Join(f.home, ".codex/sessions/2026/11/12/rollout-2026-11-12T09-00-00-0199.jsonl")}}
	got := s.usageRead(context.Background(), params).Usage
	want := []proto.UsageLimit{
		{Window: 300, Used: 0, ResetsAt: "2026-11-12T09:41:22Z"},
		{Window: 10080, Used: 12.5, ResetsAt: "2026-11-18T10:14:39Z"},
	}
	if len(got) != 3 || got[0].Agent != proto.AgentClaude || got[1].Agent != proto.AgentCodex ||
		got[2].Agent != proto.AgentAgy || got[2].Home != config || !slices.Equal(got[2].Limits, want) {
		t.Fatalf("usage.read = %+v", got)
	}
	b, err := os.ReadFile(session)
	var cached usageSession
	if err != nil || json.Unmarshal(b, &cached) != nil || !slices.Equal(cached.Limits, want) {
		t.Fatal("session did not remember both windows")
	}
	if err := os.Rename(name, path.Join(dir, "agy-0000000000000000")); err != nil {
		t.Fatal(err)
	}
	if got := (agyAgent{}).ReadUsage(context.Background(), c, nil); len(got) != 0 {
		t.Fatalf("accepted a file with a mismatched digest: %+v", got)
	}
}

func TestAgyStatuslineUsageMerge(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{noToken: true})
	env := hookEnv(f)
	start := time.Date(2026, 11, 12, 5, 0, 0, 0, time.UTC)
	now := start
	env.Now = func() time.Time { return now }
	c := &cli{env: env}
	const other = "bbbbbbb0-0000-4000-8000-000000000000"
	const reset = "2026-11-12T09:41:22Z"
	const next = "2026-11-12T14:41:22Z"

	for _, tc := range []struct {
		name, session, fraction, reset string
		after, wrote                   time.Duration
		want                           float64
		wantReset                      string
	}{
		{"first", agyStatuslineID, "0.75", reset, 0, 0, 25, reset},
		{"same window grows", other, "0.5", reset, 5, 5, 50, reset},
		{"stale redraw", agyStatuslineID, "0.75", reset, 6, 5, 50, reset},
		{"same window gives back", other, "0.625", reset, 7, 7, 37.5, reset},
		{"next window", agyStatuslineID, "0.875", next, 8, 8, 12.5, next},
		{"old window", other, "0.25", reset, 9, 8, 12.5, next},
		{"same reading before 60 seconds", agyStatuslineID, "0.875", next, 67, 8, 12.5, next},
		{"different reading does not confirm", other, "0.25", reset, 68, 8, 12.5, next},
		{"confirmation at 60 seconds", agyStatuslineID, "0.875", next, 68, 68, 12.5, next},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now = start.Add(tc.after * time.Second)
			input := fmt.Sprintf(`{"conversation_id":%q,"quota":{"gemini-5h":{"remaining_fraction":%s,"reset_time":%q}}}`, tc.session, tc.fraction, tc.reset)
			c.reportAgyStatusline(context.Background(), []byte(input))
			got := (agyAgent{}).ReadUsage(context.Background(), c, nil)
			want := proto.UsageLimit{Window: 300, Used: tc.want, ResetsAt: tc.wantReset}
			if len(got) != 1 || got[0].At != proto.UsageTime(start.Add(tc.wrote*time.Second)) || !slices.Equal(got[0].Limits, []proto.UsageLimit{want}) {
				t.Fatalf("read %+v, want %+v at %v", got, want, start.Add(tc.wrote*time.Second))
			}
		})
	}
}

func TestAgyStatuslineUsageReadSeparateLimit(t *testing.T) {
	c := &cli{env: testMethodEnv(t)}
	ctx := context.Background()
	for _, kind := range []string{proto.AgentClaude, proto.AgentAgy} {
		for i := 0; i < 70; i++ {
			c.writeStatuslineUsage(ctx, kind, usageRecord{
				Home: fmt.Sprintf("/home/%02d/.%s", i, kind), At: "2026-11-12T00:00:00Z",
				Limits: []proto.UsageLimit{{Window: 300, Used: 5, ResetsAt: "2026-11-13T00:00:00Z"}},
			}, "")
		}
	}
	for _, kind := range []string{proto.AgentClaude, proto.AgentAgy} {
		got := c.readStatuslineUsage(ctx, kind)
		if len(got) != 64 {
			t.Errorf("%s: read %d entries, want 64", kind, len(got))
		}
		for _, u := range got {
			if u.Agent != kind {
				t.Fatalf("read %s file as %s", u.Agent, kind)
			}
		}
	}
}

func TestAgyStatuslineUsageMaintenance(t *testing.T) {
	env := testMethodEnv(t)
	home := env.getenv("HOME")
	base := path.Join(home, ".phroura")
	dir := path.Join(base, "run/usage")
	c := &cli{env: env}
	ctx := context.Background()
	c.writeStatuslineUsage(ctx, proto.AgentAgy, usageRecord{
		Home: path.Join(home, ".gemini"), At: proto.UsageTime(env.now()),
		Limits: []proto.UsageLimit{{Window: 300, Used: 5, ResetsAt: proto.UsageTime(env.now().Add(time.Hour))}},
	}, agyStatuslineID)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected both cache files: %v", err)
	}
	old := env.now().Add(-8 * 24 * time.Hour)
	for _, entry := range entries {
		if err := os.Chtimes(path.Join(dir, entry.Name()), old, old); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := serveState{cli: c}
	s.cleanupReportCache(ctx, root, "usage")
	if entries, err = os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("stale agy usage files remain: %v", err)
	}
}
