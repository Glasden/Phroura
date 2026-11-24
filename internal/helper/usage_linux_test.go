package helper

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

const usageClaudeTranscript = "/home/u/.claude/projects/-workspace-phroura/session.jsonl"
const usageClaudeInput = `{"transcript_path":"` + usageClaudeTranscript + `","rate_limits":{"five_hour":{"used_percentage":1,"resets_at":1794479400},"seven_day":{"used_percentage":41,"resets_at":1794855600}}}`

func TestStatuslineUsageIndependentAndRefresh(t *testing.T) {
	e := testMethodEnv(t)
	now := time.Date(2026, 11, 12, 0, 0, 0, 123000000, time.FixedZone("offset", 3600))
	e.Now = func() time.Time { return now }
	runStatusline(t, e, []byte(usageClaudeInput)) // No model, session ID or online terminal.
	sum := sha256.Sum256([]byte("/home/u/.claude"))
	name := path.Join(e.getenv("HOME"), ".phroura/run/usage", fmt.Sprintf("claude-%x", sum[:8]))
	read := func() (usageRecord, []byte) {
		t.Helper()
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var r usageRecord
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		return r, b
	}
	r, first := read()
	want := usageRecord{Home: "/home/u/.claude", At: "2026-11-11T23:00:00Z", Limits: []proto.UsageLimit{{Window: 300, Used: 1, ResetsAt: proto.UsageTime(time.Unix(1794479400, 0))}, {Window: 10080, Used: 41, ResetsAt: proto.UsageTime(time.Unix(1794855600, 0))}}}
	if !reflect.DeepEqual(r, want) || first[len(first)-1] != '\n' {
		t.Fatalf("record=%+v", r)
	}
	for p, mode := range map[string]os.FileMode{path.Dir(name): 0700, name: 0600} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("mode %s: %v", p, err)
		}
	}
	old := time.Unix(1, 0)
	if err := os.Chtimes(name, old, old); err != nil {
		t.Fatal(err)
	}
	now = now.Add(59 * time.Second)
	runStatusline(t, e, []byte(usageClaudeInput))
	info, _ := os.Stat(name)
	if !info.ModTime().Equal(old) {
		t.Fatal("unchanged usage rewritten before 60 seconds")
	}
	now = now.Add(time.Second)
	runStatusline(t, e, []byte(usageClaudeInput))
	r, _ = read()
	if r.At != proto.UsageTime(now) {
		t.Fatal("60 second refresh missing")
	}
	now = now.Add(time.Second)
	runStatusline(t, e, []byte(strings.Replace(usageClaudeInput, `"used_percentage":1`, `"used_percentage":101`, 1)))
	r, _ = read()
	if r.At != proto.UsageTime(now) || r.Limits[0].Used != 100 {
		t.Fatal("changed/clamped usage not written")
	}
	runStatusline(t, e, []byte(`{"transcript_path":"`+usageClaudeTranscript+`"}`))
	after, _ := read()
	if !reflect.DeepEqual(r, after) {
		t.Fatal("missing limits deleted or changed existing file")
	}
}

func TestStatuslineUsageInvalid(t *testing.T) {
	for _, input := range []string{
		`{}`, `{"transcript_path":"` + usageClaudeTranscript + `"}`, `{"rate_limits":{"five_hour":{"used_percentage":1,"resets_at":1}}}`,
		strings.Replace(usageClaudeInput, usageClaudeTranscript, "/home/u/wrong.jsonl", 1),
		`{"transcript_path":"` + usageClaudeTranscript + `","rate_limits":{"five_hour":{"used_percentage":-1,"resets_at":1},"seven_day":{"used_percentage":1,"resets_at":0}}}`,
		`{"transcript_path":"` + usageClaudeTranscript + `","rate_limits":{"five_hour":{"used_percentage":null,"resets_at":1},"seven_day":{"used_percentage":"1","resets_at":1}}}`,
		`{"transcript_path":"` + usageClaudeTranscript + `","rate_limits":{"five_hour":{"used_percentage":1e999,"resets_at":1},"seven_day":{"used_percentage":1,"resets_at":1.5}}}`,
	} {
		t.Run(fmt.Sprint(len(input))+input[:min(15, len(input))], func(t *testing.T) {
			e := testMethodEnv(t)
			runStatusline(t, e, []byte(input))
			if _, err := os.Lstat(path.Join(e.getenv("HOME"), ".phroura/run/usage")); !os.IsNotExist(err) {
				t.Fatal("invalid usage created cache")
			}
		})
	}
}

func usageCodexLine(at, limits string) string {
	return `{"timestamp":"` + at + `","type":"event_msg","payload":{"type":"token_count","rate_limits":` + limits + `}}` + "\n"
}

const usagePlus = `{"limit_id":"codex","primary":{"used_percent":2.5,"window_minutes":300,"resets_at":1793543093},"secondary":{"used_percent":101,"window_minutes":10080,"resets_at":1793796221}}`
const usagePro = `{"primary":{"used_percent":9,"window_minutes":10080,"resets_at":1793796221},"secondary":null}`

func usageProWithCredits(credits string) string {
	return strings.TrimSuffix(usagePro, "}") + `,"credits":` + credits + `}`
}

func TestUsageReadCodexCredits(t *testing.T) {
	balance := func(v float64) *proto.UsageCredits { return &proto.UsageCredits{Balance: &v} }
	for _, tc := range []struct {
		name, credits string
		want          *proto.UsageCredits
	}{
		{"decimal string", `{"has_credits":true,"unlimited":false,"balance":"9591.3546795000"}`, balance(9591.3546795)},
		{"number zero", `{"has_credits":true,"balance":0}`, balance(0)},
		{"number at cap", `{"has_credits":true,"balance":1e12}`, balance(proto.MaxUsageCredits)},
		{"unlimited", `{"has_credits":false,"unlimited":true,"balance":"invalid"}`, &proto.UsageCredits{Unlimited: true}},
		{"false", `{"has_credits":false,"balance":1}`, nil},
		{"missing has_credits", `{"balance":1}`, nil},
		{"missing balance", `{"has_credits":true}`, nil},
		{"null balance", `{"has_credits":true,"balance":null}`, nil},
		{"bad boolean", `{"has_credits":"true","balance":1}`, nil},
		{"bad unlimited", `{"has_credits":true,"unlimited":"true","balance":1}`, nil},
		{"bad string", `{"has_credits":true,"balance":"invalid"}`, nil},
		{"not decimal", `{"has_credits":true,"balance":"0x1p0"}`, nil},
		{"not finite", `{"has_credits":true,"balance":"NaN"}`, nil},
		{"overflow", `{"has_credits":true,"balance":1e400}`, nil},
		{"above cap", `{"has_credits":true,"balance":1000000000001}`, nil},
		{"negative", `{"has_credits":true,"balance":-1}`, nil},
		{"wrong credits type", `["bad"]`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := codexUsageLine([]byte(usageCodexLine("2026-11-22T09:45:18Z", usageProWithCredits(tc.credits))), "/home/u/.codex", time.Time{})
			if !ok || len(got.Limits) != 1 || got.Limits[0].Used != 9 || !reflect.DeepEqual(got.Credits, tc.want) {
				t.Fatalf("usage = %+v, valid = %t, credits = %v, want %v", got, ok, got.Credits, tc.want)
			}
		})
	}
}

func TestUsageReadCodexMergesCredits(t *testing.T) {
	c := cli{env: testMethodEnv(t)}
	root := t.TempDir()
	older := path.Join(root, "sessions/2026/11/22/rollout-a.jsonl")
	newer := path.Join(root, "sessions/2026/11/22/rollout-b.jsonl")
	writeTestFile(t, newer, usageCodexLine("2026-11-22T09:45:18Z", usageProWithCredits(`{"has_credits":true,"balance":800}`)))
	for _, tc := range []struct {
		name, at, balance string
		want              float64
	}{
		{"nearby lower balance", "2026-11-22T09:44:19Z", `"700"`, 700},
		{"nearby higher balance", "2026-11-22T09:44:19Z", `"900"`, 800},
		{"older than a minute", "2026-11-22T09:44:17Z", `"700"`, 800},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeTestFile(t, older, usageCodexLine(tc.at, usageProWithCredits(`{"has_credits":true,"balance":`+tc.balance+`}`)))
			for _, records := range [][]string{{older, newer}, {newer, older}} {
				got := (codexAgent{}).ReadUsage(context.Background(), &c, records)
				if len(got) != 1 || got[0].At != "2026-11-22T09:45:18Z" || got[0].Credits == nil || got[0].Credits.Balance == nil || *got[0].Credits.Balance != tc.want {
					t.Fatalf("merged usage = %+v, want newest time with balance %g", got, tc.want)
				}
			}
		})
	}
}

func TestUsageReadCodexAndServe(t *testing.T) {
	e := testMethodEnv(t)
	root := t.TempDir()
	a := path.Join(root, "a/sessions/2026/11/12/rollout-a.jsonl")
	newer := path.Join(root, "a/sessions/2026/11/12/rollout-b.jsonl")
	b := path.Join(root, "b/sessions/2026/11/12/rollout-c.jsonl")
	writeTestFile(t, a, usageCodexLine("2026-11-01T11:33:28.712Z", usagePro))
	writeTestFile(t, newer, usageCodexLine("2026-11-12T11:33:28.712Z", usagePlus)+
		usageCodexLine("2026-11-12T12:00:00Z", strings.Replace(usagePlus, `"codex"`, `"other"`, 1))+
		usageCodexLine("2026-11-12T13:00:00Z", "null")+usageCodexLine("2026-11-12T14:00:00Z", "{}")+"not json\n")
	writeTestFile(t, b, usageCodexLine("bad", usagePro))
	mtime := time.Date(2026, 11, 12, 12, 0, 0, 999, time.UTC)
	if err := os.Chtimes(b, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	link := path.Join(root, "a/sessions/2026/11/12/rollout-link.jsonl")
	if err := os.Symlink(newer, link); err != nil {
		t.Fatal(err)
	}
	fifo := path.Join(root, "a/sessions/2026/11/12/rollout-fifo.jsonl")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	badLayout := path.Join(root, "archived_sessions/rollout-a.jsonl")
	writeTestFile(t, badLayout, usageCodexLine("2026-11-12T11:00:00Z", usagePlus))
	peer := newServePeer(t, e)
	peer.hello(t)
	var got proto.UsageReadResult
	if err := peer.call(proto.MethodUsageRead, proto.UsageReadParams{Records: []string{newer, a, b, link, badLayout, fifo}}, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Usage) != 2 {
		t.Fatalf("usage=%+v", got)
	}
	x, y := got.Usage[0], got.Usage[1]
	if !x.Valid() || x.Home != path.Join(root, "a") || x.At != "2026-11-12T11:33:28Z" || len(x.Limits) != 2 || x.Limits[0].Used != 2.5 || x.Limits[1].Used != 100 {
		t.Fatal(x)
	}
	if !y.Valid() || y.Home != path.Join(root, "b") || y.At != proto.UsageTime(mtime) || len(y.Limits) != 1 || y.Limits[0].Window != 10080 {
		t.Fatal(y)
	}
	requireCode(t, peer.call(proto.MethodUsageRead, proto.UsageReadParams{Records: []string{"relative"}}, nil), proto.CodeInvalidParams)
	if strings.Contains(peer.logs.String(), root) {
		t.Fatal("record path leaked into logs")
	}
	e.Getuid = func() int { return os.Getuid() + 1 }
	c := cli{env: e}
	if _, ok := c.readCodexUsage(context.Background(), newer); ok {
		t.Fatal("read foreign record")
	}
}

func TestUsageReadCodexTailAndWindows(t *testing.T) {
	e := testMethodEnv(t)
	c := cli{env: e}
	name := path.Join(t.TempDir(), "sessions/2026/11/12/rollout-a.jsonl")
	for _, tc := range []struct {
		name, content string
		want          bool
	}{
		{"outside tail", usageCodexLine("2026-11-12T00:00:00Z", usagePlus) + strings.Repeat("x", maxUsageTail+1), false},
		{"tail", strings.Repeat("x", maxUsageTail+10) + "\n" + usageCodexLine("2026-11-12T00:00:00Z", usagePro), true},
		// At the tail offset this looks like a complete event, but its original line
		// began earlier: the fragment must not be accepted.
		{"fragment", strings.Repeat("x", 20) + strings.TrimSuffix(usageCodexLine("2026-11-12T00:00:00Z", usagePlus), "\n") + strings.Repeat(" ", maxUsageTail-len(strings.TrimSuffix(usageCodexLine("2026-11-12T00:00:00Z", usagePlus), "\n"))), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeTestFile(t, name, tc.content)
			if _, ok := c.readCodexUsage(context.Background(), name); ok != tc.want {
				t.Fatalf("found=%v", ok)
			}
		})
	}
	for _, tc := range []struct {
		limits  string
		windows []int
	}{
		{`{"limit_id":null,"primary":{"used_percent":3,"window_minutes":300,"resets_at":1},"secondary":{"used_percent":9,"window_minutes":300,"resets_at":1}}`, []int{300}},
		{`{"primary":{"used_percent":3,"window_minutes":10080,"resets_at":1},"secondary":{"used_percent":9,"window_minutes":300,"resets_at":1}}`, []int{300, 10080}},
		{`{"primary":{"used_percent":-1,"window_minutes":300,"resets_at":1},"secondary":{"used_percent":9,"window_minutes":10080,"resets_at":1}}`, []int{10080}},
		{`{"primary":{"used_percent":null,"window_minutes":300,"resets_at":1}}`, nil},
		{`{"primary":{"used_percent":1,"window_minutes":525601,"resets_at":1}}`, nil},
		{`{"primary":{"used_percent":1,"window_minutes":1.5,"resets_at":1}}`, nil},
		{`{"limit_id":123,"primary":{"used_percent":1,"window_minutes":300,"resets_at":1}}`, nil},
	} {
		u, ok := codexUsageLine([]byte(usageCodexLine("2026-11-12T00:00:00Z", tc.limits)), "/home/u/.codex", time.Now())
		if ok != (len(tc.windows) > 0) || len(u.Limits) != len(tc.windows) {
			t.Fatalf("limits %s: %+v found=%v", tc.limits, u, ok)
		}
		for i, w := range tc.windows {
			if u.Limits[i].Window != w {
				t.Fatal(u)
			}
		}
		if len(u.Limits) == 1 && strings.Contains(tc.limits, `"used_percent":3`) && u.Limits[0].Used != 3 {
			t.Fatal("duplicate primary lost")
		}
	}
}

func TestUsageReadClaudeCacheSafety(t *testing.T) {
	for _, kind := range []string{"valid", "wrong name", "digest", "permissions", "link", "directory link", "directory mode", "owner", "directory owner", "oversize", "invalid", "null", "unsorted", "null percentage", "missing percentage", "clamped percentage"} {
		t.Run(kind, func(t *testing.T) {
			e := testMethodEnv(t)
			c := cli{env: e}
			c.reportUsage(context.Background(), []byte(usageClaudeInput))
			dir := path.Join(e.getenv("HOME"), ".phroura/run/usage")
			name := path.Join(dir, usageFilename("/home/u/.claude"))
			switch kind {
			case "wrong name":
				if err := os.Rename(name, path.Join(dir, "claude-ABCDEF0123456789")); err != nil {
					t.Fatal(err)
				}
			case "digest":
				if err := os.Rename(name, path.Join(dir, "claude-0000000000000000")); err != nil {
					t.Fatal(err)
				}
			case "permissions":
				if err := os.Chmod(name, 0644); err != nil {
					t.Fatal(err)
				}
			case "link":
				if err := os.Rename(name, name+"-real"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(name+"-real", name); err != nil {
					t.Fatal(err)
				}
			case "directory link":
				if err := os.Rename(dir, dir+"-real"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(dir+"-real", dir); err != nil {
					t.Fatal(err)
				}
			case "directory mode":
				if err := os.Chmod(dir, 0755); err != nil {
					t.Fatal(err)
				}
			case "owner", "directory owner":
				if os.Getuid() != 0 {
					t.Skip("ownership fixture requires root")
				}
				target := name
				if kind == "directory owner" {
					target = dir
				}
				if err := os.Chown(target, 1, -1); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chown(target, 0, -1) })
			case "oversize":
				b, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, append(b, []byte(strings.Repeat(" ", maxUsageFile))...), 0600); err != nil {
					t.Fatal(err)
				}
			case "invalid":
				writeTestFile(t, name, `{"home":"relative","at":"2026-11-12T00:00:00Z","limits":[]}`)
			case "null":
				writeTestFile(t, name, "null")
			case "null percentage", "missing percentage", "clamped percentage":
				b, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				replacement := `"used":null`
				if kind == "clamped percentage" {
					replacement = `"used":101`
				}
				if kind == "missing percentage" {
					replacement = `"ignored":1`
				}
				writeTestFile(t, name, strings.Replace(string(b), `"used":1`, replacement, 1))
			case "unsorted":
				b, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				var record usageRecord
				if err := json.Unmarshal(b, &record); err != nil {
					t.Fatal(err)
				}
				record.Limits[0], record.Limits[1] = record.Limits[1], record.Limits[0]
				b, err = json.Marshal(record)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			got := c.readClaudeUsage(context.Background())
			want := 0
			if kind == "valid" || kind == "clamped percentage" {
				want = 1
			}
			if len(got) != want {
				t.Fatalf("read %d entries, want %d", len(got), want)
			}
			if kind == "clamped percentage" && got[0].Limits[0].Used != 100 {
				t.Fatal("cache percentage not clamped")
			}
		})
	}
}

func TestUsageReadClaudeAccounts(t *testing.T) {
	env := testMethodEnv(t)
	c := &cli{env: env}
	s := serveState{cli: c}
	userHome := env.getenv("HOME")
	defaultHome := path.Join(userHome, ".claude")
	customHome := path.Join(userHome, "custom")
	linkedHome := path.Join(userHome, "linked")
	const customUUID = "50e75d70-27ae-449f-ae5a-989a9ca2140f"
	config := func(uuid string) string { return fmt.Sprintf(`{"oauthAccount":{"accountUuid":%q}}`, uuid) }
	writeTestFile(t, path.Join(userHome, ".claude.json"), config(statsFixtureAccount))
	writeTestFile(t, path.Join(defaultHome, ".claude.json"), config("discarded-default-shadow"))
	writeTestFile(t, path.Join(customHome, ".claude.json"), config(customUUID))
	writeTestFile(t, path.Join(userHome, "invalid/.claude.json"), `{"oauthAccount":{"accountUuid":123}}`)
	writeTestFile(t, path.Join(userHome, "malformed/.claude.json"), "{\"oauthAccount\":{\"accountUuid\":\"bad\xff\"}}")
	writeTestFile(t, path.Join(userHome, "oversized/.claude.json"), config(customUUID)+strings.Repeat(" ", maxClaudeUsageConfig))
	if err := os.Mkdir(linkedHome, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path.Join(customHome, ".claude.json"), path.Join(linkedHome, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		defaultHome:                      proto.ClaudeStatsAccount(statsFixtureAccount),
		customHome:                       proto.ClaudeStatsAccount(customUUID),
		linkedHome:                       "",
		path.Join(userHome, "missing"):   "",
		path.Join(userHome, "invalid"):   "",
		path.Join(userHome, "malformed"): "",
		path.Join(userHome, "oversized"): "",
	}
	ctx := context.Background()
	for home := range want {
		input := strings.Replace(usageClaudeInput, usageClaudeTranscript, path.Join(home, "projects/project/session.jsonl"), 1)
		c.reportUsage(ctx, []byte(input))
	}
	got := s.usageRead(ctx, proto.UsageReadParams{})
	if len(got.Usage) != len(want) {
		t.Fatalf("usage entries=%d, want %d", len(got.Usage), len(want))
	}
	for _, entry := range got.Usage {
		if account, ok := want[entry.Home]; !ok || !entry.Valid() || entry.Account != account {
			t.Fatalf("entry=%+v, want account %q", entry, account)
		}
	}
	// When the default config is absent, its old in-directory copy is ignored.
	if err := os.Remove(path.Join(userHome, ".claude.json")); err != nil {
		t.Fatal(err)
	}
	for _, entry := range s.usageRead(ctx, proto.UsageReadParams{}).Usage {
		if entry.Home == defaultHome && entry.Account != "" {
			t.Fatalf("default configuration used the shadow copy: %+v", entry)
		}
	}
}

func TestUsageReadEmptyDoesNotCreateDirectory(t *testing.T) {
	e := testMethodEnv(t)
	s := serveState{cli: &cli{env: e}}
	r := s.usageRead(context.Background(), proto.UsageReadParams{})
	b, err := json.Marshal(r)
	if err != nil || string(b) != `{"usage":[]}` {
		t.Fatalf("empty result %s: %v", b, err)
	}
	if _, err := os.Lstat(path.Join(e.getenv("HOME"), ".phroura")); !os.IsNotExist(err) {
		t.Fatal("reader created directory")
	}
}

// Several Claude Code processes of one directory tell their own last
// response's limits, an idle one's hours old (seen on a real server: 7d 38%
// with no 5h after 5h 12%, 7d 42%): the file keeps each window's newest.
func TestClaudeUsageStaleProcess(t *testing.T) {
	e := testMethodEnv(t)
	c := cli{env: e}
	limit := func(window int, used float64, resets string) proto.UsageLimit {
		return proto.UsageLimit{Window: window, Used: used, ResetsAt: resets}
	}
	write := func(at string, limits ...proto.UsageLimit) []proto.UsageLimit {
		t.Helper()
		c.writeClaudeUsage(context.Background(), usageRecord{Home: "/home/u/.claude", At: at, Limits: limits}, "")
		got := c.readClaudeUsage(context.Background())
		if len(got) != 1 {
			t.Fatalf("read %+v", got)
		}
		return got[0].Limits
	}
	five, week := "2026-11-12T10:30:00Z", "2026-11-16T19:00:00Z"
	fresh := []proto.UsageLimit{limit(300, 12, five), limit(10080, 42, week)}
	write("2026-11-12T09:39:05Z", fresh...)
	if got := write("2026-11-12T09:43:48Z", limit(10080, 38, week)); !slices.Equal(got, fresh) {
		t.Fatalf("an idle process's numbers replaced newer ones: %+v", got)
	}
	// More of the same window; the next 5h window; then an old one again.
	next := limit(300, 3, "2026-11-12T15:40:00Z")
	if got := write("2026-11-12T10:45:00Z", next, limit(10080, 44, week)); !slices.Equal(got, []proto.UsageLimit{next, limit(10080, 44, week)}) {
		t.Fatalf("newer numbers not kept: %+v", got)
	}
	if got := write("2026-11-12T10:46:00Z", limit(300, 50, five), limit(10080, 41, week)); !slices.Equal(got, []proto.UsageLimit{next, limit(10080, 44, week)}) {
		t.Fatalf("an older window replaced a newer one: %+v", got)
	}
}

// Claude's reset credits refill a window early or give back one model's
// share of the week (ADR-0095): a session told before that reads less tells
// it, and it shows; an idle session drawing its old numbers again changes
// nothing, nor confirms what is kept.
func TestClaudeUsageResets(t *testing.T) {
	e := testMethodEnv(t)
	c := cli{env: e}
	limit := func(window int, used float64, resets string) proto.UsageLimit {
		return proto.UsageLimit{Window: window, Used: used, ResetsAt: resets}
	}
	write := func(session, at string, limits ...proto.UsageLimit) proto.AgentUsage {
		t.Helper()
		c.writeClaudeUsage(context.Background(), usageRecord{Home: "/home/u/.claude", At: at, Limits: limits}, session)
		got := c.readClaudeUsage(context.Background())
		if len(got) != 1 {
			t.Fatalf("read %+v", got)
		}
		return got[0]
	}
	expect := func(got proto.AgentUsage, want ...proto.UsageLimit) {
		t.Helper()
		if !slices.Equal(got.Limits, want) {
			t.Fatalf("limits %+v, want %+v", got.Limits, want)
		}
	}
	five, week := "2026-11-12T10:30:00Z", "2026-11-16T19:00:00Z"
	write("active", "2026-11-12T06:00:00Z", limit(300, 80, five), limit(10080, 60, week))
	// First told, less: an idle process's old numbers, as before.
	expect(write("idle", "2026-11-12T06:00:10Z", limit(300, 70, five), limit(10080, 58, week)), limit(300, 80, five), limit(10080, 60, week))

	// The 5-hour window refilled with four hours and a half left: the next
	// window resets within half a window of the old one.
	refilled := limit(300, 2, "2026-11-12T11:10:00Z")
	expect(write("active", "2026-11-12T06:10:00Z", refilled, limit(10080, 60, week)), refilled, limit(10080, 60, week))
	// The idle process redraws: no news, and it confirms nothing.
	if got := write("idle", "2026-11-12T06:20:00Z", limit(300, 70, five), limit(10080, 58, week)); got.At != "2026-11-12T06:10:00Z" {
		t.Fatalf("an idle process's redraw renewed the time: %+v", got)
	} else {
		expect(got, refilled, limit(10080, 60, week))
	}
	// Telling what is kept renews it.
	if got := write("active", "2026-11-12T06:20:00Z", refilled, limit(10080, 60, week)); got.At != "2026-11-12T06:20:00Z" {
		t.Fatalf("confirmation not written: %+v", got)
	}

	// A give-back of the week: the same reset, less used.
	expect(write("active", "2026-11-12T06:30:00Z", refilled, limit(10080, 45, week)), refilled, limit(10080, 45, week))
	// A point less is the noise of responses in parallel.
	expect(write("active", "2026-11-12T06:31:00Z", refilled, limit(10080, 44, week)), refilled, limit(10080, 45, week))
	// A session first heard of tells less: kept; its next reading is news.
	expect(write("new", "2026-11-12T06:32:00Z", refilled, limit(10080, 30, week)), refilled, limit(10080, 45, week))
	expect(write("new", "2026-11-12T06:33:00Z", refilled, limit(10080, 31, week)), refilled, limit(10080, 31, week))
	// Without a session every telling is a first one.
	expect(write("", "2026-11-12T06:34:00Z", refilled, limit(10080, 20, week)), refilled, limit(10080, 31, week))

	// What each session told last is kept beside the directory's file, out of
	// the names usage.read reads.
	dir := path.Join(e.getenv("HOME"), ".phroura/run/usage")
	b, err := os.ReadFile(path.Join(dir, "claude-session-idle"))
	if err != nil {
		t.Fatal(err)
	}
	var s usageSession
	if err := json.Unmarshal(b, &s); err != nil || !slices.Equal(s.Limits, []proto.UsageLimit{limit(300, 70, five), limit(10080, 58, week)}) {
		t.Fatalf("session record %s: %v", b, err)
	}
	if info, err := os.Stat(path.Join(dir, "claude-session-idle")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("session record mode: %v", err)
	}
	// A session record unfit to read is no telling: the next is a first one.
	writeTestFile(t, path.Join(dir, "claude-session-new"), `{"limits":[{"window":10080,"used":"31","resetsAt":"`+week+`"}]}`)
	if err := os.Chmod(path.Join(dir, "claude-session-new"), 0600); err != nil {
		t.Fatal(err)
	}
	expect(write("new", "2026-11-12T06:35:00Z", refilled, limit(10080, 25, week)), refilled, limit(10080, 31, week))
}

// Sessions in parallel each write their own last response's numbers, and a
// response that began earlier may end later (seen on a real server: 88%,
// then 87% a second later in another session): each directory's records
// merge by window, the larger use of one window, a later window over an
// earlier one (ADR-0095).
func TestUsageReadCodexMergesRecords(t *testing.T) {
	e := testMethodEnv(t)
	c := cli{env: e}
	root := t.TempDir()
	week := func(used float64, reset int64) string {
		return fmt.Sprintf(`{"limit_id":"codex","plan_type":"pro","primary":{"used_percent":%v,"window_minutes":10080,"resets_at":%d},"secondary":null}`, used, reset)
	}
	const reset = 1795423751
	a := path.Join(root, "sub/sessions/2026/11/19/rollout-a.jsonl")
	b := path.Join(root, "sub/sessions/2026/11/19/rollout-b.jsonl")
	writeTestFile(t, a, usageCodexLine("2026-11-19T08:02:18.550Z", week(88, reset)))
	writeTestFile(t, b, usageCodexLine("2026-11-19T08:02:19.177Z", week(87, reset)))
	for _, records := range [][]string{{a, b}, {b, a}} {
		got := codexAgent{}.ReadUsage(context.Background(), &c, records)
		if len(got) != 1 || got[0].At != "2026-11-19T08:02:19Z" || len(got[0].Limits) != 1 || got[0].Limits[0].Used != 88 {
			t.Fatalf("records %q: %+v", records, got)
		}
	}
	// A reset starts a later window: less used, and it shows.
	writeTestFile(t, b, usageCodexLine("2026-11-19T08:30:00Z", week(3, reset+3*86400)))
	got := codexAgent{}.ReadUsage(context.Background(), &c, []string{a, b})
	if len(got) != 1 || got[0].Limits[0].Used != 3 || got[0].Limits[0].ResetsAt != proto.UsageTime(time.Unix(reset+3*86400, 0)) {
		t.Fatalf("a later window not shown: %+v", got)
	}
}

func usageCodexMeta(fields string) string {
	return `{"timestamp":"2026-11-23T09:54:46.000Z","type":"session_meta","payload":{"id":"01a207d4-565e-7732-b3cb-70c57155d90b","cwd":"/work",` + fields + `}}` + "\n"
}

func usageCodexDigest(account, user string) string {
	sum := sha256.Sum256([]byte(account + "\x00" + user))
	return fmt.Sprintf("%x", sum)[:proto.UsageAccountLen]
}

// The account a record's conversation was begun by is read from its first
// line, and only its digest leaves (ADR-0099).
func TestUsageReadCodexAccount(t *testing.T) {
	c := cli{env: testMethodEnv(t)}
	root := t.TempDir()
	const ids = `"creator_account_id":"7d1c2b3a-0000-4000-8000-000000000001","creator_user_id":"user-AbCdEf"`
	want := usageCodexDigest("7d1c2b3a-0000-4000-8000-000000000001", "user-AbCdEf")
	large := `"base_instructions":{"text":"` + strings.Repeat("x", sessionWindow) + `"}`
	for _, tc := range []struct {
		name, meta, want string
	}{
		{"whole line", usageCodexMeta(`"cli_version":"0.170.0",` + ids + `,"base_instructions":{"text":"short"}`), want},
		{"line beyond the window", usageCodexMeta(ids + "," + large), want},
		{"ids after a line beyond the window", usageCodexMeta(large + "," + ids), ""},
		{"no user", usageCodexMeta(`"creator_account_id":"7d1c2b3a-0000-4000-8000-000000000001"`), ""},
		{"null user", usageCodexMeta(`"creator_account_id":"7d1c2b3a-0000-4000-8000-000000000001","creator_user_id":null`), ""},
		{"empty account", usageCodexMeta(`"creator_account_id":"","creator_user_id":"user-AbCdEf"`), ""},
		{"number account", usageCodexMeta(`"creator_account_id":7,"creator_user_id":"user-AbCdEf"`), ""},
		{"NUL in account", usageCodexMeta(`"creator_account_id":"a\u0000b","creator_user_id":"user-AbCdEf"`), ""},
		{"long account", usageCodexMeta(`"creator_account_id":"` + strings.Repeat("a", maxCodexAccountPart+1) + `","creator_user_id":"user-AbCdEf"`), ""},
		{"not session_meta", strings.Replace(usageCodexMeta(ids), "session_meta", "turn_context", 1), ""},
		{"no first line", "not json\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := path.Join(root, "sessions/2026/11/23/rollout-a.jsonl")
			writeTestFile(t, name, tc.meta+usageCodexLine("2026-11-23T09:54:51.293Z", usagePro))
			got, ok := c.readCodexUsage(context.Background(), name)
			if !ok || got.Account != tc.want || !got.Valid() {
				t.Fatalf("usage = %+v, found = %t, want account %q", got, ok, tc.want)
			}
		})
	}
	// An id of another type must not cost the session sessions.list lists.
	if r := codexSession([]byte(usageCodexMeta(`"creator_account_id":7,"creator_user_id":{}`)), sessionTestTime); r.value.ID == "" {
		t.Fatal("a session lost to its account's type")
	}

	// Two directories of one account tell the same; another user of the
	// workspace, another. A record without the ids keeps the directory's.
	sub := path.Join(root, "sub/sessions/2026/11/23/rollout-a.jsonl")
	later := path.Join(root, "sub/sessions/2026/11/23/rollout-b.jsonl")
	main := path.Join(root, "main/sessions/2026/11/18/rollout-a.jsonl")
	other := path.Join(root, "other/sessions/2026/11/18/rollout-a.jsonl")
	writeTestFile(t, sub, usageCodexMeta(ids)+usageCodexLine("2026-11-23T09:54:51Z", usagePro))
	writeTestFile(t, later, usageCodexLine("2026-11-23T10:00:00Z", usagePro))
	writeTestFile(t, main, usageCodexMeta(ids)+usageCodexLine("2026-11-18T11:53:40Z", usagePro))
	writeTestFile(t, other, usageCodexMeta(strings.Replace(ids, "user-AbCdEf", "user-Other", 1))+usageCodexLine("2026-11-18T11:53:40Z", usagePro))
	got := codexAgent{}.ReadUsage(context.Background(), &c, []string{later, sub, main, other})
	accounts := map[string]string{}
	for _, u := range got {
		accounts[path.Base(u.Home)] = u.Account
	}
	if len(got) != 3 || accounts["sub"] != want || accounts["main"] != want || accounts["other"] == want || accounts["other"] == "" {
		t.Fatalf("accounts %v", accounts)
	}
}

func TestUsageReadClaudeCountSortAndTruncate(t *testing.T) {
	e := testMethodEnv(t)
	c := cli{env: e}
	for i := 70; i >= 0; i-- {
		record := usageRecord{Home: fmt.Sprintf("/claude/%02d", i), At: "2026-11-12T00:00:00Z", Limits: []proto.UsageLimit{{Window: 300, Used: 1, ResetsAt: "2026-11-13T00:00:00Z"}}}
		c.writeClaudeUsage(context.Background(), record, "")
	}
	if got := len(c.readClaudeUsage(context.Background())); got != maxClaudeUsageFiles {
		t.Fatalf("read %d files", got)
	}
	s := serveState{cli: &c}
	r := s.usageRead(context.Background(), proto.UsageReadParams{})
	if len(r.Usage) != proto.MaxUsageEntries {
		t.Fatalf("result count=%d", len(r.Usage))
	}
	for i, u := range r.Usage {
		if !u.Valid() || i > 0 && r.Usage[i-1].Home >= u.Home {
			t.Fatal("result not sorted and valid")
		}
	}
	// With both agents present, Claude always precedes Codex regardless of home.
	e2 := testMethodEnv(t)
	c2 := cli{env: e2}
	c2.reportUsage(context.Background(), []byte(usageClaudeInput))
	name := path.Join(t.TempDir(), "sessions/2026/11/12/rollout-a.jsonl")
	writeTestFile(t, name, usageCodexLine("2026-11-12T00:00:00Z", usagePlus))
	s2 := serveState{cli: &c2}
	r = s2.usageRead(context.Background(), proto.UsageReadParams{Records: []string{name}})
	if len(r.Usage) != 2 || r.Usage[0].Agent != proto.AgentClaude || r.Usage[1].Agent != proto.AgentCodex {
		t.Fatal(r)
	}
}

func TestUsageMaintenanceCleanup(t *testing.T) {
	e := testMethodEnv(t)
	base := path.Join(e.getenv("HOME"), ".phroura")
	old := e.now().Add(-8 * 24 * time.Hour)
	for _, name := range []string{"old", "recent", "nested/old"} {
		file := path.Join(base, "run/usage", name)
		writeTestFile(t, file, "fixture")
		if name != "recent" {
			if err := os.Chtimes(file, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	outside := path.Join(t.TempDir(), "old")
	writeTestFile(t, outside, "keep")
	if err := os.Chtimes(outside, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path.Join(base, "run/usage/link")); err != nil {
		t.Fatal(err)
	}
	s := serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}, tmux: tmuxRunner{env: e}}
	s.cleanup(context.Background())
	if _, err := os.Lstat(path.Join(base, "run/usage/old")); !os.IsNotExist(err) {
		t.Fatal("old usage file remains")
	}
	for _, name := range []string{path.Join(base, "run/usage/recent"), path.Join(base, "run/usage/nested/old"), path.Join(base, "run/usage/link"), outside} {
		if _, err := os.Lstat(name); err != nil {
			t.Fatalf("removed protected entry: %v", err)
		}
	}
}
