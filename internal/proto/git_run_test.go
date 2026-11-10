package proto

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The JSON values are protocol.md §6.8's examples of split, git.run,
// git.cancel and git.job.
func TestGitRunVectors(t *testing.T) {
	tests := []struct {
		raw   string
		value any
	}{
		{`{"repo":"/home/u/proj","split":true}`, &GitChangesParams{}},
		{`{"repo":"/home/u/proj","path":"src/app.ts","staged":false,"split":true}`, &GitFileVersionsParams{}},
		{`{"old":"…","new":"…","binary":false,"truncated":false,"oldId":"9f86d081…","newId":"2c26b46b…","hunks":true}`, &GitFileVersionsResult{}},
		{`{"repo":"/home/u/proj","op":"stage","paths":["src/app.ts","src/new.ts"]}`, &GitRunParams{}},
		{`{"repo":"/home/u/proj","op":"unstage","paths":["src/app.ts"]}`, &GitRunParams{}},
		{`{"repo":"/home/u/proj","op":"discard","paths":["src/app.ts"],"untracked":["tmp/out.log"]}`, &GitRunParams{}},
		{`{"repo":"/home/u/proj","op":"commit","message":"修复登录跳转\n\n正文"}`, &GitRunParams{}},
		{`{"repo":"/home/u/proj","op":"commit","message":"修复登录跳转","amend":true}`, &GitRunParams{}},
		{`{"repo":"/home/u/proj","op":"commit","message":"整理","paths":["src/app.ts","src/new.ts"]}`, &GitRunParams{}},
		{`{"repo":"/home/u/proj","op":"stage","path":"src/app.ts","hunk":{"oldStart":3,"oldEnd":5,"newStart":3,"newEnd":7},"versions":{"old":"9f86d081…","new":"2c26b46b…"}}`, &GitRunParams{}},
		{`{"job":"gj_1"}`, &GitRunResult{}},
		{`{"job":"gj_1"}`, &GitCancelParams{}},
		{`{}`, &GitCancelResult{}},
		{`{"job":"gj_1","repo":"/home/u/proj","op":"commit","state":"done","exit":0,"env":"login","elapsedMs":830,"output":"[STARTED] Preparing lint-staged...\n…","commit":{"hash":"c3d4e5f…","files":3}}`, &GitJob{}},
		{`{"job":"gj_2","repo":"/home/u/proj","op":"commit","state":"failed","exit":128,"reason":"sign","env":"login","elapsedMs":1032,"output":"error: gpg failed to sign the data:\n…\nfatal: failed to write commit object\n"}`, &GitJob{}},
	}
	for _, tc := range tests {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatal(err)
		}
		if v, ok := tc.value.(interface{ Validate() *Error }); ok {
			if e := v.Validate(); e != nil {
				t.Fatalf("%T %s: %v", tc.value, tc.raw, e)
			}
		}
		out, err := json.Marshal(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		var before, after any
		json.Unmarshal([]byte(tc.raw), &before)
		json.Unmarshal(out, &after)
		if !reflect.DeepEqual(before, after) {
			t.Errorf("%T roundtrip: %s != %s", tc.value, out, tc.raw)
		}
	}
}

func TestGitRunValidation(t *testing.T) {
	hunk := &GitHunk{OldStart: 1, OldEnd: 2, NewStart: 1, NewEnd: 3}
	versions := &GitVersions{Old: "a", New: "b"}
	many := make([]string, MaxGitRunPaths+1)
	for i := range many {
		many[i] = "f"
	}
	bad := []GitRunParams{
		{Repo: "relative", Op: GitRunStage, Paths: []string{"a"}},
		{Repo: "/r", Op: "rebase", Paths: []string{"a"}},
		{Repo: "/r", Op: GitRunStage},
		{Repo: "/r", Op: GitRunStage, Paths: []string{"../a"}},
		{Repo: "/r", Op: GitRunStage, Paths: []string{"/a"}},
		{Repo: "/r", Op: GitRunStage, Paths: []string{"a\x00b"}},
		{Repo: "/r", Op: GitRunStage, Paths: []string{""}},
		{Repo: "/r", Op: GitRunStage, Paths: many},
		{Repo: "/r", Op: GitRunStage, Untracked: []string{"a"}},
		{Repo: "/r", Op: GitRunUnstage, Paths: []string{"a"}, Message: "m"},
		{Repo: "/r", Op: GitRunStage, Paths: []string{"a"}, Amend: true},
		{Repo: "/r", Op: GitRunCommit},
		{Repo: "/r", Op: GitRunCommit, Message: " \n\t"},
		{Repo: "/r", Op: GitRunCommit, Message: "a\x00b"},
		{Repo: "/r", Op: GitRunCommit, Message: strings.Repeat("x", MaxGitMessage+1)},
		{Repo: "/r", Op: GitRunCommit, Message: "m", Untracked: []string{"a"}},
		{Repo: "/r", Op: GitRunCommit, Message: "m", Path: "a", Hunk: hunk, Versions: versions},
		{Repo: "/r", Op: GitRunStage, Path: "a", Hunk: hunk},
		{Repo: "/r", Op: GitRunStage, Path: "a", Versions: versions},
		{Repo: "/r", Op: GitRunStage, Hunk: hunk, Versions: versions},
		{Repo: "/r", Op: GitRunStage, Path: "a", Hunk: hunk, Versions: versions, Paths: []string{"b"}},
		{Repo: "/r", Op: GitRunStage, Path: "a", Hunk: &GitHunk{OldStart: 2, OldEnd: 1}, Versions: versions},
		{Repo: "/r", Op: GitRunStage, Path: "a", Hunk: &GitHunk{OldStart: -1}, Versions: versions},
		{Repo: "/r", Op: GitRunStage, Path: "a", Hunk: hunk, Versions: &GitVersions{Old: "a"}},
		{Repo: "/r", Op: GitRunStage, Path: "a", Hunk: hunk, Versions: &GitVersions{Old: "a", New: "b\n"}},
	}
	for _, p := range bad {
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("%+v: %v, want invalid_params", p, e)
		}
	}
	later := GitRunParams{Repo: "/r", Op: "push"}
	if e := later.Validate(); e == nil || e.Code != CodeUnsupported {
		t.Errorf("push: %v, want unsupported", e)
	}
	good := []GitRunParams{
		{Repo: "/r", Op: GitRunDiscard, Untracked: []string{"a"}},
		{Repo: "/r", Op: GitRunCommit, Message: strings.Repeat("字", MaxGitMessage)},
		{Repo: "/r", Op: GitRunDiscard, Path: "a b/\"c\"", Hunk: &GitHunk{}, Versions: versions},
	}
	for _, p := range good {
		if e := p.Validate(); e != nil {
			t.Errorf("%+v: %v", p, e)
		}
	}
	for _, job := range []string{"", "gj_", "gj_x", "j_1", "gj_1 ", "gj_" + strings.Repeat("1", 40)} {
		p := GitCancelParams{Job: job}
		if p.Validate() == nil {
			t.Errorf("job %q accepted", job)
		}
	}
	for _, p := range []GitChangesParams{
		{Repo: "/r", Split: true, Base: "main"},
		{Repo: "/r", Split: true, Head: "HEAD"},
		{Repo: "/r", Split: true, Base: "HEAD", MergeBase: true},
	} {
		if p.Validate() == nil {
			t.Errorf("%+v accepted", p)
		}
	}
	if p := (GitChangesParams{Repo: "/r", Split: true, Base: "HEAD"}); p.Validate() != nil {
		t.Error("split against HEAD refused")
	}
}

func TestGitRunSupported(t *testing.T) {
	for v, want := range map[string]bool{
		"2.43.0": true, "2.25.0": true, "2.25.1": true, "2.24.4": false, "3.0": true, "1.9.5": false,
		"2.39.3 (Apple Git-146)": true, "2.30.0.windows.1": true, "": false, "x.y": false, "2": false,
	} {
		if got := GitRunSupported(Tool{Available: true, Version: v}); got != want {
			t.Errorf("%q: %v, want %v", v, got, want)
		}
	}
	if GitRunSupported(Tool{Version: "2.43.0"}) {
		t.Error("unavailable git supported")
	}
}
