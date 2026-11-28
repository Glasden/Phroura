package helper

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestWaitAndCancelCLI(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		result any
		err    error
		method string
		params string
		code   int
		out    string
	}{
		{[]string{"wait"}, proto.PendingResult{Pending: true, RequestID: "rq_7"}, nil, proto.MethodRequestWait, `{"timeout":60}`, 5, "pending rq_7 — run: phroura wait rq_7\n"},
		{[]string{"wait", "rq_7", "--timeout", "0"}, proto.PreviewOpenResult{PreviewID: "pv_4", LocalURL: "http://example.com/", Warnings: []string{}}, nil, proto.MethodRequestWait, `{"requestId":"rq_7","timeout":0}`, 0, "opened http://example.com/ in phroura (pv_4)\n"},
		{[]string{"wait", "rq_7", "--json"}, map[string]any{"files": 2}, nil, proto.MethodRequestWait, `{"requestId":"rq_7","timeout":60}`, 0, "{\"files\":2}\n"},
		{[]string{"wait", "rq_7"}, map[string]any{"files": 2}, nil, proto.MethodRequestWait, `{"requestId":"rq_7","timeout":60}`, 0, "opened changes in phroura (2 files)\n"},
		{[]string{"cancel"}, struct{}{}, nil, proto.MethodRequestCancel, `{}`, 0, "cancel requested\n"},
		{[]string{"cancel", "rq_7", "--json"}, struct{}{}, nil, proto.MethodRequestCancel, `{"requestId":"rq_7"}`, 0, "{}\n"},
		{[]string{"wait", "rq_7"}, nil, proto.Errorf(proto.CodeDenied, "request denied"), proto.MethodRequestWait, `{"requestId":"rq_7","timeout":60}`, 4, ""},
		{[]string{"wait", "rq_7"}, nil, proto.Errorf(proto.CodeExpired, "request expired"), proto.MethodRequestWait, `{"requestId":"rq_7","timeout":60}`, 5, ""},
		{[]string{"cancel", "missing"}, nil, proto.Errorf(proto.CodeNotFound, "request not found"), proto.MethodRequestCancel, `{"requestId":"missing"}`, 6, ""},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) { return tc.result, tc.err }})
			code, out, stderr := f.run(t, tc.args...)
			if code != tc.code || out != tc.out || (tc.err == nil && stderr != "") {
				t.Fatalf("got %d %q %q", code, out, stderr)
			}
			got := f.lastCall(t)
			var params, want any
			json.Unmarshal(got.params, &params)
			json.Unmarshal([]byte(tc.params), &want)
			b, _ := json.Marshal(params)
			w, _ := json.Marshal(want)
			if got.method != tc.method || string(b) != string(w) {
				t.Fatalf("wire %s %s", got.method, b)
			}
		})
	}
	for _, args := range [][]string{{"wait", "--timeout", "601"}, {"wait", "--timeout", "-1"}, {"wait", "a", "b"}, {"cancel", "a", "b"}, {"cancel", "--timeout", "1"}} {
		code, _, _ := runCLI(t, testEnv(nil), args...)
		if code != proto.ExitUsage {
			t.Fatalf("args %v code %d", args, code)
		}
	}
}

func TestWaitVoidsPendingReview(t *testing.T) {
	for _, tc := range []struct {
		name, reason  string
		err           *proto.Error
		changed, json bool
	}{
		{name: "denied", reason: "denied: request denied", err: proto.Errorf(proto.CodeDenied, "request denied")},
		{name: "denied JSON", reason: "denied: request denied", err: proto.Errorf(proto.CodeDenied, "request denied"), json: true},
		{name: "expired", reason: "expired: request expired", err: proto.Errorf(proto.CodeExpired, "request expired")},
		{name: "policy denied", reason: "unattended", err: proto.Errorf(proto.CodePolicyDenied, "no device").With("cause", proto.SpawnCauseUnattended), changed: true, json: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id = "rq_review_denial"
			f := newReviewCLIFixture(t, func(_ *reviewCLIFixture, req *proto.Request) (any, error) {
				switch req.Method {
				case proto.MethodAgentSpawn:
					_ = reviewCLIParams(t, req)
					return proto.PendingResult{Pending: true, RequestID: id}, nil
				case proto.MethodRequestWait:
					var params proto.RequestWaitParams
					if err := req.Decode(&params); err != nil || params.RequestID != id {
						t.Errorf("unexpected wait request: %+v, %v", params, err)
					}
					return nil, tc.err
				default:
					t.Errorf("unexpected request: %s", req.Method)
					return nil, proto.Errorf(proto.CodeInvalidParams, "unexpected request")
				}
			})
			alpha := f.startBlock(t, "alpha", "STATUS: done\nAlpha finished.")
			beta := f.startBlock(t, "beta", "STATUS: done\nBeta finished.")
			code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha,beta\n", "Audit."))
			reviewCLICheckOutput(t, code, 0, out, stderr)
			code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
			reviewCLICheckOutput(t, code, 5, out, stderr, "next: phroura wait "+id)
			records := reviewRecords(f.env)
			if len(records) != 1 || !delegateHandoffExists(t, f.env, id) {
				t.Fatal("missing review registration or approval handoff")
			}
			launch, ok := delegation.ReadReviewLaunch(records[0].dir)
			tree := launch.Integration.Path
			if !ok || tree == "" || launch.Integration.Error != "" {
				t.Fatalf("expected an integrated review, got %+v", launch.Integration)
			}
			if tc.changed {
				writeTestFile(t, path.Join(tree, "keep"), "edited while approval was pending")
			}
			if tc.err.Code == proto.CodeDenied {
				newer := delegateCLIMeta(f.env, 1200, alpha.Name)
				newer.Round, newer.Prev = 2, alpha.ID
				delegateCLIWriteMeta(t, f.env, newer, "STATUS: done\nNewer reply.")
			}
			if tc.err.Code == proto.CodeExpired {
				other := f.env
				other.Getenv = func(key string) string {
					if key == "TMUX" {
						return "/tmp/private,10,99"
					}
					return f.env.Getenv(key)
				}
				code, out, stderr = runCLI(t, other, "wait", id)
				if code != proto.ExitPending || out != "" || !delegateHandoffExists(t, f.env, id) {
					t.Fatalf("other parent completed the review handoff: %d %q %q", code, out, stderr)
				}
				if _, ok := delegation.ReadReviewVoid(records[0].dir); ok {
					t.Fatal("other parent voided the review")
				}
			}
			args := []string{"wait", id}
			if tc.json {
				args = append(args, "--json")
			}
			code, out, stderr = runCLI(t, f.env, args...)
			reviewCLICheckOutput(t, code, proto.ExitOK, out, stderr)
			if tc.json {
				batch := delegateCLIResult(t, out)
				results := batch.Results
				if len(results) != 3 || results[0].ID != alpha.ID || results[1].ID != beta.ID ||
					results[0].Claim.Summary != "Alpha finished." || results[1].Claim.Summary != "Beta finished." ||
					results[0].Facts.Git == nil || results[1].Facts.Git == nil ||
					results[2].Name != "audit" || results[2].Verdict != proto.VerdictCrashed ||
					results[2].Facts.GitError != tc.reason || !slices.Contains(batch.Next, "phroura delegate <review-brief>") {
					t.Fatalf("unexpected JSON review failure: %s", out)
				}
			} else {
				reviewCLICheckOutput(t, code, proto.ExitOK, out, stderr,
					"review audit: not started ("+tc.reason+")\n", "next: phroura delegate <review-brief>")
				at := strings.Index(out, "review audit: not started")
				for _, name := range []string{"alpha", "beta"} {
					if block := strings.Index(out, name+"  round 1  claimed"); block < 0 || block >= at {
						t.Fatalf("missing ordinary block result before failure: %s", out)
					}
				}
				if stderr != "" {
					t.Fatalf("unexpected diagnostics: %q", stderr)
				}
			}
			if marker, ok := delegation.ReadReviewVoid(records[0].dir); !ok || marker.Reason != tc.reason {
				t.Fatalf("wrong void marker: %+v (%v)", marker, ok)
			}
			if delegateHandoffExists(t, f.env, id) {
				t.Fatal("finished handoff remained")
			}
			if tc.changed {
				if _, err := os.Stat(path.Join(tree, "keep")); err != nil || !strings.Contains(stderr, "changed since the review") {
					t.Fatalf("changed integration was not kept: %v %q", err, stderr)
				}
			} else if _, err := os.Lstat(tree); !os.IsNotExist(err) {
				t.Fatalf("unchanged integration still exists: %v", err)
			}
		})
	}
}

func TestWaitExpiredWorkerHandoffKeepsExitCode(t *testing.T) {
	for _, withReview := range []bool{false, true} {
		name := "delegate"
		if withReview {
			name = "delegate with review brief"
		}
		t.Run(name, func(t *testing.T) {
			const id = "rq_worker"
			f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) {
				return nil, proto.Errorf(proto.CodeExpired, "request expired")
			}})
			e := delegateCLITerminalEnv(delegateCLIEnv(t), f)
			c := &cli{env: e}
			var review delegateReviewHandoff
			if withReview {
				reg, err := c.newReviewRegistration(delegation.Brief{Name: "audit"}, []string{"alpha"})
				if err != nil {
					t.Fatal(err)
				}
				review.Registration = &reg
			}
			c.saveDelegateHandoff(id, []proto.AgentSpawnChild{{Name: "alpha", Round: 1}}, []string{"A worker brief."}, review)
			code, out, stderr := runCLI(t, e, "wait", id)
			if code != proto.ExitPending || out != "" || !strings.Contains(stderr, "expired") ||
				len(reviewRecords(e)) != 0 || !delegateHandoffExists(t, e, id) {
				t.Fatalf("worker expiry was treated as a reviewer failure: %d %q %q", code, out, stderr)
			}
		})
	}
}
