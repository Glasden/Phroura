package app

import (
	"context"
	"io"
	"net"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// usageServe is a serve that answers usage.read with what reply gives, and
// keeps each call's parameters.
type usageServe struct {
	mu       sync.Mutex
	calls    []proto.UsageReadParams
	reply    func(proto.UsageReadParams) (any, error)
	sessions []proto.AgentSession // sessions.list's answer
	lists    int                  // sessions.list calls answered
}

func (s *usageServe) dial(context.Context) (io.ReadWriteCloser, error) {
	client, server := net.Pipe()
	peer := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello, Handler: func(ctx context.Context, req *proto.Request) (any, error) {
		switch req.Method {
		case proto.MethodHello:
			return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u"}, nil
		case proto.MethodTmuxSubscribe:
			return proto.TmuxSnapshot{}, nil
		case proto.MethodPortsSubscribe:
			return proto.PortsSnapshot{}, nil
		case proto.MethodSessionsList:
			// Served one at a time with the rest: it must not wait.
			s.mu.Lock()
			defer s.mu.Unlock()
			s.lists++
			return proto.SessionsListResult{Sessions: slices.Clone(s.sessions)}, nil
		case proto.MethodUsageRead:
			var p proto.UsageReadParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			s.mu.Lock()
			s.calls = append(s.calls, p)
			reply := s.reply
			s.mu.Unlock()
			return reply(p)
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	}})
	go peer.Run()
	return client, nil
}

func (s *usageServe) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *usageServe) last() proto.UsageReadParams {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[len(s.calls)-1]
}

// usageTimers keeps the reads a.after was asked for, by their delay.
type usageTimers struct{ fns map[time.Duration]func() }

func (u *usageTimers) after(d time.Duration, fn func()) func() {
	if d != usagePoll && d != usageAfterTurn {
		return func() {}
	}
	u.fns[d] = fn
	return func() { delete(u.fns, d) }
}

func (u *usageTimers) fire(t *testing.T, d time.Duration) {
	t.Helper()
	fn := u.fns[d]
	if fn == nil {
		t.Fatalf("no read waits %v", d)
	}
	delete(u.fns, d)
	fn()
}

const (
	usageCodexLive = "/home/u/.codex/sessions/2026/11/12/rollout-2026-11-12T09-00-00-live.jsonl"
	usageCodexOld  = "/home/u/.codex/sessions/2026/11/10/rollout-2026-11-10T09-00-00-old.jsonl"
	usageCodexSub  = "/home/u/.codex-sub/sessions/2026/11/11/rollout-2026-11-11T09-00-00-sub.jsonl"
)

func usageEntries() []proto.AgentUsage {
	week := func(used float64) []proto.UsageLimit {
		return []proto.UsageLimit{{Window: proto.UsageSevenDays, Used: used, ResetsAt: "2026-11-16T19:00:00Z"}}
	}
	return []proto.AgentUsage{
		{Agent: "claude", Home: "/home/u/.claude", At: "2026-11-12T05:48:24Z", Limits: []proto.UsageLimit{
			{Window: proto.UsageFiveHours, Used: 1, ResetsAt: "2026-11-12T10:30:00Z"},
			{Window: proto.UsageSevenDays, Used: 41, ResetsAt: "2026-11-16T19:00:00Z"},
		}},
		{Agent: "codex", Home: "/home/u/.codex", At: "2026-11-12T05:40:00Z", Limits: week(12)},
		{Agent: "codex", Home: "/home/u/.codex-sub", At: "2026-11-12T05:45:00Z", Limits: week(64)},
	}
}

// TestUsage checks the status bar's usage (ADR-0043, DESIGN §9.21): read as
// the serve is ready, with the Codex records the hooks and the history tell
// of; an agent's account with the newest numbers, or the session shown's;
// read again each minute and after a turn; none read or shown with the
// setting off.
func TestUsage(t *testing.T) {
	a, p, c := deployApp(t, nil)
	timers := &usageTimers{fns: map[time.Duration]func(){}}
	a.after = timers.after
	s := &usageServe{reply: func(proto.UsageReadParams) (any, error) {
		return proto.UsageReadResult{Usage: usageEntries()}, nil
	}}
	a.o.ServeDial = s.dial
	a.history = []proto.AgentSession{
		{Agent: "codex", Root: "/home/u/.codex", TranscriptPath: usageCodexOld},
		{Agent: "claude", TranscriptPath: "/home/u/.claude/projects/-home-u/c.jsonl"},
		{Agent: "codex", TranscriptPath: usageCodexSub},
		{Agent: "codex", TranscriptPath: "/home/u/.codex/sessions/2026/11/01/rollout-2026-11-01T09-00-00-older.jsonl"},
		{Agent: "codex", TranscriptPath: "relative/sessions/2026/11/01/rollout-x.jsonl"},
	}
	a.statuses = map[string]agentStatus{
		"ph-x": {kind: "codex", chatRecord: usageCodexLive},
		"ph-c": {kind: "claude", chatRecord: "/home/u/.claude-alt/projects/-home-u/c.jsonl"},
	}
	a.AfterFrame()
	a.startServe(c, "/helper")
	until(t, p.drain, func() bool { return s.count() == 1 && len(a.m.Usage) == 2 })
	if want := []string{usageCodexLive, usageCodexOld, usageCodexSub}; !slices.Equal(s.last().Records, want) {
		t.Fatalf("records %q, want %q", s.last().Records, want)
	}
	claude, codex := a.m.Usage[0], a.m.Usage[1]
	if claude.Agent != "claude" || claude.Home != "" || len(claude.Limits) != 2 || claude.Limits[0].Window != 5*time.Hour || claude.Limits[1].Used != 41 ||
		!claude.Limits[0].ResetsAt.Equal(time.Date(2026, 11, 12, 10, 30, 0, 0, time.UTC)) {
		t.Fatalf("Claude's usage: %+v", claude)
	}
	// The newest of two accounts, named.
	if codex.Agent != "codex" || codex.Home != "~/.codex-sub" || codex.Limits[0].Used != 64 {
		t.Fatalf("Codex's usage: %+v", codex)
	}

	// The session shown runs Codex of the other account: its numbers.
	a.m.Shown = "ph-x"
	a.AfterFrame()
	if got := a.m.Usage[1]; got.Home != "~/.codex" || got.Limits[0].Used != 12 {
		t.Fatalf("the session shown's account not shown: %+v", got)
	}

	// Each minute, and a little after a turn ends anywhere.
	timers.fire(t, usagePoll)
	until(t, p.drain, func() bool { return s.count() == 2 && !a.usage.busy })
	a.applyStatus(chana.Status{Session: proto.SessionInfo{Name: "ph-c"}, Params: proto.SessionStatusParams{State: proto.StateIdle, TurnEnd: true}})
	timers.fire(t, usageAfterTurn)
	until(t, p.drain, func() bool { return s.count() == 3 && !a.usage.busy })

	// Off: nothing shown, nothing waits, no turn reads.
	a.m.Settings.StatusUsage = false
	a.AfterFrame()
	if a.m.Usage != nil || len(timers.fns) != 0 {
		t.Fatalf("off, yet usage %+v, reads waiting %v", a.m.Usage, slices.Collect(mapKeys(timers.fns)))
	}
	a.usageSoon()
	if len(timers.fns) != 0 {
		t.Fatal("a turn's read while off")
	}
	// On again: read at once, shown again.
	a.m.Settings.StatusUsage = true
	a.AfterFrame()
	until(t, p.drain, func() bool { return s.count() == 4 && len(a.m.Usage) == 2 })
}

// sessions.list bringing a record the last read did not give: read at once,
// not a minute later (the first read goes before its first answer); another
// answer with nothing new reads nothing.
func TestUsageRecordsFromHistory(t *testing.T) {
	a, p, c := deployApp(t, nil)
	timers := &usageTimers{fns: map[time.Duration]func(){}}
	a.after = timers.after
	s := &usageServe{reply: func(proto.UsageReadParams) (any, error) {
		return proto.UsageReadResult{Usage: usageEntries()}, nil
	}}
	a.o.ServeDial = s.dial
	a.AfterFrame()
	a.startServe(c, "/helper")
	until(t, p.drain, func() bool { return s.count() == 1 && !a.usage.busy && !a.historyBusy })
	if r := s.last().Records; len(r) != 0 {
		t.Fatalf("records with no history: %q", r)
	}
	s.mu.Lock()
	s.sessions = []proto.AgentSession{{Agent: "codex", ID: "c-1", CWD: "/home/u", TranscriptPath: usageCodexSub, UpdatedAt: "2026-11-12T05:45:00Z"}}
	s.mu.Unlock()
	a.loadHistory(c)
	until(t, p.drain, func() bool { return s.count() == 2 && !a.usage.busy })
	if want := []string{usageCodexSub}; !slices.Equal(s.last().Records, want) {
		t.Fatalf("records %q, want %q", s.last().Records, want)
	}
	s.mu.Lock()
	lists := s.lists
	s.mu.Unlock()
	a.loadHistory(c)
	until(t, p.drain, func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.lists == lists+1 && !a.historyBusy })
	p.drain()
	if s.count() != 2 {
		t.Fatalf("%d reads, nothing new to read", s.count())
	}
}

// A serve of another build does not know usage.read: no more reads on it.
func TestUsageUnknownToTheServe(t *testing.T) {
	for _, code := range []int{proto.CodeMethodNotFound, proto.CodeUnsupported} {
		a, p, c := deployApp(t, nil)
		timers := &usageTimers{fns: map[time.Duration]func(){}}
		a.after = timers.after
		s := &usageServe{reply: func(proto.UsageReadParams) (any, error) { return nil, proto.Errorf(code, "no") }}
		a.o.ServeDial = s.dial
		a.AfterFrame()
		a.startServe(c, "/helper")
		until(t, p.drain, func() bool { return s.count() == 1 && !a.usage.busy })
		if !a.usage.off || timers.fns[usagePoll] != nil || a.m.Usage != nil {
			t.Fatalf("code %d: off %v, poll %v, usage %+v", code, a.usage.off, timers.fns[usagePoll] != nil, a.m.Usage)
		}
	}
}

// Other errors keep the numbers shown and read again in a minute; a turn
// that ends during a read reads once more after it.
func TestUsageFailureAndTurnDuringRead(t *testing.T) {
	a, p, c := deployApp(t, nil)
	timers := &usageTimers{fns: map[time.Duration]func(){}}
	a.after = timers.after
	gate := make(chan error)
	s := &usageServe{reply: func(proto.UsageReadParams) (any, error) {
		if err := <-gate; err != nil {
			return nil, err
		}
		return proto.UsageReadResult{Usage: usageEntries()}, nil
	}}
	a.o.ServeDial = s.dial
	a.AfterFrame()
	a.startServe(c, "/helper")
	until(t, p.drain, func() bool { return s.count() == 1 })
	gate <- nil
	until(t, p.drain, func() bool { return !a.usage.busy && len(a.m.Usage) == 2 })
	shown := a.m.Usage

	timers.fire(t, usagePoll)
	until(t, p.drain, func() bool { return s.count() == 2 && a.usage.busy })
	a.usageSoon()
	timers.fire(t, usageAfterTurn)
	gate <- proto.Errorf(proto.CodeInternalError, "PRIVATE")
	until(t, p.drain, func() bool { return s.count() == 3 })
	if !reflect.DeepEqual(a.m.Usage, shown) {
		t.Fatalf("a failed read changed what shows: %+v", a.m.Usage)
	}
	gate <- proto.Errorf(proto.CodeInternalError, "PRIVATE")
	until(t, p.drain, func() bool { return !a.usage.busy && timers.fns[usagePoll] != nil })
	if a.usage.off {
		t.Fatal("an ordinary failure stopped the reads")
	}
}

func TestUsageView(t *testing.T) {
	entries := map[usageKey]proto.AgentUsage{}
	for _, u := range usageEntries() {
		entries[usageKey{u.Agent, u.Home}] = u
	}
	got := usageView(entries, usageKey{"claude", "/home/u/.claude-alt"}, "/home/u")
	if len(got) != 2 || got[0].Agent != "claude" || got[1].Agent != "codex" || got[1].Home != "~/.codex-sub" {
		t.Fatalf("view %+v", got)
	}
	if got := usageView(nil, usageKey{}, "/home/u"); got != nil {
		t.Fatalf("no entries, yet %+v", got)
	}
	var _ = view.AgentUsage{}
}

// One account in two configuration directories (seen on a real server:
// ~/.codex at 63% four days old, ~/.codex-sub at 100%): its window resets
// at the same second, so it is one account, the most used of the window
// shown whichever is focused, and no folder named. Claude's rounded resets
// meeting are no proof (ADR-0095).
func TestUsageViewOneAccountInTwoDirectories(t *testing.T) {
	week := func(used float64, reset string) []proto.UsageLimit {
		return []proto.UsageLimit{{Window: proto.UsageSevenDays, Used: used, ResetsAt: reset}}
	}
	entries := map[usageKey]proto.AgentUsage{}
	for _, u := range []proto.AgentUsage{
		{Agent: "codex", Home: "/home/u/.codex", At: "2026-11-18T11:53:40Z", Limits: week(63, "2026-11-23T08:49:11Z")},
		{Agent: "codex", Home: "/home/u/.codex-sub", At: "2026-11-22T08:38:40Z", Limits: week(100, "2026-11-23T08:49:11Z")},
		{Agent: "claude", Home: "/home/u/.claude", At: "2026-11-22T09:02:09Z", Limits: week(81, "2026-11-23T19:00:00Z")},
		{Agent: "claude", Home: "/home/u/.claude-b", At: "2026-11-22T08:02:09Z", Limits: week(20, "2026-11-23T19:00:00Z")},
	} {
		entries[usageKey{u.Agent, u.Home}] = u
	}
	for _, focus := range []usageKey{{}, {"codex", "/home/u/.codex"}, {"claude", "/home/u/.claude-b"}} {
		got := usageView(entries, focus, "/home/u")
		if len(got) != 2 {
			t.Fatalf("focus %v: %+v", focus, got)
		}
		claude, codex := got[0], got[1]
		if codex.Home != "" || codex.Limits[0].Used != 100 || !codex.At.Equal(time.Date(2026, 11, 22, 8, 38, 40, 0, time.UTC)) {
			t.Fatalf("focus %v: Codex %+v", focus, codex)
		}
		want := "~/.claude"
		if focus.home == "/home/u/.claude-b" {
			want = "~/.claude-b"
		}
		if claude.Home != want {
			t.Fatalf("focus %v: Claude %+v", focus, claude)
		}
	}
	// Another account of Codex, its own reset: two accounts, named.
	entries[usageKey{"codex", "/home/u/.codex-work"}] = proto.AgentUsage{Agent: "codex", Home: "/home/u/.codex-work", At: "2026-11-22T09:00:00Z", Limits: week(5, "2026-11-25T01:02:03Z")}
	if got := usageView(entries, usageKey{"codex", "/home/u/.codex"}, "/home/u")[1]; got.Home != "~/.codex" || got.Limits[0].Used != 100 {
		t.Fatalf("the focused account among two: %+v", got)
	}
	if got := usageView(entries, usageKey{}, "/home/u")[1]; got.Home != "~/.codex-work" || got.Limits[0].Used != 5 {
		t.Fatalf("the account heard of last: %+v", got)
	}
}

// Each read has only the records it was given: Codex's numbers merge by
// window across reads; Claude's file is merged on the server already, and
// its newest stands, less used too (ADR-0095).
func TestUsageMergeAcrossReads(t *testing.T) {
	a, _, _ := deployApp(t, nil)
	week := func(used float64, reset string) []proto.UsageLimit {
		return []proto.UsageLimit{{Window: proto.UsageSevenDays, Used: used, ResetsAt: reset}}
	}
	codex := usageKey{"codex", "/home/u/.codex-sub"}
	claude := usageKey{"claude", "/home/u/.claude"}
	read := func(at string, codexUsed float64, codexReset string, claudeUsed float64) {
		a.mergeUsage([]proto.AgentUsage{
			{Agent: codex.agent, Home: codex.home, At: at, Limits: week(codexUsed, codexReset)},
			{Agent: claude.agent, Home: claude.home, At: at, Limits: week(claudeUsed, "2026-11-23T19:00:00Z")},
		})
	}
	read("2026-11-19T08:02:00Z", 88, "2026-11-23T08:49:11Z", 60)
	read("2026-11-19T08:03:00Z", 87, "2026-11-23T08:49:11Z", 45)
	if got := a.usage.entries[codex]; got.Limits[0].Used != 88 || got.At != "2026-11-19T08:03:00Z" {
		t.Fatalf("Codex %+v", got)
	}
	if got := a.usage.entries[claude]; got.Limits[0].Used != 45 {
		t.Fatalf("Claude %+v", got)
	}
	read("2026-11-19T08:04:00Z", 2, "2026-11-26T08:04:05Z", 45)
	if got := a.usage.entries[codex]; got.Limits[0].Used != 2 {
		t.Fatalf("a later window of Codex not taken: %+v", got)
	}
}

func mapKeys[K comparable, V any](m map[K]V) func(func(K) bool) {
	return func(yield func(K) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
