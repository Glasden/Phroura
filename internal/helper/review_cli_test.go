package helper

import (
	"context"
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

type reviewCLIFixture struct {
	env        Env
	repo, head string
	terminal   *fakeTerminal
	next       atomic.Int32
}

func newReviewCLIFixture(t *testing.T, handle func(*reviewCLIFixture, *proto.Request) (any, error)) *reviewCLIFixture {
	t.Helper()
	delegateCLIFast(t)
	_, repo, head := worktreeFixture(t)
	f := &reviewCLIFixture{env: delegateCLIEnv(t), repo: repo, head: head}
	f.env.Getwd = func() (string, error) { return repo, nil }
	f.env.LookPath = exec.LookPath
	f.terminal = newFakeTerminal(t, fakeOpts{handle: func(_ context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		if req.Method == proto.MethodAgentPresets {
			presets := delegateCLIPresets()
			presets.Presets = append(presets.Presets, proto.AgentPreset{Kind: proto.AgentCodex, Name: "review", Mode: proto.SpawnModeExec, Level: "confirm"})
			return presets, nil
		}
		return handle(f, req)
	}})
	f.env = delegateCLITerminalEnv(f.env, f.terminal)
	return f
}

func (f *reviewCLIFixture) record(t *testing.T, child proto.AgentSpawnChild, reply string) proto.SpawnMeta {
	t.Helper()
	m := delegateCLIMeta(f.env, int(f.next.Add(1))+2000, child.Name)
	m.CWD, m.Round, m.Prev, m.MsgKey, m.Writes, m.Checks = child.CWD, child.Round, child.Prev, child.MsgKey, child.Writes, child.Checks
	m.Kind, m.Preset = child.Kind, child.Preset
	delegateCLIWriteMeta(t, f.env, m, reply)
	root, err := spawnDirectory(f.env, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := spawnWriteJSON(root, proto.SpawnBaseFile, proto.FactsSnapshot{Root: child.CWD, Head: f.head, At: f.env.now().Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	return m
}

func (f *reviewCLIFixture) startBlock(t *testing.T, name, reply string) proto.SpawnMeta {
	t.Helper()
	res, err := createManagedWorktree(context.Background(), f.env, f.repo, worktreeCreateOptions{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	m := f.record(t, proto.AgentSpawnChild{Kind: proto.AgentCodex, Preset: "impl", Name: name, Round: 1, CWD: res.Path, Writes: []string{name}}, reply)
	writeTestFile(t, path.Join(m.CWD, name), "work by "+name+"\n")
	if !(&cli{env: f.env}).saveDelegateBrief(m, "Requirements for "+name) {
		t.Fatal("could not save a block brief")
	}
	return m
}

func reviewCLISpawnResult(wait string, metas ...proto.SpawnMeta) proto.AgentSpawnResult {
	var result proto.AgentSpawnResult
	result.Wait = wait
	for _, m := range metas {
		result.Children = append(result.Children, proto.SpawnedChild{ID: m.ID, Name: m.Name, Session: m.Session, Mode: m.Mode})
	}
	return result
}

func reviewCLIParams(t *testing.T, req *proto.Request) proto.AgentSpawnParams {
	t.Helper()
	var p proto.AgentSpawnParams
	if req.Method != proto.MethodAgentSpawn || req.Decode(&p) != nil || p.Validate() != nil {
		t.Errorf("unexpected or invalid request %s", req.Method)
	}
	return p
}

func (f *reviewCLIFixture) brief(t *testing.T, header, body string) string {
	t.Helper()
	file := path.Join(t.TempDir(), "review.md")
	if err := os.WriteFile(file, []byte("name: audit\npreset: review\n"+header+"---\n"+body), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func reviewCLICheckOutput(t *testing.T, code, want int, out, stderr string, contains ...string) {
	t.Helper()
	if code != want {
		t.Fatalf("exit %d, want %d, stdout %q, stderr %q", code, want, out, stderr)
	}
	for _, term := range contains {
		if !strings.Contains(out+stderr, term) {
			t.Errorf("missing %q, stdout %q, stderr %q", term, out, stderr)
		}
	}
}

func TestReviewCLIBatchAndFollowUp(t *testing.T) {
	var mu sync.Mutex
	var blocks []proto.SpawnMeta
	var first, second proto.SpawnMeta
	f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		p := reviewCLIParams(t, req)
		if len(p.Children) == 2 {
			for _, child := range p.Children {
				reply := "STATUS: done\nDo not tell the reviewer about this worker reply."
				if child.Name == "beta" {
					reply = ""
				}
				m := f.record(t, child, reply)
				writeTestFile(t, path.Join(m.CWD, child.Name), "changed\n")
				blocks = append(blocks, m)
			}
			return reviewCLISpawnResult(proto.WaitPoll, blocks...), nil
		}
		if len(p.Children) != 1 {
			t.Error("wrong number of review children")
			return nil, proto.Errorf(proto.CodeInvalidParams, "bad count")
		}
		child := p.Children[0]
		if child.Name != "audit" || child.Preset != "review" || len(child.Writes) != 0 ||
			child.CWD != path.Join(f.repo, managedWorktreeRelDir, "audit") {
			t.Error("review did not use its preset, read-only scope or integration tree")
		}
		if strings.Contains(child.Prompt, f.terminal.token) || strings.Contains(child.Prompt, "worker reply") ||
			strings.Contains(child.Prompt, "STATUS: done\nDo not") {
			t.Error("review prompt contains a token or worker reply")
		}
		for _, file := range []string{"alpha", "beta"} {
			if _, err := os.Stat(path.Join(child.CWD, file)); err != nil {
				t.Errorf("integration missing %s: %v", file, err)
			}
		}
		var reply string
		if child.Round == 1 {
			if !slices.Equal(child.Checks, []string{"test -f alpha && test -f beta"}) ||
				!strings.Contains(child.Prompt, "Requirements for alpha [redacted]") ||
				!strings.Contains(child.Prompt, "Requirements for beta") || !strings.HasSuffix(child.Prompt, delegation.ReviewTail) {
				t.Error("first review lost the requirements, checks or prompt instructions")
			}
			reply = "STATUS: done\nREVIEW alpha: fix\nREVIEW beta: pass\nFINDING alpha-1 alpha:1 fix this\n\nFull reviewer reply " + f.terminal.token
			first = f.record(t, child, reply)
			return reviewCLISpawnResult(proto.WaitPoll, first), nil
		}
		if child.Round != 2 || child.Prev != first.ID || child.Resume != first.Resume || child.MsgKey == "" ||
			!strings.Contains(child.Prompt, "Block \"beta\": unchanged since review round 1") ||
			!strings.HasSuffix(child.Prompt, delegation.ReviewSingleTail) {
			t.Error("follow-up lost its resume identifiers, carried block or single-block instructions")
		}
		reply = "STATUS: done\nREVIEW alpha: pass\n\nFollow-up complete."
		second = f.record(t, child, reply)
		return reviewCLISpawnResult(proto.WaitPoll, second), nil
	})
	a := delegateCLIBrief(t, f.env, "a.md", "name: alpha\nwrites: alpha\n---\nRequirements for alpha "+f.terminal.token)
	b := delegateCLIBrief(t, f.env, "b.md", "name: beta\nwrites: beta\n---\nRequirements for beta")
	review := f.brief(t, "reviews: beta,alpha\ncheck: test -f alpha && test -f beta\n", "Assess both changes.")
	code, out, stderr := runCLI(t, f.env, "delegate", a, b, "--preset", "impl", "--worktree", "auto", "--review", review)
	reviewCLICheckOutput(t, code, 0, out, stderr, "still working: audit, beta", "next: phroura await audit")
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, 5, out, stderr, "still working: audit, beta")
	if strings.Contains(out, "alpha  round") {
		t.Fatalf("a held block was printed: %s", out)
	}
	code, out, stderr = runCLI(t, f.env, "show")
	reviewCLICheckOutput(t, code, 0, out, stderr, "held for review audit", "audit  review pending  waiting: beta")
	code, out, stderr = runCLI(t, f.env, "show", "--json")
	var roster struct {
		Pending []pendingReviewRow
	}
	if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &roster) != nil || len(roster.Pending) != 1 ||
		!slices.Equal(roster.Pending[0].Blocks, []string{"alpha", "beta"}) || !slices.Equal(roster.Pending[0].Waiting, []string{"beta"}) {
		t.Fatalf("unexpected pending roster %d %s %s", code, out, stderr)
	}

	mu.Lock()
	delegateCLIWriteMeta(t, f.env, blocks[1], "STATUS: done\nDo not tell the reviewer about this worker reply.")
	mu.Unlock()
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0", "--json")
	reviewCLICheckOutput(t, code, 0, out, stderr, "(reviewing alpha, beta)")
	if strings.Contains(out+stderr, f.terminal.token) {
		t.Fatal("review result leaked a token")
	}
	got := delegateCLIResult(t, out)
	if len(got.Results) != 1 || got.Results[0].Name != "audit" || got.Results[0].Review == nil ||
		got.Results[0].Review.Verdict != proto.ReviewFix || got.Results[0].Verdict != proto.VerdictDone ||
		got.Results[0].Claim.Reply != "" {
		t.Fatalf("unexpected review result: %s", out)
	}
	mu.Lock()
	for _, block := range blocks {
		caller := delegation.ReadCaller(delegateCardsRead(t, f.env, block.ID, proto.SpawnAnnouncedFile))
		if caller.Review != "audit" || caller.At == "" || caller.Conversation != "" {
			t.Errorf("block %s announced by %+v", block.Name, caller)
		}
	}
	dir, _ := spawnPath(f.env, first.ID)
	mu.Unlock()
	if _, ok := delegation.ReadReviewEnd(dir); !ok {
		t.Fatal("review settlement fingerprints were not saved")
	}

	code, out, stderr = runCLI(t, f.env, "show", "audit")
	reviewCLICheckOutput(t, code, 0, out, stderr, "review fix", "alpha  fix", "checks 1/1 pass", "\n\nSTATUS: done", "Full reviewer reply [redacted]")
	if strings.Contains(out+stderr, f.terminal.token) {
		t.Fatal("show leaked a token")
	}
	code, out, stderr = runCLI(t, f.env, "show")
	reviewCLICheckOutput(t, code, 0, out, stderr, "audit round 1 review fix")
	body := delegateCLIBrief(t, f.env, "again.md", "Review alpha after the fix.")
	for range 2 {
		code, out, stderr = runCLI(t, f.env, "send", "audit", body, "--reviews", "alpha")
		reviewCLICheckOutput(t, code, 0, out, stderr, "audit  round 2  working")
	}
	if records := reviewRecords(f.env); len(records) != 2 {
		t.Fatalf("send registered twice: %d records", len(records))
	}
	code, out, stderr = runCLI(t, f.env, "await", "audit", "--timeout", "0", "--json")
	reviewCLICheckOutput(t, code, 0, out, stderr, "started in")
	got = delegateCLIResult(t, out)
	if len(got.Results) != 1 || got.Results[0].Review == nil || got.Results[0].Review.Verdict != proto.ReviewPass ||
		!got.Results[0].Review.Blocks[1].Carried || got.Results[0].Review.Blocks[1].Since != 1 {
		t.Fatalf("unexpected follow-up: %s", out)
	}
	mu.Lock()
	defer mu.Unlock()
	lastDir, _ := spawnPath(f.env, second.ID)
	if _, ok := delegation.ReadReviewRound(lastDir); !ok {
		t.Fatal("follow-up review.json missing")
	}
}

func TestReviewCLISelection(t *testing.T) {
	for _, included := range []bool{true, false} {
		t.Run(fmt.Sprint(included), func(t *testing.T) {
			var spawned atomic.Int32
			f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
				spawned.Add(1)
				child := reviewCLIParams(t, req).Children[0]
				if strings.Contains(child.Prompt, "Block \"beta\"") || !strings.HasSuffix(child.Prompt, delegation.ReviewSingleTail) {
					t.Error("excluded block appeared in the prompt")
				}
				m := f.record(t, child, "STATUS: done\nREVIEW alpha: pass")
				return reviewCLISpawnResult(proto.WaitPoll, m), nil
			})
			alphaReply := "STATUS: question\nAlpha needs an answer."
			if included {
				alphaReply = "STATUS: done\nAlpha done."
			}
			alpha := f.startBlock(t, "alpha", alphaReply)
			beta := f.startBlock(t, "beta", "")
			review := f.brief(t, "reviews: alpha,beta\n", "Inspect the settled blocks.")
			code, out, stderr := runCLI(t, f.env, "delegate", review)
			reviewCLICheckOutput(t, code, 0, out, stderr, "next: phroura await audit")

			code, out, stderr = runCLI(t, f.env, "await", "alpha", "--timeout", "0")
			reviewCLICheckOutput(t, code, 0, out, stderr, "alpha  round 1")
			dir, _ := spawnPath(f.env, alpha.ID)
			if !delegation.Claimed(dir) {
				t.Fatal("explicit await did not claim the named block")
			}
			delegateCLIWriteMeta(t, f.env, beta, "STATUS: question\nBeta needs an answer.")
			if included {
				code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0", "--json")
				reviewCLICheckOutput(t, code, 0, out, stderr)
				results := delegateCLIResult(t, out).Results
				if len(results) != 2 || results[0].Name != "audit" || results[0].Review == nil ||
					results[0].Review.Blocks[1].Verdict != proto.ReviewExcluded || results[1].Verdict != proto.VerdictQuestion || spawned.Load() != 1 {
					t.Fatalf("unexpected excluded results: %s", out)
				}
				if caller := delegation.ReadCaller(delegateCardsRead(t, f.env, alpha.ID, proto.SpawnAnnouncedFile)); caller.Review != "" {
					t.Fatal("launch replaced the coordinator's prior block claim")
				}
			} else {
				code, out, stderr = runCLI(t, f.env, "await", "beta", "--timeout", "0")
				// Both the ordinary result and the void line are returned.
				reviewCLICheckOutput(t, code, 0, out, stderr, "beta  round 1  question", "review audit: not started (no block to review: alpha question, beta question)")
				records := reviewRecords(f.env)
				if len(records) != 1 || !records[0].void || spawned.Load() != 0 {
					t.Fatal("all-excluded registration still launched")
				}
			}
		})
	}
}

func TestReviewCLIConcurrentStartSettlementAndClose(t *testing.T) {
	for _, changed := range []bool{true, false} {
		t.Run(fmt.Sprint(changed), func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			defer releaseOnce.Do(func() { close(release) })
			var calls atomic.Int32
			var reviewer proto.SpawnMeta
			f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
				p := reviewCLIParams(t, req)
				if calls.Add(1) != 1 {
					t.Error("review spawned more than once")
					return nil, proto.Errorf(proto.CodeInvalidParams, "duplicate launch")
				}
				close(entered)
				<-release
				reviewer = f.record(t, p.Children[0], "")
				return reviewCLISpawnResult(proto.WaitPoll, reviewer), nil
			})
			alpha := f.startBlock(t, "alpha", "STATUS: done\nBlock ready.")
			header := "reviews: alpha\n"
			if changed {
				header += "check: touch check-touched\n"
			}
			code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, header, "Review it."))
			reviewCLICheckOutput(t, code, 0, out, stderr)
			type cliResult struct {
				code        int
				out, stderr string
			}
			finished := make(chan cliResult, 1)
			go func() {
				code, out, stderr := runCLI(t, f.env, "await", "--timeout", "0")
				finished <- cliResult{code, out, stderr}
			}()
			select {
			case <-entered:
			case r := <-finished:
				t.Fatalf("first await did not start review: %d %s %s", r.code, r.out, r.stderr)
			case <-time.After(10 * time.Second):
				t.Fatal("review spawn was not reached")
			}
			code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
			reviewCLICheckOutput(t, code, 5, out, stderr, "still working: audit")
			releaseOnce.Do(func() { close(release) })
			r := <-finished
			reviewCLICheckOutput(t, r.code, 5, r.out, r.stderr, "still working: audit")
			if calls.Load() != 1 {
				t.Fatal("multiple launches")
			}
			dir, _ := spawnPath(f.env, reviewer.ID)
			if changed {
				writeTestFile(t, path.Join(alpha.CWD, "alpha"), "changed during the review")
			}
			delegateCLIWriteMeta(t, f.env, reviewer, "STATUS: done\nREVIEW alpha: pass\n\nFull reply.")
			code, out, stderr = runCLI(t, f.env, "show", "audit")
			verdict := "pass"
			if changed {
				verdict = "escalate"
			}
			reviewCLICheckOutput(t, code, 0, out, stderr, "review "+verdict)
			if _, ok := delegation.ReadReviewEnd(dir); ok {
				t.Fatal("show published review-end.json")
			}
			code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
			reviewCLICheckOutput(t, code, 0, out, stderr, "review "+verdict)
			end, ok := delegation.ReadReviewEnd(dir)
			if !ok {
				t.Fatal("await did not publish review-end.json")
			}
			if changed {
				current, err := delegationGit(f.env).ReviewFingerprint(context.Background(), reviewer.CWD)
				if err != nil || current.String() == end.Fingerprints[reviewer.CWD] {
					t.Fatal("review fingerprints were taken after acceptance checks")
				}
			}
			// This tmux fixture confirms the reviewer already left.
			tmux := path.Join(t.TempDir(), "tmux")
			if err := os.WriteFile(tmux, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
				t.Fatal(err)
			}
			e := f.env
			e.LookPath = func(name string) (string, error) {
				if name == "tmux" {
					return tmux, nil
				}
				return exec.LookPath(name)
			}
			code, out, stderr = runCLI(t, e, "close", "audit")
			reviewCLICheckOutput(t, code, 0, out, stderr, "next: phroura show")
			_, err := os.Stat(reviewer.CWD)
			if changed {
				if err != nil || !strings.Contains(stderr, "changed since the review") {
					t.Fatalf("changed integration tree was not kept: %v %q", err, stderr)
				}
			} else if !os.IsNotExist(err) || stderr != "" {
				t.Fatalf("unchanged integration tree was not removed: %v %q", err, stderr)
			}
		})
	}
}

func TestReviewCLIFallback(t *testing.T) {
	var first string
	f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
		child := reviewCLIParams(t, req).Children[0]
		if child.CWD != first || len(child.Checks) != 0 ||
			!strings.Contains(child.Prompt, "review the block trees:") || !strings.Contains(child.Prompt, "beta:") {
			t.Error("failed integration did not fall back to block trees")
		}
		m := f.record(t, child, "STATUS: done\nREVIEW alpha: pass\nREVIEW beta: pass")
		return reviewCLISpawnResult(proto.WaitPoll, m), nil
	})
	alpha := f.startBlock(t, "alpha", "STATUS: done")
	beta := f.startBlock(t, "beta", "STATUS: done")
	first = alpha.CWD
	writeTestFile(t, path.Join(alpha.CWD, "edit"), "conflict on alpha\n")
	writeTestFile(t, path.Join(beta.CWD, "edit"), "conflict on beta\n")
	code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha,beta\ncheck: false\n", "Look at both trees."))
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, 0, out, stderr, "review escalate", "integration: failed", "gates: integration failed")
	if _, err := os.Stat(path.Join(f.repo, managedWorktreeRelDir, "audit")); !os.IsNotExist(err) {
		t.Fatalf("failed integration tree was not removed: %v", err)
	}
}

func TestReviewCLIHandoffAndRepair(t *testing.T) {
	const batchID, reviewID = "rq_test_batch", "rq_test_review"
	var batch, review proto.AgentSpawnParams
	var reviewer proto.SpawnMeta
	var mu sync.Mutex
	f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method {
		case proto.MethodAgentSpawn:
			p := reviewCLIParams(t, req)
			if p.Children[0].Name == "audit" {
				review = p
				return proto.PendingResult{Pending: true, RequestID: reviewID}, nil
			}
			batch = p
			return proto.PendingResult{Pending: true, RequestID: batchID}, nil
		case proto.MethodRequestWait:
			var p proto.RequestWaitParams
			if req.Decode(&p) != nil {
				t.Error("invalid request wait")
			}
			switch p.RequestID {
			case batchID:
				var metas []proto.SpawnMeta
				for _, child := range batch.Children {
					m := f.record(t, child, "STATUS: done")
					writeTestFile(t, path.Join(m.CWD, child.Name), "changed\n")
					metas = append(metas, m)
				}
				return reviewCLISpawnResult(proto.WaitPoll, metas...), nil
			case reviewID:
				reviewer = f.record(t, review.Children[0], "STATUS: done\nREVIEW alpha: pass\nREVIEW beta: pass")
				return reviewCLISpawnResult(proto.WaitPoll, reviewer), nil
			}
		}
		return nil, proto.Errorf(proto.CodeInvalidParams, "unexpected request")
	})
	a := delegateCLIBrief(t, f.env, "a.md", "name: alpha\nwrites: alpha\n---\nImplement alpha.")
	b := delegateCLIBrief(t, f.env, "b.md", "name: beta\nwrites: beta\n---\nImplement beta.")
	r := f.brief(t, "", "Inspect both changes.")
	code, out, stderr := runCLI(t, f.env, "delegate", a, b, "--preset", "impl", "--worktree", "auto", "--review", r, "--wait", "0")
	reviewCLICheckOutput(t, code, 5, out, stderr, "next: phroura wait "+batchID)
	if len(reviewRecords(f.env)) != 0 || !delegateHandoffExists(t, f.env, batchID) {
		t.Fatal("batch pending state is missing or already registered")
	}
	code, out, stderr = runCLI(t, f.env, "wait", batchID)
	reviewCLICheckOutput(t, code, 0, out, stderr, "next: phroura await audit")
	if rs := reviewRecords(f.env); len(rs) != 1 || !rs[0].pending {
		t.Fatal("wait did not register the review")
	}
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, 5, out, stderr, "next: phroura wait "+reviewID)
	if !delegateHandoffExists(t, f.env, reviewID) {
		t.Fatal("review handoff was not saved")
	}
	code, out, stderr = runCLI(t, f.env, "wait", reviewID)
	reviewCLICheckOutput(t, code, 0, out, stderr, "next: phroura await audit", "reviewing alpha, beta")
	mu.Lock()
	dir, _ := spawnPath(f.env, reviewer.ID)
	mu.Unlock()
	if _, ok := delegation.ReadReviewRound(dir); !ok {
		t.Fatal("wait did not copy launch.json")
	}
	if err := os.Remove(path.Join(dir, delegation.ReviewRoundFile)); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = runCLI(t, f.env, "show", "audit")
	reviewCLICheckOutput(t, code, 0, out, stderr, "review pass")
	if _, ok := delegation.ReadReviewRound(dir); !ok {
		t.Fatal("show did not recover review.json")
	}
}

func TestReviewCLIApprovalFailure(t *testing.T) {
	f := newReviewCLIFixture(t, func(_ *reviewCLIFixture, req *proto.Request) (any, error) {
		_ = reviewCLIParams(t, req)
		return nil, proto.Errorf(proto.CodePolicyDenied, "no device").With("cause", proto.SpawnCauseUnattended)
	})
	f.startBlock(t, "alpha", "STATUS: done")
	code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha\n", "Audit."))
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, 0, out, stderr, "alpha  round 1", "review audit: not started (unattended)", "next: phroura delegate <review-brief>")
	if records := reviewRecords(f.env); len(records) != 1 || !records[0].void || records[0].pending {
		t.Fatal("rejected review was not voided")
	}
}

func TestReviewCLIFailedLaunchReturnsBlocks(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		overflow     bool
		unconfirmed  bool
	}{
		{name: "too many checks", reason: "more than 16 combined checks", overflow: true},
		{name: "user denied", reason: "denied: request denied"},
		{name: "launch unconfirmed", reason: errBadAnswer.Error(), unconfirmed: true},
	} {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%v", tc.name, asJSON), func(t *testing.T) {
				var spawns atomic.Int32
				f := newReviewCLIFixture(t, func(_ *reviewCLIFixture, req *proto.Request) (any, error) {
					_ = reviewCLIParams(t, req)
					spawns.Add(1)
					if tc.unconfirmed {
						return proto.AgentSpawnResult{}, nil
					}
					return nil, proto.Errorf(proto.CodeDenied, "request denied")
				})
				var blocks []proto.SpawnMeta
				for _, name := range []string{"alpha", "beta"} {
					m := f.startBlock(t, name, "STATUS: done\nFinished "+name+".")
					if tc.overflow {
						for i := range 9 {
							m.Checks = append(m.Checks, fmt.Sprintf("true # %s %d", name, i))
						}
						delegateCLIWriteMeta(t, f.env, m, "STATUS: done\nFinished "+name+".")
					}
					blocks = append(blocks, m)
				}
				code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha,beta\n", "Audit."))
				reviewCLICheckOutput(t, code, 0, out, stderr)
				args := []string{"await", "--timeout", "0"}
				if tc.overflow {
					args = append(args, "alpha") // a named block is still only printed once
				}
				if asJSON {
					args = append(args, "--json")
				}
				code, out, stderr = runCLI(t, f.env, args...)
				wantCode := proto.ExitOK
				if tc.unconfirmed {
					wantCode = proto.ExitError
				}
				reviewCLICheckOutput(t, code, wantCode, out, stderr, tc.reason)
				if asJSON {
					results := delegateCLIResult(t, out).Results
					want := len(blocks) + 1
					if tc.unconfirmed {
						want = 1
					}
					if len(results) != want || results[want-1].Name != "audit" || results[want-1].Verdict != proto.VerdictCrashed {
						t.Fatalf("unexpected result list: %s", out)
					}
					for i, result := range results[:want-1] {
						if result.ID != blocks[i].ID || result.Claim.Status != proto.ClaimDone || result.Facts.Git == nil ||
							result.Claim.Reply != "" || len(result.Facts.Checks) != len(blocks[i].Checks) {
							t.Fatalf("missing ordinary block result: %+v", result)
						}
					}
				} else {
					line := "review audit: not started"
					if tc.unconfirmed {
						line = "review audit: launch unconfirmed"
					}
					failure := strings.Index(out, line)
					for _, block := range blocks {
						header := block.Name + "  round 1  "
						index := strings.Index(out, header)
						if tc.unconfirmed && index >= 0 || !tc.unconfirmed && (index < 0 || index >= failure || strings.Count(out, header) != 1) {
							t.Fatalf("unexpected block result placement: %s", out)
						}
					}
				}
				if records := reviewRecords(f.env); len(records) != 1 || records[0].void == tc.unconfirmed {
					t.Fatal("incorrect void marker")
				}
				if tc.overflow && spawns.Load() != 0 || !tc.overflow && spawns.Load() != 1 {
					t.Fatalf("unexpected number of spawn calls: %d", spawns.Load())
				}
			})
		}
	}
}

func TestReviewCLIUsage(t *testing.T) {
	f := newReviewCLIFixture(t, func(_ *reviewCLIFixture, req *proto.Request) (any, error) {
		t.Errorf("invalid request reached the terminal: %s", req.Method)
		return nil, proto.Errorf(proto.CodeInvalidParams, "unexpected request")
	})
	f.startBlock(t, "alpha", "")
	hasWrites := delegateCLIBrief(t, f.env, "block.md", "preset: impl\nname: worker\nwrites: file\n---\nDo something.")
	another := delegateCLIBrief(t, f.env, "another.md", "preset: impl\nname: another\nwrites: file\n---\nDo more.")
	readOnly := delegateCLIBrief(t, f.env, "read-only.md", "preset: impl\nname: read-only\n---\nRead.")
	shared := delegateCLIMeta(f.env, 600, "shared")
	shared.Writes = []string{"file"}
	delegateCLIWriteMeta(t, f.env, shared, "")
	root, err := spawnDirectory(f.env, shared.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := spawnWriteJSON(root, proto.SpawnBaseFile, proto.FactsSnapshot{Root: f.repo}); err != nil {
		t.Fatal(err)
	}
	root.Close()
	if _, err := createManagedWorktree(context.Background(), f.env, f.repo, worktreeCreateOptions{Name: "occupied"}); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		args    []string
		want    int
		message string
	}{
		{"duplicate", []string{"delegate", f.brief(t, "reviews: alpha,alpha\n", "Check it.")}, 2, "duplicate"},
		{"invalid block name", []string{"delegate", f.brief(t, "reviews: a/b\n", "Check it.")}, 2, "invalid"},
		{"self", []string{"delegate", f.brief(t, "reviews: audit\n", "Check it.")}, 2, "cannot include itself"},
		{"standalone with writes", []string{"delegate", f.brief(t, "reviews: alpha\nwrites: file\n", "Check it.")}, 2, "both reviews and writes"},
		{"standalone with worktree", []string{"delegate", f.brief(t, "reviews: alpha\nworktree: auto\n", "Check it.")}, 2, "both reviews and worktree"},
		{"standalone with cwd", []string{"delegate", f.brief(t, "reviews: alpha\ncwd: /tmp\n", "Check it.")}, 2, "both reviews and cwd"},
		{"forbidden writes flag", []string{"delegate", f.brief(t, "reviews: alpha\n", "Check it."), "--writes", "file"}, 2, "cannot set writes"},
		{"forbidden worktree flag", []string{"delegate", f.brief(t, "reviews: alpha\n", "Check it."), "--worktree", "auto"}, 2, "cannot set worktree"},
		{"forbidden cwd flag", []string{"delegate", f.brief(t, "reviews: alpha\n", "Check it."), "--cwd", f.repo}, 2, "cannot set cwd"},
		{"standalone is one brief", []string{"delegate", f.brief(t, "reviews: alpha\n", "Check it."), hasWrites}, 2, "supplied alone"},
		{"no preset inherited", []string{"delegate", hasWrites, "--worktree", "auto", "--preset", "impl", "--review",
			delegateCLIBrief(t, f.env, "no-preset.md", "name: audit\n---\nCheck it.")}, 2, "preset is required"},
		{"wrong roster", []string{"delegate", hasWrites, "--worktree", "auto", "--review", f.brief(t, "reviews: alpha\n", "Check it.")}, 2, "exactly the blocks"},
		{"read only batch", []string{"delegate", readOnly, "--worktree", "auto", "--review", f.brief(t, "", "Check it.")}, 2, "must declare writes"},
		{"shared cwd", []string{"delegate", hasWrites, "--cwd", f.repo, "--review", f.brief(t, "", "Check it.")}, 2, "separate from the caller"},
		{"duplicate batch tree", []string{"delegate", hasWrites, another, "--cwd", path.Join(f.repo, managedWorktreeRelDir, "alpha"), "--review", f.brief(t, "", "Check it.")}, 2, "shares a worktree with worker"},
		{"shared registered block", []string{"delegate", f.brief(t, "reviews: shared\n", "Check it.")}, 2, "separate from the caller"},
		{"missing block", []string{"delegate", f.brief(t, "reviews: missing\n", "Check it.")}, 1, "missing: delegation not found"},
		{"occupied integration", []string{"delegate", delegateCLIBrief(t, f.env, "occupied.md", "name: occupied\npreset: review\nreviews: alpha\n---\nCheck it.")}, 1, "path occupied"},
		{"review flag on worker", []string{"send", "alpha", hasWrites, "--reviews", "shared"}, 2, "--reviews requires a review"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			code, out, stderr := runCLI(t, f.env, test.args...)
			reviewCLICheckOutput(t, code, test.want, out, stderr, test.message)
		})
	}
	review := f.brief(t, "reviews: alpha\n", "Check it.")
	code, out, stderr := runCLI(t, f.env, "delegate", review)
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, f.env, "delegate", review, "--name", "audit-again")
	reviewCLICheckOutput(t, code, 2, out, stderr, "alpha: already in pending review audit")
	code, out, stderr = runCLI(t, f.env, "delegate", readOnly, "--name", "audit")
	reviewCLICheckOutput(t, code, 1, out, stderr, "review name is in use: audit", "next: phroura show")
}

func TestReviewCLIPendingCardAndUnrelatedResult(t *testing.T) {
	const id = "rq_audit"
	f := newReviewCLIFixture(t, func(_ *reviewCLIFixture, req *proto.Request) (any, error) {
		if p := reviewCLIParams(t, req); p.Wait != 0 {
			t.Error("the approval wait would block a ready result")
		}
		return proto.PendingResult{Pending: true, RequestID: id}, nil
	})
	f.startBlock(t, "alpha", "STATUS: done")
	code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha\n", "Audit."))
	reviewCLICheckOutput(t, code, 0, out, stderr)
	beta := delegateCLIMeta(f.env, 333, "beta")
	delegateCLIWriteMeta(t, f.env, beta, "STATUS: question\nOpen question.")
	code, out, stderr = runCLI(t, f.env, "await", "--json")
	reviewCLICheckOutput(t, code, 5, out, stderr, "phroura wait "+id)
	var got struct {
		proto.DelegationResults
		proto.PendingResult
	}
	if json.Unmarshal([]byte(out), &got) != nil || !got.Pending || got.RequestID != id ||
		len(got.Results) != 1 || got.Results[0].Name != beta.Name || got.Results[0].Verdict != proto.VerdictQuestion {
		t.Fatalf("did not deliver approval handoff with the ordinary result: %s", out)
	}
}

func TestReviewCLIPromptLimits(t *testing.T) {
	for _, tooLarge := range []bool{false, true} {
		t.Run(fmt.Sprint(tooLarge), func(t *testing.T) {
			var calls atomic.Int32
			f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
				calls.Add(1)
				child := reviewCLIParams(t, req).Children[0]
				records := reviewRecords(f.env)
				if len(records) != 1 {
					t.Error("review launch is missing its registration")
					return nil, proto.Errorf(proto.CodeInvalidParams, "missing registration")
				}
				facts, ok := delegation.ReadReviewFacts(records[0].dir)
				expected := path.Join(records[0].dir, delegation.ReviewFactsFile)
				if !ok || len(facts) < delegation.ReviewFactsInlineBytes ||
					!strings.Contains(facts, "Secret in old requirement [redacted]") || strings.Contains(facts+child.Prompt, f.terminal.token) ||
					!strings.Contains(child.Prompt, "see "+expected) || strings.Contains(child.Prompt, "Secret in old requirement") {
					t.Error("large facts were not referenced and redacted")
				}
				reviewer := f.record(t, child, "STATUS: done\nREVIEW alpha: pass")
				return reviewCLISpawnResult(proto.WaitPoll, reviewer), nil
			})
			m := f.startBlock(t, "alpha", "STATUS: done")
			root, err := spawnDirectory(f.env, m.ID)
			if err != nil {
				t.Fatal(err)
			}
			requirements := "Secret in old requirement " + f.terminal.token + "\n" + strings.Repeat("One requirement.\n", 3300)
			if err := spawnAtomic(root, "brief.md", []byte(requirements)); err != nil {
				t.Fatal(err)
			}
			root.Close()
			body := "Inspect carefully."
			if tooLarge {
				body = strings.Repeat("Requirement.\n", 9500)
			}
			code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha\n", body))
			reviewCLICheckOutput(t, code, 0, out, stderr)
			code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
			if tooLarge {
				reviewCLICheckOutput(t, code, 0, out, stderr, "alpha  round 1", "not started", "prompt must be at most")
				if calls.Load() != 0 {
					t.Fatal("oversized prompt reached the terminal")
				}
			} else {
				reviewCLICheckOutput(t, code, 0, out, stderr, "review pass")
				if calls.Load() != 1 {
					t.Fatal("review was not started")
				}
			}
		})
	}
}

func TestReviewCLIFallbackWithoutGit(t *testing.T) {
	var blockTree string
	f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
		row := reviewCLIParams(t, req).Children[0]
		if row.CWD != blockTree || len(row.Checks) != 0 {
			t.Error("review without git did not fall back to its block tree")
		}
		m := f.record(t, row, "STATUS: done\nREVIEW alpha: pass")
		return reviewCLISpawnResult(proto.WaitPoll, m), nil
	})
	blockTree = f.startBlock(t, "alpha", "STATUS: done").CWD
	f.env.LookPath = func(name string) (string, error) {
		if name == "git" {
			return "", exec.ErrNotFound
		}
		return exec.LookPath(name)
	}
	code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha\ncheck: false\n", "Audit."))
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, 0, out, stderr, "review escalate", "integration: failed", "git is unavailable")
}
