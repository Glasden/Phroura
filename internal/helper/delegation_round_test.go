package helper

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func delegationTestRepo(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=t@example.invalid", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "seed"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.WriteFile(dir+"/dirty.txt", []byte("before\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestDelegationLaunchReplacesAndWritesFacts: a delegation's round writes its
// facts' starting point and its fields before the child starts, and the next
// round closes the previous one's session first, by identity (§6.12).
func TestDelegationLaunchReplacesAndWritesFacts(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	delegationTestRepo(t, home)
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home)
	parent := findSession(mustSnapshot(t, runner), "ph-parent")
	cwd, err := spawnRealDir(home)
	if err != nil {
		t.Fatal(err)
	}
	s := spawnTestState(e, runner)
	first := proto.AgentLaunchParams{ID: testSpawnID, Session: "ph-auth-1", CWD: cwd, Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec,
		Input: "sleep 30", Prompt: "task", Parent: parent.ID, ParentName: parent.Name, ParentSocket: runner.socket, Name: "auth",
		Round: 1, MsgKey: "0123456789abcdef0123456789abcdef", Writes: []string{"internal/**"}, Checks: []string{"true"}, PresetFp: "0123456789abcdef", Model: "gpt-6.1", Effort: "high"}
	if err := first.Validate(); err != nil {
		t.Fatal(err)
	}
	launched, err := s.launchSpawn(context.Background(), first)
	if err != nil {
		t.Fatal(err)
	}
	one := launched.(proto.AgentLaunchResult)
	dir, err := spawnDirectory(e, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	var meta proto.SpawnMeta
	var base proto.FactsSnapshot
	if !spawnJSON(dir, proto.SpawnMetaFile, &meta) || !spawnJSON(dir, proto.SpawnBaseFile, &base) {
		t.Fatal("meta.json or base.json missing")
	}
	dir.Close()
	if meta.Round != 1 || meta.MsgKey != first.MsgKey || !slices.Equal(meta.Writes, first.Writes) || !slices.Equal(meta.Checks, first.Checks) ||
		meta.PresetFp != first.PresetFp || meta.Model != "gpt-6.1" || meta.Effort != "high" {
		t.Fatalf("meta %+v", meta)
	}
	if base.Error != "" || base.Root != cwd || base.Head == "" || base.Dirty["dirty.txt"] == "" {
		t.Fatalf("base %+v", base)
	}

	second := first
	second.ID, second.Session, second.Round, second.Prev = "sp_0123456789abcdee", "ph-auth-2", 2, first.ID
	second.Replace = &proto.SpawnReplace{TmuxID: one.TmuxID, Created: one.Created}
	if err := second.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.launchSpawn(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	snap := mustSnapshot(t, runner)
	if findSession(snap, "ph-auth-1") != nil || findSession(snap, "ph-auth-2") == nil {
		t.Fatal("the next round did not replace the previous session")
	}

	// What it would replace is gone already: the round starts all the same.
	third := second
	third.ID, third.Session, third.Round, third.Prev = "sp_0123456789abcded", "ph-auth-3", 3, second.ID
	if _, err := s.launchSpawn(context.Background(), third); err != nil {
		t.Fatal(err)
	}
	if findSession(mustSnapshot(t, runner), "ph-auth-2") == nil {
		t.Fatal("a stale replace closed another session")
	}
}

// TestDelegationSnapshotVerdictAndUnread: serve shows a round's verdict, reads
// checks only from checks.json, writes end.json once the round settles, and
// marks a result nobody claimed a minute on as unread (§6.5).
func TestDelegationSnapshotVerdictAndUnread(t *testing.T) {
	e, d, meta, now := spawnFixture(t)
	meta.Round, meta.Checks, meta.CWD = 1, []string{"true"}, t.TempDir()
	if err := spawnWriteJSON(d, proto.SpawnMetaFile, meta); err != nil {
		t.Fatal(err)
	}
	spawnStarted(t, e, d)
	s := spawnTestState(e, tmuxRunner{env: e})
	s.spawnProbes = map[string]spawnProbe{}
	annotate := func() proto.TmuxSpawn {
		t.Helper()
		spawn := proto.TmuxSpawn{ID: meta.ID}
		s.spawnMu.Lock()
		s.annotateDelegation(d, meta, &spawn)
		s.spawnMu.Unlock()
		return spawn
	}
	if got := annotate(); got.Round != 1 || got.Verdict != proto.VerdictWorking || got.Unread {
		t.Fatalf("running round %+v", got)
	}
	*now = now.Add(time.Second)
	spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: now.Format(time.RFC3339)})
	spawnAtomic(d, proto.SpawnResultFile, []byte("STATUS: done\nAll set.\n\nReport."))
	if got := annotate(); got.Verdict != proto.VerdictClaimed || got.Unread {
		t.Fatalf("settled round without checks.json %+v", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var end proto.FactsSnapshot
		if spawnJSON(d, proto.SpawnEndFile, &end) {
			if end.Error == "" || end.Late {
				t.Fatalf("end %+v: a temp dir is no repository, and serve is not late", end)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("end.json was not written")
		}
		time.Sleep(20 * time.Millisecond)
	}
	spawnWriteJSON(d, proto.SpawnChecksFile, proto.ChecksFile{Results: []proto.CheckResult{{Cmd: "true", Exit: 1}}})
	if got := annotate(); got.Verdict != proto.VerdictUnmet {
		t.Fatalf("failed check %+v", got)
	}
	// 16 check tails can pass spawnJSON's 64 KiB: still read.
	big := proto.ChecksFile{}
	for range 16 {
		big.Results = append(big.Results, proto.CheckResult{Cmd: "true", Exit: 0, Tail: strings.Repeat("\x01", 4096)})
	}
	big.Results[15].Exit = 1
	spawnWriteJSON(d, proto.SpawnChecksFile, big)
	if got := annotate(); got.Verdict != proto.VerdictUnmet {
		t.Fatalf("large checks.json %+v", got)
	}
	*now = now.Add(61 * time.Second)
	if got := annotate(); !got.Unread {
		t.Fatal("an unclaimed result a minute on was not unread")
	}
	dir, err := spawnPath(e, meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	lease, held := delegation.TryLease(dir + "/" + proto.SpawnMetaFile)
	if !held {
		t.Fatal("no lease")
	}
	if got := annotate(); got.Unread {
		t.Fatal("a result a wait holds was unread")
	}
	lease.Release()
	if claimed, err := delegation.Claim(dir); !claimed || err != nil {
		t.Fatal(claimed, err)
	}
	if got := annotate(); got.Unread {
		t.Fatal("a claimed result was unread")
	}
}

// TestDelegationVerdictInputs: the block a needs_user verdict is about is the
// line that entered waiting, or the start while no signal came (§7.8).
func TestDelegationVerdictInputs(t *testing.T) {
	at := func(s string) string { return "2026-11-08T10:00:" + s + "Z" }
	events := []proto.SpawnEvent{
		{At: at("00"), Via: proto.SpawnViaSpawn, Event: proto.SpawnEventStarted},
		{At: at("05"), Via: proto.SpawnViaHook, State: proto.SpawnStateRunning},
		{At: at("10"), Via: proto.SpawnViaHook, State: proto.SpawnStateWaiting},
		{At: at("20"), Via: proto.SpawnViaHook, State: proto.SpawnStateWaiting},
	}
	want, _ := time.Parse(time.RFC3339, at("10"))
	if got := delegationBlocked(events, proto.SpawnReasonApproval); !got.Equal(want) {
		t.Fatalf("approval block from %v, want %v", got, want)
	}
	events = append(events, proto.SpawnEvent{At: at("30"), Via: proto.SpawnViaHook, State: proto.SpawnStateRunning}, proto.SpawnEvent{At: at("40"), Via: proto.SpawnViaHook, State: proto.SpawnStateWaiting})
	want, _ = time.Parse(time.RFC3339, at("40"))
	if got := delegationBlocked(events, proto.SpawnReasonApproval); !got.Equal(want) {
		t.Fatalf("a new block after running kept the old one: %v", got)
	}
	want, _ = time.Parse(time.RFC3339, at("00"))
	if got := delegationBlocked(events, proto.SpawnReasonNoSignal); !got.Equal(want) {
		t.Fatalf("no_signal block from %v", got)
	}
	for _, tc := range []struct {
		verdict string
		settled bool
	}{{"", false}, {proto.VerdictWorking, false}, {proto.VerdictNeedsUser, false}, {proto.VerdictClaimed, true}, {proto.VerdictClosed, true}} {
		if delegationSettled(tc.verdict) != tc.settled {
			t.Errorf("%q settled = %v", tc.verdict, !tc.settled)
		}
	}
	if _, err := exec.LookPath("git"); err == nil && delegationGit(osEnv()).Path == "" {
		t.Fatal("git on PATH was not found")
	}
}

// TestDelegationEndWhenSessionGone: a round whose session is gone before a poll
// saw it settle still gets its end snapshot from serve, not late (§6.12).
func TestDelegationEndWhenSessionGone(t *testing.T) {
	e, runner, home := privateTmux(t, "/bin/sh")
	e.ProcRoot = "/proc"
	runner.env = e
	t.Setenv(spawnTestHelperEnv, "1")
	delegationTestRepo(t, home)
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", home, "-x", "80", "-y", "24")
	parent := findSession(mustSnapshot(t, runner), "ph-parent")
	cwd, err := spawnRealDir(home)
	if err != nil {
		t.Fatal(err)
	}
	s := spawnTestState(e, runner)
	p := proto.AgentLaunchParams{ID: testSpawnID, Session: "ph-auth-1", CWD: cwd, Kind: proto.AgentCodex, Preset: "exec", Mode: proto.SpawnModeExec,
		Input: "sleep 30", Prompt: "task", Parent: parent.ID, ParentName: parent.Name, ParentSocket: runner.socket, Name: "auth",
		Round: 1, MsgKey: "0123456789abcdef0123456789abcdef", PresetFp: "0123456789abcdef", Cols: 80, Rows: 24}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.launchSpawn(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	dir, err := spawnDirectory(e, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	started := time.Now().Add(8 * time.Second)
	for !slices.ContainsFunc(spawnEvents(dir), func(ev proto.SpawnEvent) bool { return ev.Event == "started" && ev.Shell > 0 }) {
		if time.Now().After(started) {
			t.Fatal("the round did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := s.spawnSnapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.spawnMu.Lock()
	_, known := s.spawnKnown[p.ID]
	s.spawnMu.Unlock()
	if !known {
		t.Fatal("serve does not follow the round")
	}
	if err := dir.Mkdir(proto.SpawnEndFile, 0700); err != nil {
		t.Fatal(err)
	}
	mustTmux(t, runner, "kill-session", "-t", "=ph-auth-1")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := s.spawnSnapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
		s.spawnMu.Lock()
		_, pending := s.delegations[p.ID]
		_, known = s.spawnKnown[p.ID]
		s.spawnMu.Unlock()
		if !known || time.Now().After(deadline) {
			t.Fatal("serve did not retain a pending end for the closed round")
		}
		if pending {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitDelegationEndWrite(t, s, p.ID)
	if err := dir.Remove(proto.SpawnEndFile); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := s.spawnSnapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
		var end proto.FactsSnapshot
		if delegateReadJSON(dir, proto.SpawnEndFile, &end) {
			if end.Late || end.Error != "" || end.Root != cwd {
				t.Fatalf("end %+v", end)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("end.json was not written for a round whose session is gone")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// serve keeps following a closed round only while it may still publish the
// end.json: not once it is pinned, and not after the bounded retries.
func TestDelegationPendingEndIsBounded(t *testing.T) {
	s := &serveState{delegations: map[string]delegationRound{
		"retrying": {tries: 1},
		"spent":    {tries: maxDelegationEndTries},
		"pinned":   {spawn: spawnOutcome{PinnedEnd: true}},
	}}
	for id, want := range map[string]bool{"retrying": true, "spent": false, "pinned": false, "unknown": false} {
		if got := s.pendingEnd(id); got != want {
			t.Errorf("pendingEnd(%s) = %v, want %v", id, got, want)
		}
	}
}
