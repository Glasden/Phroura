package helper

import (
	"fmt"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func delegationReviewReply(t *testing.T, root *os.Root, turn, reply string, at time.Time, background bool) proto.SpawnEvent {
	t.Helper()
	event := stamped(turnReply(turn), at.Format(time.RFC3339Nano))
	event.BgWork = background
	if ok, _ := spawnHookReply(root, event.E, reply); !ok {
		t.Fatal("reply write failed")
	}
	appendDelegationEvents(t, root, event)
	return event
}

func delegationReviewVerdict(env Env, root *os.Root, meta proto.SpawnMeta, probe spawnProbe) (string, spawnOutcome) {
	o, r := delegationOutcome(env, root, meta, probe)
	return delegation.Verdict(o, nil, env.now()), r
}

func waitDelegationEndWrite(t *testing.T, s *serveState, id string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.spawnMu.Lock()
		pending := s.delegationEnding[id]
		s.spawnMu.Unlock()
		if !pending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("end snapshot write did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDelegationDeadlineAgreesBeforeAndAfterEnd(t *testing.T) {
	for _, serveFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("serve-first-%t", serveFirst), func(t *testing.T) {
			const original = "STATUS: done\nOriginal."
			e, root, m, now, first := delegationTestTurn(t, 630, "deadline", original, false)
			deadline := now.Add(time.Second)
			*now = deadline.Add(time.Second)
			s := spawnTestState(e, tmuxRunner{env: e})
			c := &cli{env: e}
			if err := root.Mkdir(proto.SpawnEndFile, 0700); err != nil {
				t.Fatal(err)
			}
			serve := func() {
				t.Helper()
				var spawn proto.TmuxSpawn
				s.spawnMu.Lock()
				s.annotateDelegation(root, m, &spawn)
				s.spawnMu.Unlock()
				if spawn.Verdict != proto.VerdictClaimed || s.delegations[m.ID].outcome.Reply != original && !spawnHasEnd(root) {
					t.Fatalf("serve: %+v", spawn)
				}
			}
			check := func() {
				t.Helper()
				serve()
				row := readChatDelegation(e, root, m, chatDelegationCached{}).row
				if row.Verdict != proto.VerdictClaimed || row.Claim == nil || row.Claim.Summary != "Original." || path.Base(row.ReplyPath) != first.E+".md" {
					t.Fatalf("chat: %+v", row)
				}
				obs, ok := c.observeDelegation(m, spawnProbe{})
				if !ok || obs.verdict != proto.VerdictClaimed || obs.outcome.Reply != original {
					t.Fatalf("CLI poll: %+v", obs)
				}
				result, reply := c.delegateEnvelope(obs, false, true, true, false)
				if result.Verdict != proto.VerdictClaimed || reply != original || result.Facts.SettledAt != deadline.Format(time.RFC3339Nano) {
					t.Fatalf("CLI envelope: %+v, %q", result, reply)
				}
				waitDelegationEndWrite(t, s, m.ID)
			}
			check()
			if spawnHasEnd(root) {
				t.Fatal("the first write unexpectedly succeeded")
			}
			*now = now.Add(200 * time.Millisecond)
			if serveFirst {
				delegationReviewReply(t, root, "first", "STATUS: failed\nLate terminal report.", *now, false)
			} else {
				delegationReviewReply(t, root, "first", "Late background draft.", deadline, true)
			}
			check()
			if err := root.Remove(proto.SpawnEndFile); err != nil {
				t.Fatal(err)
			}
			if serveFirst {
				serve()
				waitDelegationEndWrite(t, s, m.ID)
			} else {
				obs, _ := c.observeDelegation(m, spawnProbe{})
				c.delegateEnvelope(obs, false, true, true, false)
			}
			end, ok := readDelegationEnd(root)
			if !ok || end.Reply != first.E || end.Late == serveFirst || end.At != deadline.Format(time.RFC3339Nano) {
				t.Fatalf("published end: %+v", end)
			}
			check()
		})
	}
}

func spawnHasEnd(root *os.Root) bool {
	_, ok := readDelegationEnd(root)
	return ok
}

func TestDelegationAwaitKeepsResultDuringBatch(t *testing.T) {
	delegateCLIFast(t)
	e, root, m, now, first := delegationTestTurn(t, 634, "batch-deadline", "STATUS: done\nOriginal.", false)
	*now = now.Add(2 * time.Second)
	observations := 0
	e.Now = func() time.Time {
		at := *now
		observations++
		if observations == 1 {
			// The first poll has read events. The next poll during batching
			// will see this late Stop, before await has written an end.
			*now = now.Add(100 * time.Millisecond)
			delegationReviewReply(t, root, "first", "Later draft.", *now, true)
		}
		return at
	}
	code, out, stderr := runCLI(t, e, "await", m.Name, "--no-check", "--timeout", "1")
	end, ok := readDelegationEnd(root)
	if code != 0 || !strings.Contains(out, "round 1  claimed") || !strings.Contains(out, "Original.") || strings.Contains(out, "Later draft.") ||
		!ok || end.Reply != first.E {
		t.Fatalf("await %d %s %s, end %+v", code, out, stderr, end)
	}
}

func TestDelegationTranscriptEndsGoThroughSettlement(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		continuing  bool
		anonymous   bool
	}{
		{name: "missing-stop-with-child", reply: "Parent transcript draft."},
		{name: "named-continuation", reply: "STATUS: done\nContinuation transcript.", continuing: true},
		{name: "anonymous-continuation", reply: "STATUS: done\nContinuation transcript.", continuing: true, anonymous: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := turnOutcome{Ended: true, Reply: tc.reply}
			var asked string
			registerFakeTurnAgent(t, fakeTurnAgent{outcome: &out, asked: &asked})
			e, root, m, now := tuiFixture(t)
			m.Round = 1
			start := turnEvent(proto.SpawnPhaseStart, "first")
			appendDelegationEvents(t, root, start)
			wantID, wantVerdict := "first", proto.VerdictWorking
			nextAt := now.Add(time.Second)
			if tc.continuing {
				delegationReviewReply(t, root, "first", "First background draft.", nextAt, true)
				if !tc.anonymous {
					wantID = "second"
				}
				continued := turnEvent(proto.SpawnPhaseStart, "")
				if !tc.anonymous {
					continued.TurnID = wantID
				}
				continued.Continues = true
				appendDelegationEvents(t, root, stamped(continued, now.Add(2*time.Second).Format(time.RFC3339Nano)))
				wantVerdict = proto.VerdictClaimed
			} else {
				sub := stamped(turnEvent(proto.SpawnPhaseSubagentStart, "nested"), nextAt.Format(time.RFC3339Nano))
				sub.AgentID = "child"
				appendDelegationEvents(t, root, sub)
			}
			*now = now.Add(time.Hour)
			got, r := delegationReviewVerdict(e, root, m, spawnProbe{})
			if got != wantVerdict || asked != wantID || r.Reply != tc.reply || r.ReplyE != "" || r.Background ||
				r.Subagents == tc.continuing || (r.QuietEvent == "") != tc.continuing {
				t.Fatalf("verdict=%s asked=%s outcome=%+v", got, asked, r)
			}
		})
	}
}

func TestDelegationBackgroundHookWithTranscriptReply(t *testing.T) {
	reply := "STATUS: done\nThe transcript has the report."
	registerFakeTurnAgent(t, fakeTurnAgent{reply: &reply})
	e, root, m, now := tuiFixture(t)
	m.Round = 1
	appendDelegationEvents(t, root, turnEvent(proto.SpawnPhaseStart, "first"))
	stop := stamped(turnEvent("", "first"), now.Add(time.Second).Format(time.RFC3339Nano))
	stop.BgWork = true
	appendDelegationEvents(t, root, stop)
	*now = now.Add(2 * time.Second)
	if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictClaimed || !r.Background || r.Reply != reply || r.ReplyE != "" {
		t.Fatalf("verdict=%s outcome=%+v", got, r)
	}
}

func TestDelegationContinuationRejectsLateEndAndDuplicateStart(t *testing.T) {
	e, root, m, now, _ := delegationTestTurn(t, 631, "segments", "First draft.", true)
	continued := stamped(turnEvent(proto.SpawnPhaseStart, "second"), now.Add(time.Second).Format(time.RFC3339Nano))
	continued.Continues = true
	appendDelegationEvents(t, root, continued)
	delegationReviewReply(t, root, "second", "Second background draft.", now.Add(2*time.Second), true)
	delegationReviewReply(t, root, "first", "STATUS: failed\nLate first Stop.", now.Add(2200*time.Millisecond), false)
	for _, id := range []string{"first", "second"} {
		duplicate := stamped(turnEvent(proto.SpawnPhaseStart, id), now.Add(2400*time.Millisecond).Format(time.RFC3339Nano))
		duplicate.Continues = true
		appendDelegationEvents(t, root, duplicate)
	}
	*now = now.Add(time.Hour)
	got, r := delegationReviewVerdict(e, root, m, spawnProbe{})
	if got != proto.VerdictWorking || !r.Background || r.Reply != "Second background draft." || r.QuietEvent == "" {
		t.Fatalf("verdict=%s outcome=%+v", got, r)
	}
	delegationReviewReply(t, root, "second", "STATUS: done\nFinal second Stop.", *now, false)
	*now = now.Add(2 * time.Second)
	if got, _ := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictClaimed {
		t.Fatal(got)
	}
}

func TestDelegationSubagentsDeduplicateAndPairByTime(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprintf("stop-first-%t", reverse), func(t *testing.T) {
			e, root, m, now := tuiFixture(t)
			m.Round = 1
			began := *now
			event := func(phase string, seconds int) proto.SpawnEvent {
				row := stamped(turnEvent(phase, "nested"), began.Add(time.Duration(seconds)*time.Second).Format(time.RFC3339Nano))
				row.AgentID = "x"
				return row
			}
			appendDelegationEvents(t, root, turnEvent(proto.SpawnPhaseStart, "first"))
			stop := event(proto.SpawnPhaseSubagentStop, 5)
			if reverse {
				appendDelegationEvents(t, root, stop)
			}
			appendDelegationEvents(t, root, event(proto.SpawnPhaseSubagentStart, 1), event(proto.SpawnPhaseSubagentStart, 2))
			delegationReviewReply(t, root, "first", "Draft.", began.Add(3*time.Second), false)
			if !reverse {
				*now = began.Add(4 * time.Second)
				if got, _ := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking {
					t.Fatal(got)
				}
				appendDelegationEvents(t, root, stop)
				appendDelegationEvents(t, root, event(proto.SpawnPhaseSubagentStop, 12))
				*now = began.Add(15*time.Second - time.Nanosecond)
				if got, _ := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking {
					t.Fatalf("grace ended early: %s", got)
				}
			}
			*now = began.Add(16 * time.Second)
			if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictNoReport ||
				r.Subagents == reverse || !reverse && !r.SettledAt.Equal(began.Add(15*time.Second)) {
				t.Fatalf("verdict=%s outcome=%+v", got, r)
			}
			if !reverse {
				delegationReviewReply(t, root, "first", "STATUS: done\nLate after the grace period.", began.Add(15*time.Second), false)
				*now = now.Add(time.Second)
				if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictNoReport || r.Reply != "Draft." {
					t.Fatalf("a reply at the grace deadline replaced the report: %s %+v", got, r)
				}
			}
		})
	}
}

func TestDelegationFailedAndInterruptedHooksSettleForOneSecond(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		for _, replaced := range []bool{false, true} {
			t.Run(fmt.Sprintf("interrupt-%t/replaced-%t", interrupted, replaced), func(t *testing.T) {
				e, root, m, now := tuiFixture(t)
				m.Round = 1
				appendDelegationEvents(t, root, turnEvent(proto.SpawnPhaseStart, "first"))
				ended := stamped(turnEvent("", "first"), now.Add(time.Second).Format(time.RFC3339Nano))
				ended.Failed = true
				want := proto.VerdictCrashed
				if interrupted {
					ended = stamped(turnEvent(proto.SpawnPhaseInterrupt, "first"), ended.At)
					want = proto.VerdictInterrupted
				}
				appendDelegationEvents(t, root, ended)
				*now = now.Add(1050 * time.Millisecond)
				if got, _ := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictWorking {
					t.Fatalf("concluded after 50ms: %s", got)
				}
				if replaced {
					delegationReviewReply(t, root, "first", "STATUS: done", now.Add(50*time.Millisecond), false)
					want = proto.VerdictClaimed
				}
				*now = now.Add(2050 * time.Millisecond)
				if got, _ := delegationReviewVerdict(e, root, m, spawnProbe{}); got != want {
					t.Fatalf("got %s want %s", got, want)
				}
			})
		}
	}
}

func TestDelegationInvalidEndUsesLiveReply(t *testing.T) {
	for _, name := range []string{"short", "uppercase", "missing", "directory", "symlink", "not-object", "missing-exit", "null-exit", "fractional-exit", "negative-exit", "large-exit"} {
		t.Run(name, func(t *testing.T) {
			e, root, m, now, first := delegationTestTurn(t, 632, "invalid", "STATUS: done", false)
			*now = now.Add(2 * time.Second)
			delegationReviewReply(t, root, "first", "STATUS: failed\nLive.", *now, false)
			*now = now.Add(time.Second)
			reply := first.E
			saved := `{"exit":0}`
			switch name {
			case "short":
				reply = "a1"
				if ok, _ := spawnHookReply(root, reply, "STATUS: done"); !ok {
					t.Fatal("reply write failed")
				}
			case "uppercase":
				reply = strings.Repeat("A", 32)
			case "missing":
				reply = strings.Repeat("a", 32)
			case "directory":
				reply = strings.Repeat("b", 32)
				if err := root.Mkdir(path.Join(proto.SpawnRepliesDir, reply+".md"), 0700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				reply = strings.Repeat("c", 32)
				if err := root.Symlink(first.E+".md", path.Join(proto.SpawnRepliesDir, reply+".md")); err != nil {
					t.Fatal(err)
				}
			case "not-object":
				saved = "[]"
			case "missing-exit":
				saved = "{}"
			case "null-exit":
				saved = `{"exit":null}`
			case "fractional-exit":
				saved = `{"exit":0.5}`
			case "negative-exit":
				saved = `{"exit":-1}`
			case "large-exit":
				saved = `{"exit":6}`
			}
			record := fmt.Sprintf(`{"at":%q,"reply":%q,"settlement":%s}`, now.Format(time.RFC3339Nano), reply, saved)
			if err := spawnAtomic(root, proto.SpawnEndFile, []byte(record)); err != nil {
				t.Fatal(err)
			}
			if got, r := delegationReviewVerdict(e, root, m, spawnProbe{}); got != proto.VerdictFailed || r.Reply != "STATUS: failed\nLive." || r.PinnedEnd {
				t.Fatalf("verdict=%s outcome=%+v", got, r)
			}
		})
	}
}

func TestDelegationTranscriptReplyBoundsEnd(t *testing.T) {
	e, root, m, _ := tuiFixture(t)
	m.Round = 1
	reply := strings.Repeat("a", proto.MaxSpawnReplyBytes-1) + "界"
	snapshot := proto.FactsSnapshot{Settlement: &proto.DelegationSettlement{Exit: 0, TranscriptReply: reply}}
	if err := spawnWriteJSON(root, proto.SpawnEndFile, snapshot); err != nil {
		t.Fatal(err)
	}
	_, read := delegationOutcome(e, root, m, spawnProbe{})
	if !read.PinnedEnd || !read.ReplyTruncated || read.Reply != reply[:proto.MaxSpawnReplyBytes-1] {
		t.Fatal("transcript read did not truncate at the UTF-8 boundary")
	}
	var written proto.FactsSnapshot
	delegationEndReply(&written, m, delegation.Outcome{Exit: 0, Reply: reply}, spawnOutcome{})
	if written.Settlement == nil || !written.Settlement.ReplyTruncated || written.Settlement.TranscriptReply != read.Reply {
		t.Fatal("transcript write did not truncate at the same boundary")
	}
}

func TestDelegationQuietRechecksProcessAndPreset(t *testing.T) {
	for _, change := range []string{"closed-shell", "disabled-preset"} {
		t.Run(change, func(t *testing.T) {
			e, root, m, now, stop := delegationTestTurn(t, 633, "quiet-recheck", "Background draft.", true)
			*now = now.Add(delegation.QuietAfter)
			c := &cli{env: e}
			obs, ok := c.observeDelegation(m, spawnProbe{})
			if !ok || obs.verdict != proto.VerdictWorking || obs.spawn.QuietEvent != stop.E {
				t.Fatalf("initial candidate: %+v", obs)
			}
			switch change {
			case "closed-shell":
				if err := os.RemoveAll(path.Join(e.ProcRoot, "42")); err != nil {
					t.Fatal(err)
				}
				if got, _ := delegationReviewVerdict(e, root, m, obs.spawn.Probe); got != proto.VerdictNoReport {
					t.Fatal(got)
				}
			case "disabled-preset":
				home, _ := e.homeDir()
				settings := []byte(`{"version":1,"quietRemindOff":true,"presets":[]}`)
				if err := os.WriteFile(path.Join(home, ".phroura", publishedPresetsName), settings, 0600); err != nil {
					t.Fatal(err)
				}
			}
			dir, _ := spawnPath(e, m.ID)
			if ok, err := c.claimDelegationQuiet(m, dir, stop.E, obs.spawn.Probe); ok || err != nil || delegation.QuietMark(dir) != "" {
				t.Fatalf("stale reminder claimed: %t, %v", ok, err)
			}
		})
	}
}
