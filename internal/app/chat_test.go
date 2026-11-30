package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/view"
)

const (
	chatRecord      = "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl"
	chatOther       = "/home/u/.claude/projects/-home-u-proj/9d4e1b.jsonl"
	codexChatRecord = "/home/u/.codex/sessions/2026/11/09/rollout-2026-11-09T09-00-00-019a65de-02c0-7890-9012-345678901234.jsonl"
	piChatRecord    = "/home/u/.pi/agent/sessions/--home-u-proj--/2026-11-17T01-00-00-000Z_019a65de-02c0-7890-9012-345678901234.jsonl"
	// chatMovedRecord is chatRecord's conversation as Claude Code moves it into a
	// worktree it enters.
	chatMovedRecord = "/home/u/.claude/projects/-home-u-proj--claude-worktrees-fix/8f3c2a.jsonl"
)

func TestChatSameRecord(t *testing.T) {
	for _, tc := range []struct {
		kind, a, b string
		want       bool
	}{
		{proto.AgentClaude, chatRecord, "/linked/config/projects/other-project/8f3c2a.jsonl", true},
		{proto.AgentClaude, chatRecord, chatOther, false},
		{proto.AgentCodex, "/config/sessions/2026/11/09/rollout-id.jsonl", "/linked/sessions/2026/11/10/rollout-id.jsonl", true},
		{proto.AgentPi, "/config/sessions/project/id.jsonl", "/linked/sessions/other/id.jsonl", true},
		{proto.AgentClaude, "/unknown/a.jsonl", "/elsewhere/a.jsonl", false},
		{proto.AgentClaude, chatRecord, "/unknown/8f3c2a.jsonl", false},
		{proto.AgentClaude, "/unknown/a.jsonl", "/unknown/a.jsonl", true},
		{"unknown", chatRecord, "/linked/config/projects/project/8f3c2a.jsonl", false},
	} {
		if got := chatSameRecord(tc.kind, tc.a, tc.b); got != tc.want {
			t.Errorf("chatSameRecord(%q, %q, %q) = %v, want %v", tc.kind, tc.a, tc.b, got, tc.want)
		}
	}
}

// chatServe answers Chat's methods over real channel B framing, and records them.
type chatServe struct {
	mu     sync.Mutex
	server *proto.Conn
	subs   []proto.ChatSubscribeParams
	unsubs []string
	pages  []proto.ChatHistoryParams
	subErr error
	page   func(proto.ChatHistoryParams) (proto.ChatHistoryResult, error)
	// pageHit and subHold hold their calls up until something closes them, and the
	// server with them, as it answers in order.
	pageHit chan struct{}
	subHold chan struct{}
	// active is the subscriptions of the last serve, as a helper keeps them, and calls
	// is what reached it, in order. strays are unsubscribes that found nothing.
	active map[string]bool
	calls  []string
	strays []string
	// prompt answers chat.prompt, nothing on the screen without it; prompts are the
	// reads asked for.
	prompt  func(proto.ChatPromptParams) (proto.ChatPromptResult, error)
	prompts []proto.ChatPromptParams
	keys    func(proto.ChatKeysParams) (proto.ChatActionResult, error)
	fill    func(proto.ChatFillParams) (proto.ChatSendResult, error)
	// ready answers chat.ready, ready without it; readies are the checks asked for.
	ready      func(proto.ChatReadyParams) (proto.ChatReadyResult, error)
	readies    []proto.ChatReadyParams
	send       func(proto.ChatSendParams) (proto.ChatSendResult, error)
	sends      []proto.ChatSendParams
	interrupt  func(proto.ChatInterruptParams) (proto.ChatActionResult, error)
	interrupts []proto.ChatInterruptParams
	sendNow    func(proto.ChatSendNowParams) (proto.ChatActionResult, error)
	withdraw   func(proto.ChatWithdrawParams) (proto.ChatWithdrawResult, error)
	models     func(proto.ChatModelsParams) (proto.ChatModelsResult, error)
	commands   func(proto.ChatCommandsParams) (proto.ChatCommandsResult, error)
	files      func(proto.ChatFilesParams) (proto.ChatFilesResult, error)
	shell      proto.Handler
	model      func(proto.ChatModelParams) (proto.ChatModelResult, error)
	modelCalls []proto.ChatModelParams
	// agentModels answers agent.models, nothing listed without it; agentModelAsks are
	// the kinds asked for.
	agentModels    func(proto.AgentModelsParams) (proto.AgentModelsResult, error)
	agentModelAsks []string
	// image answers chat.image, not_found without it; images are the pieces asked for.
	image  func(proto.ChatImageParams) (proto.ChatImageResult, error)
	images []proto.ChatImageParams
	// sessions is what tmux.subscribe answers with.
	sessions []proto.TmuxSession
	// boards are the subscriptions to subagents asked for (ADR-0067), boardUnsubs
	// their ends, and boardActive those the last serve holds; boardErr fails them.
	boards      []proto.SubagentsSubscribeParams
	boardUnsubs []string
	boardActive map[string]bool
	boardErr    error
	// swarms are the subscriptions to a swarm's board asked for (ADR-0110), swarmUnsubs
	// their ends; swarmErr fails them, swarmHistory answers swarm.history, and
	// histories are what it was asked.
	swarms       []proto.SwarmSubscribeParams
	swarmUnsubs  []string
	swarmErr     error
	swarmHistory func(proto.SwarmHistoryParams) (proto.SwarmHistoryResult, error)
	histories    []proto.SwarmHistoryParams
	statsSubs    []proto.StatsSubscribeParams
	statsUnsubs  []string
	statsAnswer  func(*proto.Request, proto.StatsSubscribeParams) error
	turnsSubs    []proto.TurnsSubscribeParams
	turnsUnsubs  int
	turnsResult  proto.TurnsSubscribeResult
	// unsubsLimited is how many stats.unsubscribe calls to come are rate limited, not
	// done; turnsErr fails turns.subscribe, as one that took the subscription and
	// failed on its reply does.
	unsubsLimited int
	turnsErr      error
}

// chatSessions are "one" and "two" as tmux shows them with an agent of kind in each,
// which tells nothing of itself: their statuses stand as those of sessions that are there.
func chatSessions(kind string) []proto.TmuxSession {
	var out []proto.TmuxSession
	for i, name := range []string{"one", "two"} {
		out = append(out, proto.TmuxSession{Name: name, ID: "$" + strconv.Itoa(i+1), Path: "/home/u/proj",
			Windows: []proto.TmuxWindow{{ID: "@" + strconv.Itoa(i+1), Active: true, Panes: []proto.TmuxPane{
				{ID: "%" + strconv.Itoa(i+1), PID: 4700 + i, Active: true, Agent: &proto.PaneAgent{Kind: kind, PID: 4712 + i}}}}}})
	}
	return out
}

func (f *chatServe) dial(context.Context) (io.ReadWriteCloser, error) {
	cc, peer := net.Pipe()
	active, boards := map[string]bool{}, map[string]bool{}
	stats := map[string]bool{}
	tmuxSubscribed := false
	srv := proto.NewConn(peer, proto.ConnOptions{First: proto.MethodHello, Handler: func(ctx context.Context, r *proto.Request) (any, error) {
		switch r.Method {
		case proto.MethodHello:
			return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Tmux: proto.Tool{Available: true}, Git: proto.Tool{Available: true}}, nil
		case proto.MethodTmuxSubscribe:
			tmuxSubscribed = true
			f.mu.Lock()
			defer f.mu.Unlock()
			return proto.TmuxSnapshot{Sessions: slices.Clone(f.sessions)}, nil
		case proto.MethodTurnsSubscribe:
			if !tmuxSubscribed {
				return nil, proto.Errorf(proto.CodeInvalidParams, "turns requires tmux.subscribe on this serve")
			}
			var p proto.TurnsSubscribeParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.turnsSubs = append(f.turnsSubs, p)
			if f.turnsErr != nil {
				return nil, f.turnsErr
			}
			return f.turnsResult, nil
		case proto.MethodTurnsUnsubscribe:
			f.mu.Lock()
			defer f.mu.Unlock()
			f.turnsUnsubs++
			return proto.TurnsUnsubscribeResult{}, nil
		case proto.MethodPortsSubscribe:
			return proto.PortsSnapshot{Ports: []proto.Port{}}, nil
		case proto.MethodSessionsList:
			return proto.SessionsListResult{Sessions: []proto.AgentSession{}}, nil
		case proto.MethodChatSubscribe:
			var p proto.ChatSubscribeParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.subs = append(f.subs, p)
			hold := f.subHold
			f.mu.Unlock()
			if hold != nil {
				<-hold
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.subErr != nil {
				return nil, f.subErr
			}
			if active[p.SubscriptionID] {
				return nil, proto.Errorf(proto.CodeInvalidParams, "already active")
			}
			active[p.SubscriptionID] = true
			f.calls = append(f.calls, "sub "+p.SubscriptionID)
			return struct{}{}, nil
		case proto.MethodChatUnsubscribe:
			var p proto.ChatUnsubscribeParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.unsubs = append(f.unsubs, p.SubscriptionID)
			if !active[p.SubscriptionID] {
				f.strays = append(f.strays, p.SubscriptionID)
				return nil, proto.Errorf(proto.CodeNotFound, "no such subscription")
			}
			delete(active, p.SubscriptionID)
			f.calls = append(f.calls, "unsub "+p.SubscriptionID)
			return struct{}{}, nil
		case proto.MethodSubagentsSubscribe:
			var p proto.SubagentsSubscribeParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.boards = append(f.boards, p)
			if f.boardErr != nil {
				return nil, f.boardErr
			}
			if boards[p.SubscriptionID] {
				return nil, proto.Errorf(proto.CodeInvalidParams, "already active")
			}
			boards[p.SubscriptionID] = true
			return struct{}{}, nil
		case proto.MethodSubagentsUnsubscribe:
			var p proto.SubagentsUnsubscribeParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.boardUnsubs = append(f.boardUnsubs, p.SubscriptionID)
			if !boards[p.SubscriptionID] {
				return nil, proto.Errorf(proto.CodeNotFound, "subagents subscription does not exist")
			}
			delete(boards, p.SubscriptionID)
			return struct{}{}, nil
		case proto.MethodSwarmSubscribe:
			var p proto.SwarmSubscribeParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.swarms = append(f.swarms, p)
			if f.swarmErr != nil {
				return nil, f.swarmErr
			}
			return struct{}{}, nil
		case proto.MethodSwarmUnsubscribe:
			var p proto.SwarmUnsubscribeParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.swarmUnsubs = append(f.swarmUnsubs, p.SubscriptionID)
			return struct{}{}, nil
		case proto.MethodSwarmHistory:
			var p proto.SwarmHistoryParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.histories = append(f.histories, p)
			answer := f.swarmHistory
			f.mu.Unlock()
			if answer == nil {
				return nil, proto.Errorf(proto.CodeNotFound, "swarm subscription does not exist")
			}
			return answer(p)
		case proto.MethodStatsSubscribe:
			var p proto.StatsSubscribeParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.statsSubs = append(f.statsSubs, p)
			answer := f.statsAnswer
			f.mu.Unlock()
			if answer != nil {
				if err := answer(r, p); err != nil {
					return nil, err
				}
			}
			stats[p.SubscriptionID] = true
			return struct{}{}, nil
		case proto.MethodStatsUnsubscribe:
			var p proto.StatsUnsubscribeParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.statsUnsubs = append(f.statsUnsubs, p.SubscriptionID)
			if f.unsubsLimited > 0 {
				f.unsubsLimited--
				return nil, proto.Errorf(proto.CodeRateLimited, "too many requests")
			}
			if !stats[p.SubscriptionID] {
				return nil, proto.Errorf(proto.CodeNotFound, "stats subscription does not exist")
			}
			delete(stats, p.SubscriptionID)
			return struct{}{}, nil
		case proto.MethodChatHistory:
			var p proto.ChatHistoryParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.pages = append(f.pages, p)
			page := f.page
			f.mu.Unlock()
			if f.pageHit != nil {
				<-f.pageHit
			}
			return page(p)
		case proto.MethodChatPrompt:
			var p proto.ChatPromptParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.prompts = append(f.prompts, p)
			answer := f.prompt
			f.mu.Unlock()
			if answer == nil {
				return proto.ChatPromptResult{Last: -1, Cols: 120, Rows: 40}, nil
			}
			return answer(p)
		case proto.MethodChatKeys:
			var p proto.ChatKeysParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			answer := f.keys
			f.mu.Unlock()
			if answer == nil {
				return proto.ChatActionResult{Sent: true}, nil
			}
			return answer(p)
		case proto.MethodChatFill:
			var p proto.ChatFillParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			answer := f.fill
			f.mu.Unlock()
			if answer == nil {
				return proto.ChatSendResult{Sent: true}, nil
			}
			return answer(p)
		case proto.MethodChatReady:
			var p proto.ChatReadyParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.readies = append(f.readies, p)
			answer := f.ready
			f.mu.Unlock()
			if answer == nil {
				return proto.ChatReadyResult{Ready: true}, nil
			}
			return answer(p)
		case proto.MethodChatSend:
			var p proto.ChatSendParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.sends = append(f.sends, p)
			answer := f.send
			f.mu.Unlock()
			if answer == nil {
				return proto.ChatSendResult{Sent: true}, nil
			}
			return answer(p)
		case proto.MethodChatInterrupt:
			var p proto.ChatInterruptParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.interrupts = append(f.interrupts, p)
			answer := f.interrupt
			f.mu.Unlock()
			if answer == nil {
				return proto.ChatActionResult{Sent: true}, nil
			}
			return answer(p)
		case proto.MethodChatSendNow:
			var p proto.ChatSendNowParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			answer := f.sendNow
			f.mu.Unlock()
			if answer != nil {
				return answer(p)
			}
		case proto.MethodChatWithdraw:
			var p proto.ChatWithdrawParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			answer := f.withdraw
			f.mu.Unlock()
			if answer != nil {
				return answer(p)
			}
		case proto.MethodChatModels:
			var p proto.ChatModelsParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			answer := f.models
			f.mu.Unlock()
			if answer != nil {
				return answer(p)
			}
		case proto.MethodChatCommands:
			var p proto.ChatCommandsParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			answer := f.commands
			f.mu.Unlock()
			if answer != nil {
				return answer(p)
			}
		case proto.MethodChatFiles:
			var p proto.ChatFilesParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			answer := f.files
			f.mu.Unlock()
			if answer != nil {
				return answer(p)
			}
		case proto.MethodShellRun, proto.MethodShellCancel, proto.MethodShellForward, proto.MethodShellComplete:
			if f.shell != nil {
				return f.shell(ctx, r)
			}
		case proto.MethodChatModel:
			var p proto.ChatModelParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.modelCalls = append(f.modelCalls, p)
			answer := f.model
			f.mu.Unlock()
			if answer != nil {
				return answer(p)
			}
			return proto.ChatModelResult{Sent: true}, nil
		case proto.MethodAgentModels:
			var p proto.AgentModelsParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.agentModelAsks = append(f.agentModelAsks, p.Agent)
			answer := f.agentModels
			f.mu.Unlock()
			if answer == nil {
				return proto.AgentModelsResult{Models: []proto.AgentModelOption{}}, nil
			}
			return answer(p)
		case proto.MethodChatImage:
			var p proto.ChatImageParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.images = append(f.images, p)
			answer := f.image
			f.mu.Unlock()
			if answer == nil {
				return nil, proto.Errorf(proto.CodeNotFound, "chat image does not exist")
			}
			return answer(p)
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
	}})
	f.mu.Lock()
	f.server, f.active, f.boardActive = srv, active, boards
	f.mu.Unlock()
	go srv.Run()
	return cc, nil
}

func (f *chatServe) rows(t *testing.T, e proto.ChatRowsParams) {
	t.Helper()
	if e.Rows == nil {
		e.Rows = []proto.ChatRow{}
	}
	f.mu.Lock()
	s := f.server
	if e.Ended {
		delete(f.active, e.SubscriptionID)
	}
	f.mu.Unlock()
	if err := s.Notify(proto.NotifyChatRows, e); err != nil {
		t.Fatal(err)
	}
}

// board sends a subagents.changed event.
func (f *chatServe) board(t *testing.T, e proto.SubagentsChangedParams) {
	t.Helper()
	f.mu.Lock()
	s := f.server
	f.mu.Unlock()
	if err := s.Notify(proto.NotifySubagentsChanged, e); err != nil {
		t.Fatal(err)
	}
}

// swarmPosts sends a swarm.posts event.
func (f *chatServe) swarmPosts(t *testing.T, e proto.SwarmPostsParams) {
	t.Helper()
	f.mu.Lock()
	s := f.server
	f.mu.Unlock()
	if err := s.Notify(proto.NotifySwarmPosts, e); err != nil {
		t.Fatal(err)
	}
}

func (f *chatServe) swarmSubscribes() []proto.SwarmSubscribeParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.swarms)
}

func (f *chatServe) swarmUnsubscribes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.swarmUnsubs)
}

func (f *chatServe) swarmHistories() []proto.SwarmHistoryParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.histories)
}

func (f *chatServe) boardSubscribes() []proto.SubagentsSubscribeParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.boards)
}

func (f *chatServe) boardUnsubscribes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.boardUnsubs)
}

// boardNow is what subscriptions to subagents the last serve holds, in no order.
func (f *chatServe) boardNow() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for id := range f.boardActive {
		out = append(out, id)
	}
	return out
}

func (f *chatServe) subscribes() []proto.ChatSubscribeParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.subs)
}

func (f *chatServe) answerSend(result proto.ChatSendResult, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.send = func(proto.ChatSendParams) (proto.ChatSendResult, error) { return result, err }
}

func (f *chatServe) sendCalls() []proto.ChatSendParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sends)
}

func (f *chatServe) interruptCalls() []proto.ChatInterruptParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.interrupts)
}

func (f *chatServe) unsubscribes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.unsubs)
}

// subscribedNow is what the last serve holds, in no order.
func (f *chatServe) subscribedNow() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for id := range f.active {
		out = append(out, id)
	}
	return out
}

func (f *chatServe) strayCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.strays)
}

func (f *chatServe) promptReads() []proto.ChatPromptParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.prompts)
}

// answerPrompt has chat.prompt find what screen says, read for read: the last stays.
func (f *chatServe) answerPrompt(screens ...proto.ChatPromptResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompt = func(proto.ChatPromptParams) (proto.ChatPromptResult, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		r := screens[0]
		if len(screens) > 1 {
			screens = screens[1:]
		}
		return r, nil
	}
}

func (f *chatServe) history() []proto.ChatHistoryParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.pages)
}

type chatHarness struct {
	a      *App
	p      *fakePlatform
	c      *connection
	f      *chatServe
	timers *[]*fakeTimer
}

// chatApp is an app on a ready channel B, showing the session "one" of "one" and "two".
func chatApp(t *testing.T) *chatHarness {
	t.Helper()
	return chatAppWithServe(t, &chatServe{sessions: chatSessions(proto.AgentClaude)})
}

func chatAppWithServe(t *testing.T, f *chatServe) *chatHarness {
	t.Helper()
	a, p, c := fileApp(t, &fileServer{})
	timers := &[]*fakeTimer{}
	a.after = func(d time.Duration, fn func()) func() {
		timer := &fakeTimer{d: d, fn: fn}
		*timers = append(*timers, timer)
		return func() { timer.stopped = true }
	}
	a.m.Mounted, a.m.Shown = []string{"one", "two"}, "one"
	a.o.ServeDial = f.dial
	a.startServe(c, "/helper")
	until(t, p.drain, func() bool { return c.chatQueue != nil && a.tmux != nil && len(a.tmux.Sessions) == 2 })
	return &chatHarness{a: a, p: p, c: c, f: f, timers: timers}
}

func chatHook(name, state, file string) chana.Status {
	return chana.Status{Session: proto.SessionInfo{Name: name}, Origin: proto.Origin{Via: proto.ViaHook},
		Params: proto.SessionStatusParams{State: state,
			Agent: &proto.StatusAgent{Kind: proto.AgentClaude, SessionID: "8f3c2a", TranscriptPath: file}}}
}

// shown puts "one" on Chat, and gives its first event: rows at 100 and 200.
func (h *chatHarness) shown(t *testing.T) *view.ChatPane {
	t.Helper()
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	id := h.f.subscribes()[0].SubscriptionID
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 100, End: 300, Rows: []proto.ChatRow{
		{Offset: 100, Kind: proto.ChatKindUser, Text: "hello"}, {Offset: 200, Kind: proto.ChatKindText, Text: "hi"}}})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive })
	return pane
}

func TestOpenCodeChatUsesBoundSessionAndKeepsRunningStream(t *testing.T) {
	h := chatApp(t)
	const sid = "ses_demo"
	h.a.applySelf("one", proto.PaneAgent{Kind: proto.AgentOpenCode, PID: 4712, State: proto.StateIdle, SessionID: sid}, time.Now())
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	sub := h.f.subscribes()[0]
	if sub.AgentSessionID != sid || sub.Session != "one" || sub.Path != "" {
		t.Fatalf("API subscription: %+v", sub)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Reset: true, File: sid, State: proto.StateIdle})
	cs := h.a.chats["one"]
	until(t, h.p.drain, func() bool { return cs.pane.Phase == view.ChatLive })
	if cs.board.id != "" || len(h.f.boardSubscribes()) != 0 {
		t.Fatal("OpenCode API session opened a file-backed subagents subscription")
	}
	requests := make(chan proto.ChatSendParams, 1)
	h.f.mu.Lock()
	h.f.send = func(p proto.ChatSendParams) (proto.ChatSendResult, error) {
		requests <- p
		return proto.ChatSendResult{Sent: true}, nil
	}
	h.f.mu.Unlock()
	const prompt = "Check the bridge."
	cs.pane.Draft = prompt
	h.a.chatSend("one", prompt, false)
	until(t, h.p.drain, func() bool { return cs.pane.Draft == "" && len(requests) == 1 })
	if p := <-requests; p.AgentSessionID != sid || p.AgentPID != 0 || p.Session != "one" || p.Text != prompt || p.TranscriptPath != "" {
		t.Fatalf("API send: %+v", p)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, File: sid, State: proto.StateRunning, End: 2, Replace: true,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: prompt}, {Offset: 1, Kind: proto.ChatKindText, Text: "Checking"}}})
	until(t, h.p.drain, func() bool { return cs.apiState == proto.StateRunning })
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	if cs.id != sub.SubscriptionID {
		t.Fatal("turn in progress lost its SSE subscription when switching to terminal")
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, File: sid, State: proto.StateIdle, Start: 1, End: 2, Replace: true,
		Rows: []proto.ChatRow{{Offset: 1, Kind: proto.ChatKindText, Text: "Checked"}}})
	until(t, h.p.drain, func() bool { return cs.apiState == proto.StateIdle })
	if rows := cs.pane.Rows(); len(rows) != 2 || rows[0].Text != prompt || rows[1].Text != "Checked" {
		t.Fatalf("rows after returning to terminal: %+v", rows)
	}
	h.a.applySelf("one", proto.PaneAgent{Kind: proto.AgentOpenCode, PID: 4712}, time.Now())
	h.a.AfterFrame()
	if h.a.chats["one"] != cs || !cs.pane.Available || cs.id != sub.SubscriptionID {
		t.Fatalf("snapshot without state changed Chat: available %v, subscription %q", cs.pane.Available, cs.id)
	}
	if rows := cs.pane.Rows(); len(rows) != 2 || rows[0].Text != prompt || rows[1].Text != "Checked" {
		t.Fatalf("rows after snapshot without state: %+v", rows)
	}

	h.a.applySelf("one", proto.PaneAgent{Kind: proto.AgentOpenCode, PID: 4712, State: proto.StateIdle}, time.Now())
	if h.a.chats["one"] != cs || !cs.pane.Available || cs.path != "" || cs.id != "" || len(cs.pane.Rows()) != 0 {
		t.Fatalf("returned home: available %v, path %q, subscription %q, rows %+v", cs.pane.Available, cs.path, cs.id, cs.pane.Rows())
	}
	until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 1 })
	if got := h.f.unsubscribes()[0]; got != sub.SubscriptionID {
		t.Fatalf("home unsubscribed %q, want %q", got, sub.SubscriptionID)
	}

	h.a.applySelf("one", proto.PaneAgent{Kind: proto.AgentOpenCode, PID: 4712, State: proto.StateIdle, SessionID: sid}, time.Now())
	if h.a.chats["one"] != cs || !cs.pane.Available || cs.path != sid {
		t.Fatalf("reopened conversation: available %v, path %q", cs.pane.Available, cs.path)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	if reopened := h.f.subscribes()[1]; reopened.SubscriptionID == sub.SubscriptionID || reopened.SubscriptionID != cs.id || reopened.AgentSessionID != sid {
		t.Fatalf("reopened subscription: %+v", reopened)
	}
}

// retries are the timers on the way that aren't some other part of the app's.
func (h *chatHarness) retries() int {
	n := 0
	for _, timer := range *h.timers {
		// A retry waits a whole number of seconds; what else the sessions being there
		// sets going waits for what is left of something.
		if !timer.stopped && timer.d != historySoonDelay && timer.d != statusGrace+time.Second && timer.d%chatRetryFirst == 0 {
			n++
		}
	}
	return n
}

func (h *chatHarness) fireTimers() {
	for _, timer := range *h.timers {
		if !timer.stopped {
			timer.stopped = true
			timer.fn()
		}
	}
}

func chatTexts(p *view.ChatPane) []string {
	var out []string
	for _, it := range p.Items() {
		out = append(out, it.Text)
	}
	return out
}

// TestChatHooksDoNotTakeOver: what an agent reports offers its Chat, and goes no further
// (AGENTS.md invariant 4): nothing shows, moves or subscribes until the user chooses.
func TestChatHooksDoNotTakeOver(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("two", proto.StateRunning, chatRecord))
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	for _, name := range []string{"one", "two"} {
		p := h.a.m.Chats[name]
		if p == nil || !p.Available || p.On {
			t.Fatalf("%s: %+v", name, p)
		}
	}
	h.p.drain()
	if h.a.m.Shown != "one" || len(h.f.subscribes()) != 0 {
		t.Fatalf("shown %q, subscribed %v", h.a.m.Shown, h.f.subscribes())
	}
	// And one that shows stays as the user left it, whatever comes after.
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
	if h.a.m.Chats["one"].On {
		t.Fatal("a hook showed the Chat the user had left")
	}
}

func TestChatNeedsAKnownAgentAndAValidRecord(t *testing.T) {
	h := chatApp(t)
	st := chatHook("one", proto.StateRunning, "relative/8f3c2a.jsonl")
	h.a.applyStatus(st)
	st = chatHook("one", proto.StateRunning, chatRecord)
	st.Params.Agent.Kind = proto.AgentGemini
	h.a.applyStatus(st)
	h.a.applyStatus(chatHook("one", proto.StateRunning, ""))
	if len(h.a.m.Chats) != 0 {
		t.Fatalf("offered: %v", h.a.m.Chats)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
}

func TestCodexChatSubscribesAndSends(t *testing.T) {
	h := chatApp(t)
	st := chatHook("one", proto.StateIdle, codexChatRecord)
	st.Params.Agent.Kind = proto.AgentCodex
	st.Origin.Agent = &proto.AgentOrigin{Kind: proto.AgentCodex, PID: 100}
	h.a.applyStatus(st)
	pane := h.a.m.Chats["one"]
	if pane == nil || !pane.Available || pane.On || pane.ReadOnly() || len(h.f.subscribes()) != 0 {
		t.Fatalf("hook offered %+v, subscriptions %v", pane, h.f.subscribes())
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	sub := h.f.subscribes()[0]
	if sub.Agent != proto.AgentCodex || sub.Path != codexChatRecord || sub.Session != "one" {
		t.Fatalf("subscribed %+v", sub)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Reset: true, File: "1:2", Start: 100, End: 300, Rows: []proto.ChatRow{
		{Offset: 100, Kind: proto.ChatKindUser, Text: "hello"}, {Offset: 200, Kind: proto.ChatKindText, Text: "hi"}}})
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive })
	if got := chatTexts(pane); !slices.Equal(got, []string{"hello", "hi"}) {
		t.Fatalf("rows %q", got)
	}

	term := h.term(t, "one")
	h.a.setup = &setupConnection{c: h.c, report: &proto.SetupReport{Targets: []proto.SetupTarget{
		{Agent: proto.AgentCodex, Kind: proto.SetupHooks, Path: "/home/u/.codex/hooks.json", Status: proto.SetupUntrusted},
	}}}
	h.a.AfterFrame()
	if pane.Send != view.ChatSendUntrusted {
		t.Fatalf("before approval: send %v", pane.Send)
	}
	pane.Draft = "hello"
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: pane.Draft})
	if pane.Draft != "hello" || len(h.f.sendCalls()) != 0 {
		t.Fatal("sent before the hooks were approved")
	}
	h.a.setup.report.Targets[0].Status = proto.SetupOK
	// A restored Chat may first hear from the thread that generates the title.
	delete(h.a.statuses, "one")
	notify := chatHook("one", proto.StateIdle, "")
	notify.Origin.Agent = st.Origin.Agent
	notify.Params.Agent.Kind = proto.AgentCodex
	notify.Params.Agent.SessionID = "title"
	h.a.applyStatus(notify)
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: pane.Draft})
	if pane.Send != view.ChatSendUnknown || pane.Draft != "hello" || len(h.f.sendCalls()) != 0 {
		t.Fatalf("title notified: send %v, draft %q, checks %v", pane.Send, pane.Draft, h.f.sendCalls())
	}
	st.Params.State = proto.StateRunning
	h.a.applyStatus(st)
	notify.Params.Agent.SessionID = st.Params.Agent.SessionID
	h.a.applyStatus(notify)
	if pane.Send != view.ChatSendUnknown {
		t.Fatalf("pathless idle while running: send %v", pane.Send)
	}
	st.Params.State = proto.StateRunning
	h.a.applyStatus(st)
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: "hello"})
	if pane.Send != view.ChatSendRunning || pane.Sending || pane.Steer != "" {
		t.Fatalf("running without steer: send %v, sending %v, steer %q", pane.Send, pane.Sending, pane.Steer)
	}
	h.a.do(view.Action{Kind: view.DoChatInterrupt, Session: "one"})
	until(t, h.p.drain, func() bool { return !pane.Sending })
	wantInterrupt := proto.ChatInterruptParams{Session: "one", Agent: proto.AgentCodex}
	if got := h.f.interruptCalls(); !slices.Equal(got, []proto.ChatInterruptParams{wantInterrupt}) {
		t.Fatalf("interrupts %+v", got)
	}
	st.Params.State = proto.StateWaiting
	h.a.applyStatus(st)
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: "hello"})
	h.a.do(view.Action{Kind: view.DoChatInterrupt, Session: "one"})
	if pane.Send != view.ChatSendWaiting || pane.Sending || h.a.chats["one"].prompt.on {
		t.Fatalf("waiting: send %v, sending %v, prompt %v", pane.Send, pane.Sending, h.a.chats["one"].prompt.on)
	}
	st.Params.State = proto.StateIdle
	h.a.applyStatus(st)
	// The main thread's redundant notify can preserve the preceding Stop hook.
	h.a.applyStatus(notify)
	if pane.Send != view.ChatSendReady {
		t.Fatalf("main notified after Stop: send %v", pane.Send)
	}
	for _, command := range []string{"/model", "  !echo hi", "\x1b/exit"} {
		pane.Draft = command
		h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: command})
		if pane.Send != view.ChatSendCommand || pane.Draft != command || len(h.f.sendCalls()) != 0 {
			t.Fatalf("command %q: send %v, draft %q", command, pane.Send, pane.Draft)
		}
	}
	h.f.answerSend(proto.ChatSendResult{Reason: proto.ChatReadyComposer}, nil)
	h.sendViaServe(t, pane, "hello", false)
	if pane.Send != view.ChatSendComposer || pane.Draft != "hello" {
		t.Fatalf("busy composer: send %v, draft %q", pane.Send, pane.Draft)
	}
	h.f.answerSend(proto.ChatSendResult{Sent: true}, nil)
	h.sendViaServe(t, pane, "hello\nworld", false)

	chatReadyAttachments(h, "/uploads/codex shot.png")
	h.sendViaServe(t, pane, "", false)
	if pane.Sending || pane.Sent != 2 || len(pane.Attachments) != 0 {
		t.Fatalf("image-only send: sending %v, sent %d, attachments %+v", pane.Sending, pane.Sent, pane.Attachments)
	}
	got := h.f.sendCalls()
	want := []proto.ChatSendParams{
		{Session: "one", Agent: proto.AgentCodex, TranscriptPath: codexChatRecord, Text: "hello"},
		{Session: "one", Agent: proto.AgentCodex, TranscriptPath: codexChatRecord, Text: "hello\nworld"},
		{Session: "one", Agent: proto.AgentCodex, TranscriptPath: codexChatRecord, Attachments: []string{"/uploads/codex shot.png"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sends %+v", got)
	}
	if term.input() != "" || len(h.f.readyChecks()) != 0 {
		t.Fatalf("terminal input %q, ready calls %v", term.input(), h.f.readyChecks())
	}
}

func TestChatSubscribesOnlyWhileItShows(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	first := h.f.subscribes()[0]
	if first.After != nil || first.File != "" || first.Path != chatRecord || first.Agent != proto.AgentClaude {
		t.Fatalf("first subscription: %+v", first)
	}
	if got := chatTexts(pane); !slices.Equal(got, []string{"hello", "hi"}) || pane.More != true {
		t.Fatalf("rows %q, more %v", got, pane.More)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: first.SubscriptionID, Start: 300, End: 400,
		Rows: []proto.ChatRow{{Offset: 300, Kind: proto.ChatKindText, Text: "more"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })

	// Another session shown: nothing of this one's goes over the wire any more.
	h.a.m.Shown = "two"
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return slices.Equal(h.f.unsubscribes(), []string{first.SubscriptionID}) })
	if pane.Phase != view.ChatLive {
		t.Fatalf("hidden, phase %d: it goes on from where it was", pane.Phase)
	}
	// Late, from before the server took that in.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: first.SubscriptionID, Start: 400, End: 500,
		Rows: []proto.ChatRow{{Offset: 400, Kind: proto.ChatKindText, Text: "late"}}})
	h.p.drain()

	// Back: it goes on from where it was, on a new ID, keeping the rows.
	h.a.m.Shown = "one"
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	second := h.f.subscribes()[1]
	if second.After == nil || *second.After != 400 || second.File != "1:2" || second.SubscriptionID == first.SubscriptionID {
		t.Fatalf("second subscription: %+v", second)
	}
	if got := chatTexts(pane); !slices.Equal(got, []string{"hello", "hi", "more"}) {
		t.Fatalf("rows %q", got)
	}

	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 2 })
}

// TestChatNotThereYetLoadsAsItShowsAgain: a record not there yet, as a new session's
// before its first message, is read from the start as the Chat shows again, what it held
// coming by a reset: the view puts the box where that leaves it at once (DESIGN §9.20).
// Meanwhile the Chat shows what it showed.
func TestChatNotThereYetLoadsAsItShowsAgain(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateIdle, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.f.subscribes()[0].SubscriptionID, Reset: true})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive })

	h.a.m.Shown = "two"
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 1 })

	h.a.m.Shown = "one"
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	second := h.f.subscribes()[1]
	if second.After != nil || pane.Phase != view.ChatLive {
		t.Fatalf("second subscription %+v, phase %d", second, pane.Phase)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: second.SubscriptionID, Reset: true, File: "1:2", Start: 0, End: 100,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "hello"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 1 })
	if got := chatTexts(pane); !slices.Equal(got, []string{"hello"}) || pane.Phase != view.ChatLive {
		t.Fatalf("rows %q, phase %d", got, pane.Phase)
	}
}

func TestChatResumesWhenChannelBComesBack(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.f.mu.Lock()
	old := h.f.server
	h.f.mu.Unlock()
	_ = old.Close()
	until(t, h.p.drain, func() bool {
		subs := h.f.subscribes()
		return len(subs) == 2 && subs[1].After != nil
	})
	sub := h.f.subscribes()[1]
	if *sub.After != 300 || sub.File != "1:2" {
		t.Fatalf("resumed with %+v", sub)
	}
	if len(pane.Items()) != 2 || pane.Phase != view.ChatLive {
		t.Fatalf("lost what it held: %d rows, phase %d", len(pane.Items()), pane.Phase)
	}
	// The channel is new, and the old stream's end of it won't come: a new one works.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Start: 300, End: 400,
		Rows: []proto.ChatRow{{Offset: 300, Kind: proto.ChatKindText, Text: "more"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
}

// TestChatEndedStartsOver: an ended event's position says nothing (protocol §6.13, 0 and
// 0 if it couldn't be read), and what comes next replaces what shows.
func TestChatEndedStartsOver(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	id := h.f.subscribes()[0].SubscriptionID
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Ended: true})
	until(t, h.p.drain, func() bool { return h.a.chats["one"].id == "" })
	h.a.AfterFrame()
	h.p.drain()
	if len(h.f.subscribes()) != 1 || len(pane.Items()) != 2 {
		t.Fatalf("before the retry's time: %d subscriptions, %d rows", len(h.f.subscribes()), len(pane.Items()))
	}
	h.fireTimers()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	sub := h.f.subscribes()[1]
	if sub.After != nil || sub.File != "" {
		t.Fatalf("resumed what ended: %+v", sub)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Reset: true, File: "1:3", Start: 0, End: 50,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "new"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 1 })
	if pane.Items()[0].Text != "new" || pane.More || h.a.chats["one"].wait != 0 {
		t.Fatalf("after the reset: %q, more %v, wait %v", chatTexts(pane), pane.More, h.a.chats["one"].wait)
	}
}

// TestChatSaysWhereTheAgentWorks: the line under the box shows what the record says last
// of the session (protocol §6.13), an event with no meta leaving it as it was, and till
// the record says anything, the session's directory with no branch.
func TestChatSaysWhereTheAgentWorks(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	cs := h.a.chats["one"]
	// What the hooks said of the session, as the harness's snapshot has no row to keep it.
	hooked := func() {
		h.a.statuses["one"] = agentStatus{state: proto.StateRunning, cwd: "/home/u/hook"}
		h.a.chatWhere("one", cs)
	}
	hooked()
	if pane.Dir != "/home/u/hook" || pane.Branch != "" {
		t.Fatalf("before the record says: %q on %q", pane.Dir, pane.Branch)
	}
	id := h.f.subscribes()[0].SubscriptionID
	// Only the session's facts changed: no rows, and they still count.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 300, End: 350, Rows: []proto.ChatRow{},
		Meta: &proto.ChatMeta{CWD: "/home/u/proj", Branch: "main"}})
	until(t, h.p.drain, func() bool { return pane.Branch == "main" })
	if pane.Dir != "/home/u/proj" || len(pane.Items()) != 2 {
		t.Fatalf("after meta: %q, %q", pane.Dir, chatTexts(pane))
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 350, End: 400,
		Rows: []proto.ChatRow{{Offset: 350, Kind: proto.ChatKindText, Text: "more"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
	if pane.Dir != "/home/u/proj" || pane.Branch != "main" {
		t.Fatalf("no meta changed it: %q on %q", pane.Dir, pane.Branch)
	}
	// Out of the repository.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 400, End: 450, Rows: []proto.ChatRow{},
		Meta: &proto.ChatMeta{CWD: "/tmp"}})
	until(t, h.p.drain, func() bool { return pane.Dir == "/tmp" })
	if pane.Branch != "" {
		t.Fatalf("a branch outside a repository: %q", pane.Branch)
	}
	// A reset that says nothing: not known, back to the session's directory.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 0, End: 450, Rows: []proto.ChatRow{}})
	until(t, h.p.drain, func() bool { return cs.meta == nil })
	hooked()
	if pane.Dir != "/home/u/hook" || pane.Branch != "" || pane.Home != h.a.serverHome {
		t.Fatalf("after the reset: %q on %q, home %q", pane.Dir, pane.Branch, pane.Home)
	}
}

// TestChatGapStartsOver: rows after a gap would leave some out with nothing to say so.
func TestChatGapStartsOver(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	first := h.f.subscribes()[0].SubscriptionID
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: first, Start: 999, End: 1000,
		Rows: []proto.ChatRow{{Offset: 999, Kind: proto.ChatKindText, Text: "after a gap"}}})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 && len(h.f.unsubscribes()) == 1 })
	if sub := h.f.subscribes()[1]; sub.After != nil || len(pane.Items()) != 2 {
		t.Fatalf("subscription %+v, %q", sub, chatTexts(pane))
	}
}

func TestChatHistory(t *testing.T) {
	h := chatApp(t)
	h.f.page = func(p proto.ChatHistoryParams) (proto.ChatHistoryResult, error) {
		switch p.Before {
		case 100:
			// Nothing to show here, and it isn't the end.
			return proto.ChatHistoryResult{Start: 60, Rows: []proto.ChatRow{}}, nil
		case 60:
			return proto.ChatHistoryResult{Start: 0, Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindText, Text: "first"}}}, nil
		}
		return proto.ChatHistoryResult{}, proto.Errorf(proto.CodeInvalidParams, "unexpected")
	}
	gate := make(chan struct{})
	h.f.pageHit = gate
	pane := h.shown(t)
	id := h.f.subscribes()[0].SubscriptionID
	page := view.Action{Kind: view.DoChatHistory, Session: "one"}
	h.a.do(page)
	// Built twice in a frame, a view asks twice: one call goes out.
	h.a.do(page)
	until(t, h.p.drain, func() bool { return len(h.f.history()) == 1 })
	gate <- struct{}{}
	until(t, h.p.drain, func() bool { return !pane.Paging })
	if !pane.More || h.a.chats["one"].start != 60 || len(pane.Items()) != 2 {
		t.Fatalf("after an empty page: more %v, start %d, rows %q", pane.More, h.a.chats["one"].start, chatTexts(pane))
	}
	h.a.do(page)
	until(t, h.p.drain, func() bool { return len(h.f.history()) == 2 })
	gate <- struct{}{}
	until(t, h.p.drain, func() bool { return !pane.Paging })
	if pane.More || !slices.Equal(chatTexts(pane), []string{"first", "hello", "hi"}) {
		t.Fatalf("after the last page: more %v, rows %q", pane.More, chatTexts(pane))
	}
	got := h.f.history()
	if got[0].SubscriptionID != id || got[0].Before != 100 || got[1].Before != 60 {
		t.Fatalf("asked %+v", got)
	}
	h.a.do(page)
	h.p.drain()
	if len(h.f.history()) != 2 {
		t.Fatal("asked past the start of the record")
	}
}

// TestChatHistoryLateAfterReset: rows of the file that was must not land in the new one's.
func TestChatHistoryLateAfterReset(t *testing.T) {
	h := chatApp(t)
	h.f.page = func(proto.ChatHistoryParams) (proto.ChatHistoryResult, error) {
		return proto.ChatHistoryResult{Start: 0, Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindText, Text: "old file"}}}, nil
	}
	gate := make(chan struct{})
	h.f.pageHit = gate
	pane := h.shown(t)
	id := h.f.subscribes()[0].SubscriptionID
	h.a.do(view.Action{Kind: view.DoChatHistory, Session: "one"})
	until(t, h.p.drain, func() bool { return len(h.f.history()) == 1 })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "9:9", Start: 0, End: 10,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindText, Text: "new file"}}})
	until(t, h.p.drain, func() bool { return pane.Items()[0].Text == "new file" })
	close(gate)
	// Its result is on the way, and nothing says when it lands: a call after it marks that.
	if err := h.c.chatQueue.serve.Unsubscribe(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	h.p.drain()
	if got := chatTexts(pane); !slices.Equal(got, []string{"new file"}) {
		t.Fatalf("rows %q", got)
	}
}

func TestChatHistoryFailureWaits(t *testing.T) {
	h := chatApp(t)
	h.f.page = func(proto.ChatHistoryParams) (proto.ChatHistoryResult, error) {
		return proto.ChatHistoryResult{}, proto.Errorf(proto.CodeInternalError, "fail")
	}
	pane := h.shown(t)
	h.a.do(view.Action{Kind: view.DoChatHistory, Session: "one"})
	until(t, h.p.drain, func() bool { return h.retries() > 0 })
	if !pane.Paging {
		t.Fatal("the view would ask again at once")
	}
	h.fireTimers()
	if pane.Paging || !pane.More {
		t.Fatalf("after the wait: paging %v, more %v", pane.Paging, pane.More)
	}
}

func TestChatGoneAndComingBack(t *testing.T) {
	h := chatApp(t)
	h.f.subErr = proto.Errorf(proto.CodeNotFound, "no")
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatGone })
	h.a.AfterFrame()
	h.p.drain()
	if len(h.f.subscribes()) != 1 || h.retries() != 0 {
		t.Fatalf("retried what can't be: %d subscriptions, %d timers", len(h.f.subscribes()), h.retries())
	}
	// A hook says it may be there now.
	h.f.mu.Lock()
	h.f.subErr = nil
	h.f.mu.Unlock()
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	if pane.Phase != view.ChatLoading || !pane.On {
		t.Fatalf("phase %d, on %v", pane.Phase, pane.On)
	}
}

// TestChatWaitsForANewRecord: a new session's record isn't there before its first
// message: the Chat shows, empty, and the user can send from it; what comes reads from
// its start, and a subscription again before it came goes on from nothing.
func TestChatWaitsForANewRecord(t *testing.T) {
	h := chatApp(t)
	h.setupReport(proto.SetupOK)
	h.term(t, "one")
	h.a.applyStatus(chatHook("one", proto.StateIdle, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	id := h.f.subscribes()[0].SubscriptionID
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, Rows: []proto.ChatRow{}})
	pane := h.a.m.Chats["one"]
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive })
	h.status(proto.StateIdle)
	if pane.Send != view.ChatSendReady || len(pane.Rows()) != 0 || pane.More {
		t.Fatalf("send %v, %d rows, more %v", pane.Send, len(pane.Rows()), pane.More)
	}

	// Channel B again before the record came: from the start, not from the empty one.
	h.a.chatsReady(h.c, h.c.chatQueue.serve)
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	again := h.f.subscribes()[1]
	if again.After != nil || again.File != "" {
		t.Fatalf("resumed from nothing: %+v", again)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: again.SubscriptionID, Reset: true, Rows: []proto.ChatRow{}})
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: again.SubscriptionID, Reset: true, File: "1:2", Start: 0, End: 80, Rows: []proto.ChatRow{
		{Offset: 0, Kind: proto.ChatKindUser, Text: "first message"}}})
	until(t, h.p.drain, func() bool { return len(pane.Rows()) == 1 })
	if pane.Phase != view.ChatLive {
		t.Fatalf("phase %d", pane.Phase)
	}
}

// TestChatRecordGoneIsNotNew: a record it read, gone, and the server waiting at its path as
// for a new one's: it says that it can't be read, not that nothing was said.
func TestChatRecordGoneIsNotNew(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	first := h.f.subscribes()[0].SubscriptionID
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: first, Start: 300, End: 300, Rows: []proto.ChatRow{}, Ended: true})
	until(t, h.p.drain, func() bool { return h.retries() == 1 })
	h.fireTimers()
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	id := h.f.subscribes()[1].SubscriptionID
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, Rows: []proto.ChatRow{}})
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatGone })
	until(t, h.p.drain, func() bool { return slices.Contains(h.f.unsubscribes(), id) })
}

func TestChatOtherFailuresRetryLater(t *testing.T) {
	h := chatApp(t)
	h.f.subErr = proto.Errorf(proto.CodeTooLarge, "limit")
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	var waits []time.Duration
	for n := 1; n <= 7; n++ {
		cs := h.a.chats["one"]
		until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == n && cs.waiting })
		waits = append(waits, cs.wait)
		h.fireTimers()
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second}
	if !slices.Equal(waits, want) {
		t.Fatalf("waits %v", waits)
	}
	if h.a.m.Chats["one"].Phase == view.ChatGone {
		t.Fatal("a limit for now says the record is gone")
	}
}

func TestChatRenameMovesIt(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	// The name it takes was a deleted session's, whose Chat isn't this one.
	h.a.chatNote("two", proto.AgentClaude, chatOther, agentProcess{}, false, "")
	h.a.renameView("one", "three")
	if h.a.m.Chats["three"] != pane || h.a.m.Chats["one"] != nil || h.a.chats["three"] == nil {
		t.Fatalf("chats %v", h.a.m.Chats)
	}
	h.a.m.Shown = "three"
	// Claude's subscription reads its suggestion off the named session's screen
	// (ADR-0119): under the new name it subscribes again, from where it was.
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	sub := h.f.subscribes()[1]
	if sub.Session != "three" || sub.After == nil || *sub.After != 300 {
		t.Fatalf("subscribed %+v", sub)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Start: 300, End: 400,
		Rows: []proto.ChatRow{{Offset: 300, Kind: proto.ChatKindText, Text: "more"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
	h.a.renameView("three", "two")
	if h.a.m.Chats["two"] != pane || h.a.chats["two"].path != chatRecord {
		t.Fatal("the name's old Chat stayed")
	}
}

func TestChatAnotherRecordStartsOver(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 && len(h.f.unsubscribes()) == 1 })
	sub := h.f.subscribes()[1]
	if sub.Path != chatOther || sub.After != nil || len(pane.Items()) != 0 || pane.Phase != view.ChatLoading || !pane.On {
		t.Fatalf("subscription %+v, %d rows, phase %d, on %v", sub, len(pane.Items()), pane.Phase, pane.On)
	}
	// The first ended before the second began: the server's limit counts them.
	first := h.f.subscribes()[0].SubscriptionID
	want := []string{"sub " + first, "unsub " + first, "sub " + sub.SubscriptionID}
	h.f.mu.Lock()
	calls := slices.Clone(h.f.calls)
	h.f.mu.Unlock()
	if !slices.Equal(calls, want) {
		t.Fatalf("calls %q, want %q", calls, want)
	}
}

// TestChatRecordMovedGoesOn: Claude Code moves a conversation's record into the project
// directory of a worktree it enters, and back as it leaves. A hook naming the same
// conversation at another path names no other record: what shows stays, and the Chat
// goes on at the new path from where it was, whether the hook comes before the old
// subscription ends, after it ended as the file left, or after the old path read as gone.
func TestChatRecordMovedGoesOn(t *testing.T) {
	t.Run("hook first", func(t *testing.T) {
		h := chatApp(t)
		pane := h.shown(t)
		first := h.f.subscribes()[0].SubscriptionID
		h.a.applyStatus(chatHook("one", proto.StateRunning, chatMovedRecord))
		if len(pane.Items()) != 2 || pane.Phase != view.ChatLive {
			t.Fatalf("emptied as it moved: %d rows, phase %d", len(pane.Items()), pane.Phase)
		}
		h.a.AfterFrame()
		until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
		sub := h.f.subscribes()[1]
		if sub.Path != chatMovedRecord || sub.After == nil || *sub.After != 300 || sub.File != "1:2" {
			t.Fatalf("subscribed %+v", sub)
		}
		h.f.mu.Lock()
		calls := slices.Clone(h.f.calls)
		h.f.mu.Unlock()
		if want := []string{"sub " + first, "unsub " + first, "sub " + sub.SubscriptionID}; !slices.Equal(calls, want) {
			t.Fatalf("calls %q, want %q", calls, want)
		}
		// The old one's end, on its way, is nobody's; the new one goes on.
		h.f.rows(t, proto.ChatRowsParams{SubscriptionID: first, Start: 300, End: 300, Rows: []proto.ChatRow{}, Ended: true})
		h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Start: 300, End: 400,
			Rows: []proto.ChatRow{{Offset: 300, Kind: proto.ChatKindText, Text: "more"}}})
		until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
		if h.retries() != 0 || h.a.chats["one"].path != chatMovedRecord || pane.Phase != view.ChatLive {
			t.Fatalf("%d retries, path %q, phase %d", h.retries(), h.a.chats["one"].path, pane.Phase)
		}
		// And back, as it leaves the worktree.
		h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
		h.a.AfterFrame()
		until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 3 })
		if back := h.f.subscribes()[2]; back.Path != chatRecord || back.After == nil || *back.After != 400 || back.File != "1:2" || len(pane.Items()) != 3 {
			t.Fatalf("subscribed %+v, %d rows", back, len(pane.Items()))
		}
	})
	t.Run("ended first", func(t *testing.T) {
		h := chatApp(t)
		pane := h.shown(t)
		first := h.f.subscribes()[0].SubscriptionID
		h.f.rows(t, proto.ChatRowsParams{SubscriptionID: first, Start: 300, End: 300, Rows: []proto.ChatRow{}, Ended: true})
		until(t, h.p.drain, func() bool { return h.retries() == 1 })
		h.a.applyStatus(chatHook("one", proto.StateRunning, chatMovedRecord))
		h.a.AfterFrame()
		until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
		sub := h.f.subscribes()[1]
		if sub.Path != chatMovedRecord || sub.After == nil || *sub.After != 300 || sub.File != "1:2" {
			t.Fatalf("subscribed %+v", sub)
		}
		if h.retries() != 0 || len(pane.Items()) != 2 || pane.Phase != view.ChatLive {
			t.Fatalf("%d retries, %d rows, phase %d", h.retries(), len(pane.Items()), pane.Phase)
		}
	})
	t.Run("gone first", func(t *testing.T) {
		h := chatApp(t)
		pane := h.shown(t)
		first := h.f.subscribes()[0].SubscriptionID
		h.f.rows(t, proto.ChatRowsParams{SubscriptionID: first, Start: 300, End: 300, Rows: []proto.ChatRow{}, Ended: true})
		until(t, h.p.drain, func() bool { return h.retries() == 1 })
		h.fireTimers()
		h.a.AfterFrame()
		until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
		h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.f.subscribes()[1].SubscriptionID, Reset: true, Rows: []proto.ChatRow{}})
		until(t, h.p.drain, func() bool { return pane.Phase == view.ChatGone })
		h.a.applyStatus(chatHook("one", proto.StateRunning, chatMovedRecord))
		if pane.Phase != view.ChatLive || len(pane.Items()) != 2 {
			t.Fatalf("phase %d, %d rows", pane.Phase, len(pane.Items()))
		}
		h.a.AfterFrame()
		until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 3 })
		// What the server said of the old path was lost with it: from the end, in place.
		sub := h.f.subscribes()[2]
		if sub.Path != chatMovedRecord || sub.After != nil || sub.File != "" {
			t.Fatalf("subscribed %+v", sub)
		}
		h.f.rows(t, proto.ChatRowsParams{SubscriptionID: sub.SubscriptionID, Reset: true, File: "1:2", Start: 100, End: 400, Rows: []proto.ChatRow{
			{Offset: 100, Kind: proto.ChatKindUser, Text: "hello"}, {Offset: 200, Kind: proto.ChatKindText, Text: "hi"},
			{Offset: 300, Kind: proto.ChatKindText, Text: "more"}}})
		until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
	})
}

// TestChatRecordMovedTakesItsSubagents: the record of a subagent the subagents tab shows
// and the subscription to the conversation's subagents move with the conversation's
// record, the folder beside it going too: what they showed stays, and each goes on at
// the new path.
func TestChatRecordMovedTakesItsSubagents(t *testing.T) {
	const (
		subID    = "a88e9e908d2e49469"
		movedSub = "/home/u/.claude/projects/-home-u-proj--claude-worktrees-fix/8f3c2a/subagents/agent-" + subID + ".jsonl"
	)
	h := chatApp(t)
	pane := h.shown(t)
	until(t, h.p.drain, func() bool { return len(h.f.boardSubscribes()) == 1 })
	board := h.f.boardSubscribes()[0]
	running := &proto.ChatAgents{Subagents: []proto.ChatSubagent{{ID: subID, ToolID: "t1", State: proto.ChatAgentRunning}}}
	h.f.board(t, proto.SubagentsChangedParams{SubscriptionID: board.SubscriptionID, Agents: running})
	until(t, h.p.drain, func() bool { _, _, got := pane.Board(); return got })
	h.a.do(view.Action{Kind: view.DoChatAgentShow, Session: "one", ID: subID})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.f.subscribes()[1].SubscriptionID, Reset: true, File: "1:9", Start: 50, End: 300, Rows: []proto.ChatRow{
		{Offset: 50, Kind: proto.ChatKindUser, Text: "the task"}, {Offset: 200, Kind: proto.ChatKindText, Text: "on it"}}})
	sub := pane.Sub.Pane
	until(t, h.p.drain, func() bool { return sub.Phase == view.ChatLive })

	h.a.applyStatus(chatHook("one", proto.StateRunning, chatMovedRecord))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 4 && len(h.f.boardSubscribes()) == 2 })
	var moved *proto.ChatSubscribeParams
	for _, s := range h.f.subscribes()[2:] {
		if s.Path == movedSub {
			moved = &s
		}
	}
	if moved == nil || moved.After == nil || *moved.After != 300 || moved.File != "1:9" {
		t.Fatalf("the subagent's record: %+v", h.f.subscribes()[2:])
	}
	if pane.Sub == nil || pane.Sub.Pane != sub || len(sub.Items()) != 2 {
		t.Fatalf("the subagent's record went as it moved: %+v", pane.Sub)
	}
	if got := h.f.boardSubscribes()[1]; got.Path != chatMovedRecord || !slices.Contains(h.f.boardUnsubscribes(), board.SubscriptionID) {
		t.Fatalf("the subagents: %+v, ended %q", got, h.f.boardUnsubscribes())
	}
	if a, _, got := pane.Board(); !got || len(a.Subagents) != 1 {
		t.Fatal("what the subagents did went as the record moved")
	}
}

// TestChatCallsRunInOrder: one at a time, each after those asked before it, and the
// queue starts again after it ran out.
func TestChatCallsRunInOrder(t *testing.T) {
	var q chatQueue
	var mu sync.Mutex
	var ran []int
	record := func(n int) {
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, n)
	}
	got := func() []int {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(ran)
	}
	starts := 0
	start := func(fn func()) { starts++; go fn() }
	release, done := make(chan struct{}), make(chan struct{})
	q.add(start, func() { <-release; record(1) })
	q.add(start, func() { record(2) })
	q.add(start, func() { record(3); close(done) })
	time.Sleep(20 * time.Millisecond)
	if len(got()) != 0 || starts != 1 {
		t.Fatalf("ran %v past a call still running, started %d", got(), starts)
	}
	close(release)
	<-done
	if !slices.Equal(got(), []int{1, 2, 3}) {
		t.Fatalf("ran %v", got())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		q.mu.Lock()
		idle := !q.running
		q.mu.Unlock()
		if idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the queue never went idle")
		}
		time.Sleep(time.Millisecond)
	}
	again := make(chan struct{})
	q.add(start, func() { record(4); close(again) })
	<-again
	if !slices.Equal(got(), []int{1, 2, 3, 4}) || starts != 2 {
		t.Fatalf("ran %v, started %d", got(), starts)
	}
}

// TestChatLeavingWaitsForTheSubscribe: an unsubscribe that overtook its subscribe would
// find nothing, and the subscription would stay on the server for good.
func TestChatLeavingWaitsForTheSubscribe(t *testing.T) {
	h := chatApp(t)
	hold := make(chan struct{})
	h.f.subHold = hold
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.a.AfterFrame()
	h.p.drain()
	if got := h.f.unsubscribes(); len(got) != 0 {
		t.Fatalf("unsubscribed %q with the subscribe unanswered", got)
	}
	h.f.mu.Lock()
	h.f.subHold = nil
	h.f.mu.Unlock()
	close(hold)
	until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 1 })
	if got, strays := h.f.subscribedNow(), h.f.strayCalls(); len(got) != 0 || len(strays) != 0 {
		t.Fatalf("left %q, strays %q", got, strays)
	}
}

// TestChatChoosingToAndFroLeavesNothing goes back and forth, as fast as it comes: the
// server ends up with no subscription, and no call of them found nothing to end.
func TestChatChoosingToAndFroLeavesNothing(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	for range 100 {
		for _, on := range []bool{true, false} {
			h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: on})
			h.a.AfterFrame()
		}
	}
	until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 100 })
	if got, strays := h.f.subscribedNow(), h.f.strayCalls(); len(got) != 0 || len(strays) != 0 {
		t.Fatalf("left %q, strays %q", got, strays)
	}
}

// TestChatChannelBackLeavesTheOldCallsBehind: calls still waiting as the serve goes get
// their turn with another ready, and reach nothing there: nobody would end what they
// started. serve doesn't come into it, as the queue is what holds them up here.
func TestChatChannelBackLeavesTheOldCallsBehind(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	old := h.c.chatQueue
	gate, done := make(chan struct{}), make(chan struct{})
	old.add(h.a.worker, func() { <-gate })
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	cs := h.a.chats["one"]
	first := cs.id
	if first == "" {
		t.Fatal("no subscription asked for")
	}
	h.a.do(view.Action{Kind: view.DoChatHistory, Session: "one"})
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.a.AfterFrame()
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	if second := cs.id; second == "" || second == first {
		t.Fatalf("%q then %q", first, second)
	}
	old.add(h.a.worker, func() { close(done) })

	h.f.mu.Lock()
	server := h.f.server
	h.f.mu.Unlock()
	_ = server.Close()
	until(t, h.p.drain, func() bool { return h.c.chatQueue != nil && h.c.chatQueue != old && len(h.f.subscribedNow()) == 1 })
	now := h.f.subscribedNow()[0]
	close(gate)
	<-done
	h.p.drain()
	if got, strays := h.f.subscribedNow(), h.f.strayCalls(); !slices.Equal(got, []string{now}) || now != cs.id || len(strays) != 0 {
		t.Fatalf("holds %q, its own %q, strays %q", got, cs.id, strays)
	}
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	if !slices.Equal(h.f.calls, []string{"sub " + now}) {
		t.Fatalf("calls %q", h.f.calls)
	}
}

func TestChatAgentEnding(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.a.applyStatus(chana.Status{Session: proto.SessionInfo{Name: "one"}, Params: proto.SessionStatusParams{State: proto.StateEnded}})
	// On screen, it stays to read. Left, nothing offers it.
	if h.a.m.Chats["one"] != pane || !pane.On || pane.Available {
		t.Fatalf("while shown: %+v", pane)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	if h.a.m.Chats["one"] != nil {
		t.Fatal("still offered with no agent")
	}
	h.a.applyStatus(chatHook("two", proto.StateRunning, chatRecord))
	h.a.applyStatus(chana.Status{Session: proto.SessionInfo{Name: "two"}, Params: proto.SessionStatusParams{State: proto.StateEnded}})
	if h.a.m.Chats["two"] != nil {
		t.Fatal("offered after its agent ended")
	}
}

func TestChatClosedTabHoldsNothing(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.a.do(view.Action{Kind: view.DoDetach, Session: "one"})
	until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 1 })
	if pane.On || len(pane.Items()) != 0 || !pane.Available {
		t.Fatalf("after closing: %+v", pane)
	}
}

func TestChatVanishedSessionForgetsIt(t *testing.T) {
	h := chatApp(t)
	h.shown(t)
	h.a.dropSession("one")
	until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 1 })
	if h.a.m.Chats["one"] != nil || h.a.chats["one"] != nil {
		t.Fatal("kept what a later session of this name would show")
	}
}

// TestChatSessionGoneFromTheSnapshot: nothing but the next snapshot tells of a session
// that ended, and a session made again under the name between two snapshots looks like
// it never left, by its name.
func TestChatSessionGoneFromTheSnapshot(t *testing.T) {
	const created, later = "2026-11-07T10:00:00Z", "2026-11-07T10:00:05Z"
	two := proto.TmuxSession{Name: "two", ID: "$2", Created: created}
	for _, tc := range []struct {
		name string
		next []proto.TmuxSession
	}{
		{"gone", []proto.TmuxSession{two}},
		{"made again", []proto.TmuxSession{{Name: "one", ID: "$3", Created: later}, two}},
		{"made again the same second", []proto.TmuxSession{{Name: "one", ID: "$3", Created: created}, two}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := chatApp(t)
			h.a.applyTmux(proto.TmuxSnapshot{Socket: "/s", Sessions: []proto.TmuxSession{{Name: "one", ID: "$1", Created: created}, two}})
			h.shown(t)
			h.a.applyTmux(proto.TmuxSnapshot{Socket: "/s", Sessions: tc.next})
			until(t, h.p.drain, func() bool { return len(h.f.unsubscribes()) == 1 })
			if h.a.m.Chats["one"] != nil || h.a.chats["one"] != nil {
				t.Fatal("kept what the session before it wrote")
			}
		})
	}
}

// TestChatStaysWithTheSameSession: another snapshot of the same session is nothing to it,
// nor is its name changing.
func TestChatStaysWithTheSameSession(t *testing.T) {
	h := chatApp(t)
	s := proto.TmuxSession{Name: "one", ID: "$1", Created: "2026-11-07T10:00:00Z"}
	h.a.applyTmux(proto.TmuxSnapshot{Socket: "/s", Sessions: []proto.TmuxSession{s}})
	pane := h.shown(t)
	h.a.applyTmux(proto.TmuxSnapshot{Socket: "/s", Sessions: []proto.TmuxSession{s}})
	if h.a.m.Chats["one"] != pane {
		t.Fatal("a snapshot took it away")
	}
	s.Name = "three"
	h.a.applyTmux(proto.TmuxSnapshot{Socket: "/s", Sessions: []proto.TmuxSession{s}})
	if h.a.m.Chats["three"] != pane || h.a.m.Chats["one"] != nil {
		t.Fatalf("after the rename: %v", h.a.m.Chats)
	}
	h.p.drain()
	if got := h.f.unsubscribes(); len(got) != 0 {
		t.Fatalf("unsubscribed %q", got)
	}
}

func TestChatTabMemory(t *testing.T) {
	h := chatApp(t)
	var saved []localstate.Tabs
	h.a.o.TabsChanged = func(tabs localstate.Tabs) { saved = append(saved, tabs) }
	h.a.tabsReady = true
	h.shown(t)
	last := saved[len(saved)-1]
	if ref := last.Chat["one"]; ref.Path != chatRecord || ref.Agent != proto.AgentClaude || len(last.Chat) != 1 {
		t.Fatalf("saved %+v", last.Chat)
	}
	n := len(saved)
	h.a.AfterFrame()
	if len(saved) != n {
		t.Fatal("saved with nothing changed")
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	if last := saved[len(saved)-1]; len(last.Chat) != 0 || len(saved) != n+1 {
		t.Fatalf("after leaving it: %+v", last.Chat)
	}
}

// TestChatRestored: a record known from the last run shows at once, with no hook yet, and
// a reference that doesn't hold goes no further than this.
func TestChatRestored(t *testing.T) {
	h := chatApp(t)
	h.a.chatRestore(map[string]localstate.ChatRef{
		"one":         {Agent: proto.AgentClaude, Path: chatRecord},
		"bad":         {Agent: proto.AgentClaude, Path: "rel/x.jsonl"},
		"unsupported": {Agent: proto.AgentGemini, Path: chatRecord},
		"gone":        {Agent: proto.AgentClaude, Path: chatRecord},
	}, []string{"one", "two", "bad", "unsupported"})
	if p := h.a.m.Chats["one"]; p == nil || !p.On || !p.Available || p.Phase != view.ChatLoading {
		t.Fatalf("one: %+v", p)
	}
	for _, name := range []string{"two", "bad", "unsupported", "gone"} {
		if h.a.m.Chats[name] != nil {
			t.Fatalf("%s came back as Chat", name)
		}
	}
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	if sub := h.f.subscribes()[0]; sub.Path != chatRecord || sub.After != nil {
		t.Fatalf("subscription %+v", sub)
	}
	// A hook first knows better which record it is.
	h.a.chatNote("two", proto.AgentClaude, chatOther, agentProcess{}, false, "")
	h.a.chatRestore(map[string]localstate.ChatRef{"two": {Agent: proto.AgentClaude, Path: chatRecord}}, []string{"two"})
	if cs := h.a.chats["two"]; cs.path != chatOther || !cs.pane.On {
		t.Fatalf("two: %s, on %v", cs.path, cs.pane.On)
	}
}

// TestChatRestoredWithItsTabs goes through a real start: nothing that saves the tabs on
// the way may leave out the Chat, or the next run would show the terminal.
func TestChatRestoredWithItsTabs(t *testing.T) {
	server := newReconnectSSH(t)
	server.running = []string{"one"}
	h := newReconnectApp(t, server.dial)
	var saved []localstate.Tabs
	h.a.o.TabsChanged = func(tabs localstate.Tabs) { saved = append(saved, tabs) }
	h.a.o.LoadTabs = func(done func(localstate.Tabs)) {
		done(localstate.Tabs{Sessions: []string{"one"}, Shown: "one", Chat: map[string]localstate.ChatRef{"one": {Agent: proto.AgentClaude, Path: chatRecord}}})
	}
	h.a.Start()
	h.ready(t, nil, "one")
	until(t, h.p.drain, func() bool { return len(saved) > 0 })
	if p := h.a.m.Chats["one"]; p == nil || !p.On {
		t.Fatalf("one: %+v", p)
	}
	for _, tabs := range saved {
		if tabs.Chat["one"].Path != chatRecord {
			t.Fatalf("saved without it: %+v", tabs)
		}
	}
}

func TestChatLinksOpenAsParsed(t *testing.T) {
	h := chatApp(t)
	h.shown(t)
	h.a.do(view.Action{Kind: view.DoChatLink, Session: "one", Path: "https://EXAMPLE.com/a"})
	h.a.do(view.Action{Kind: view.DoChatLink, Session: "one", Path: "javascript:alert(1)"})
	h.a.do(view.Action{Kind: view.DoChatLink, Session: "one", Path: "file:///etc/passwd"})
	if h.p.externalCalls != 1 || h.p.external != "https://example.com/a" {
		t.Fatalf("opened %d: %q", h.p.externalCalls, h.p.external)
	}
	// What opens nothing says so, once for the one link of another scheme: the file
	// is the server's, never this machine's, and there is no tab to open it from.
	if len(h.a.linkToasts) != 1 || !h.a.linkToasts[0].unsupported {
		t.Fatalf("toasts %+v", h.a.linkToasts)
	}
	// No tab to preview or to resolve from: neither takes one for granted.
	h.a.do(view.Action{Kind: view.DoChatLink, Session: "one", Path: "http://localhost:3000/"})
	h.a.do(view.Action{Kind: view.DoChatLink, Session: "one", Path: "src/main.go"})
	if h.p.externalCalls != 1 {
		t.Fatalf("opened outside: %q", h.p.external)
	}
}

func TestChatCopyWritesTheClipboard(t *testing.T) {
	h := chatApp(t)
	h.a.do(view.Action{Kind: view.DoChatCopy, Name: "text\n"})
	until(t, h.p.drain, func() bool {
		h.p.mu.Lock()
		defer h.p.mu.Unlock()
		return len(h.p.clipboard) == 1 && h.p.clipboard[0] == "text\n"
	})
}

// TestChatContentStaysOutOfTheLog: records hold what agents read, secrets among them
// (AGENTS.md invariant 3), and nothing failing may carry it to the log.
func TestChatContentStaysOutOfTheLog(t *testing.T) {
	const secret = "sentinel-3f9a-do-not-log"
	h := chatApp(t)
	var mu sync.Mutex
	var logged []string
	h.a.o.Logf = func(format string, args ...any) {
		data, _ := json.Marshal(args)
		mu.Lock()
		logged = append(logged, format+string(data))
		mu.Unlock()
	}
	h.f.subErr = proto.Errorf(proto.CodeInternalError, "%s", secret)
	// Told by its hook, as nothing is read off the screen of an agent that was.
	h.a.applyStatus(chatHook("one", proto.StateRunning, "/home/u/.claude/projects/"+secret+"/x.jsonl"))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 && h.retries() == 1 })
	h.a.chatRows(proto.ChatRowsParams{SubscriptionID: "cs_nobody", Rows: []proto.ChatRow{{Text: secret}}})
	h.p.clipboardErr = os.ErrPermission
	h.a.do(view.Action{Kind: view.DoChatCopy, Name: secret})
	h.a.do(view.Action{Kind: view.DoChatLink, Session: "one", Path: "not a link " + secret})
	h.a.Shutdown()
	h.a.Teardown(time.Second)
	mu.Lock()
	defer mu.Unlock()
	for _, line := range logged {
		if strings.Contains(line, secret) {
			t.Fatalf("logged: %s", line)
		}
	}
}

// TestChatKeepsThePTYAtItsPaneSize: an agent lays out for the size its PTY has, and with
// no terminal view built nothing else says when the window changes (ADR-0023).
func TestChatKeepsThePTYAtItsPaneSize(t *testing.T) {
	server := newReconnectSSH(t)
	h := newReconnectApp(t, server.dial)
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1440, 880, func(c *ui.Context, _ *theme.Tokens) {
		view.Window(c, h.a.Model())
		h.a.AfterFrame()
	})
	h.a.Start()
	h.ready(t, nil, "one")
	h.a.m.Start = false
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.p.drain()
	tt.Frame()
	cols, rows, ok := h.a.m.GridOf("one")
	if !ok {
		t.Fatal("no pane size")
	}
	term := h.a.terminals["one"].term
	term.Resize(cols+3, rows+3)
	h.a.AfterFrame()
	if c0, r0 := term.Size(); c0 != cols || r0 != rows {
		t.Fatalf("PTY at %dx%d, want %dx%d", c0, r0, cols, rows)
	}
}

func TestChatContextMergesAndHistory(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	id := h.subID()
	check := func(want view.ChatContext) {
		t.Helper()
		if pane.Context != want {
			t.Fatalf("context=%+v, want %+v", pane.Context, want)
		}
	}
	known := func(used int) view.ChatContext { return view.ChatContext{Used: used, UsedKnown: true} }
	apply := func(p proto.ChatRowsParams) {
		p.SubscriptionID = id
		h.a.chatRows(p)
	}
	check(view.ChatContext{})
	apply(proto.ChatRowsParams{Reset: true, File: "1:2", Start: 100, End: 300, Context: &proto.ChatContext{Used: 0}})
	check(known(0))
	apply(proto.ChatRowsParams{Start: 300, End: 400})
	check(known(0))
	apply(proto.ChatRowsParams{Start: 400, End: 500, Context: &proto.ChatContext{Used: 20}})
	check(known(20))
	compacted := []proto.ChatRow{{Offset: 500, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCompacted}}
	apply(proto.ChatRowsParams{Start: 500, End: 600, Rows: compacted})
	check(view.ChatContext{})
	apply(proto.ChatRowsParams{Start: 600, End: 700, Rows: compacted, Context: &proto.ChatContext{Used: 20}})
	check(known(20))
	// A reset replaces context wholesale even if its rows contain an older compaction.
	apply(proto.ChatRowsParams{Reset: true, File: "1:2", Start: 100, End: 800, Rows: compacted, Context: &proto.ChatContext{Used: 30}})
	check(known(30))
	// Go through the actual history result callback: an old compaction cannot clear it.
	h.f.page = func(proto.ChatHistoryParams) (proto.ChatHistoryResult, error) {
		return proto.ChatHistoryResult{Start: 0, Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCompacted}}}, nil
	}
	h.a.chatHistory("one", "")
	until(t, h.p.drain, func() bool { return !pane.Paging })
	check(known(30))
	apply(proto.ChatRowsParams{Reset: true, File: "1:2", End: 900})
	check(view.ChatContext{})
	apply(proto.ChatRowsParams{Start: 900, End: 1000, Context: &proto.ChatContext{Used: 40}})
	h.a.chatForget(h.a.chats["one"])
	check(view.ChatContext{})
	// A no-file reset clears even when the previous file has gone away.
	apply(proto.ChatRowsParams{Reset: true, File: "1:2", End: 100, Context: &proto.ChatContext{Used: 50}})
	apply(proto.ChatRowsParams{Reset: true})
	check(view.ChatContext{})
}
