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
	probe    func(agent string) (any, error)
	probes   []string // the agents usage.probe asked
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
		case proto.MethodUsageProbe:
			var p proto.UsageProbeParams
			if err := req.Decode(&p); err != nil {
				return nil, err
			}
			s.mu.Lock()
			s.probes = append(s.probes, p.Agent)
			probe := s.probe
			s.mu.Unlock()
			if probe == nil {
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
			}
			return probe(p.Agent)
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

func (s *usageServe) asked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.probes)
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

	// Nothing chosen: nothing shown, nothing waits, no turn reads.
	a.m.Settings.StatusUsage = []string{}
	a.AfterFrame()
	if a.m.Usage != nil || len(timers.fns) != 0 {
		t.Fatalf("off, yet usage %+v, reads waiting %v", a.m.Usage, slices.Collect(mapKeys(timers.fns)))
	}
	a.usageSoon()
	if len(timers.fns) != 0 {
		t.Fatal("a turn's read while off")
	}
	// Chosen again: read at once, shown again.
	a.m.Settings.StatusUsage = []string{"codex.7d"}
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

func usageAgy() *proto.AgentUsage {
	week := []proto.UsageLimit{{Window: proto.UsageFiveHours, Used: 0, ResetsAt: "2026-11-12T10:48:24Z"}, {Window: proto.UsageSevenDays, Used: 8.1253, ResetsAt: "2026-11-18T10:14:39Z"}}
	zero := 0.0
	return &proto.AgentUsage{Agent: proto.AgentAgy, Home: "/home/u/.gemini", At: "2026-11-12T05:48:24Z", Limits: week,
		Groups:  []proto.UsageGroup{{Name: "Gemini Models", Limits: week}, {Name: "Claude and GPT models", Limits: week[:1]}},
		Credits: &proto.UsageCredits{Balance: &zero}}
}

// openUsagePage shows the settings' usage group, wherever the navigation
// puts it.
func openUsagePage(t *testing.T, a *App) {
	t.Helper()
	a.m.Page = view.PageSettings
	for g := range 64 {
		if a.m.Settings.Group = g; a.m.UsagePageOpen() {
			return
		}
	}
	t.Fatal("no usage group")
}

// TestUsagePage checks the usage group (DESIGN §11.7, ADR-0096): the status
// bar's switch off, nothing read until it opens; open, read and agy asked,
// every account shown with its folders, Codex's credits, agy's groups; not
// asked again opening within five minutes, unless Refresh; closed, no reads
// wait.
func TestUsagePage(t *testing.T) {
	a, p, c := deployApp(t, nil)
	timers := &usageTimers{fns: map[time.Duration]func(){}}
	a.after = timers.after
	balance := 9591.35
	s := &usageServe{reply: func(proto.UsageReadParams) (any, error) {
		u := usageEntries()
		u[2].Credits = &proto.UsageCredits{Balance: &balance}
		return proto.UsageReadResult{Usage: u}, nil
	}, probe: func(string) (any, error) { return proto.UsageProbeResult{Usage: usageAgy()}, nil }}
	a.o.ServeDial = s.dial
	a.m.Settings.StatusUsage = []string{}
	a.AfterFrame()
	a.startServe(c, "/helper")
	until(t, p.drain, func() bool { return c.serveClient() != nil && a.usage.conn == c })
	p.drain()
	if s.count() != 0 || s.asked() != 0 {
		t.Fatalf("%d reads, %d asks with the switch off and the page closed", s.count(), s.asked())
	}

	openUsagePage(t, a)
	a.AfterFrame()
	// Asked once, then read again on the answer: the serve keeps it for the
	// status bar too (ADR-0114). The reads' answers as well, not only their
	// sending.
	until(t, p.drain, func() bool {
		return s.count() == 2 && s.asked() == 1 && !a.usage.busy && len(a.m.UsagePage.Sections) == 3 && !a.m.UsagePage.Sections[2].Asking &&
			len(a.m.UsagePage.Sections[0].Accounts) > 0
	})
	// The page's status bar section draws the status bar's accounts, nothing
	// chosen as well (ADR-0114).
	if len(a.m.Usage) == 0 {
		t.Fatal("the page has no status bar usage to draw")
	}
	claude, codex, agy := a.m.UsagePage.Sections[0], a.m.UsagePage.Sections[1], a.m.UsagePage.Sections[2]
	if claude.Agent != "claude" || claude.Source != view.UsageFromStatusline || len(claude.Accounts) != 1 || !slices.Equal(claude.Accounts[0].Homes, []string{"~/.claude"}) {
		t.Fatalf("Claude %+v", claude)
	}
	// Two accounts, both shown, by folder.
	if codex.Source != view.UsageFromRecords || len(codex.Accounts) != 2 || !slices.Equal(codex.Accounts[0].Homes, []string{"~/.codex"}) ||
		codex.Accounts[0].Credits != nil || codex.Accounts[1].Limits[0].Used != 64 || codex.Accounts[1].Credits == nil || codex.Accounts[1].Credits.Balance != balance {
		t.Fatalf("Codex %+v", codex)
	}
	if agy.Agent != proto.AgentAgy || agy.Source != view.UsageFromProbe || agy.Reason != "" || len(agy.Accounts) != 1 {
		t.Fatalf("agy %+v", agy)
	}
	if u := agy.Accounts[0]; !slices.Equal(u.Homes, []string{"~/.gemini"}) || len(u.Groups) != 2 || u.Groups[1].Name != "Claude and GPT models" ||
		u.Limits[1].Used != 8.1253 || u.Credits == nil || u.Credits.Balance != 0 || u.Credits.Unlimited {
		t.Fatalf("agy's account %+v", u)
	}

	// Closed and open again at once: read, not asked.
	a.m.Page = view.PageMain
	a.AfterFrame()
	if len(timers.fns) != 0 || a.m.UsagePage.Sections != nil {
		t.Fatalf("closed, yet reads wait %v, page %+v", slices.Collect(mapKeys(timers.fns)), a.m.UsagePage)
	}
	openUsagePage(t, a)
	a.AfterFrame()
	until(t, p.drain, func() bool { return s.count() == 3 && !a.usage.busy })
	if s.asked() != 1 {
		t.Fatalf("asked %d times within five minutes", s.asked())
	}
	// Refresh: asked again, failing this time; what it told stays.
	s.mu.Lock()
	s.probe = func(string) (any, error) { return nil, proto.Errorf(proto.CodeInternalError, "PRIVATE") }
	s.mu.Unlock()
	a.do(view.Action{Kind: view.DoUsageProbe, Agent: proto.AgentAgy})
	a.do(view.Action{Kind: view.DoUsageProbe, Agent: proto.AgentAgy})
	until(t, p.drain, func() bool { return s.asked() == 2 && a.m.UsagePage.Sections[2].Reason == proto.UsageProbeFailed })
	if agy := a.m.UsagePage.Sections[2]; agy.Asking || len(agy.Accounts) != 1 {
		t.Fatalf("agy after a failed ask %+v", agy)
	}
	p.drain()
	if s.asked() != 2 {
		t.Fatalf("a second Refresh during the ask asked again: %d", s.asked())
	}
	// An answer is old after five minutes: asked again as the page opens.
	a.usage.probes[proto.AgentAgy].at = time.Now().Add(-usageProbeAgain)
	a.m.Page = view.PageMain
	a.AfterFrame()
	openUsagePage(t, a)
	a.AfterFrame()
	until(t, p.drain, func() bool { return s.asked() == 3 && !a.usage.probes[proto.AgentAgy].busy })
}

// usagePage on its own: one Codex account in two folders one card with
// both; no answer and no server, the reason says so.
func TestUsagePageSections(t *testing.T) {
	entries := map[usageKey]proto.AgentUsage{}
	for _, u := range usageEntries() {
		entries[usageKey{u.Agent, u.Home}] = u
	}
	sub := entries[usageKey{"codex", "/home/u/.codex-sub"}]
	sub.Limits = []proto.UsageLimit{{Window: proto.UsageSevenDays, Used: 64, ResetsAt: "2026-11-16T19:00:07Z"}}
	entries[usageKey{"codex", "/home/u/.codex-sub"}] = sub
	old := entries[usageKey{"codex", "/home/u/.codex"}]
	old.Limits = []proto.UsageLimit{{Window: proto.UsageSevenDays, Used: 12, ResetsAt: "2026-11-16T19:00:07Z"}}
	entries[usageKey{"codex", "/home/u/.codex"}] = old
	if codex := usagePage(entries, nil, "/home/u", true).Sections[1]; len(codex.Accounts) != 1 ||
		!slices.Equal(codex.Accounts[0].Homes, []string{"~/.codex", "~/.codex-sub"}) || codex.Accounts[0].Limits[0].Used != 64 {
		t.Fatalf("one account in two folders: %+v", codex)
	}
	page := usagePage(entries, nil, "/home/u", false)
	if len(page.Sections) != 3 || page.Sections[2].Reason != view.UsageOffline || len(page.Sections[2].Accounts) != 0 {
		t.Fatalf("offline %+v", page)
	}
	if page := usagePage(entries, nil, "/home/u", true); page.Sections[2].Reason != "" {
		t.Fatalf("not asked yet, live: %+v", page.Sections[2])
	}
	asked := usageAgy()
	probes := map[string]*usageProbe{proto.AgentAgy: {usage: asked, reason: proto.UsageProbeAPIKey, busy: true}}
	page = usagePage(entries, probes, "/home/u", false)
	if agy := page.Sections[2]; !agy.Asking || agy.Reason != proto.UsageProbeAPIKey || len(agy.Accounts) != 1 || agy.Accounts[0].Homes[0] != "~/.gemini" {
		t.Fatalf("asking %+v", agy)
	}
	// Told before, the server gone since: its card stays, offline said.
	probes[proto.AgentAgy] = &usageProbe{usage: asked}
	if agy := usagePage(entries, probes, "/home/u", false).Sections[2]; agy.Reason != view.UsageOffline || len(agy.Accounts) != 1 {
		t.Fatalf("offline after an answer %+v", agy)
	}
}

// Three folders of one account, the first and second each found it by a
// window of their own with the third: one account, one card.
func TestUsageAccountsJoin(t *testing.T) {
	five := proto.UsageLimit{Window: proto.UsageFiveHours, Used: 10, ResetsAt: "2026-11-22T12:00:07Z"}
	week := proto.UsageLimit{Window: proto.UsageSevenDays, Used: 40, ResetsAt: "2026-11-25T08:49:11Z"}
	entries := map[usageKey]proto.AgentUsage{}
	for _, u := range []proto.AgentUsage{
		{Agent: "codex", Home: "/home/u/.codex-a", At: "2026-11-22T09:00:00Z", Limits: []proto.UsageLimit{five}},
		{Agent: "codex", Home: "/home/u/.codex-b", At: "2026-11-22T09:01:00Z", Limits: []proto.UsageLimit{week}},
		{Agent: "codex", Home: "/home/u/.codex-c", At: "2026-11-22T09:02:00Z", Limits: []proto.UsageLimit{five, week}},
		{Agent: "codex", Home: "/home/u/.codex-d", At: "2026-11-22T09:03:00Z", Limits: []proto.UsageLimit{{Window: proto.UsageSevenDays, Used: 5, ResetsAt: "2026-11-27T01:02:03Z"}}},
	} {
		entries[usageKey{u.Agent, u.Home}] = u
	}
	got := usageAccounts(entries, "codex")
	if len(got) != 2 || len(got[0]) != 3 || got[0][0].Home != "/home/u/.codex-a" || got[0][2].Home != "/home/u/.codex-c" || got[1][0].Home != "/home/u/.codex-d" {
		t.Fatalf("accounts %+v", got)
	}
}

// After a window resets, a directory not used since shares no window with
// one used again: the digests of their accounts still tell they are one;
// different digests are two accounts, the same reset or not (ADR-0099).
func TestUsageAccountsByDigest(t *testing.T) {
	week := func(used float64, reset string) []proto.UsageLimit {
		return []proto.UsageLimit{{Window: proto.UsageSevenDays, Used: used, ResetsAt: reset}}
	}
	balance := func(v float64) *proto.UsageCredits { return &proto.UsageCredits{Balance: &v} }
	const one, two = "5c1f0e7a92d4b836", "0123456789abcdef"
	entries := map[usageKey]proto.AgentUsage{}
	for _, u := range []proto.AgentUsage{
		{Agent: "codex", Home: "/home/u/.codex", At: "2026-11-18T11:53:40Z", Limits: week(63, "2026-11-23T08:49:11Z"), Credits: balance(23022.41), Account: one},
		{Agent: "codex", Home: "/home/u/.codex-sub", At: "2026-11-23T09:54:51Z", Limits: week(0, "2026-11-30T09:54:49Z"), Credits: balance(8115.72), Account: one},
	} {
		entries[usageKey{u.Agent, u.Home}] = u
	}
	page := usagePage(entries, nil, "/home/u", true)
	var codex view.UsageSection
	for _, s := range page.Sections {
		if s.Agent == "codex" {
			codex = s
		}
	}
	if len(codex.Accounts) != 1 {
		t.Fatalf("one account in two directories: %+v", codex.Accounts)
	}
	got := codex.Accounts[0]
	if !slices.Equal(got.Homes, []string{"~/.codex", "~/.codex-sub"}) || got.Limits[0].Used != 0 || !got.Limits[0].ResetsAt.Equal(time.Date(2026, 11, 30, 9, 54, 49, 0, time.UTC)) || got.Credits == nil || got.Credits.Balance != 8115.72 {
		t.Fatalf("merged account %+v", got)
	}
	if shown := usageView(entries, usageKey{"codex", "/home/u/.codex"}, "/home/u"); len(shown) != 1 || shown[0].Home != "" || shown[0].Limits[0].Used != 0 {
		t.Fatalf("status bar %+v", shown)
	}

	// The same reset to the second, other accounts: two.
	entries[usageKey{"codex", "/home/u/.codex-sub"}] = proto.AgentUsage{Agent: "codex", Home: "/home/u/.codex-sub", At: "2026-11-22T09:00:00Z", Limits: week(90, "2026-11-23T08:49:11Z"), Account: two}
	if got := usageAccounts(entries, "codex"); len(got) != 2 {
		t.Fatalf("other accounts joined: %+v", got)
	}
	// One without a digest: the reset tells, as before.
	u := entries[usageKey{"codex", "/home/u/.codex-sub"}]
	u.Account = ""
	entries[usageKey{"codex", "/home/u/.codex-sub"}] = u
	if got := usageAccounts(entries, "codex"); len(got) != 1 || len(got[0]) != 2 {
		t.Fatalf("one without a digest: %+v", got)
	}
}

// Behind another server (ADR-0088), an App keeps the page it showed, which
// is not on the screen: nothing read for it, nothing asked.
func TestUsagePageBehind(t *testing.T) {
	a, p, c := deployApp(t, nil)
	timers := &usageTimers{fns: map[time.Duration]func(){}}
	a.after = timers.after
	s := &usageServe{reply: func(proto.UsageReadParams) (any, error) { return proto.UsageReadResult{Usage: usageEntries()}, nil },
		probe: func(string) (any, error) { return proto.UsageProbeResult{Usage: usageAgy()}, nil }}
	a.o.ServeDial = s.dial
	front := false
	a.o.Current = func() bool { return front }
	a.m.Settings.StatusUsage = []string{}
	openUsagePage(t, a)
	a.AfterFrame()
	a.startServe(c, "/helper")
	until(t, p.drain, func() bool { return c.serveClient() != nil && a.usage.conn == c })
	a.AfterFrame()
	p.drain()
	if s.count() != 0 || s.asked() != 0 || len(timers.fns) != 0 {
		t.Fatalf("behind: %d reads, %d asks, waiting %v", s.count(), s.asked(), slices.Collect(mapKeys(timers.fns)))
	}
	front = true
	a.AfterFrame()
	until(t, p.drain, func() bool { return s.count() == 1 && s.asked() == 1 })
	front = false
	a.AfterFrame()
	if len(timers.fns) != 0 || a.m.UsagePage.Sections != nil {
		t.Fatalf("behind again, yet reads wait %v", slices.Collect(mapKeys(timers.fns)))
	}
}

// An answer coming after its connection went tells nothing of the server
// shown now: not kept, and the page says why it has none.
func TestUsageProbeAfterItsConnection(t *testing.T) {
	a, p, c := deployApp(t, nil)
	gate := make(chan struct{})
	s := &usageServe{reply: func(proto.UsageReadParams) (any, error) { return proto.UsageReadResult{}, nil },
		probe: func(string) (any, error) { <-gate; return proto.UsageProbeResult{Usage: usageAgy()}, nil }}
	a.o.ServeDial = s.dial
	openUsagePage(t, a)
	a.AfterFrame()
	a.startServe(c, "/helper")
	until(t, p.drain, func() bool {
		return s.asked() == 1 && a.m.UsagePage.Sections != nil && a.m.UsagePage.Sections[2].Asking
	})
	a.current = nil
	close(gate)
	until(t, p.drain, func() bool { return !a.usage.probes[proto.AgentAgy].busy })
	a.AfterFrame()
	if agy := a.m.UsagePage.Sections[2]; len(agy.Accounts) != 0 || agy.Asking || agy.Reason != view.UsageOffline {
		t.Fatalf("agy %+v", agy)
	}
	a.current = c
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
