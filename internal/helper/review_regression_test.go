package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestReviewCLIRedactsPersistedRecords(t *testing.T) {
	f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
		child := reviewCLIParams(t, req).Children[0]
		if strings.Contains(child.Prompt, f.terminal.token) || !slices.Equal(child.Checks, []string{"test -n '[redacted]'"}) {
			t.Error("review request lost its redaction")
		}
		reviewer := f.record(t, child, "STATUS: done\nREVIEW alpha: pass")
		return reviewCLISpawnResult(proto.WaitPoll, reviewer), nil
	})
	alpha := f.startBlock(t, "alpha", "STATUS: done")
	filename := "other-" + f.terminal.token
	f.record(t, proto.AgentSpawnChild{Kind: proto.AgentCodex, Preset: "impl", Name: "other", Round: 1, CWD: alpha.CWD, Writes: []string{filename}}, "")
	writeTestFile(t, path.Join(alpha.CWD, filename), "another delegation's change")
	brief := f.brief(t, "reviews: alpha\ncheck: test -n '"+f.terminal.token+"'\n", "Inspect "+f.terminal.token+".")
	code, out, stderr := runCLI(t, f.env, "delegate", brief)
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, 0, out, stderr, "review escalate")

	records := reviewRecords(f.env)
	if len(records) != 1 {
		t.Fatal("expected one review registration")
	}
	registered := records[0]
	if !slices.Equal(registered.Checks, []string{"test -n '[redacted]'"}) {
		t.Error("registration did not preserve the redacted check")
	}
	reviewer := delegationCurrent(f.env)["audit"]
	dir, _ := spawnPath(f.env, reviewer.ID)
	for _, file := range []string{path.Join(registered.dir, delegation.ReviewRegistrationFile), path.Join(registered.dir, delegation.ReviewLaunchFile), path.Join(dir, delegation.ReviewRoundFile)} {
		data, err := os.ReadFile(file)
		if err != nil || bytes.Contains(data, []byte(f.terminal.token)) || !bytes.Contains(data, []byte("[redacted]")) {
			t.Errorf("%s missing or redaction failed: %v", path.Base(file), err)
		}
	}
	launch, ok := delegation.ReadReviewLaunch(registered.dir)
	round, roundOK := delegation.ReadReviewRound(dir)
	if !ok || !roundOK || len(launch.Blocks) != 1 || len(round.Blocks) != 1 ||
		!slices.Equal(launch.Blocks[0].OthersWrites, []string{"other-[redacted]"}) ||
		!slices.Equal(round.Blocks[0].OthersWrites, launch.Blocks[0].OthersWrites) {
		t.Error("expected redacted othersWrites paths in both launch and round")
	}
}

func reviewWithoutTmuxSessions(t *testing.T, env Env) Env {
	t.Helper()
	tmux := path.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(tmux, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return tmux, nil
		}
		return exec.LookPath(name)
	}
	return env
}

func TestReviewCLICloseKeepsRecreatedIntegration(t *testing.T) {
	var parentB atomic.Bool
	f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
		child := reviewCLIParams(t, req).Children[0]
		if parentB.Load() {
			m := f.record(t, child, "")
			m.Parent = "$99"
			delegateCLIWriteMeta(t, f.env, m, "")
			return reviewCLISpawnResult(proto.WaitPoll, m), nil
		}
		m := f.record(t, child, "STATUS: done\nREVIEW alpha: pass")
		return reviewCLISpawnResult(proto.WaitPoll, m), nil
	})
	block := f.startBlock(t, "alpha", "STATUS: done")
	brief := f.brief(t, "reviews: alpha\n", "Audit.")
	envA := reviewWithoutTmuxSessions(t, f.env)
	code, out, stderr := runCLI(t, envA, "delegate", brief)
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, envA, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, 0, out, stderr, "review pass")
	first := delegationCurrent(envA)["audit"]
	firstDir, _ := spawnPath(envA, first.ID)
	roundA, ok := delegation.ReadReviewRound(firstDir)
	if !ok || len(roundA.Integration.Mark) != 32 {
		t.Fatal("first review did not record a mark")
	}
	code, out, stderr = runCLI(t, envA, "close", "audit")
	reviewCLICheckOutput(t, code, 0, out, stderr, "next: phroura show")
	if _, err := os.Lstat(first.CWD); !os.IsNotExist(err) {
		t.Fatalf("first close did not remove the tree: %v", err)
	}

	envB := envA
	envB.Getenv = func(key string) string {
		if key == "TMUX" {
			return "/tmp/private,10,99"
		}
		return envA.Getenv(key)
	}
	parentB.Store(true)
	m := f.record(t, proto.AgentSpawnChild{Kind: proto.AgentCodex, Preset: "impl", Name: "alpha", Round: 1, CWD: block.CWD, Writes: block.Writes}, "STATUS: done")
	m.Parent = "$99"
	delegateCLIWriteMeta(t, envB, m, "STATUS: done")
	code, out, stderr = runCLI(t, envB, "delegate", brief)
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, envB, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, proto.ExitPending, out, stderr, "still working: audit")
	second := delegationCurrent(envB)["audit"]
	secondDir, _ := spawnPath(envB, second.ID)
	roundB, ok := delegation.ReadReviewRound(secondDir)
	if !ok || first.CWD != second.CWD || roundA.Integration.Fingerprint != roundB.Integration.Fingerprint ||
		len(roundB.Integration.Mark) != 32 || roundA.Integration.Mark == roundB.Integration.Mark {
		t.Fatal("expected identical trees with different ownership marks")
	}
	code, out, stderr = runCLI(t, envA, "close", "audit")
	reviewCLICheckOutput(t, code, 0, out, stderr, "changed since the review")
	if _, err := os.Stat(path.Join(second.CWD, "alpha")); err != nil {
		t.Fatalf("the old review removed another parent's tree: %v", err)
	}
}

func TestReviewCLIIgnoresMisplacedReviewRound(t *testing.T) {
	for _, integrated := range []bool{true, false} {
		t.Run(fmt.Sprint(integrated), func(t *testing.T) {
			f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
				reviewer := f.record(t, reviewCLIParams(t, req).Children[0], "STATUS: done\nREVIEW alpha: pass")
				return reviewCLISpawnResult(proto.WaitPoll, reviewer), nil
			})
			f.startBlock(t, "alpha", "STATUS: done")
			code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha\n", "Audit."))
			reviewCLICheckOutput(t, code, 0, out, stderr)
			code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
			reviewCLICheckOutput(t, code, 0, out, stderr, "review pass")
			reviewer := delegationCurrent(f.env)["audit"]
			tree := reviewer.CWD
			dir, _ := spawnPath(f.env, reviewer.ID)
			if !integrated {
				round, ok := delegation.ReadReviewRound(dir)
				if !ok {
					t.Fatal("missing review round")
				}
				round.Integration = delegation.ReviewLaunchTree{ReviewIntegration: proto.ReviewIntegration{Error: "patch did not apply"}}
				data, err := json.Marshal(round)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path.Join(dir, delegation.ReviewRoundFile), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			// Neither the misplaced round nor its registration matches meta.cwd.
			reviewer.CWD = f.repo
			delegateCLIWriteMeta(t, f.env, reviewer, "")
			code, out, stderr = runCLI(t, f.env, "show", "audit", "--json")
			var env proto.DelegationEnvelope
			if code != 0 || json.Unmarshal([]byte(out), &env) != nil || env.Review != nil {
				t.Fatalf("show trusted a misplaced review: %d %q %q", code, out, stderr)
			}
			code, out, stderr = runCLI(t, f.env, "await", "audit", "--timeout", "0", "--json")
			reviewCLICheckOutput(t, code, 0, out, stderr)
			results := delegateCLIResult(t, out).Results
			if len(results) != 1 || results[0].Review != nil {
				t.Fatalf("await trusted a misplaced review: %s", out)
			}
			code, out, stderr = runCLI(t, reviewWithoutTmuxSessions(t, f.env), "close", "audit")
			if code != 1 || !strings.Contains(stderr, "delegation not found") {
				t.Fatalf("close treated the missing session as a review: %d %q %q", code, out, stderr)
			}
			if _, err := os.Stat(tree); err != nil {
				t.Fatalf("close removed a misplaced review's tree: %v", err)
			}
		})
	}
}

func TestReviewCLIApprovalKeepsOtherPendingBlocksHeld(t *testing.T) {
	const card = "rq_first_review"
	f := newReviewCLIFixture(t, func(_ *reviewCLIFixture, req *proto.Request) (any, error) {
		child := reviewCLIParams(t, req).Children[0]
		if child.Name != "audit" {
			t.Errorf("unexpected reviewer: %s", child.Name)
		}
		return proto.PendingResult{Pending: true, RequestID: card}, nil
	})
	f.startBlock(t, "alpha", "STATUS: done")
	beta := f.startBlock(t, "beta", "STATUS: done")
	code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha\n", "First."))
	reviewCLICheckOutput(t, code, 0, out, stderr)
	later := f.env
	later.Now = func() time.Time { return f.env.now().Add(time.Second) }
	code, out, stderr = runCLI(t, later, "delegate", f.brief(t, "reviews: beta\n", "Second."), "--name", "next-review")
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, later, "await", "--timeout", "0", "--json")
	var pending proto.PendingResult
	if code != proto.ExitPending || strings.Contains(out, "beta") || json.Unmarshal([]byte(out), &pending) != nil || !pending.Pending || pending.RequestID != card {
		t.Fatalf("second review lost its held block: %d %q %q", code, out, stderr)
	}
	dir, _ := spawnPath(f.env, beta.ID)
	if delegation.Claimed(dir) {
		t.Fatal("the approval wait claimed the other review's block")
	}
}

func TestReviewCLIRecoversInterruptedLaunch(t *testing.T) {
	f := newReviewCLIFixture(t, func(_ *reviewCLIFixture, req *proto.Request) (any, error) {
		t.Errorf("interrupted review unexpectedly called %s", req.Method)
		return nil, proto.Errorf(proto.CodeInvalidParams, "unexpected method")
	})
	alpha := f.startBlock(t, "alpha", "STATUS: done\nFinished alpha.")
	beta := f.startBlock(t, "beta", "STATUS: done\nFinished beta.")
	code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha,beta\n", "Audit."))
	reviewCLICheckOutput(t, code, 0, out, stderr)
	func() {
		sentinel := new(int)
		old := reviewAfterAnnouncing
		defer func() {
			reviewAfterAnnouncing = old
			if got := recover(); got != sentinel {
				t.Fatalf("launch interruption hook not reached: %v", got)
			}
		}()
		reviewAfterAnnouncing = func() {
			records := reviewRecords(f.env)
			if len(records) != 1 || (&cli{env: f.env}).recoverInterruptedReview(records[0], false) != nil {
				t.Error("recovered a launch while its lock was held")
			}
			panic(sentinel)
		}
		runCLI(t, f.env, "await", "--timeout", "0")
	}()
	records := reviewRecords(f.env)
	if len(records) != 1 || !records[0].launchMissing() {
		t.Fatal("expected a launched registration without launch.json")
	}
	for _, m := range []proto.SpawnMeta{alpha, beta} {
		caller := delegation.ReadCaller(delegateCardsRead(t, f.env, m.ID, proto.SpawnAnnouncedFile))
		if caller.Review != "audit" {
			t.Fatalf("block %s was not announced", m.Name)
		}
	}
	code, out, stderr = runCLI(t, f.env, "await", "audit", "--timeout", "0", "--json")
	reviewCLICheckOutput(t, code, 0, out, stderr, "launch interrupted")
	results := delegateCLIResult(t, out).Results
	if len(results) != 3 || results[0].ID != alpha.ID || results[1].ID != beta.ID || results[2].Name != "audit" ||
		results[0].Claim.Summary != "Finished alpha." || results[1].Claim.Summary != "Finished beta." {
		t.Fatalf("interrupted review lost block results: %s", out)
	}
	if marker, ok := delegation.ReadReviewVoid(records[0].dir); !ok || marker.Reason != "launch interrupted" {
		t.Fatal("interrupted review was not voided")
	}
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
	if code != 0 || strings.Contains(out, "launch interrupted") {
		t.Fatalf("the interruption was delivered again: %d %q %q", code, out, stderr)
	}
}

func TestReviewCLISendReturnsBlockClaimedByAnotherWaiter(t *testing.T) {
	var workerRound, otherRound atomic.Pointer[proto.SpawnMeta]
	settle := func(env Env, m proto.SpawnMeta, reply string) {
		t.Helper()
		// Publish settlement without replacing meta.json. The waiter still
		// holds its lease on that file.
		root, err := spawnDirectory(env, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if err := spawnAtomic(root, proto.SpawnResultFile, []byte(reply)); err != nil {
			t.Fatal(err)
		}
		if err := spawnWriteJSON(root, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: env.now().Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
		child := reviewCLIParams(t, req).Children[0]
		switch child.Name {
		case "l3r":
			if child.Round == 2 {
				m := otherRound.Load()
				if m == nil {
					t.Error("review launched before starting the unrelated batch")
					return nil, proto.Errorf(proto.CodeInvalidParams, "unexpected review launch")
				}
				settle(f.env, *m, "STATUS: done\nUnrelated batch finished.")
			}
			reviewer := f.record(t, child, "STATUS: done\nREVIEW l3s: pass")
			return reviewCLISpawnResult(proto.WaitPoll, reviewer), nil
		case "l3s":
			m := f.record(t, child, "")
			workerRound.Store(&m)
			return reviewCLISpawnResult(proto.WaitBackground, m), nil
		case "unrelated":
			m := f.record(t, child, "")
			otherRound.Store(&m)
			return reviewCLISpawnResult(proto.WaitBackground, m), nil
		default:
			t.Errorf("unexpected delegation %s", child.Name)
			return nil, proto.Errorf(proto.CodeInvalidParams, "unexpected delegation")
		}
	})
	f.startBlock(t, "l3s", "STATUS: done\nInitial work.")
	code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: l3s\n", "Audit."), "--name", "l3r")
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, 0, out, stderr, "review pass")

	// Signal after waitDelegations takes the round lease. Park the sender
	// there until the unrelated batch has launched and reported the review.
	atWait := func(round *atomic.Pointer[proto.SpawnMeta], entered chan<- struct{}, release <-chan struct{}) Env {
		env := f.env
		var once sync.Once
		env.Now = func() time.Time {
			if m := round.Load(); m != nil {
				dir, _ := spawnPath(f.env, m.ID)
				if delegation.LeaseHeld(path.Join(dir, proto.SpawnMetaFile)) {
					once.Do(func() {
						close(entered)
						if release != nil {
							<-release
						}
					})
				}
			}
			return f.env.now()
		}
		return env
	}
	type result struct {
		code        int
		out, stderr string
	}
	var waits sync.WaitGroup
	resumeSend := make(chan struct{})
	var unparkOnce sync.Once
	unpark := func() { unparkOnce.Do(func() { close(resumeSend) }) }
	defer func() {
		unpark()
		waits.Wait()
	}()
	start := func(env Env, args ...string) <-chan result {
		done := make(chan result, 1)
		waits.Go(func() {
			code, out, stderr := runCLI(t, env, args...)
			done <- result{code, out, stderr}
		})
		return done
	}
	waitForLease := func(entered <-chan struct{}, done <-chan result) {
		t.Helper()
		select {
		case <-entered:
		case r := <-done:
			t.Fatalf("command returned before taking its lease: %d %q %q", r.code, r.out, r.stderr)
		case <-time.After(10 * time.Second):
			t.Fatal("command never took its lease")
		}
	}
	receive := func(done <-chan result) result {
		t.Helper()
		select {
		case r := <-done:
			return r
		case <-time.After(10 * time.Second):
			t.Fatal("command never finished")
			return result{}
		}
	}

	workerWaiting := make(chan struct{})
	work := delegateCLIBrief(t, f.env, "work.md", "Revise the block.")
	sender := start(atWait(&workerRound, workerWaiting, resumeSend), "send", "l3s", work, "--timeout", "10", "--json")
	waitForLease(workerWaiting, sender)
	followUp := delegateCLIBrief(t, f.env, "followup.md", "Review the revised block.")
	code, out, stderr = runCLI(t, f.env, "send", "l3r", followUp, "--reviews", "l3s")
	reviewCLICheckOutput(t, code, 0, out, stderr, "l3r  round 2")

	otherWaiting := make(chan struct{})
	brief := delegateCLIBrief(t, f.env, "other.md", "name: unrelated\npreset: impl\n---\nAn unrelated batch.")
	other := start(atWait(&otherRound, otherWaiting, nil), "delegate", brief, "--timeout", "10", "--json")
	waitForLease(otherWaiting, other)
	m := *workerRound.Load()
	settle(f.env, m, "STATUS: done\nRevised block finished.")
	otherResult := receive(other)
	reviewCLICheckOutput(t, otherResult.code, 0, otherResult.out, otherResult.stderr)
	reviewResults := delegateCLIResult(t, otherResult.out).Results
	if len(reviewResults) != 2 || !slices.ContainsFunc(reviewResults, func(env proto.DelegationEnvelope) bool {
		return env.Name == "l3r" && env.Round == 2 && env.Review != nil
	}) || slices.ContainsFunc(reviewResults, func(env proto.DelegationEnvelope) bool { return env.Name == m.Name }) {
		t.Fatalf("unexpected results from the unrelated batch: %s", otherResult.out)
	}
	before := delegateCardsRead(t, f.env, m.ID, proto.SpawnAnnouncedFile)
	if delegation.ReadCaller(before).Review != "l3r" {
		t.Fatal("the unrelated waiter did not announce the block for its review")
	}
	unpark()
	sent := receive(sender)
	reviewCLICheckOutput(t, sent.code, 0, sent.out, sent.stderr)
	reported := delegateCLIResult(t, sent.out).Results
	if len(reported) != 1 || reported[0].ID != m.ID || reported[0].Round != 2 ||
		reported[0].Verdict != proto.VerdictClaimed || reported[0].Claim.Summary != "Revised block finished." {
		t.Fatalf("named send lost its round: %s", sent.out)
	}
	if after := delegateCardsRead(t, f.env, m.ID, proto.SpawnAnnouncedFile); !bytes.Equal(before, after) {
		t.Fatal("named send replaced the review's announcement")
	}
}
