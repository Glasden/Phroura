package helper

import (
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestDelegationTranscriptReplySkipsLaterUserTurn(t *testing.T) {
	e, root, m, now := spawnFixture(t)
	m.Round, m.Mode, m.Kind, m.CWD = 1, proto.SpawnModeTUI, proto.AgentAgy, t.TempDir()
	if err := spawnWriteJSON(root, proto.SpawnMetaFile, m); err != nil {
		t.Fatal(err)
	}
	transcript := path.Join(m.CWD, "transcript.jsonl")
	if err := os.WriteFile(transcript, []byte("{\"type\":\"USER_INPUT\",\"step_index\":0}\n"+
		"{\"type\":\"USER_INPUT\",\"step_index\":1}\n"+
		"{\"type\":\"PLANNER_RESPONSE\",\"content\":\"STATUS: done\\nUser's report.\"}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if reply, ok := (agyAgent{}).ReplyFromTranscript(transcript, ""); !ok || !strings.Contains(reply, "User's report.") {
		t.Fatalf("fixture must have a later transcript reply: %q", reply)
	}
	start := turnEvent(proto.SpawnPhaseStart, "")
	stop := turnEvent("", "")
	user := stamped(turnEvent(proto.SpawnPhaseStart, "u1"), now.Add(3*time.Second).Format(time.RFC3339Nano))
	start.Transcript, stop.Transcript, user.Transcript = transcript, transcript, transcript
	appendDelegationEvents(t, root, start, stop, user)
	*now = now.Add(4 * time.Second)
	code, out, stderr := runCLI(t, e, "show", m.Name, "--json")
	var result proto.DelegationEnvelope
	if code != 0 || json.Unmarshal([]byte(out), &result) != nil || result.Verdict != proto.VerdictNoReply || result.Claim.Reply != "" {
		t.Fatalf("show %d %s %s", code, out, stderr)
	}
}

func TestDelegationHookDeliveryWaitsForInFlightStop(t *testing.T) {
	e, root, m, now, _ := delegationTestTurn(t, 640, "in-flight", "STATUS: done\nReport A.", false)
	stopAt := *now
	s := spawnTestState(e, tmuxRunner{env: e})
	c := &cli{env: e}
	readers := func(want, reply string, settledAt time.Time) {
		t.Helper()
		obs, ok := c.observeDelegation(m, spawnProbe{})
		if !ok || obs.verdict != want || obs.outcome.Reply != reply || !obs.spawn.SettledAt.Equal(settledAt) {
			t.Fatalf("CLI: %+v", obs)
		}
		row := readChatDelegation(e, root, m, chatDelegationCached{}).row
		if row.Verdict != want || (row.SettledAt == "") != settledAt.IsZero() {
			t.Fatalf("Chat: %+v", row)
		}
		var snapshot proto.TmuxSpawn
		s.spawnMu.Lock()
		s.annotateDelegation(root, m, &snapshot)
		s.spawnMu.Unlock()
		if snapshot.Verdict != want {
			t.Fatalf("serve: %+v", snapshot)
		}
		if settledAt.IsZero() && spawnHasEnd(root) {
			t.Fatal("end.json was published before the write grace elapsed")
		}
	}
	*now = stopAt.Add(1010 * time.Millisecond)
	readers(proto.VerdictWorking, "STATUS: done\nReport A.", time.Time{})

	*now = stopAt.Add(1020 * time.Millisecond)
	secondAt := stopAt.Add(990 * time.Millisecond)
	second := delegationReviewReply(t, root, "first", "STATUS: failed\nReport B.", secondAt, false)
	*now = stopAt.Add(2 * time.Second)
	readers(proto.VerdictWorking, "STATUS: failed\nReport B.", time.Time{})

	deadline := secondAt.Add(time.Second)
	*now = deadline.Add(time.Second)
	readers(proto.VerdictFailed, "STATUS: failed\nReport B.", deadline)
	waitDelegationEndWrite(t, s, m.ID)
	end, ok := readDelegationEnd(root)
	if !ok || end.Reply != second.E || end.At != deadline.Format(time.RFC3339Nano) {
		t.Fatalf("serve published a different conclusion: %+v", end)
	}
	readers(proto.VerdictFailed, "STATUS: failed\nReport B.", deadline)
}

func TestDelegationProcessEndWaitsForLastEvent(t *testing.T) {
	for _, gone := range []string{"exit", "closed"} {
		t.Run(gone, func(t *testing.T) {
			e, root, m, now, _ := delegationTestTurn(t, 641, "exit-grace", "Background draft.", true)
			*now = now.Add(2 * time.Second)
			stopped := *now
			at := now.Format(time.RFC3339Nano)
			if gone == "exit" {
				code := 0
				if err := spawnWriteJSON(root, proto.SpawnExitFile, proto.SpawnExit{At: at, Code: code}); err != nil {
					t.Fatal(err)
				}
				// The process writes exit.json before it appends the exited row.
				if got, _ := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking {
					t.Fatalf("between exit.json and exited: %s", got)
				}
				appendDelegationEvents(t, root, proto.SpawnEvent{At: at, Via: proto.SpawnViaSpawn, Event: proto.SpawnEventExited, Code: &code})
			} else {
				if err := os.RemoveAll(path.Join(e.ProcRoot, "42")); err != nil {
					t.Fatal(err)
				}
				appendDelegationEvents(t, root, proto.SpawnEvent{At: at, Via: proto.SpawnViaServe, Event: proto.SpawnEventState, State: proto.SpawnStateClosed, Reason: proto.SpawnReasonSessionClosed})
			}
			chat := readChatDelegation(e, root, m, chatDelegationCached{}).row
			if chat.Verdict != proto.VerdictWorking || chat.SettledAt != "" {
				t.Fatalf("Chat ended immediately: %+v", chat)
			}
			*now = stopped.Add(100 * time.Millisecond)
			second := delegationReviewReply(t, root, "first", "STATUS: done\nFinal.", *now, false)
			last := stopped.Add(200 * time.Millisecond)
			appendDelegationEvents(t, root, proto.SpawnEvent{At: last.Format(time.RFC3339Nano), Via: proto.SpawnViaServe})
			*now = last.Add(time.Second - time.Nanosecond)
			if got, _ := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking {
				t.Fatalf("CLI settled before the final row was quiet: %s", got)
			}
			*now = last.Add(time.Second)
			if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictClaimed || r.ReplyE != second.E || !r.SettledAt.Equal(*now) {
				t.Fatalf("CLI after exit grace: %s %+v", got, r)
			}
		})
	}
}

func TestDelegationServeFollowsClosedRoundThroughEventGrace(t *testing.T) {
	emptySnapshot, err := exec.LookPath("true")
	if err != nil {
		t.Skip("no command for the empty tmux snapshot")
	}
	e, root, m, now, stop := delegationTestTurn(t, 647, "closed-grace", "Background draft.", true)
	e.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return emptySnapshot, nil
		}
		return "", exec.ErrNotFound
	}
	s := spawnTestState(e, tmuxRunner{env: e})
	*now = now.Add(2 * time.Second)
	if err := os.RemoveAll(path.Join(e.ProcRoot, "42")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.spawnSnapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, tracked := s.spawnKnown[m.ID]; !tracked || spawnHasEnd(root) {
		t.Fatal("serve must keep following the closed round during the grace")
	}
	*now = now.Add(time.Second)
	if _, err := s.spawnSnapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitDelegationEndWrite(t, s, m.ID)
	end, ok := readDelegationEnd(root)
	if !ok || end.Reply != stop.E || end.At != now.Format(time.RFC3339Nano) || end.Late {
		t.Fatalf("closed round was not archived by serve: %+v", end)
	}
}

func TestDelegationInterruptIgnoresTrailingWork(t *testing.T) {
	for _, state := range []string{proto.SpawnStateRunning, proto.SpawnStateWaiting} {
		t.Run(state, func(t *testing.T) {
			e, root, m, now := tuiFixture(t)
			m.Round = 1
			start := *now
			interrupt := stamped(turnEvent(proto.SpawnPhaseInterrupt, "first"), start.Add(time.Second).Format(time.RFC3339Nano))
			work := stamped(turnWork(state, "first"), start.Add(1200*time.Millisecond).Format(time.RFC3339Nano))
			appendDelegationEvents(t, root, turnEvent(proto.SpawnPhaseStart, "first"), interrupt, work)
			*now = start.Add(time.Hour)
			if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictInterrupted ||
				r.QuietEvent != "" || !r.SettledAt.Equal(start.Add(2200*time.Millisecond)) {
				t.Fatalf("verdict=%s outcome=%+v", got, r)
			}
		})
	}
}

func TestDelegationBackgroundStopCanReopenForApproval(t *testing.T) {
	e, root, m, now, _ := delegationTestTurn(t, 642, "reopen", "STATUS: done\nDraft.", true)
	waitingAt := now.Add(300 * time.Millisecond)
	appendDelegationEvents(t, root, stamped(turnWork(proto.SpawnStateWaiting, "first"), waitingAt.Format(time.RFC3339Nano)))
	*now = waitingAt.Add(90 * time.Second)
	o, r := delegationOutcome(e, root, m, spawnProbe{})
	if got := delegation.Verdict(o, nil, *now); got != proto.VerdictNeedsUser || !o.Blocked.Equal(waitingAt) ||
		r.Reply != "" || r.Background || r.QuietEvent != "" {
		t.Fatalf("verdict=%s outcome=%+v", got, r)
	}
}

func TestDelegationCodexTranscriptSubagentGrace(t *testing.T) {
	for _, stamp := range []string{"valid", "missing", "invalid", "non-string"} {
		t.Run(stamp, func(t *testing.T) {
			e, root, m, now := tuiFixture(t)
			m.Round, m.Kind = 1, proto.AgentCodex
			startAt := *now
			transcript := path.Join(t.TempDir(), "rollout.jsonl")
			start := turnEvent(proto.SpawnPhaseStart, "first")
			start.Transcript = transcript
			child := stamped(turnEvent(proto.SpawnPhaseSubagentStart, "nested"), startAt.Add(time.Second).Format(time.RFC3339Nano))
			child.AgentID = "x"
			appendDelegationEvents(t, root, start, child)
			written := startAt.Add(9 * time.Second)
			record := map[string]any{"type": "event_msg", "payload": map[string]string{
				"type": "task_complete", "turn_id": "first", "last_agent_message": "Parent draft.",
			}}
			switch stamp {
			case "valid":
				record["timestamp"] = written.Format(time.RFC3339Nano)
			case "invalid":
				record["timestamp"] = "invalid"
			case "non-string":
				record["timestamp"] = 9
			}
			data, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(transcript, append(data, '\n'), 0600); err != nil {
				t.Fatal(err)
			}
			out, ok := (codexAgent{}).OutcomeFromTranscript(transcript, "first")
			if !ok || !out.Ended || (stamp == "valid" && !out.Since.Equal(written)) ||
				(stamp != "valid" && !out.Since.IsZero()) {
				t.Fatalf("parsed transcript: %+v", out)
			}
			*now = startAt.Add(10 * time.Second)
			if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking || !r.Subagents || r.Reply != "Parent draft." {
				t.Fatalf("first read: %s %+v", got, r)
			}
			finished := stamped(turnEvent(proto.SpawnPhaseSubagentStop, "nested"), startAt.Add(20*time.Second).Format(time.RFC3339Nano))
			finished.AgentID = child.AgentID
			appendDelegationEvents(t, root, finished)
			*now = startAt.Add(25 * time.Second)
			if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking || !r.Subagents {
				t.Fatalf("inside grace: %s %+v", got, r)
			}
			*now = startAt.Add(30 * time.Second)
			if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictNoReport || !r.Subagents || !r.SettledAt.Equal(*now) {
				t.Fatalf("after grace: %s %+v", got, r)
			}
		})
	}
}

func TestDelegationContinuationCanRemindWithoutStop(t *testing.T) {
	e, root, m, now, _ := delegationTestTurn(t, 643, "quiet-continuation", "Background draft.", true)
	continuedAt := now.Add(time.Second)
	continued := stamped(turnEvent(proto.SpawnPhaseStart, "second"), continuedAt.Format(time.RFC3339Nano))
	continued.Continues = true
	appendDelegationEvents(t, root, continued)
	*now = continuedAt.Add(delegation.QuietAfter - time.Nanosecond)
	if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking || r.QuietEvent != "" {
		t.Fatalf("before quiet: %s %+v", got, r)
	}
	*now = continuedAt.Add(delegation.QuietAfter)
	if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking || r.QuietEvent != continued.E {
		t.Fatalf("quiet continuation: %s %+v", got, r)
	}
	code, out, stderr := runCLI(t, e, "await", m.Name, "--timeout", "0")
	if code != 5 || !strings.Contains(out, "\n  quiet:") || spawnHasEnd(root) {
		t.Fatalf("await %d %s %s", code, out, stderr)
	}
}

func TestDelegationDuplicateStartExtendsHookQuiet(t *testing.T) {
	e, root, m, now, _ := delegationTestTurn(t, 644, "duplicate-start", "STATUS: done\nReport A.", false)
	stopAt := *now
	duplicate := stamped(turnEvent(proto.SpawnPhaseStart, "first"), stopAt.Add(800*time.Millisecond).Format(time.RFC3339Nano))
	appendDelegationEvents(t, root, duplicate)
	secondAt := stopAt.Add(1100 * time.Millisecond)
	second := delegationReviewReply(t, root, "first", "STATUS: failed\nReport B.", secondAt, false)
	*now = secondAt.Add(2 * time.Second)
	if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictFailed || r.ReplyE != second.E ||
		!r.SettledAt.Equal(secondAt.Add(time.Second)) {
		t.Fatalf("verdict=%s outcome=%+v", got, r)
	}
}

func TestDelegationUserTakeoverPinsEventTime(t *testing.T) {
	e, root, m, now, _ := delegationTestTurn(t, 645, "manual-time", "Background draft.", true)
	takeover := now.Add(2 * time.Second)
	appendDelegationEvents(t, root, proto.SpawnEvent{Via: proto.SpawnViaServe, At: takeover.Add(200 * time.Millisecond).Format(time.RFC3339Nano)},
		stamped(turnEvent(proto.SpawnPhaseStart, "user"), takeover.Format(time.RFC3339Nano)))
	*now = takeover
	if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictNoReport || !r.SettledAt.Equal(takeover) {
		t.Fatalf("manual takeover: %s %+v", got, r)
	}
	*now = takeover.Add(time.Hour)
	code, out, stderr := runCLI(t, e, "show", m.Name, "--json")
	end, ok := readDelegationEnd(root)
	if code != 0 || !ok || end.At != takeover.Format(time.RFC3339Nano) {
		t.Fatalf("show %d %s %s, end %+v", code, out, stderr, end)
	}
}

func TestDelegationNotifyReplyStartsNewHookQuiet(t *testing.T) {
	e, root, m, now := tuiFixture(t)
	m.Round = 1
	start := *now
	child := stamped(turnEvent(proto.SpawnPhaseSubagentStart, "nested"), start.Add(500*time.Millisecond).Format(time.RFC3339Nano))
	child.AgentID = "x"
	stop := stamped(turnEvent("", "first"), start.Add(time.Second).Format(time.RFC3339Nano))
	appendDelegationEvents(t, root, turnEvent(proto.SpawnPhaseStart, "first"), child, stop)
	*now = start.Add(2 * time.Second)
	if got, _ := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking {
		t.Fatal(got)
	}
	notify := stamped(turnReply("first"), start.Add(3*time.Second).Format(time.RFC3339Nano))
	notify.Fallback = true
	if ok, _ := spawnHookReply(root, notify.E, "STATUS: done\nNotify report."); !ok {
		t.Fatal("reply write failed")
	}
	appendDelegationEvents(t, root, notify)
	*now = start.Add(5*time.Second - time.Nanosecond)
	if got, _ := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking {
		t.Fatalf("notify delivered before its own quiet: %s", got)
	}
	*now = start.Add(5 * time.Second)
	if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictClaimed || r.ReplyE != notify.E ||
		!r.SettledAt.Equal(start.Add(4*time.Second)) {
		t.Fatalf("after notify: %s %+v", got, r)
	}
}

func TestChatDelegationDurationUsesHookDeadlineBeforeEnd(t *testing.T) {
	e, root, m, now, _ := delegationTestTurn(t, 646, "chat-deadline", "STATUS: done\nReport.", false)
	deadline := now.Add(time.Second)
	*now = deadline.Add(time.Minute)
	first := readChatDelegation(e, root, m, chatDelegationCached{})
	*now = now.Add(time.Minute)
	second := readChatDelegation(e, root, m, first)
	for i, entry := range []chatDelegationCached{first, second} {
		if entry.row.Verdict != proto.VerdictClaimed || entry.row.SettledAt != deadline.Format(time.RFC3339Nano) || entry.row.Seconds != 6 {
			t.Fatalf("read %d: %+v", i+1, entry.row)
		}
	}
	if spawnHasEnd(root) {
		t.Fatal("Chat published end.json")
	}
}
