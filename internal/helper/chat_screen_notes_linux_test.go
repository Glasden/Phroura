package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func writeChatNotesScreen(t *testing.T, name string, pane chatReadyPane) {
	t.Helper()
	visible := 0
	if pane.cursorVisible {
		visible = 1
	}
	capture := fmt.Sprintf("100 0 0 %d %d %d %d %d\n%s\n",
		pane.cols, len(pane.rows), pane.cursorX, pane.cursorY, visible, strings.Join(pane.rows, "\n"))
	writeTestFile(t, name+".new", capture)
	if err := os.Rename(name+".new", name); err != nil {
		t.Fatal(err)
	}
}

func subscribeChatNotes(t *testing.T, peer *servePeer, p proto.ChatSubscribeParams) proto.ChatRowsParams {
	t.Helper()
	if err := peer.call(proto.MethodChatSubscribe, p, nil); err != nil {
		t.Fatal(err)
	}
	return chatEvent(t, peer)
}

func assertChatSuggestion(t *testing.T, event proto.ChatRowsParams, text string) {
	t.Helper()
	if want := (proto.ChatSuggestion{Text: text}); event.Suggestion == nil || *event.Suggestion != want ||
		event.Recap != nil || event.Validate() != nil {
		t.Fatalf("suggestion = %+v, want %+v, event = %+v", event.Suggestion, want, event)
	}
}

func chatSuggestionClaudeFixture(t *testing.T, contents string) (Env, string, string, proto.ChatSubscribeParams) {
	t.Helper()
	env, config := claudeSelfStateEnv(t)
	env, screen, calls := chatQueueScreenEnv(t, env)
	writeClaudeSelfState(t, config, "idle", selfStateSessionID, "/workspace/app")
	record := path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")
	writeTestFile(t, record, contents)
	pane := chatReadyPane{rows: chatReadyRows(claudeReadyScreen(t, "empty"), 30), cols: 100, cursorX: 2, cursorY: 27}
	pane.rows[pane.cursorY] = "❯ \x1b[7m\x1b[2mr\x1b[27mun the tests\x1b[0m"
	writeChatNotesScreen(t, screen, pane)
	p := proto.ChatSubscribeParams{SubscriptionID: "cs_suggestion", Session: "ph-code-1", Agent: proto.AgentClaude, Path: record, MaxRows: 1}
	return env, config, calls, p
}

func TestChatSuggestionClaudeSubscription(t *testing.T) {
	env, config, calls, p := chatSuggestionClaudeFixture(t, chatUserLine("first question"))
	record := p.Path
	writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
	peer := newServePeer(t, env)
	peer.hello(t)
	first := subscribeChatNotes(t, peer, p)
	if !first.Reset {
		t.Fatalf("first event = %+v", first)
	}
	assertChatSuggestion(t, first, "")
	for _, status := range []string{"busy", "waiting", "shell"} {
		before := chatQueueTmuxCalls(t, calls)
		writeClaudeSelfState(t, config, status, selfStateSessionID, "/workspace/app")
		chatNoEvent(t, peer)
		if got := chatQueueTmuxCalls(t, calls); got != before {
			t.Fatalf("Claude status %s started a tmux command: %q -> %q", status, before, got)
		}
	}

	writeClaudeSelfState(t, config, "idle", selfStateSessionID, "/workspace/app")
	changed := chatEvent(t, peer)
	assertChatSuggestion(t, changed, "run the tests")
	if len(changed.Rows) != 0 || changed.Start != changed.End || changed.End != first.End || changed.Queue != nil {
		t.Fatalf("suggestion-only event = %+v", changed)
	}
	if got := chatQueueTmuxCalls(t, calls); strings.Count(got, "screen\n") != 1 {
		t.Fatalf("idle capture calls = %q", got)
	}

	chatAppend(t, record, turnsReply)
	ordinary := chatEvent(t, peer)
	if len(ordinary.Rows) != 1 || ordinary.Suggestion != nil || ordinary.Recap != nil {
		t.Fatalf("ordinary event = %+v", ordinary)
	}
	chatAppend(t, record, turnsAPIError+turnsEnd+claudeRecapRecord)
	failed := chatEvent(t, peer)
	assertChatSuggestion(t, failed, "")
	if len(failed.Rows) != 3 || failed.Rows[2].Notice != proto.ChatNoticeRecap {
		t.Fatalf("API failure event = %+v", failed)
	}
	captures := chatQueueTmuxCalls(t, calls)
	if err := peer.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: p.SubscriptionID}, nil); err != nil {
		t.Fatal(err)
	}
	reset := subscribeChatNotes(t, peer, p)
	assertChatSuggestion(t, reset, "")
	if !reset.Reset || len(reset.Rows) != 1 || reset.Rows[0].Notice != proto.ChatNoticeRecap {
		t.Fatalf("reset after API failure = %+v", reset)
	}
	if got := chatQueueTmuxCalls(t, calls); got != captures {
		t.Fatalf("API failure captured a screen: %q", got)
	}
	var history map[string]json.RawMessage
	if err := peer.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: p.SubscriptionID, Before: reset.End}, &history); err != nil {
		t.Fatal(err)
	}
	if history["suggestion"] != nil || history["recap"] != nil {
		t.Fatal("history carried screen state")
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if ended := chatEvent(t, peer); !ended.Ended || ended.Suggestion != nil || ended.Recap != nil {
		t.Fatalf("ended event = %+v", ended)
	}
}

func TestChatSuggestionClaudeStateChangesDuringCapture(t *testing.T) {
	env, config, calls, p := chatSuggestionClaudeFixture(t, turnsUser+turnsReply)
	stateFile := path.Join(config, "sessions/200.json")
	writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
	if err := os.Rename(stateFile, stateFile+".busy"); err != nil {
		t.Fatal(err)
	}
	writeClaudeSelfState(t, config, "idle", selfStateSessionID, "/workspace/app")
	switchState := path.Join(path.Dir(calls), "before-screen")
	writeTestFile(t, switchState, "#!/bin/sh\n/bin/mv "+shellQuote(stateFile+".busy")+" "+shellQuote(stateFile)+"\n")
	if err := os.Chmod(switchState, 0700); err != nil {
		t.Fatal(err)
	}
	peer := newServePeer(t, env)
	peer.hello(t)
	assertChatSuggestion(t, subscribeChatNotes(t, peer, p), "")
	if got := chatQueueTmuxCalls(t, calls); got != "pane\nscreen\n" {
		t.Fatalf("the busy transition did not run during capture: %q", got)
	}
}

func TestChatSuggestionClaudeOnlyChecksSelectedPane(t *testing.T) {
	for _, status := range []string{"idle", "busy"} {
		t.Run(status, func(t *testing.T) {
			env, config, calls, p := chatSuggestionClaudeFixture(t, turnsUser+turnsReply)
			// PID 150 sorts before PID 200, but belongs to a different pane.
			writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{{50, 1, 50, 150, "bash", nil}, {150, 50, 150, 150, "claude", nil}})
			writeTestFile(t, path.Join(env.ProcRoot, "150/stat"), "150 (claude) S 50 150 100 34817 150"+strings.Repeat(" 0", 13)+" 12345\n")
			writeTestFile(t, path.Join(env.ProcRoot, "150/environ"), "CLAUDE_CONFIG_DIR="+config+"\x00")
			state, err := json.Marshal(map[string]any{
				"pid": 150, "sessionId": selfStateSessionID, "cwd": "/workspace/app", "procStart": "12345", "kind": "interactive", "status": status,
			})
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, path.Join(config, "sessions/150.json"), string(state))
			peer := newServePeer(t, env)
			peer.hello(t)
			assertChatSuggestion(t, subscribeChatNotes(t, peer, p), "run the tests")
			if got := chatQueueTmuxCalls(t, calls); got != "pane\nscreen\n" {
				t.Fatalf("selected pane capture calls = %q", got)
			}
		})
	}
}

func TestChatSuggestionClaudeSharesSnapshotRecordCache(t *testing.T) {
	env, config, calls, p := chatSuggestionClaudeFixture(t, turnsUser+turnsReply)
	computed := p.Path
	p.Path = path.Join(config, "projects/restored", path.Base(computed))
	writeTestFile(t, p.Path, turnsUser+turnsReply)
	if err := os.Remove(computed); err != nil {
		t.Fatal(err)
	}
	s := &serveState{cli: &cli{env: env}, tmux: tmuxRunner{env: env}}
	s.tmux.selfStates = &s.selfStates
	agent := &proto.PaneAgent{Kind: proto.AgentClaude, PID: 200}
	readAgentSelfState(env, s.tmux.selfStates, agent, nil)
	if agent.TranscriptPath != p.Path {
		t.Fatalf("snapshot selected %q, want %q", agent.TranscriptPath, p.Path)
	}
	// An uncached lookup now prefers the computed path. The cached one still
	// points at the currently subscribed record, which continues to exist.
	writeTestFile(t, computed, turnsUser+turnsReply)
	peer := chatQueueTestPeer(t, s)
	peer.hello(t)
	assertChatSuggestion(t, subscribeChatNotes(t, peer, p), "run the tests")
	if got := chatQueueTmuxCalls(t, calls); got != "pane\nscreen\n" {
		t.Fatalf("cached record capture calls = %q", got)
	}
}

func TestChatSuggestionClaudeDoesNotChangeSendRecord(t *testing.T) {
	for _, target := range []string{"A", "B"} {
		t.Run(target, func(t *testing.T) {
			type sendOutcome struct {
				result proto.ChatSendResult
				pastes int
			}
			run := func(withSuggestion bool) sendOutcome {
				f := newChatActionFixture(t)
				p := defaultChatSend()
				name := selfStateSessionID + ".jsonl"
				recordA := path.Join(f.config, "projects/restored", name)
				recordB := path.Join(f.config, "projects/-workspace-app", name)
				writeTestFile(t, recordA, turnsUser+turnsReply)
				if withSuggestion {
					// Supply the pane identity a tmux poll would have returned,
					// without priming its transcript-path cache.
					pane := proto.TmuxPane{PID: 100, Active: true, Agent: &proto.PaneAgent{Kind: proto.AgentClaude, PID: 200}}
					f.s.updateTurns(t.Context(), proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{
						Name: p.Session, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{pane}}},
					}}})
					rows := chatReadyRows(claudeReadyScreen(t, "empty"), 30)
					rows[27] = "❯ \x1b[2mrun the tests\x1b[0m"
					writeChatNotesScreen(t, f.capture, chatReadyPane{rows: rows, cols: 100, cursorX: 2, cursorY: 27})
					peer := chatQueueTestPeer(t, f.s)
					peer.hello(t)
					sub := proto.ChatSubscribeParams{SubscriptionID: "cs_suggestion", Agent: p.Agent, Session: p.Session, Path: recordA}
					assertChatSuggestion(t, subscribeChatNotes(t, peer, sub), "run the tests")
					if err := peer.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: sub.SubscriptionID}, nil); err != nil {
						t.Fatal(err)
					}
					f.screen(t, "empty")
				}
				// B appears at the path computed from Claude's cwd after the
				// subscription to A was closed, with the same conversation ID.
				writeTestFile(t, recordB, turnsUser+turnsReply)
				p.TranscriptPath = recordA
				if target == "B" {
					p.TranscriptPath = recordB
				}
				result, err := f.s.chatSend(t.Context(), p)
				if err != nil {
					t.Fatal(err)
				}
				return sendOutcome{result, strings.Count(f.invoked(t), "\npaste-buffer\n")}
			}
			want := sendOutcome{result: proto.ChatSendResult{Reason: proto.ChatReasonConversation}}
			if target == "B" {
				want = sendOutcome{result: proto.ChatSendResult{Sent: true}, pastes: 1}
			}
			baseline := run(false)
			if baseline != want {
				t.Fatalf("send without suggestion = %+v, want %+v", baseline, want)
			}
			if got := run(true); got != baseline {
				t.Fatalf("send after reading a suggestion = %+v, without suggestion = %+v", got, baseline)
			}
		})
	}
}

func TestChatSuggestionClaudeFollowsActivePaneSnapshot(t *testing.T) {
	env, config, calls, p := chatSuggestionClaudeFixture(t, turnsUser+turnsReply)
	writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
	s := &serveState{cli: &cli{env: env}, tmux: tmuxRunner{env: env}}
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	q := newChatSubscriptionQueue(p, spec)
	snapshot := func(pane, agent int) {
		active := proto.TmuxPane{PID: pane, Active: true, Agent: &proto.PaneAgent{Kind: proto.AgentClaude, PID: agent}}
		s.updateTurns(t.Context(), proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{
			Name: p.Session, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{active}}},
		}}})
	}
	snapshot(100, 200)
	if got := q.readSuggestion(t.Context(), s, p); got.Text != "" || chatQueueTmuxCalls(t, calls) != "" {
		t.Fatal("the known busy pane was read")
	}
	writeChatSuggestionIdlePane(t, env, config, calls)
	snapshot(110, 300)
	if got := q.readSuggestion(t.Context(), s, p); got.Text != "run the tests" {
		t.Fatalf("active idle pane suggestion = %+v", got)
	}
	if got := chatQueueTmuxCalls(t, calls); got != "screen\n" {
		t.Fatalf("new cached pane used unexpected commands: %q", got)
	}
}

func writeChatSuggestionIdlePane(t *testing.T, env Env, config, calls string) {
	t.Helper()
	writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{{110, 1, 110, 300, "bash", nil}, {300, 110, 300, 300, "claude", nil}})
	writeTestFile(t, path.Join(env.ProcRoot, "300/stat"), "300 (claude) S 110 300 100 34817 300"+strings.Repeat(" 0", 13)+" 12345\n")
	writeTestFile(t, path.Join(env.ProcRoot, "300/environ"), "CLAUDE_CONFIG_DIR="+config+"\x00")
	state, err := json.Marshal(map[string]any{
		"pid": 300, "sessionId": selfStateSessionID, "cwd": "/workspace/app", "procStart": "12345", "kind": "interactive", "status": "idle",
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(config, "sessions/300.json"), string(state))
	screen := path.Join(path.Dir(calls), "screen")
	data, err := os.ReadFile(screen)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, screen, "110 "+strings.TrimPrefix(string(data), "100 "))
	writeTestFile(t, path.Join(path.Dir(calls), "pane"), "110 0 0\n")
}

func TestChatSuggestionClaudeRefreshesExpiredBusyPane(t *testing.T) {
	env, config, calls, p := chatSuggestionClaudeFixture(t, turnsUser+turnsReply)
	writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
	s := &serveState{cli: &cli{env: env}, tmux: tmuxRunner{env: env}}
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	q := newChatSubscriptionQueue(p, spec)
	if got := q.readSuggestion(t.Context(), s, p); got.Text != "" || chatQueueTmuxCalls(t, calls) != "pane\n" {
		t.Fatal("the initial busy pane should only be located")
	}
	writeChatSuggestionIdlePane(t, env, config, calls)
	if got := q.readSuggestion(t.Context(), s, p); got.Text != "" || chatQueueTmuxCalls(t, calls) != "pane\n" {
		t.Fatal("a fresh busy pane binding should not start tmux")
	}
	// No tmux snapshot arrives, and the old Claude remains busy.
	q.screenPane.validUntil = time.Now().Add(-time.Nanosecond)
	if got := q.readSuggestion(t.Context(), s, p); got.Text != "run the tests" {
		t.Fatalf("new idle pane suggestion = %+v", got)
	}
	if got := chatQueueTmuxCalls(t, calls); got != "pane\npane\nscreen\n" {
		t.Fatalf("expired pane should be located once before capturing: %q", got)
	}
}

func TestChatSuggestionClaudeResumeChecksFileEnd(t *testing.T) {
	prompt := strings.Repeat("x", chatBatchTargetBytes)
	env, _, calls, p := chatSuggestionClaudeFixture(t, chatUserLine(prompt)+turnsAPIError)
	peer := newServePeer(t, env)
	peer.hello(t)
	resume := chatSubscribeTest(t, peer, p.Path, 1)
	if err := peer.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: resume.SubscriptionID}, nil); err != nil {
		t.Fatal(err)
	}
	after := int64(0)
	p.After, p.File = &after, resume.File
	first := subscribeChatNotes(t, peer, p)
	assertChatSuggestion(t, first, "")
	if first.Reset || len(first.Rows) != 1 || first.Rows[0].Text != prompt {
		t.Fatal("first replay batch was expected to contain only the old prompt")
	}
	second := chatEvent(t, peer)
	if len(second.Rows) != 1 || second.Rows[0].Notice != proto.ChatNoticeAPIError || second.Suggestion != nil {
		t.Fatalf("second replay batch = %+v", second)
	}
	if got := chatQueueTmuxCalls(t, calls); got != "" {
		t.Fatalf("replay captured a screen after a current API error: %q", got)
	}
}

func chatSuggestionProgress(bytes int) string {
	const prefix = `{"type":"progress","padding":"`
	const suffix = "\"}\n"
	return prefix + strings.Repeat("x", bytes-len(prefix)-len(suffix)) + suffix
}

func TestChatSuggestionClaudeSharesResetScanBudget(t *testing.T) {
	for _, tc := range []struct {
		name    string
		padding int
		want    string
	}{
		{"successful turn inside budget", 3 << 20, "run the tests"},
		{"successful turn outside budget", 5 << 20, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := turnsUser + turnsReply + chatSuggestionProgress(tc.padding) + claudeRecapRecord + chatSuggestionProgress(4<<20)
			env, _, calls, p := chatSuggestionClaudeFixture(t, content)
			peer := newServePeer(t, env)
			peer.hello(t)
			reset := subscribeChatNotes(t, peer, p)
			assertChatSuggestion(t, reset, tc.want)
			if !reset.Reset || len(reset.Rows) != 1 || reset.Rows[0].Notice != proto.ChatNoticeRecap {
				t.Fatalf("reset = %+v", reset)
			}
			if got := chatQueueTmuxCalls(t, calls); (tc.want != "") != strings.Contains(got, "screen\n") {
				t.Fatalf("capture calls = %q", got)
			}
		})
	}
}

func TestChatSuggestionClaudeResetChargesIncompleteTail(t *testing.T) {
	complete := turnsUser + turnsReply + chatSuggestionProgress(3<<20) + claudeRecapRecord
	for _, tc := range []struct {
		name string
		tail int
		want string
	}{
		{"fits", 2 << 20, "run the tests"},
		{"combined scan exceeds budget", 6 << 20, ""},
		{"unfinished line consumes budget", proto.MaxChatScanBytes, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _, calls, p := chatSuggestionClaudeFixture(t, complete+strings.Repeat("x", tc.tail))
			peer := newServePeer(t, env)
			peer.hello(t)
			reset := subscribeChatNotes(t, peer, p)
			assertChatSuggestion(t, reset, tc.want)
			if !reset.Reset || reset.End != int64(len(complete)) || len(reset.Rows) != 1 || reset.Rows[0].Notice != proto.ChatNoticeRecap {
				t.Fatalf("reset did not end at the last complete record: %+v", reset)
			}
			if got := chatQueueTmuxCalls(t, calls); (tc.want != "") != strings.Contains(got, "screen\n") {
				t.Fatalf("capture calls = %q", got)
			}
		})
	}
}

func TestChatSuggestionClaudeSharesReplayScanBudget(t *testing.T) {
	prompt := strings.Repeat("x", chatBatchTargetBytes)
	record := chatSuggestionProgress(5<<20) + chatUserLine(prompt) + turnsReply + chatSuggestionProgress(4<<20)
	env, _, _, p := chatSuggestionClaudeFixture(t, record)
	peer := newServePeer(t, env)
	peer.hello(t)
	baseline := chatSubscribeTest(t, peer, p.Path, 1)
	if err := peer.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: baseline.SubscriptionID}, nil); err != nil {
		t.Fatal(err)
	}
	after := int64(0)
	p.After, p.File = &after, baseline.File
	first := subscribeChatNotes(t, peer, p)
	assertChatSuggestion(t, first, "")
	if first.Reset || len(first.Rows) != 1 || first.Rows[0].Text != prompt {
		t.Fatal("the first replay event was expected to have only the prompt")
	}
	second := chatEvent(t, peer)
	assertChatSuggestion(t, second, "run the tests")
	if len(second.Rows) != 1 || second.Rows[0].Kind != proto.ChatKindText || second.End != int64(len(record)) {
		t.Fatalf("the reply should establish the current outcome: %+v", second)
	}
}

func TestChatRecapCodexSubscription(t *testing.T) {
	env, screen, calls := chatQueueCodexEnv(t)
	record := path.Join(t.TempDir(), "sessions/2026/11/25/rollout-recap.jsonl")
	writeTestFile(t, record, "")
	writeChatNotesScreen(t, screen, codexRecapTestPane(t, "05-after-turn"))
	peer := newServePeer(t, env)
	peer.hello(t)
	p := proto.ChatSubscribeParams{SubscriptionID: "cs_recap", Session: "ph-code-1", Agent: proto.AgentCodex, Path: record}
	first := subscribeChatNotes(t, peer, p)
	assertChatQueue(t, first, false)
	if !first.Reset || first.Recap == nil || *first.Recap != (proto.ChatRecap{}) || first.Suggestion != nil {
		t.Fatalf("first recap event = %+v", first)
	}
	const user = `{"type":"event_msg","payload":{"type":"user_message","message":"new turn"}}` + "\n"
	chatAppend(t, record, `{"type":"invisible"}`+"\n")
	writeChatNotesScreen(t, screen, codexRecapTestPane(t, "recap"))
	changed := chatEvent(t, peer)
	want := proto.ChatRecap{Text: "The focused tests passed."}
	if changed.Recap == nil || *changed.Recap != want || changed.Queue != nil ||
		len(changed.Rows) != 0 || changed.Start != changed.End || changed.End != first.End || changed.Validate() != nil {
		t.Fatalf("recap-only event = %+v", changed)
	}
	if got := chatQueueTmuxCalls(t, calls); got != "screen\nscreen\n" {
		t.Fatalf("queue and recap capture calls = %q", got)
	}
	chatAppend(t, record, user)
	ordinary := chatEvent(t, peer)
	if len(ordinary.Rows) != 1 || ordinary.Recap != nil || ordinary.Suggestion != nil {
		t.Fatalf("ordinary event = %+v", ordinary)
	}
	writeChatNotesScreen(t, screen, codexRecapTestPane(t, "recap-superseded"))
	cleared := chatEvent(t, peer)
	if cleared.Recap == nil || *cleared.Recap != (proto.ChatRecap{}) ||
		cleared.Start != ordinary.End || cleared.End != ordinary.End || len(cleared.Rows) != 0 {
		t.Fatalf("cleared recap event = %+v", cleared)
	}

	writeTestFile(t, record+".new", user)
	if err := os.Rename(record+".new", record); err != nil {
		t.Fatal(err)
	}
	if ended := chatEvent(t, peer); !ended.Ended || ended.Suggestion != nil || ended.Recap != nil {
		t.Fatalf("ended event = %+v", ended)
	}
	writeChatNotesScreen(t, screen, codexRecapTestPane(t, "recap"))
	p.File, p.After = first.File, &ordinary.End
	reset := subscribeChatNotes(t, peer, p)
	if !reset.Reset || reset.File == first.File || reset.Recap == nil || *reset.Recap != want || len(reset.Rows) != 1 {
		t.Fatalf("replacement reset = %+v", reset)
	}
}

func TestChatScreenNotesAtFrameLimit(t *testing.T) {
	items := make([]proto.ChatQueueItem, proto.MaxChatQueueItems)
	for i := range items {
		items[i] = proto.ChatQueueItem{When: proto.ChatRunningStep, Text: strings.Repeat("<", proto.MaxChatQueueTextBytes)}
	}
	row := strings.Repeat("x", 150<<10)
	event := proto.ChatRowsParams{SubscriptionID: "cs_frame", Reset: true, File: "test", End: 2, Rows: []proto.ChatRow{
		{Kind: proto.ChatKindText, Text: row}, {Offset: 1, Kind: proto.ChatKindText, Text: row},
	}}
	for _, tc := range []struct {
		name       string
		suggestion *proto.ChatSuggestion
		recap      *proto.ChatRecap
	}{
		{name: "suggestion", suggestion: &proto.ChatSuggestion{Text: "check the logs"}},
		{name: "recap", recap: &proto.ChatRecap{Text: "The focused tests passed.", Next: "Review the change."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := chatSubscriptionValues{queue: &proto.ChatQueue{Items: items}, suggestion: tc.suggestion, recap: tc.recap}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			server, client := net.Pipe()
			q := &chatSubscriptionQueue{}
			notifications := make(chan methodNotification, 4)
			serverConn := proto.NewConn(server, proto.ConnOptions{Handler: func(_ context.Context, req *proto.Request) (any, error) {
				return struct{}{}, q.notify(req, event, change)
			}})
			clientConn := proto.NewConn(client, proto.ConnOptions{OnNotify: func(method string, raw json.RawMessage) {
				select {
				case notifications <- methodNotification{method, raw}:
				case <-ctx.Done():
				}
			}})
			t.Cleanup(func() { clientConn.Close(); serverConn.Close() })
			go serverConn.Run()
			go clientConn.Run()
			peer := &servePeer{conn: clientConn, ctx: ctx, notifications: notifications}
			if err := peer.call("test.chatScreenNotesFrame", nil, nil); err != nil {
				t.Fatal(err)
			}
			first, second := chatEvent(t, peer), chatEvent(t, peer)
			if !first.Reset || first.File != event.File || first.End != first.Start || len(first.Rows) != 0 || first.Queue == nil ||
				!reflect.DeepEqual(first.Suggestion, tc.suggestion) || !reflect.DeepEqual(first.Recap, tc.recap) || first.Validate() != nil {
				t.Fatalf("first frame lost its reset or its screen values")
			}
			if second.Reset || second.File != "" || second.Queue != nil || second.Suggestion != nil || second.Recap != nil ||
				second.Start != first.End || second.End != event.End || len(second.Rows) != 2 || second.Validate() != nil {
				t.Fatalf("second frame has invalid cursor, rows or screen values")
			}
		})
	}
}

func TestClaudeRecapSearchAndTurns(t *testing.T) {
	s, record := turnsTestState(t, claudeRecapRecord)
	if panes := s.turnsSnapshot(t.Context(), true); len(panes) != 1 || len(panes[0].Turns) != 0 {
		t.Fatalf("recap-only transcript produced a turn: %+v", panes)
	}
	chatAppend(t, record, turnsUser+turnsReply+turnsAPIError+claudeRecapRecord)
	panes := s.turnsSnapshot(t.Context(), true)
	if len(panes) != 1 || len(panes[0].Turns) != 1 {
		t.Fatalf("turns = %+v", panes)
	}
	turn := panes[0].Turns[0]
	if turn.End != "error" || turn.EndedAt != "2026-11-14T06:00:05Z" || turn.Reply != "# Fixed\n\nAll tests pass." {
		t.Fatalf("recap changed the turn summary: %+v", turn)
	}
	peer := newServePeer(t, s.cli.env)
	peer.hello(t)
	reset := chatSubscribeTest(t, peer, record, 10)
	if len(reset.Rows) == 0 || reset.Rows[len(reset.Rows)-1].Notice != proto.ChatNoticeRecap {
		t.Fatalf("reset = %+v", reset)
	}
	var result proto.ChatSearchResult
	p := proto.ChatSearchParams{SubscriptionID: reset.SubscriptionID, Text: "商城现金交易", Scope: proto.ChatSearchAll}
	if err := peer.call(proto.MethodChatSearch, p, &result); err != nil || len(result.Hits) != 0 {
		t.Fatalf("recap search hits = %+v, error = %v", result.Hits, err)
	}
}
