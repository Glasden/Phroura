package proto

import (
	"strings"
	"testing"
)

func chatDelegationSample() ChatDelegation {
	added := 3
	return ChatDelegation{
		ID: "sp_3f9a1c0d2b4e6f70", Name: "chat-ready", Round: 1, Task: "byqmd2h63", Verdict: VerdictUnmet,
		Kind: "codex", Preset: "impl", Session: "ph-proj-3", CWD: "/home/u/proj",
		Writes: []string{"internal/**"}, Checks: []string{"go vet ./..."},
		Brief: "# chat-ready\nbody\n", BriefBytes: 18,
		Claim:        &ChatDelegationClaim{Status: "done", Summary: "Did it."},
		CheckResults: []CheckResult{{Cmd: "go vet ./...", Exit: 1, Seconds: 2, Tail: "a.go:1: bad\n\tdetail"}},
		Changes:      &ChatDelegationChanges{Files: []DelegationChange{{Path: "a.go", Status: "M", Added: &added}}},
	}
}

func TestChatDelegationsValid(t *testing.T) {
	ok := ChatDelegations{Rounds: []ChatDelegation{chatDelegationSample()}}
	if !ok.Valid() {
		t.Fatal("sample should be valid")
	}
	if (ChatDelegations{}).Valid() {
		t.Fatal("rounds are required on the wire")
	}
	bad := []func(*ChatDelegation){
		func(r *ChatDelegation) { r.ID = "sp_x" },
		func(r *ChatDelegation) { r.Name = "bad name" },
		func(r *ChatDelegation) { r.Round = 0 },
		func(r *ChatDelegation) { r.Verdict = "great" },
		func(r *ChatDelegation) { r.Task = "has space" },
		func(r *ChatDelegation) { r.CWD = "relative" },
		func(r *ChatDelegation) { r.Brief = "bell\a" },
		func(r *ChatDelegation) { r.BriefPath = "/x/brief.md" }, // no more than the preview
		func(r *ChatDelegation) { r.CheckResults[0].Tail = strings.Repeat("x", MaxChatDelegationTail+1) },
		func(r *ChatDelegation) { r.Changes.Files[0].Path = "/abs" },
		func(r *ChatDelegation) { r.Writes = []string{"/abs"} },
		func(r *ChatDelegation) { r.Claim.Summary = strings.Repeat("é", MaxDelegationSummaryChars+1) },
	}
	for i, change := range bad {
		r := chatDelegationSample()
		change(&r)
		if (ChatDelegations{Rounds: []ChatDelegation{r}}).Valid() {
			t.Errorf("case %d: invalid round passed", i)
		}
	}
}

func TestChatDelegationsNormalized(t *testing.T) {
	long := chatDelegationSample()
	long.Brief = strings.Repeat("line\n", 2000)
	long.BriefBytes = 0
	long.BriefPath = "/home/u/.phroura/spawn/sp_3f9a1c0d2b4e6f70/brief.md"
	long.CheckResults[0].Tail = strings.Repeat("0123456789\n", 400)
	long.Task = "bad task"
	long.CWD = "proj"
	files := make([]DelegationChange, 60)
	for i := range files {
		files[i] = DelegationChange{Path: "f.go", Status: "M"}
	}
	files[3].Path = "/abs"
	long.Changes = &ChatDelegationChanges{Files: files, More: 2}
	dropped := chatDelegationSample()
	dropped.Verdict = ""
	in := ChatDelegations{Rounds: []ChatDelegation{dropped, long}}
	for range MaxChatDelegations {
		in.Rounds = append(in.Rounds, chatDelegationSample())
	}
	out := in.Normalized()
	if !out.Valid() {
		t.Fatalf("normalized value is not valid: %+v", out.Rounds[0])
	}
	if len(out.Rounds) != MaxChatDelegations {
		t.Fatalf("kept %d rounds", len(out.Rounds))
	}
	got := ChatDelegations{Rounds: []ChatDelegation{long}}.Normalized().Rounds[0]
	if len(got.Brief) > MaxChatDelegationBrief || !strings.HasSuffix(got.Brief, "\n") || got.BriefBytes != 10000 || got.BriefPath == "" {
		t.Fatalf("brief %d bytes of %d, path %q", len(got.Brief), got.BriefBytes, got.BriefPath)
	}
	if tail := got.CheckResults[0].Tail; len(tail) > MaxChatDelegationTail || !strings.HasPrefix(tail, "0123456789\n") {
		t.Fatalf("tail does not start at a line: %q", tail[:20])
	}
	if got.Task != "" || got.CWD != "" {
		t.Fatal("unusable fields stay")
	}
	if len(got.Changes.Files) != MaxChatDelegationFiles || got.Changes.More != 2+1+(59-MaxChatDelegationFiles) {
		t.Fatalf("files %d, more %d", len(got.Changes.Files), got.Changes.More)
	}
	empty := ChatDelegations{}.Normalized()
	if !empty.Valid() || !empty.Empty() {
		t.Fatal("no rounds normalizes to an empty, valid value")
	}
}

func TestChatTaskValid(t *testing.T) {
	for _, task := range []ChatTask{{}, {Status: "completed", Result: "line\n\tmore", Tokens: 1, ToolUses: 2, DurationMs: 3}, {Status: "killed"}} {
		if !task.Valid() {
			t.Errorf("valid task rejected: %+v", task)
		}
	}
	for _, task := range []ChatTask{{Status: "Completed"}, {Status: strings.Repeat("a", 33)}, {Result: "\x1b[31m"}, {ResultTruncated: true}, {Tokens: -1}, {Result: strings.Repeat("x", MaxChatTaskResult+1)}} {
		if task.Valid() {
			t.Errorf("invalid task accepted: %+v", task)
		}
	}
}

func TestChatBlockCuts(t *testing.T) {
	if got := ChatBlockHead("ab\ncd\nef", 7); got != "ab\ncd\n" {
		t.Fatalf("head %q", got)
	}
	if got := ChatBlockHead("一二三", 4); got != "一" {
		t.Fatalf("head at rune %q", got)
	}
	if got := ChatBlockTail("ab\ncd\nef", 5); got != "ef" {
		t.Fatalf("tail %q", got)
	}
	if got := ChatBlockTail("一二三", 4); got != "三" {
		t.Fatalf("tail at rune %q", got)
	}
}
