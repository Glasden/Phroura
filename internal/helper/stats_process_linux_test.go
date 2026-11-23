package helper

import (
	"context"
	"errors"
	"net"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

func statsClient(t *testing.T, ctx context.Context, home string) *proto.Conn {
	t.Helper()
	nc, err := (&net.Dialer{}).DialContext(ctx, "unix", path.Join(home, proto.StatsSocketFile))
	if err != nil {
		t.Fatal(err)
	}
	conn := proto.NewConn(nc, proto.ConnOptions{})
	go func() { _ = conn.Run() }()
	t.Cleanup(func() { conn.Close() })
	return conn
}

func statsWriteFixture(t *testing.T, file string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(path.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	old := statsFixtureTime.Add(-20 * time.Minute)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestStatsProcessHelloScanAndReplacement(t *testing.T) {
	// Keep the actual Unix socket pathname short enough for direct test peers.
	home, err := os.MkdirTemp("", "phroura-ss-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	env := statsTestEnv(home)
	names := []string{
		path.Join(home, ".claude/projects/test/conversation.jsonl"),
		path.Join(home, ".codex/sessions/2026/11/23/rollout-synth.jsonl"),
		path.Join(home, ".gemini/antigravity-cli/brain/11111111-2222-4333-8444-555555555555/.system_generated/logs/transcript_full.jsonl"),
		path.Join(home, ".claude/projects/test/conversation/subagents/workflows/work/agent-synth.jsonl"),
	}
	for i, fixture := range []string{"claude", "codex", "agy", "claude"} {
		statsWriteFixture(t, names[i], statsFixture(t, fixture))
	}
	statsWriteFixture(t, path.Join(home, ".gemini/antigravity-cli/cache/conversation_metadata.json"),
		[]byte(`{"conversations":{"11111111-2222-4333-8444-555555555555":{"summary":{"WorkspaceURIs":["file:///synthetic/agy"]}}}}`))
	s := &serveState{cli: &cli{env: env}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exited := make(chan int, 1)
	go func() { exited <- s.runStats(ctx) }() // In process; no launcher or child binary.
	var stopped bool
	t.Cleanup(func() {
		cancel()
		if !stopped {
			select {
			case <-exited:
			case <-time.After(2 * time.Second):
				t.Error("in-process stats fixture did not stop")
			}
		}
	})
	var live *proto.Conn
	var hello proto.StatsHelloResult
	for ctx.Err() == nil {
		live, hello, err = s.cli.connectStats(ctx)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if hello.Helper != version.Version || hello.Protocol != proto.Version || hello.OTel != nil {
		t.Fatalf("hello=%+v", hello)
	}
	bad := statsClient(t, ctx, home)
	var result proto.StatsHelloResult
	wrong := proto.StatsHelloParams{Protocol: proto.Version, Helper: "fixture", Token: statsFixtureToken}
	err = bad.Call(ctx, proto.MethodHello, wrong, &result)
	requireCode(t, err, proto.CodeUnauthorized)
	if strings.Contains(err.Error(), statsFixtureToken) {
		t.Fatal("stats token was reflected")
	}
	select {
	case <-bad.Done():
	case <-ctx.Done():
		t.Fatal("unauthorized peer was not closed")
	}
	tokFile := path.Join(home, proto.StatsTokenFile)
	token, err := os.ReadFile(tokFile)
	if err != nil {
		t.Fatal(err)
	}
	wrong.Token, wrong.Protocol = string(token), proto.Version+1
	requireCode(t, statsClient(t, ctx, home).Call(ctx, proto.MethodHello, wrong, &result), proto.CodeProtocolMismatch)
	requireCode(t, statsClient(t, ctx, home).Call(ctx, proto.MethodStatsScan, nil, nil), proto.CodeUnauthorized)
	requireCode(t, live.Call(ctx, "fixture.unknown", nil, nil), proto.CodeMethodNotFound)

	var scan proto.StatsScanResult
	if err := live.Call(ctx, proto.MethodStatsScan, proto.StatsScanParams{}, &scan); err != nil || scan.Validate() != nil {
		t.Fatalf("scan=%+v, err=%v", scan, err)
	}
	dir, err := s.cli.openStatsDir(false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	cursor, err := readStatsCursor(dir)
	if err != nil || len(cursor.Files) != len(names) || cursor.ScannedAt != scan.ScannedAt {
		t.Fatalf("cursor files=%d, err=%v", len(cursor.Files), err)
	}
	rows, err := readStatsLedger(ctx, dir, statsRecords, statsFixtureTime.Add(-2*time.Minute), statsFixtureTime.Add(time.Minute), nil)
	if err != nil || len(rows) != 7 {
		t.Fatalf("ledger rows=%d, err=%v", len(rows), err)
	}
	for _, row := range rows {
		if row.Agent == proto.AgentAgy && row.CWD != "/synthetic/agy" {
			t.Fatalf("agy CWD=%q", row.CWD)
		}
	}
	raw, err := os.ReadFile(path.Join(home, proto.StatsCursorFile))
	if err != nil || strings.Contains(string(raw), "fixtureprompt") || strings.Contains(string(raw), "failedfixture") {
		t.Fatal("cursor contained transcript text or could not be read")
	}
	socket := path.Join(home, proto.StatsSocketFile)
	if err := os.Rename(socket, socket+".old"); err != nil {
		t.Fatal(err)
	}
	statsWriteFixture(t, socket, []byte("fixture replacement"))
	statsWriteFixture(t, tokFile, []byte("fixture replacement token"))
	select {
	case code := <-exited:
		stopped = true
		if code != proto.ExitOK {
			t.Fatalf("process exit=%d", code)
		}
	case <-ctx.Done():
		t.Fatal("stats process did not retire on inode replacement")
	}
	for _, name := range []string{socket, tokFile} {
		if b, err := os.ReadFile(name); err != nil || !strings.HasPrefix(string(b), "fixture replacement") {
			t.Fatalf("replacement %s disturbed", path.Base(name))
		}
	}
}

func TestStatsProcessConcurrentStartKeepsSameVersion(t *testing.T) {
	home := t.TempDir()
	first := &serveState{cli: &cli{env: statsTestEnv(home)}}
	second := &serveState{cli: &cli{env: statsTestEnv(home)}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Both parents make the decision to start before either child publishes.
	if first.cli.statsPeerCurrent(ctx) || second.cli.statsPeerCurrent(ctx) {
		t.Fatal("unexpected published stats process")
	}
	finished := make(chan int, 1)
	go func() { finished <- first.runStats(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(2 * time.Second):
			t.Error("first stats process did not stop")
		}
	})
	for !first.cli.statsPeerCurrent(ctx) {
		if ctx.Err() != nil {
			t.Fatal("first stats process did not answer hello")
		}
		time.Sleep(10 * time.Millisecond)
	}
	files := []string{path.Join(home, proto.StatsSocketFile), path.Join(home, proto.StatsTokenFile)}
	before := make([]os.FileInfo, len(files))
	for i, name := range files {
		var err error
		if before[i], err = os.Stat(name); err != nil {
			t.Fatal(err)
		}
	}
	duplicateCtx, cancelDuplicate := context.WithCancel(ctx)
	defer cancelDuplicate()
	duplicate := make(chan int, 1)
	go func() { duplicate <- second.runStats(duplicateCtx) }()
	select {
	case code := <-duplicate:
		if code != proto.ExitOK {
			t.Fatalf("duplicate process exit=%d", code)
		}
	case <-ctx.Done():
		t.Fatal("duplicate stats process did not exit")
	}
	for i, name := range files {
		after, err := os.Stat(name)
		if err != nil || !os.SameFile(before[i], after) {
			t.Fatalf("duplicate process replaced %s: %v", path.Base(name), err)
		}
	}
	if !second.cli.statsPeerCurrent(ctx) {
		t.Fatal("original stats process stopped answering")
	}
}

func TestStatsServeCheckAndRememberRoots(t *testing.T) {
	home := t.TempDir()
	env := statsTestEnv(home)
	starts := make(chan struct{}, 2)
	env.startStats = func(Env) error {
		starts <- struct{}{}
		return errors.New(statsFixtureToken)
	}
	root := path.Join(home, "alternate", "claude-config")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	peer := newServePeer(t, env)
	peer.hello(t)
	select {
	case <-starts:
	case <-time.After(time.Second):
		t.Fatal("hello did not schedule the injected launcher")
	}
	p := proto.SessionsListParams{Agents: []string{proto.AgentClaude}, Roots: map[string][]string{
		proto.AgentClaude: {"~/alternate/*", "~/alternate/claude-config", "~/absent"},
	}}
	if err := peer.call(proto.MethodSessionsList, p, nil); err != nil {
		t.Fatal(err)
	}
	c := &cli{env: env}
	dir, err := c.openStatsDir(false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	roots, err := loadStatsRoots(dir)
	if err != nil || !reflect.DeepEqual(roots, statsRoots{proto.AgentClaude: {root}}) {
		t.Fatalf("roots off disk=%+v, err=%v", roots, err)
	}
	file := path.Join(home, proto.StatsRootsFile)
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.call(proto.MethodSessionsList, p, nil); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(file)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("unchanged roots were republished")
	}
	// The launcher's failure is logged after it returns: wait for the line.
	var logs []byte
	for deadline := time.Now().Add(5 * time.Second); ; {
		logs, err = os.ReadFile(path.Join(home, ".phroura/logs/serve.log"))
		if err == nil && strings.Contains(string(logs), "could not start stats serve") || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil || !strings.Contains(string(logs), "could not start stats serve") ||
		strings.Contains(string(logs), statsFixtureToken) || strings.Contains(peer.logs.String(), statsFixtureToken) {
		t.Fatal("launcher failure did not stay private in serve.log")
	}
}
