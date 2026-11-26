package helper

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func delegationTime(t *testing.T, clock string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, "2026-11-26T"+clock+"Z")
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func delegationProbe(t *testing.T, name string, events []proto.SpawnEvent, root *os.Root, until time.Time) {
	t.Helper()
	if err := root.Remove(proto.SpawnEventsFile); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, event := range events {
		if spawnEventTime(event).After(until) {
			continue
		}
		if event.Reply {
			reply, err := os.ReadFile(path.Join("testdata/delegation", name, "replies", event.E+".md"))
			if err != nil {
				t.Fatal(err)
			}
			if ok, _ := spawnHookReply(root, event.E, string(reply)); !ok {
				t.Fatal("reply write failed")
			}
		}
		if err := spawnAppend(root, event); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDelegationSettlementProbes(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		steps      []string
		settled    string
		subagents  bool
	}{
		{"swarm-probe", proto.AgentAgy, []string{"07:50:09.004", "07:52:46.629", "07:52:47.629"}, proto.VerdictClaimed, false},
		{"codex-sub-probe", proto.AgentCodex, []string{"08:22:26.721", "08:23:53.942732635", "08:23:54.942732634", "08:23:54.942732635"}, proto.VerdictNoReport, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, root, meta, now := spawnFixture(t)
			meta.Round, meta.Mode, meta.Kind, meta.CWD = 1, proto.SpawnModeTUI, tc.kind, t.TempDir()
			if err := spawnWriteJSON(root, proto.SpawnMetaFile, meta); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path.Join("testdata/delegation", tc.name, "events.ndjson"))
			if err != nil {
				t.Fatal(err)
			}
			var events []proto.SpawnEvent
			for _, line := range bytes.Split(bytes.TrimSpace(data), []byte{'\n'}) {
				var event proto.SpawnEvent
				if err := json.Unmarshal(line, &event); err != nil {
					t.Fatal(err)
				}
				events = append(events, event)
			}
			s := spawnTestState(e, tmuxRunner{env: e})
			for i, step := range tc.steps {
				*now = delegationTime(t, step)
				delegationProbe(t, tc.name, events, root, *now)
				want := proto.VerdictWorking
				if i == len(tc.steps)-1 {
					want = tc.settled
				}
				code, out, stderr := runCLI(t, e, "show", meta.Name, "--json")
				var result proto.DelegationEnvelope
				if code != 0 || json.Unmarshal([]byte(out), &result) != nil ||
					result.Verdict != want || result.Facts.Interim != (want == proto.VerdictWorking) ||
					result.Facts.Subagents != tc.subagents {
					t.Fatalf("at %s: CLI %d %s %s", step, code, out, stderr)
				}
				var snapshot proto.TmuxSpawn
				s.annotateDelegation(root, meta, &snapshot)
				if snapshot.Verdict != result.Verdict {
					t.Fatalf("at %s: serve %s, CLI %s", step, snapshot.Verdict, result.Verdict)
				}
				if i == 0 {
					join := spawnEvaluateTurn(e, root, meta, spawnProbe{}, 1)
					if code := spawnJoinCode(&join); code != 0 || join.Background == tc.subagents || join.Subagents != tc.subagents {
						t.Fatalf("join changed: %d %+v", code, join)
					}
				}
			}
			if tc.subagents {
				code, out, stderr := runCLI(t, e, "show", meta.Name)
				if code != 0 || !strings.Contains(out, "  subagents: native sub-agents had not finished") ||
					strings.SplitN(out, "next: ", 2)[1] != "phroura send auth <brief>\nnext: phroura close auth\n" {
					t.Fatalf("show %d %s %s", code, out, stderr)
				}
			}
		})
	}
}

func appendDelegationEvents(t *testing.T, root *os.Root, events ...proto.SpawnEvent) {
	t.Helper()
	for _, event := range events {
		if err := spawnAppend(root, event); err != nil {
			t.Fatal(err)
		}
	}
}

func delegationTestTurn(t *testing.T, mark int, name, reply string, background bool) (Env, *os.Root, proto.SpawnMeta, *time.Time, proto.SpawnEvent) {
	t.Helper()
	e := delegateCLIEnv(t)
	e.Getuid = os.Getuid
	now := e.now()
	e.Now = func() time.Time { return now }
	m := delegateCLIMeta(e, mark, name)
	m.Mode = proto.SpawnModeTUI
	delegateCLIWriteMeta(t, e, m, "")
	root, err := spawnDirectory(e, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	spawnStarted(t, e, root)
	spawnFakeStat(t, e, 43, 42, "S", "101")
	spawnFakeChildren(t, e, "43")
	stop := turnReply("first")
	stop.BgWork = background
	if ok, _ := spawnHookReply(root, stop.E, reply); !ok {
		t.Fatal("reply write failed")
	}
	now = now.Add(5 * time.Second)
	stop.At = now.Format(time.RFC3339Nano)
	appendDelegationEvents(t, root, turnEvent(proto.SpawnPhaseStart, "first"), stop)
	return e, root, m, &now, stop
}

func TestDelegationSettlementStatusAndForcedEnd(t *testing.T) {
	for _, tc := range []struct {
		name, reply, want string
		bg, interim       bool
	}{
		{"status", "STATUS: done\nResult.", proto.VerdictClaimed, true, true},
		{"plain", "No status.", proto.VerdictNoReport, false, false},
		{"manual", "No status.", proto.VerdictNoReport, true, true},
		{"process", "No status.", proto.VerdictNoReport, true, true},
		{"interrupt", "No status.", proto.VerdictInterrupted, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, root, m, now, stop := delegationTestTurn(t, 613, tc.name, tc.reply, tc.bg)
			if o, _ := delegationOutcome(e, root, m, spawnProbe{}); delegation.Verdict(o, nil, *now) != proto.VerdictWorking {
				t.Fatalf("turn settled without a second of quiet: %+v", o)
			}
			*now = now.Add(2 * time.Second)
			switch tc.name {
			case "manual":
				appendDelegationEvents(t, root, stamped(turnEvent(proto.SpawnPhaseStart, "manual"), now.Format(time.RFC3339Nano)))
				other := stamped(turnReply("first"), now.Add(time.Second).Format(time.RFC3339Nano))
				if ok, _ := spawnHookReply(root, other.E, "STATUS: failed"); !ok {
					t.Fatal("reply write failed")
				}
				appendDelegationEvents(t, root, other)
				*now = now.Add(12 * time.Second)
			case "process":
				if err := spawnWriteJSON(root, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: stop.At}); err != nil {
					t.Fatal(err)
				}
			case "interrupt":
				appendDelegationEvents(t, root, stamped(turnEvent(proto.SpawnPhaseInterrupt, "first"), now.Format(time.RFC3339Nano)))
				*now = now.Add(2 * time.Second)
			}
			code, out, stderr := runCLI(t, e, "show", m.Name, "--json")
			var env proto.DelegationEnvelope
			if code != 0 || json.Unmarshal([]byte(out), &env) != nil || env.Verdict != tc.want ||
				env.Facts.Interim != tc.interim || env.Claim.Reply != tc.reply || env.Facts.Subagents {
				t.Fatalf("show %d %s %s", code, out, stderr)
			}
			code, out, stderr = runCLI(t, e, "show", m.Name)
			if code != 0 || strings.Contains(out, "\n  background: still running when this round settled; close may not stop it\n") != tc.interim {
				t.Fatalf("show %d %s %s", code, out, stderr)
			}
		})
	}
}

func TestDelegationSettlementContinuesAfterSubagentStop(t *testing.T) {
	e, root, m, now, _ := delegationTestTurn(t, 614, "continue", "First draft.", false)
	start := stamped(turnEvent(proto.SpawnPhaseSubagentStart, "subagent-turn"), now.Add(-time.Second).Format(time.RFC3339Nano))
	start.AgentID = "subagent"
	// Put the subagent start before the reply as it was emitted by the harness.
	events := spawnAllEvents(root)
	if err := root.Remove(proto.SpawnEventsFile); err != nil {
		t.Fatal(err)
	}
	appendDelegationEvents(t, root, events[0], events[1], start, events[2])
	*now = now.Add(20 * time.Second)
	subStop := stamped(turnEvent(proto.SpawnPhaseSubagentStop, "subagent-turn"), now.Format(time.RFC3339Nano))
	subStop.AgentID = start.AgentID
	continues := stamped(turnEvent(proto.SpawnPhaseStart, "follow-up"), now.Add(time.Second).Format(time.RFC3339Nano))
	continues.Continues = true
	staleNotify := stamped(turnReply("first"), now.Add(2*time.Second).Format(time.RFC3339Nano))
	staleNotify.Fallback = true
	appendDelegationEvents(t, root, subStop, continues, staleNotify)
	*now = now.Add(15 * time.Second)
	if o, _ := delegationOutcome(e, root, m, spawnProbe{}); delegation.Verdict(o, nil, *now) != proto.VerdictWorking {
		t.Fatalf("still in continuation: %+v", o)
	}
	latest := stamped(turnReply("follow-up"), now.Format(time.RFC3339Nano))
	if ok, _ := spawnHookReply(root, latest.E, "STATUS: done"); !ok {
		t.Fatal("reply write failed")
	}
	appendDelegationEvents(t, root, latest)
	*now = now.Add(2 * time.Second)
	if o, r := delegationOutcome(e, root, m, spawnProbe{}); delegation.Verdict(o, nil, *now) != proto.VerdictClaimed || r.Subagents {
		t.Fatalf("follow-up: %+v, %+v", o, r)
	}
}

func TestDelegationSettlementFrozenReply(t *testing.T) {
	for _, serveFirst := range []bool{false, true} {
		name := "cli-first"
		if serveFirst {
			name = "serve-first"
		}
		t.Run(name, func(t *testing.T) {
			e, root, m, now, stop := delegationTestTurn(t, 615, name, "STATUS: done\nOriginal report.", true)
			*now = now.Add(2 * time.Second)
			s := spawnTestState(e, tmuxRunner{env: e})
			var snapshot proto.TmuxSpawn
			if serveFirst {
				s.spawnMu.Lock()
				s.annotateDelegation(root, m, &snapshot)
				s.spawnMu.Unlock()
				if snapshot.Verdict != proto.VerdictClaimed {
					t.Fatal(snapshot)
				}
				deadline := time.Now().Add(2 * time.Second)
				for {
					if _, err := root.Stat(proto.SpawnEndFile); err == nil {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("serve did not write end.json")
					}
					time.Sleep(time.Millisecond)
				}
			} else if code, out, err := runCLI(t, e, "show", m.Name); code != 0 {
				t.Fatalf("first show %d %s %s", code, out, err)
			}
			var end proto.FactsSnapshot
			if !delegateReadJSON(root, proto.SpawnEndFile, &end) || end.Reply != stop.E || end.Late == serveFirst {
				t.Fatalf("end: %+v", end)
			}
			*now = now.Add(2 * time.Second)
			replacement := stamped(turnReply("first"), now.Format(time.RFC3339Nano))
			if ok, _ := spawnHookReply(root, replacement.E, "STATUS: failed\nReplacement."); !ok {
				t.Fatal("reply write failed")
			}
			appendDelegationEvents(t, root, replacement)
			*now = now.Add(time.Second)
			code, out, stderr := runCLI(t, e, "show", m.Name, "--json")
			var env proto.DelegationEnvelope
			if code != 0 || json.Unmarshal([]byte(out), &env) != nil || env.Verdict != proto.VerdictClaimed ||
				!env.Facts.Interim || env.Claim.Reply != "STATUS: done\nOriginal report." {
				t.Fatalf("later show %d %s %s", code, out, stderr)
			}
			s.annotateDelegation(root, m, &snapshot)
			restarted := spawnTestState(e, tmuxRunner{env: e})
			var fresh proto.TmuxSpawn
			restarted.annotateDelegation(root, m, &fresh)
			chat := readChatDelegation(e, root, m, chatDelegationCached{}).row
			if snapshot.Verdict != env.Verdict || fresh.Verdict != env.Verdict || chat.Verdict != env.Verdict ||
				chat.Claim == nil || chat.Claim.Summary != "Original report." || path.Base(chat.ReplyPath) != stop.E+".md" {
				t.Fatalf("serve: current=%s restarted=%s chat=%+v", snapshot.Verdict, fresh.Verdict, chat)
			}
			join := spawnEvaluateTurn(e, root, m, spawnProbe{}, 1)
			if join.Reply != "STATUS: failed\nReplacement." {
				t.Fatalf("join no longer shows the latest reply: %+v", join)
			}
		})
	}
}

func TestDelegationSettlementEndCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, verdict string
		replyOnly     bool
		noReply       bool
	}{
		{name: "legacy", verdict: proto.VerdictFailed},
		{name: "reply-only", verdict: proto.VerdictClaimed, replyOnly: true},
		{name: "without-reply", verdict: proto.VerdictNoReply, noReply: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, root, m, now, stop := delegationTestTurn(t, 620, tc.name, "STATUS: done", false)
			*now = now.Add(2 * time.Second)
			if tc.noReply {
				if err := root.Remove(path.Join(proto.SpawnRepliesDir, stop.E+".md")); err != nil {
					t.Fatal(err)
				}
				if code, out, stderr := runCLI(t, e, "show", m.Name); code != 0 || !strings.Contains(out, "round 1  no_reply") {
					t.Fatalf("show %d %s %s", code, out, stderr)
				}
				var end proto.FactsSnapshot
				if !delegateReadJSON(root, proto.SpawnEndFile, &end) || end.Reply != "" {
					t.Fatalf("end: %+v", end)
				}
			} else {
				end := proto.FactsSnapshot{At: now.Format(time.RFC3339Nano)}
				if tc.replyOnly {
					end.Reply = stop.E
				}
				if err := spawnWriteJSON(root, proto.SpawnEndFile, end); err != nil {
					t.Fatal(err)
				}
			}
			replacement := stamped(turnReply("first"), now.Add(time.Second).Format(time.RFC3339Nano))
			if ok, _ := spawnHookReply(root, replacement.E, "STATUS: failed"); !ok {
				t.Fatal("reply write failed")
			}
			appendDelegationEvents(t, root, replacement)
			*now = now.Add(2 * time.Second)
			code, out, stderr := runCLI(t, e, "show", m.Name)
			if code != 0 || !strings.Contains(out, "round 1  "+tc.verdict) {
				t.Fatalf("show %d %s %s", code, out, stderr)
			}
			s := spawnTestState(e, tmuxRunner{env: e})
			var snapshot proto.TmuxSpawn
			s.annotateDelegation(root, m, &snapshot)
			if snapshot.Verdict != tc.verdict {
				t.Fatalf("serve: %s, want %s", snapshot.Verdict, tc.verdict)
			}
		})
	}
}

func TestDelegationSettlementTranscriptFallbackPinned(t *testing.T) {
	report := turnOutcome{Ended: true, Reply: "STATUS: done\nOriginal transcript."}
	registerFakeTurnAgent(t, fakeTurnAgent{outcome: &report})
	e, root, meta, now := tuiFixture(t)
	meta.Round, meta.CWD = 1, t.TempDir()
	if err := spawnWriteJSON(root, proto.SpawnMetaFile, meta); err != nil {
		t.Fatal(err)
	}
	appendDelegationEvents(t, root, turnEvent(proto.SpawnPhaseStart, "first"))
	*now = now.Add(5 * time.Second)
	code, out, stderr := runCLI(t, e, "show", meta.Name)
	if code != 0 || !strings.Contains(out, "\nOriginal transcript.\n") {
		t.Fatalf("first show %d %s %s", code, out, stderr)
	}
	var end proto.FactsSnapshot
	if !delegateReadJSON(root, proto.SpawnEndFile, &end) || end.Reply != "" {
		t.Fatalf("transcript cannot name a hook reply: %+v", end)
	}
	report.Reply = "STATUS: failed\nEdited transcript."
	code, out, stderr = runCLI(t, e, "show", meta.Name)
	if code != 0 || !strings.Contains(out, "\nOriginal transcript.\n") || !strings.Contains(out, "round 1  claimed") {
		t.Fatalf("later show %d %s %s", code, out, stderr)
	}
}

func TestDelegationQuietOncePerEvent(t *testing.T) {
	e, root, m, now, stop := delegationTestTurn(t, 616, "quiet-task", "Waiting.", true)
	wait := func(asJSON bool) (int, string) {
		t.Helper()
		args := []string{"await", m.Name, "--timeout", "0"}
		if asJSON {
			args = append(args, "--json")
		}
		code, out, stderr := runCLI(t, e, args...)
		if code != 5 || stderr != "" || !strings.Contains(out, "phroura await quiet-task") {
			t.Fatalf("await %d %s %s", code, out, stderr)
		}
		return code, out
	}
	*now = now.Add(delegation.QuietAfter - time.Nanosecond)
	if _, out := wait(false); strings.Contains(out, "\n  quiet:") {
		t.Fatalf("early reminder: %s", out)
	}
	*now = now.Add(time.Nanosecond)
	if _, out := wait(false); !strings.Contains(out, "round 1  working") ||
		!strings.Contains(out, "\n  quiet: background work or sub-agents still running, no report for 30m\n") ||
		!strings.Contains(out, "\nnext: phroura await quiet-task\n") {
		t.Fatalf("reminder: %s", out)
	}
	dir, _ := spawnPath(e, m.ID)
	if delegation.Claimed(dir) || delegation.QuietMark(dir) != stop.E {
		t.Fatal("quiet must mark the event without claiming the result")
	}
	if _, err := root.Stat(proto.SpawnEndFile); !os.IsNotExist(err) {
		t.Fatalf("quiet must not settle: %v", err)
	}
	if _, out := wait(true); len(delegateCLIResult(t, out).Results) != 0 {
		t.Fatalf("duplicate reminder: %s", out)
	}
	newEvent := proto.SpawnEvent{E: "cafe", At: now.Format(time.RFC3339Nano), Via: proto.SpawnViaServe, Event: proto.SpawnEventState, State: proto.SpawnStateRunning}
	appendDelegationEvents(t, root, newEvent)
	if _, out := wait(true); len(delegateCLIResult(t, out).Results) != 0 {
		t.Fatalf("serve event did not restart the clock: %s", out)
	}
	*now = now.Add(delegation.QuietAfter)
	if _, out := wait(true); len(delegateCLIResult(t, out).Results) != 1 || delegation.QuietMark(dir) != newEvent.E {
		t.Fatalf("did not remind for a new period: %s", out)
	}
}

func TestDelegationQuietSettingAndBatch(t *testing.T) {
	for _, tc := range []struct {
		name, settings string
		off, mixed     bool
	}{
		{"missing", "", false, false},
		{"off", `{"version":1,"quietRemindOff":true,"presets":[]}`, true, false},
		{"invalid-value", `{"version":1,"quietRemindOff":"true","presets":[]}`, false, false},
		{"invalid-file", `{"version":1,"quietRemindOff":true,`, false, false},
		{"batch", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, m, now, _ := delegationTestTurn(t, 617, "quiet-task", "Waiting.", true)
			*now = now.Add(delegation.QuietAfter)
			if tc.settings != "" {
				home, _ := e.homeDir()
				if err := os.WriteFile(path.Join(home, ".phroura", publishedPresetsName), []byte(tc.settings), 0600); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"await", m.Name, "--timeout", "0", "--json"}
			wantCode, wantCount := 5, 1
			if tc.off {
				wantCount = 0
			}
			if tc.mixed {
				other := delegateCLIMeta(e, 618, "done-task")
				delegateCLIWriteMeta(t, e, other, "STATUS: done")
				wantCode, wantCount = 0, 2
			}
			code, out, stderr := runCLI(t, e, args...)
			got := delegateCLIResult(t, out)
			if code != wantCode || stderr != "" || len(got.Results) != wantCount ||
				wantCount > 0 && got.Results[0].Verdict != proto.VerdictWorking {
				t.Fatalf("await %d %s %s", code, out, stderr)
			}
		})
	}
}

func TestDelegationQuietConcurrentAndWriteFailure(t *testing.T) {
	e, root, m, now, stop := delegationTestTurn(t, 619, "quiet-task", "Waiting.", true)
	*now = now.Add(delegation.QuietAfter)
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for range 2 {
		wg.Go(func() {
			code, out, stderr := runCLI(t, e, "await", m.Name, "--timeout", "0", "--json")
			if code != 5 || stderr != "" {
				t.Errorf("await %d %s %s", code, out, stderr)
			}
			results <- len(delegateCLIResult(t, out).Results)
		})
	}
	wg.Wait()
	if got := <-results + <-results; got != 1 {
		t.Fatalf("concurrent reminders: %d", got)
	}
	dir, _ := spawnPath(e, m.ID)
	if delegation.QuietMark(dir) != stop.E {
		t.Fatal("incorrect quiet marker")
	}
	if err := root.Remove(proto.SpawnQuietFile); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir(proto.SpawnQuietFile, 0700); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := runCLI(t, e, "await", m.Name, "--timeout", "0")
	if code != 5 || !strings.Contains(out, "\n  quiet:") || !strings.Contains(stderr, "cannot mark this quiet period") {
		t.Fatalf("await %d %s %s", code, out, stderr)
	}
}
