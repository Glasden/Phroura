package helper

import (
	"os"
	"path"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func TestCodexTurnSamples(t *testing.T) {
	names, err := os.ReadDir("../../spikes/04-codex-hooks/samples")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range names {
		t.Run(entry.Name(), func(t *testing.T) {
			b, err := os.ReadFile(path.Join("../../spikes/04-codex-hooks/samples", entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			src := hookStdin
			if strings.HasPrefix(entry.Name(), "notify.") {
				src = hookLastArg
			}
			r, err := (codexAgent{}).ParseTurn(src, b)
			if err != nil || r == nil || r.SessionID == "" || r.Event == "" {
				t.Fatal(r, err)
			}
			switch {
			case strings.HasPrefix(entry.Name(), "user-prompt-submit"):
				if r.Phase != "start" || r.TurnID == "" {
					t.Fatal(r)
				}
				if strings.Contains(entry.Name(), "subagent") && r.AgentID == "" {
					t.Fatal(r)
				}
			case strings.HasPrefix(entry.Name(), "stop"):
				if !r.HasReply || r.Reply != "tool finished" || r.TurnID == "" {
					t.Fatal(r)
				}
			case strings.HasPrefix(entry.Name(), "interrupt"):
				if r.Phase != "interrupt" {
					t.Fatal(r)
				}
			case src == hookLastArg:
				if !r.Fallback || !r.HasReply || r.Reply != "pong" || r.Transcript != "" || r.TurnID == "" {
					t.Fatal(r)
				}
			}
		})
	}
	for _, name := range []string{"SubagentStart", "SubagentStop"} {
		for _, id := range []string{"", "child"} {
			b := []byte(`{"hook_event_name":"` + name + `","agent_id":"` + id + `","session_id":"parent","turn_id":"turn","transcript_path":"/child/own"}`)
			a := codexAgent{}
			p, err := a.ParseHook(hookStdin, b)
			if err != nil || p != nil {
				t.Fatal("subagent sent session.status", p, err)
			}
			r, err := a.ParseTurn(hookStdin, b)
			if err != nil || r == nil || r.Transcript != "" || r.AgentID != id || r.Phase == "" {
				t.Fatal(r, err)
			}
		}
	}
}
func TestClaudeTurnReports(t *testing.T) {
	for _, tc := range []struct {
		fields                         string
		phase, reply, errText, message string
		bg, continues, failed          bool
	}{
		{fields: `"hook_event_name":"UserPromptSubmit","prompt_id":"p","prompt":"task"`, phase: "start"},
		{fields: `"hook_event_name":"UserPromptSubmit","prompt_id":"p","prompt":"<task-notification>done"`, phase: "start", continues: true},
		{fields: `"hook_event_name":"Stop","prompt_id":"p","last_assistant_message":"answer","background_tasks":[],"session_crons":[{}]`, reply: "answer", message: "answer"},
		{fields: `"hook_event_name":"Stop","prompt_id":"p","last_assistant_message":"interim","background_tasks":[{"id":"bg","type":"shell"}]`, reply: "interim", message: "interim", bg: true},
		{fields: `"hook_event_name":"StopFailure","prompt_id":"p","last_assistant_message":"API detail","error":"server_error"`, errText: "API detail", message: "API detail", failed: true},
		{fields: `"hook_event_name":"StopFailure","prompt_id":"p","error":"server_error"`, errText: "server_error", failed: true},
		{fields: `"hook_event_name":"SessionStart","prompt_id":"p"`},
	} {
		b := []byte(`{"session_id":"s","transcript_path":"/t","agent_id":"a",` + tc.fields + `}`)
		a := claudeAgent{}
		r, err := a.ParseTurn(hookStdin, b)
		if err != nil || r == nil || r.Phase != tc.phase || r.Reply != tc.reply || r.HasReply != (tc.reply != "") || r.Error != tc.errText || r.BgWork != tc.bg || r.Continues != tc.continues || r.Failed != tc.failed || r.AgentID != "a" || r.TurnID != "p" {
			t.Fatalf("%s: %+v %v", tc.fields, r, err)
		}
		// The same event of the parent's: a subagent's does not change its state.
		p, err := a.ParseHook(hookStdin, []byte(`{"session_id":"s","transcript_path":"/t",`+tc.fields+`}`))
		if err != nil || p == nil || p.Message != tc.message || tc.failed && (p.State != "idle" || !p.TurnEnd) {
			t.Fatal(p, err)
		}
		if p, err := a.ParseHook(hookStdin, b); err != nil || p != nil {
			t.Fatal(p, err)
		}
		if r, err := a.ParseTurn(hookLastArg, b); err != nil || r != nil {
			t.Fatal(r, err)
		}
	}
	for _, a := range []turnReporter{claudeAgent{}, codexAgent{}} {
		if r, err := a.ParseTurn(hookStdin, []byte(`{"hook_event_name":"unknown"}`)); err != nil || r != nil {
			t.Fatal(r, err)
		}
		if _, err := a.ParseTurn(hookStdin, []byte("{")); err == nil {
			t.Fatal("accepted malformed input")
		}
	}
	for _, a := range []spawnLauncher{claudeAgent{}, codexAgent{}} {
		if got := strings.Join(a.SpawnWords(`"$PHROURA_PROMPT_FILE"`), " "); got != `-- "$(cat "$PHROURA_PROMPT_FILE")"` {
			t.Fatal(got)
		}
	}
}
func transcriptFile(t *testing.T, text string) string {
	t.Helper()
	name := path.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(name, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}
func TestClaudeTurnTranscript(t *testing.T) {
	user := `{"type":"user","promptId":"p1","message":{"content":"task"}}` + "\n"
	tool := `{"type":"assistant","message":{"stop_reason":"tool_use","content":[{"type":"text","text":"using tool"}]}}` + "\n"
	end := `{"type":"assistant","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"hello"},{"type":"tool_use","text":"hidden"},{"type":"text","text":" world"}]}}` + "\n"
	interrupted := `{"type":"user","interruptedMessageId":"m1","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}` + "\n"
	accounting := `{"type":"last-prompt","lastPrompt":"task"}` + "\n" + `{"type":"mode","mode":"normal"}` + "\n"
	for _, tc := range []struct {
		name, text, id          string
		ended, interrupt, known bool
		reply                   string
	}{
		{"tool active", user + tool + accounting, "p1", false, false, false, ""},
		{"interrupted", user + tool + interrupted + accounting, "p1", false, true, true, ""},
		{"interrupted with a new prompt id", user + tool + `{"type":"user","promptId":"p9","interruptedMessageId":"m1"}` + "\n" + accounting, "p1", false, true, true, ""},
		{"ended", user + end + accounting, "p1", true, false, true, "hello world"},
		{"half first line", `half json` + "\n" + user + end, "p1", true, false, true, "hello world"},
		{"sidechain ignored", user + end + `{"type":"user","isSidechain":true,"promptId":"side"}` + "\n" + `{"type":"assistant","isSidechain":true,"message":{"stop_reason":"tool_use"}}` + "\n", "p1", true, false, true, "hello world"},
		{"sidechain with no prompt ignored", user + end + `{"type":"assistant","isSidechain":true,"message":{"stop_reason":"tool_use"}}` + "\n", "p1", true, false, true, "hello world"},
		{"meta ignored", user + end + `{"type":"user","isMeta":true,"promptId":"meta","interruptedMessageId":"m"}` + "\n", "p1", true, false, true, "hello world"},
		{"earlier prompt", user + end + `{"type":"user","promptId":"p2"}` + "\n" + tool, "p1", true, false, true, "hello world"},
		{"unknown prompt", user + end, "missing", false, false, false, ""},
		{"last meaningful line", user + end + `{"type":"user","promptId":"p2"}` + "\n", "", false, false, false, ""},
		// The turn's first lines fell out of the window.
		{"interrupted, no prompt in the window", tool + interrupted + accounting, "p1", false, true, true, ""},
		{"interrupted before the asked prompt", interrupted + `{"type":"user","promptId":"p2"}` + "\n" + tool, "p2", false, false, false, ""},
		{"an end nothing ties to the turn", tool + end, "p1", false, false, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := transcriptFile(t, tc.text)
			out, ok := (claudeAgent{}).OutcomeFromTranscript(name, tc.id)
			if ok != tc.known || out.Ended != tc.ended || out.Interrupted != tc.interrupt || out.Reply != tc.reply || out.Ended && out.MinQuiet != 30*time.Second {
				t.Fatal(out, ok)
			}
		})
	}
	name := transcriptFile(t, user+end+accounting)
	if reply, ok := (claudeAgent{}).ReplyFromTranscript(name, ""); !ok || reply != "hello world" {
		t.Fatal(reply, ok)
	}
	// The turn asked about, not whichever came last.
	name = transcriptFile(t, user+end+`{"type":"user","promptId":"p2"}`+"\n"+`{"type":"assistant","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"later"}]}}`+"\n")
	if reply, ok := (claudeAgent{}).ReplyFromTranscript(name, "p1"); !ok || reply != "hello world" {
		t.Fatal(reply, ok)
	}
	if reply, ok := (claudeAgent{}).ReplyFromTranscript(name, "gone"); ok {
		t.Fatal(reply, ok)
	}
	// Tail starts partway through a long line. It is ignored, and the next
	// prompt marker associates subsequent assistant lines with the right turn.
	name = transcriptFile(t, strings.Repeat("x", maxSpawnTranscriptBytes+100)+"\n"+user+end)
	if out, ok := (claudeAgent{}).OutcomeFromTranscript(name, "p1"); !ok || !out.Ended {
		t.Fatal(out, ok)
	}
	// Its quiet counts from the transcript's last change.
	written := time.Date(2026, 11, 4, 10, 0, 35, 0, time.UTC)
	if err := os.Chtimes(name, written, written); err != nil {
		t.Fatal(err)
	}
	if out, ok := (claudeAgent{}).OutcomeFromTranscript(name, "p1"); !ok || !out.Since.Equal(written) {
		t.Fatal(out, ok)
	}
}
func TestCodexTurnTranscript(t *testing.T) {
	line := func(turn, fields string) string {
		return `{"type":"event_msg","payload":{"turn_id":"` + turn + `",` + fields + `}}` + "\n"
	}
	done := line("t1", `"type":"task_complete","last_agent_message":"reply","error":null`)
	failed := line("t1", `"type":"task_complete","last_agent_message":null,"error":{"message":"API failed","codex_error_info":"server_error"}`)
	abort := line("t1", `"type":"turn_aborted"`)
	for _, tc := range []struct {
		text, id string
		want     turnOutcome
		known    bool
	}{
		{done, "t1", turnOutcome{Ended: true, Reply: "reply"}, true},
		{failed, "t1", turnOutcome{Failed: true, Error: "API failed"}, true},
		{abort, "t1", turnOutcome{Interrupted: true}, true},
		{done + failed, "t1", turnOutcome{Failed: true, Error: "API failed"}, true},
		{failed + done, "t1", turnOutcome{Ended: true, Reply: "reply"}, true},
		{abort + done, "t1", turnOutcome{Ended: true, Reply: "reply"}, true},
		{done + line("other", `"type":"turn_aborted"`), "t1", turnOutcome{Ended: true, Reply: "reply"}, true},
		{done, "", turnOutcome{}, false},
		{done, "missing", turnOutcome{}, false},
		{line("t1", `"type":"task_complete","last_agent_message":null,"error":null`), "t1", turnOutcome{}, false},
		{"partial\n" + done + "{malformed\n", "t1", turnOutcome{Ended: true, Reply: "reply"}, true},
	} {
		name := transcriptFile(t, tc.text)
		out, ok := (codexAgent{}).OutcomeFromTranscript(name, tc.id)
		if out != tc.want || ok != tc.known {
			t.Fatalf("%s: %+v %v", tc.text, out, ok)
		}
	}
	name := transcriptFile(t, done+line("other", `"type":"task_complete","last_agent_message":"last"`))
	if reply, ok := (codexAgent{}).ReplyFromTranscript(name, ""); !ok || reply != "last" {
		t.Fatal(reply, ok)
	}
	// The turn asked about, not whichever came last.
	if reply, ok := (codexAgent{}).ReplyFromTranscript(name, "t1"); !ok || reply != "reply" {
		t.Fatal(reply, ok)
	}
	if reply, ok := (codexAgent{}).ReplyFromTranscript(name, "gone"); ok {
		t.Fatal(reply, ok)
	}
}
func TestSpawnTranscriptSymlinkAndErrors(t *testing.T) {
	name := transcriptFile(t, "content")
	link := path.Join(t.TempDir(), "link")
	if err := os.Symlink(name, link); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{link, path.Dir(name), name + "-missing"} {
		if b, _ := spawnTranscript(bad); len(b) != 0 {
			t.Fatal("read unsafe transcript", bad)
		}
	}
}
func TestSpawnHookReplyCharacterBoundary(t *testing.T) {
	_, d, _, _ := spawnFixture(t)
	text := strings.Repeat("界", proto.MaxSpawnReplyBytes)
	id := spawnEventID()
	ok, truncated := spawnHookReply(d, id, text)
	b, err := spawnRead(d, path.Join(proto.SpawnRepliesDir, id+".md"), proto.MaxSpawnReplyBytes+1)
	if !ok || !truncated || err != nil || len(b) > proto.MaxSpawnReplyBytes || !utf8.Valid(b) {
		t.Fatal(ok, truncated, len(b), err)
	}
}
