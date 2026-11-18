package proto

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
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
		func(r *ChatDelegation) { r.Changes.Root = "/a/../b" },
		func(r *ChatDelegation) { r.Changes.OutsideMore = -1 },
		func(r *ChatDelegation) { r.Changes.OthersWrites = []string{"/abs"} },
		func(r *ChatDelegation) { r.Changes.OthersMore = -1 },
		func(r *ChatDelegation) { r.Changes.SharedWith = []string{"sp_3f9a1c0d2b4e6f70"} },
		func(r *ChatDelegation) { r.Changes.Added = new(-1) },
		func(r *ChatDelegation) { r.Changes.Deleted = new(-1) },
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

func TestChatDelegationChangesNormalized(t *testing.T) {
	row := chatDelegationSample()
	changes := row.Changes
	changes.Root = "/repo/../root"
	changes.Added, changes.Deleted = new(-1), new(-2)
	changes.OutsideMore, changes.OthersMore = -3, -4
	paths := make([]string, 51)
	for i := range paths {
		paths[i] = fmt.Sprintf("dir/file%d", i)
	}
	changes.Outside = append([]string{"/abs"}, paths...)
	changes.OthersWrites = append([]string{"bad\npath"}, paths...)
	names := make([]string, 21)
	for i := range names {
		names[i] = fmt.Sprintf("parallel-%d", i)
	}
	changes.SharedWith = append([]string{"bad name", "sp_3f9a1c0d2b4e6f70"}, names...)
	in := ChatDelegations{Rounds: []ChatDelegation{row}}
	out := in.Normalized()
	if !out.Valid() {
		t.Fatal("normalized changes are invalid")
	}
	got := out.Rounds[0].Changes
	// The path that does not fit and the one past the limit still count.
	if got.Root != "" || got.Added != nil || got.Deleted != nil || got.OutsideMore != 2 || got.OthersMore != 2 {
		t.Fatalf("invalid root or counts survived: %+v", got)
	}
	if !slices.Equal(got.Outside, paths[:50]) || !slices.Equal(got.OthersWrites, paths[:50]) || !slices.Equal(got.SharedWith, names[:20]) {
		t.Fatalf("incorrect path or name lists: %+v", got)
	}
	got.Root = "/repo"
	got.Added, got.Deleted = new(0), new(0)
	got.OutsideMore, got.OthersMore = 3, 4
	if !out.Valid() || !reflect.DeepEqual(out, out.Normalized()) {
		t.Fatal("normalization changed a valid root, zero totals, positive counts, or lists at the limit")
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

// TestChatDelegationPathsStayInTheTree: a path with a ".." step names no file in
// the round's work tree; it goes, and still counts (ADR-0077).
func TestChatDelegationPathsStayInTheTree(t *testing.T) {
	row := chatDelegationSample()
	row.Changes.Files = []DelegationChange{{Path: "../other/f.go", Status: "M"}, {Path: "a/../../b", Status: "M"}, {Path: "ok/f.go", Status: "M"}}
	row.Changes.More = 0
	row.Changes.Outside, row.Changes.OutsideMore = []string{"../x"}, 0
	if (ChatDelegations{Rounds: []ChatDelegation{row}}).Valid() {
		t.Fatal("a path out of the tree is valid")
	}
	got := ChatDelegations{Rounds: []ChatDelegation{row}}.Normalized().Rounds[0].Changes
	if len(got.Files) != 1 || got.Files[0].Path != "ok/f.go" || got.More != 2 || len(got.Outside) != 0 || got.OutsideMore != 1 {
		t.Fatalf("changes: %+v", got)
	}
}

// TestChatDelegationPathBudget: the rounds' file lists share a budget, the round
// created last first; an older round keeps its counts only, so the rounds fit a
// message beside a reset's rows (§4.1, ADR-0077).
func TestChatDelegationPathBudget(t *testing.T) {
	long := strings.Repeat("dir/", 49) // 196 bytes
	var in ChatDelegations
	for i := range MaxChatDelegations {
		r := chatDelegationSample()
		r.ID, r.Name = fmt.Sprintf("sp_%016x", i+1), fmt.Sprintf("task-%d", i)
		files := make([]DelegationChange, MaxChatDelegationFiles)
		paths := make([]string, MaxChatDelegationFiles)
		for j := range files {
			paths[j] = fmt.Sprintf("%sf%d", long, j)
			files[j] = DelegationChange{Path: paths[j], Status: "M"}
		}
		c := *r.Changes
		c.Files, c.More, c.Outside, c.OutsideMore, c.OthersWrites, c.OthersMore = files, 0, paths, 0, paths, 0
		r.Changes = &c
		in.Rounds = append(in.Rounds, r)
	}
	out := in.Normalized()
	if !out.Valid() || !reflect.DeepEqual(out, out.Normalized()) {
		t.Fatal("the cut rounds are not normalized")
	}
	total := 0
	for i, r := range out.Rounds {
		c := r.Changes
		kept := len(c.Files) == MaxChatDelegationFiles && len(c.Outside) == MaxChatDelegationFiles
		if kept != (i >= len(out.Rounds)-2) {
			t.Fatalf("round %d kept its lists: %v", i, kept)
		}
		if len(c.Files)+c.More != MaxChatDelegationFiles || len(c.Outside)+c.OutsideMore != MaxChatDelegationFiles || len(c.OthersWrites)+c.OthersMore != MaxChatDelegationFiles {
			t.Fatalf("round %d lost its counts: %+v", i, c)
		}
		lists, _ := json.Marshal([]any{c.Files, c.Outside, c.OthersWrites})
		total += len(lists)
	}
	if total > MaxChatDelegationPathBytes {
		t.Fatalf("lists take %d bytes", total)
	}
	// Escaped, a path takes more: "&" is 6 bytes in a message's params.
	in.Rounds = in.Rounds[len(in.Rounds)-2:]
	for i := range in.Rounds {
		c := *in.Rounds[i].Changes
		amp := strings.Repeat("&", 196)
		for j := range c.Files {
			c.Files[j].Path, c.Outside[j], c.OthersWrites[j] = fmt.Sprintf("%s%d", amp, j), fmt.Sprintf("%s%d", amp, j), fmt.Sprintf("%s%d", amp, j)
		}
		in.Rounds[i].Changes = &c
	}
	if in.Valid() {
		t.Fatal("lists over the budget once escaped are valid")
	}
	if out := in.Normalized(); !out.Valid() || len(out.Rounds[0].Changes.Files) != 0 {
		t.Fatal("lists over the budget once escaped were kept")
	}
}
