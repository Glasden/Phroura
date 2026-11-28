package helper

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func chatDelegationWrite(t *testing.T, env Env, m proto.SpawnMeta, caller, announced delegation.Caller, reply string) {
	t.Helper()
	delegateCLIWriteMeta(t, env, m, reply)
	root, err := spawnDirectory(env, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := spawnWriteJSON(root, delegateReceiptFile, delegateReceipt{Wait: proto.WaitBackground, Caller: &caller}); err != nil {
		t.Fatal(err)
	}
	if announced != (delegation.Caller{}) {
		if err := spawnWriteJSON(root, proto.SpawnAnnouncedFile, announced); err != nil {
			t.Fatal(err)
		}
	}
}
func chatDelegationOne(t *testing.T, env Env, conversation string, cache *chatDelegationsCache) proto.ChatDelegation {
	t.Helper()
	got := readChatDelegations(env, conversation, cache)
	if !got.Valid() || len(got.Rounds) != 1 {
		t.Fatalf("snapshot rounds=%d valid=%v", len(got.Rounds), got.Valid())
	}
	return got.Rounds[0]
}

func TestChatDelegationsReviewProjection(t *testing.T) {
	e := delegateCLIEnv(t)
	block := delegateCLIMeta(e, 1700, "store")
	chatDelegationWrite(t, e, block, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "STATUS: done\nSummary.")
	root, err := spawnDirectory(e, block.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	dir, err := spawnPath(e, block.ID)
	if err != nil {
		t.Fatal(err)
	}
	const id = "rv_0123456789abcdef"
	const name = "store-review"
	reg := delegation.ReviewRegistration{
		ID: "rv_1123456789abcdef", Name: name, Round: 1, Preset: "audit", Kind: proto.AgentCodex,
		ParentSocket: block.ParentSocket, Parent: block.Parent, ServerPid: block.ServerPid + 1,
		Created: block.Created, Blocks: []delegation.ReviewRegistrationBlock{{Name: block.Name, ID: block.ID}, {Name: "unstarted"}},
	}
	var cache chatDelegationsCache
	writeRegistration := func(want string) string {
		t.Helper()
		registration := path.Join(path.Dir(dir), delegation.ReviewRegistrationsDir, reg.ID)
		if ok, err := delegation.WriteReviewRegistration(registration, reg); !ok || err != nil {
			t.Fatalf("write review registration: %v, %v", ok, err)
		}
		if got := chatDelegationOne(t, e, "parent", &cache).ReviewedBy; got != want {
			t.Fatalf("reviewedBy = %q, want %q", got, want)
		}
		return registration
	}
	writeRegistration("")
	reg.ServerPid, reg.ID = block.ServerPid, "rv_2123456789abcdef"
	reg.Blocks[0].ID = "sp_1123456789abcdef"
	writeRegistration("")
	reg.ID, reg.Blocks[0].ID = id, block.ID
	registration := writeRegistration(name)
	if ok, err := delegation.WriteReviewLaunched(registration, delegation.ReviewLaunched{PID: 123, At: block.Created}); !ok || err != nil {
		t.Fatalf("write review launched: %v, %v", ok, err)
	}
	if got := chatDelegationOne(t, e, "parent", &cache).ReviewedBy; got != "" {
		t.Fatalf("launched registration remained pending: %q", got)
	}
	if err := spawnAtomic(root, proto.SpawnAnnouncedFile, []byte(`{"conversation":"reporter","task":"job","review":true}`)); err != nil {
		t.Fatal(err)
	}
	if row := chatDelegationOne(t, e, "reporter", &cache); row.Reported != "job" || row.ReviewedBy != "" {
		t.Fatalf("malformed review hid caller attribution: %q, %q", row.Reported, row.ReviewedBy)
	}
	if err := spawnAtomic(root, proto.SpawnAnnouncedFile, []byte(`{"review":"store-review"}`)); err != nil {
		t.Fatal(err)
	}
	if got := chatDelegationOne(t, e, "parent", &cache).ReviewedBy; got != name {
		t.Fatalf("announced review = %q, want %q", got, name)
	}

	review := delegateCLIMeta(e, 1701, name)
	chatDelegationWrite(t, e, review, delegation.Caller{Conversation: "review-parent"}, delegation.Caller{}, "STATUS: done\nSummary.")
	reviewRoot, err := spawnDirectory(e, review.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer reviewRoot.Close()
	launch := delegation.ReviewRound{Registration: id, ReviewLaunch: delegation.ReviewLaunch{
		Blocks: []delegation.ReviewLaunchBlock{
			{Name: "auth", ID: "sp_00000000000006a2", Round: 1, Root: "/auth", Start: "base", Verdict: proto.VerdictDone, Carried: true, Since: 1, Prior: proto.ReviewPass},
			{Name: "store", ID: block.ID, Round: 1, Root: "/store", Start: "base", Verdict: proto.VerdictDone},
		},
		Excluded: []delegation.ReviewExcludedBlock{{Name: "api", Reason: "superseded"}},
		Integration: delegation.ReviewLaunchTree{ReviewIntegration: proto.ReviewIntegration{
			Path: "/review", Start: "base", Applied: []string{"store", "auth"},
		}},
		Reviewed: []string{"store"}, Order: []string{"store", "api", "auth"},
	}}
	if ok, err := delegation.WriteReviewRound(reviewRoot.Name(), launch); !ok || err != nil {
		t.Fatalf("write review round: %v, %v", ok, err)
	}
	if row := chatDelegationOne(t, e, "review-parent", &cache); !slices.Equal(row.Reviews, []string{"store", "auth"}) || row.Review != nil {
		t.Fatalf("unreported review = %v, %+v", row.Reviews, row.Review)
	}
	report := `{"review":{"verdict":"fix","blocks":[{"name":"store","verdict":"fix","findings":[{"id":"store-1","text":"finding details"}],"findingsMore":1},{"name":"api","verdict":"excluded"}],"cross":[],"crossMore":1,"integration":{"path":"/hidden","applied":["store","auth"]},"gates":[{"name":"trees","ok":true,"detail":"gate details"},{"name":"missing-ok"}]}}`
	if err := spawnAtomic(reviewRoot, "result.json", []byte(report)); err != nil {
		t.Fatal(err)
	}
	row := chatDelegationOne(t, e, "review-parent", &cache)
	if !slices.Equal(row.Reviews, []string{"store", "auth"}) || row.Review == nil || row.Review.Verdict != "fix" || row.Review.Cross != 1 ||
		len(row.Review.Blocks) != 2 || row.Review.Blocks[0].Findings != 2 || row.Review.Blocks[1].Verdict != "excluded" ||
		row.Review.Integration == nil || !slices.Equal(row.Review.Integration.Applied, []string{"store", "auth"}) ||
		!slices.Equal(row.Review.Gates, []proto.ChatDelegationReviewGate{{Name: "trees", OK: true}}) {
		t.Fatalf("unexpected review projection: %v %+v", row.Reviews, row.Review)
	}
	if encoded, _ := json.Marshal(row); strings.Contains(string(encoded), "details") || strings.Contains(string(encoded), "/hidden") {
		t.Fatal("review projection included findings, gate details or integration path")
	}
	launch.Order = nil
	data, err := json.Marshal(launch)
	if err != nil {
		t.Fatal(err)
	}
	if err := spawnAtomic(reviewRoot, delegation.ReviewRoundFile, data); err != nil {
		t.Fatal(err)
	}
	if row := chatDelegationOne(t, e, "review-parent", &cache); !slices.Equal(row.Reviews, []string{"auth", "store"}) {
		t.Fatalf("review order without explicit roster: %v", row.Reviews)
	}
	oversize := append(data, strings.Repeat(" ", delegation.MaxReviewLaunchBytes+1-len(data))...)
	if err := spawnAtomic(reviewRoot, delegation.ReviewRoundFile, oversize); err != nil {
		t.Fatal(err)
	}
	if row := chatDelegationOne(t, e, "review-parent", &cache); len(row.Reviews) != 0 || row.Review == nil {
		t.Fatal("oversized review.json was accepted or hid the reported verdict")
	}
	if err := spawnAtomic(reviewRoot, "result.json", []byte(`{"facts":{"gitError":"no git"},"review":true}`)); err != nil {
		t.Fatal(err)
	}
	if row := chatDelegationOne(t, e, "review-parent", &cache); row.Review != nil || row.GitError != "no git" {
		t.Fatal("malformed review hid unrelated round results")
	}
}

// TestChatDelegationsCalledAt: when the command that started a round did goes to the
// Chat of the conversation that started it, in UTC; a time that doesn't parse goes
// nowhere (ADR-0052).
func TestChatDelegationsCalledAt(t *testing.T) {
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 901, "code-mode")
	chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent", Task: "b3dgor9qc", At: "2026-11-14T13:28:00.25+08:00"},
		delegation.Caller{Conversation: "other", Task: "reported", At: "2026-11-14T13:39:00+08:00"}, "STATUS: done\nSummary.")
	var cache chatDelegationsCache
	if row := chatDelegationOne(t, e, "parent", &cache); row.Task != "b3dgor9qc" || row.CalledAt != "2026-11-14T05:28:00.25Z" {
		t.Fatalf("started here: %q %q", row.Task, row.CalledAt)
	}
	if row := chatDelegationOne(t, e, "other", &cache); row.Reported != "reported" || row.CalledAt != "" {
		t.Fatalf("reported elsewhere: %q %q", row.Reported, row.CalledAt)
	}
	e = delegateCLIEnv(t)
	m = delegateCLIMeta(e, 902, "bad-time")
	chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent", Task: "t", At: "yesterday"}, delegation.Caller{}, "STATUS: done\nSummary.")
	cache = chatDelegationsCache{}
	if row := chatDelegationOne(t, e, "parent", &cache); row.CalledAt != "" {
		t.Fatalf("bad time: %q", row.CalledAt)
	}
}

func TestChatDelegationsSelection(t *testing.T) {
	e := delegateCLIEnv(t)
	for i := 1; i <= 25; i++ {
		m := delegateCLIMeta(e, 900+i, fmt.Sprintf("task-%d", i))
		m.Created = e.now().Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		// Closed child sessions are deliberately absent from any tmux snapshot.
		m.Parent = "$other"
		caller, announced := delegation.Caller{Conversation: "parent", Task: "started"}, delegation.Caller{Conversation: "other", Task: "elsewhere"}
		if i%2 == 0 {
			caller, announced = announced, delegation.Caller{Conversation: "parent", Task: "reported"}
		}
		chatDelegationWrite(t, e, m, caller, announced, "STATUS: done\nSummary.")
	}
	unrelated := delegateCLIMeta(e, 999, "unrelated")
	chatDelegationWrite(t, e, unrelated, delegation.Caller{Conversation: "other"}, delegation.Caller{}, "STATUS: done\nOther.")
	notRound := delegateCLIMeta(e, 1000, "not-round")
	notRound.Round = 0
	chatDelegationWrite(t, e, notRound, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "STATUS: done\nOther.")
	var cache chatDelegationsCache
	got := readChatDelegations(e, "parent", &cache)
	if !got.Valid() || len(got.Rounds) != 20 || got.Rounds[0].Name != "task-6" || got.Rounds[19].Name != "task-25" {
		t.Fatal("selection or ordering")
	}
	for i, row := range got.Rounds {
		if (i+6)%2 == 0 {
			if row.Task != "" || row.Reported != "reported" {
				t.Fatal(row.Task, row.Reported)
			}
		} else if row.Task != "started" || row.Reported != "" {
			t.Fatal(row.Task, row.Reported)
		}
	}
	if got := readChatDelegations(e, "unknown", &cache); !got.Empty() || !got.Valid() {
		t.Fatal("unrelated conversation selected")
	}
	if len(cache.rounds) != 0 {
		t.Fatal("stale cached selection")
	}
}
func TestChatDelegationsFactsAndCache(t *testing.T) {
	e := delegateCLIEnv(t)
	now := e.now()
	e.Now = func() time.Time { return now }
	m := delegateCLIMeta(e, 1100, "task")
	m.Checks = []string{"false"}
	m.Writes = []string{"internal/**"}
	chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent", Task: "task"}, delegation.Caller{}, "STATUS: done\nFirst.")
	root, err := spawnDirectory(e, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	started := now.Add(-3 * time.Minute).Format(time.RFC3339Nano)
	settled := now.Add(-2 * time.Minute).Format(time.RFC3339Nano)
	if err := spawnAppend(root, proto.SpawnEvent{Via: proto.SpawnViaSpawn, Event: proto.SpawnEventStarted, At: started}); err != nil {
		t.Fatal(err)
	}
	if err := spawnWriteJSON(root, proto.SpawnEndFile, proto.FactsSnapshot{At: settled}); err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("line 界\n", 900)
	if err := spawnAtomic(root, "brief.md", []byte(body)); err != nil {
		t.Fatal(err)
	}
	var cache chatDelegationsCache
	row := chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictClaimed || !row.Unread || row.Checking || row.Claim == nil || row.Claim.Summary != "First." || row.Changes != nil || row.GitError != "" || row.StartedAt != started || row.SettledAt != settled || row.Seconds != 60 || row.BriefBytes != len(body) || len(row.Brief) > proto.MaxChatDelegationBrief || !strings.HasSuffix(row.Brief, "\n") || row.BriefPath == "" || row.ReplyPath == "" {
		t.Fatal("incorrect initial facts")
	}
	dir, _ := spawnPath(e, m.ID)
	lease, ok := delegation.TryLease(path.Join(dir, proto.SpawnMetaFile))
	if !ok {
		t.Fatal("missing lease")
	}
	row = chatDelegationOne(t, e, "parent", &cache)
	if !row.Checking || row.Unread {
		t.Fatal("lease flags")
	}
	lease.Release()
	// Same size/mtime/identity means no re-fold: corrupt bytes of an unchanged
	// result file cannot replace the cached claim. A metadata change invalidates.
	file := path.Join(dir, proto.SpawnResultFile)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("STATUS: done\nOther."), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Claim.Summary != "First." {
		t.Fatal("settled round was folded again")
	}
	if err := os.Chtimes(file, info.ModTime(), info.ModTime().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Claim.Summary != "Other." {
		t.Fatal("changed result did not invalidate cache")
	}
	checks := proto.ChecksFile{Results: []proto.CheckResult{{Cmd: "false", Exit: 1, Tail: strings.Repeat("line\n", 1000)}}}
	if err := spawnWriteJSON(root, proto.SpawnChecksFile, checks); err != nil {
		t.Fatal(err)
	}
	result := delegateBasicEnvelope(m)
	result.Facts.Git = &proto.DelegationGit{Changed: make([]proto.DelegationChange, 55), OutsideWrites: make([]string, 23), DirtyAtStart: []string{"dirty"}, Head: proto.DelegationHead{Commits: 2}, Shared: true, Partial: true}
	for i := range result.Facts.Git.Changed {
		result.Facts.Git.Changed[i] = proto.DelegationChange{Path: fmt.Sprintf("internal/file%d.go", i), Status: "M"}
	}
	for i := range result.Facts.Git.OutsideWrites {
		result.Facts.Git.OutsideWrites[i] = fmt.Sprintf("outside%d", i)
	}
	result.Facts.GitError = "read only diagnostic"
	result.Facts.UserTurns = 2
	result.Delegate.PresetChanged = []proto.PresetChange{{Field: "model", From: "old", To: "new"}}
	if err := spawnWriteJSON(root, "result.json", result); err != nil {
		t.Fatal(err)
	}
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictUnmet || len(row.CheckResults) != 1 || len(row.CheckResults[0].Tail) > proto.MaxChatDelegationTail || row.Changes == nil || len(row.Changes.Files) != 50 || row.Changes.More != 5 || len(row.Changes.Outside) != 23 || row.Changes.DirtyAtStart != 1 || row.Changes.Commits != 2 || !row.Changes.Shared || !row.Changes.Partial || row.GitError != result.Facts.GitError || row.UserTurns != 2 || len(row.PresetChanged) != 1 {
		t.Fatal("stored result/check projection")
	}
	if row.Changes.Root != "" || row.Changes.Added != nil || row.Changes.Deleted != nil {
		t.Fatal("missing base and unknown counts must be omitted")
	}
	// Legacy markers are still claimed and carry no reporter.
	if err := spawnAtomic(root, proto.SpawnAnnouncedFile, nil); err != nil {
		t.Fatal(err)
	}
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Unread || row.Reported != "" {
		t.Fatal("legacy announcement")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if got := readChatDelegations(e, "parent", &cache); !got.Empty() || len(cache.rounds) != 0 {
		t.Fatal("removed round survived")
	}
}

func TestChatDelegationsChangeSummary(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		outside, others, own int
	}{
		{name: "mixed", outside: 3, others: 2, own: 50},
		{name: "scope overflow", outside: 53, others: 52, own: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := delegateCLIEnv(t)
			m := delegateCLIMeta(e, 1101, "web")
			m.CWD = "/repo/packages/web"
			chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "STATUS: done\nSummary.")
			root, err := spawnDirectory(e, m.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			base := proto.FactsSnapshot{Root: "/repo", At: m.Created}
			if err := spawnWriteJSON(root, proto.SpawnBaseFile, base); err != nil {
				t.Fatal(err)
			}
			if err := spawnWriteJSON(root, proto.SpawnEndFile, proto.FactsSnapshot{At: e.now().Format(time.RFC3339Nano)}); err != nil {
				t.Fatal(err)
			}
			git := &proto.DelegationGit{Shared: true}
			var outside, others, own []string
			for i := range max(tc.outside, tc.others, tc.own) {
				if i < tc.own {
					p := fmt.Sprintf("packages/web/src/file%d.ts", i)
					own = append(own, p)
					git.Changed = append(git.Changed, proto.DelegationChange{Path: p, Status: "M"})
				}
				if i < tc.others {
					p := fmt.Sprintf("packages/api/file%d.ts", i)
					others = append(others, p)
					git.Changed = append(git.Changed, proto.DelegationChange{Path: p, Status: "M"})
				}
				if i < tc.outside {
					p := fmt.Sprintf("docs/file%d.md", i)
					outside = append(outside, p)
					git.Changed = append(git.Changed, proto.DelegationChange{Path: p, Status: "M"})
				}
			}
			git.OutsideWrites, git.OthersWrites = slices.Clone(outside), slices.Clone(others)
			slices.Reverse(git.OutsideWrites)
			slices.Reverse(git.OthersWrites)
			for i := range 22 {
				git.SharedWith = append(git.SharedWith, fmt.Sprintf("parallel-%02d", i))
			}
			git.Changed[0].Added, git.Changed[0].Deleted = new(4), new(0)
			git.Changed[1].Added = new(2)
			// The last entry falls beyond the displayed list in both cases.
			last := &git.Changed[len(git.Changed)-1]
			last.Added, last.Deleted = new(8), new(3)
			result := delegateBasicEnvelope(m)
			result.Facts.Git = git
			if err := spawnWriteJSON(root, "result.json", result); err != nil {
				t.Fatal(err)
			}
			var cache chatDelegationsCache
			row := chatDelegationOne(t, e, "parent", &cache)
			got := row.Changes
			if got == nil || row.CWD != m.CWD || got.Root != base.Root || !got.Shared {
				t.Fatalf("CWD or changes: %q, %+v", row.CWD, got)
			}
			wantFiles := slices.Concat(outside, others, own)
			if len(got.Files) != 50 || got.More != len(wantFiles)-50 {
				t.Fatalf("files %d, more %d", len(got.Files), got.More)
			}
			for i, f := range got.Files {
				if f.Path != wantFiles[i] {
					t.Errorf("file %d: got %q, want %q", i, f.Path, wantFiles[i])
				}
			}
			if !slices.Equal(got.Outside, outside[:min(50, len(outside))]) || got.OutsideMore != max(0, len(outside)-50) {
				t.Errorf("outside %v, more %d", got.Outside, got.OutsideMore)
			}
			if !slices.Equal(got.OthersWrites, others[:min(50, len(others))]) || got.OthersMore != max(0, len(others)-50) {
				t.Errorf("others' writes %v, more %d", got.OthersWrites, got.OthersMore)
			}
			if !slices.Equal(got.SharedWith, git.SharedWith[:20]) {
				t.Errorf("shared with %v", got.SharedWith)
			}
			if got.Added == nil || *got.Added != 14 || got.Deleted == nil || *got.Deleted != 3 {
				t.Errorf("incorrect totals: added %v, deleted %v", got.Added, got.Deleted)
			}
			if row.SettledAt == "" || cache.rounds[m.ID].files == nil {
				t.Fatal("expected a cached settled round")
			}
			base.Root = "/updated-repo"
			if err := spawnWriteJSON(root, proto.SpawnBaseFile, base); err != nil {
				t.Fatal(err)
			}
			if got := chatDelegationOne(t, e, "parent", &cache).Changes; got == nil || got.Root != base.Root {
				t.Fatalf("changing base.json did not refresh the root: %+v", got)
			}
		})
	}
}

func TestChatDelegationsRunningAndReadOnly(t *testing.T) {
	e := delegateCLIEnv(t)
	now := e.now()
	e.Now = func() time.Time { return now }
	m := delegateCLIMeta(e, 1200, "task")
	m.Checks = []string{"touch must-not-run"}
	chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "")
	root, err := spawnDirectory(e, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var cache chatDelegationsCache
	row := chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictWorking {
		t.Fatal(row.Verdict)
	}
	// No file changed: running outcomes must still be re-evaluated on the clock.
	now = now.Add(31 * time.Second)
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictCrashed {
		t.Fatal(row.Verdict)
	}
	if _, err := root.Lstat(proto.SpawnEndFile); !os.IsNotExist(err) {
		t.Fatal("chat wrote end.json")
	}
	if _, err := root.Lstat(proto.SpawnChecksFile); !os.IsNotExist(err) {
		t.Fatal("chat ran checks")
	}
	if _, err := os.Stat(path.Join(e.getwd(), "must-not-run")); !os.IsNotExist(err) {
		t.Fatal("check executed")
	}
	// A late end snapshot invalidates the settled cache and updates age flags.
	if err := spawnWriteJSON(root, proto.SpawnEndFile, proto.FactsSnapshot{At: now.Add(-2 * time.Minute).Format(time.RFC3339Nano)}); err != nil {
		t.Fatal(err)
	}
	row = chatDelegationOne(t, e, "parent", &cache)
	if !row.Unread {
		t.Fatal("late end snapshot ignored")
	}
}
func TestChatDelegationsChanged(t *testing.T) {
	empty := proto.ChatDelegations{}.Normalized()
	firstEmpty := chatDelegationsChanged(empty, nil)
	if firstEmpty == nil || !firstEmpty.Valid() || !firstEmpty.Empty() || chatDelegationsChanged(empty, firstEmpty) != nil {
		t.Fatal("resume must send the first empty snapshot once")
	}
	value := proto.ChatDelegations{Rounds: []proto.ChatDelegation{{ID: testSpawnID, Name: "task", Round: 1, Verdict: proto.VerdictWorking}}}.Normalized()
	first := chatDelegationsChanged(value, nil)
	if first == nil || chatDelegationsChanged(value, first) != nil {
		t.Fatal("change detection")
	}
	if got := chatDelegationsChanged(empty, first); got == nil || !got.Empty() {
		t.Fatal("empty replacement omitted")
	}
	if !reflect.DeepEqual(value, *first) {
		t.Fatal("value changed")
	}
}
func TestChatDelegationsBadFiles(t *testing.T) {
	for _, kind := range []string{"receipt symlink", "announced invalid", "brief invalid", "result invalid", "meta invalid"} {
		t.Run(kind, func(t *testing.T) {
			e := delegateCLIEnv(t)
			m := delegateCLIMeta(e, 1300, "task")
			chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "STATUS: done\nSummary.")
			root, err := spawnDirectory(e, m.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			switch kind {
			case "receipt symlink":
				if err := root.Rename(delegateReceiptFile, "target"); err != nil {
					t.Fatal(err)
				}
				dir, _ := spawnPath(e, m.ID)
				if err := os.Symlink("target", path.Join(dir, delegateReceiptFile)); err != nil {
					t.Fatal(err)
				}
			case "announced invalid":
				if err := spawnAtomic(root, proto.SpawnAnnouncedFile, []byte("not JSON")); err != nil {
					t.Fatal(err)
				}
			case "brief invalid":
				if err := spawnAtomic(root, "brief.md", []byte("bad\x00text")); err != nil {
					t.Fatal(err)
				}
			case "result invalid":
				if err := spawnAtomic(root, "result.json", []byte("not JSON")); err != nil {
					t.Fatal(err)
				}
			case "meta invalid":
				if err := spawnAtomic(root, proto.SpawnMetaFile, []byte("not JSON")); err != nil {
					t.Fatal(err)
				}
			}
			got := readChatDelegations(e, "parent", &chatDelegationsCache{})
			if !got.Valid() {
				raw, _ := json.Marshal(got)
				t.Fatalf("invalid snapshot (%d bytes)", len(raw))
			}
			if kind == "receipt symlink" || kind == "meta invalid" {
				if !got.Empty() {
					t.Fatal("unreadable round selected")
				}
			} else if len(got.Rounds) != 1 || got.Rounds[0].Brief != "" || got.Rounds[0].Changes != nil {
				t.Fatal("invalid optional files leaked")
			}
		})
	}
}

func TestChatDelegationsFirstTUITurn(t *testing.T) {
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 1600, "turns")
	m.Mode = proto.SpawnModeTUI
	chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "")
	root, err := spawnDirectory(e, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	transcript := path.Join(e.getwd(), "transcript")
	for i := 1; i <= 2; i++ {
		at := e.now().Add(time.Duration(-30+i*5) * time.Second)
		turn := fmt.Sprintf("turn-%d", i)
		event := fmt.Sprintf("%032x", i+10)
		if err := spawnAppend(root, proto.SpawnEvent{E: fmt.Sprintf("%04x", i), At: at.Format(time.RFC3339Nano), Via: proto.SpawnViaHook, Phase: proto.SpawnPhaseStart, State: proto.SpawnStateRunning, SessionID: "agent-session", TurnID: turn, Transcript: transcript}); err != nil {
			t.Fatal(err)
		}
		if ok, _ := spawnHookReply(root, event, fmt.Sprintf("STATUS: done\nTurn %d.\n", i)); !ok {
			t.Fatal("missing reply")
		}
		if err := spawnAppend(root, proto.SpawnEvent{E: event, At: at.Add(time.Second).Format(time.RFC3339Nano), Via: proto.SpawnViaHook, State: proto.SpawnStateIdle, SessionID: "agent-session", TurnID: turn, Transcript: transcript, TurnEnd: true, Reply: true}); err != nil {
			t.Fatal(err)
		}
	}
	var cache chatDelegationsCache
	row := chatDelegationOne(t, e, "parent", &cache)
	first := fmt.Sprintf("%032x", 11)
	if row.Claim == nil || row.Claim.Summary != "Turn 1." || row.Verdict != proto.VerdictClaimed || !strings.HasSuffix(row.ReplyPath, "/replies/"+first+".md") {
		t.Fatal("snapshot did not select first turn")
	}
	if err := spawnWriteJSON(root, proto.SpawnEndFile, proto.FactsSnapshot{At: e.now().Format(time.RFC3339Nano), Reply: first, Settlement: &proto.DelegationSettlement{Exit: 0}}); err != nil {
		t.Fatal(err)
	}
	if row := chatDelegationOne(t, e, "parent", &cache); row.Verdict != proto.VerdictClaimed || cache.rounds[m.ID].files == nil {
		t.Fatal("pinned result was not cached")
	}
	// The actual reply file is a cache dependency, including same-directory edits.
	replies, err := openCleanupRoot(root, proto.SpawnRepliesDir)
	if err != nil {
		t.Fatal(err)
	}
	defer replies.Close()
	if err := spawnAtomic(replies, first+".md", []byte("STATUS: partial\nEdited first reply.")); err != nil {
		t.Fatal(err)
	}
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictPartial || row.Claim.Summary != "Edited first reply." {
		t.Fatal("reply file did not invalidate settled cache")
	}
}
func TestChatDelegationsNeedsUser(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	m := delegateCLIMeta(e, 1601, "blocked")
	m.Mode = proto.SpawnModeTUI
	chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent"}, delegation.Caller{}, "")
	root, err := spawnDirectory(e, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	spawnStarted(t, e, root)
	spawnFakeStat(t, e, 43, 42, "S", "101")
	spawnFakeChildren(t, e, "43")
	transcript := path.Join(e.getwd(), "transcript")
	for _, ev := range []proto.SpawnEvent{
		{E: "aaaa", At: e.now().Add(-110 * time.Second).Format(time.RFC3339Nano), Via: proto.SpawnViaHook, Phase: proto.SpawnPhaseStart, State: proto.SpawnStateRunning, SessionID: "agent-session", TurnID: "turn-1", Transcript: transcript},
		{E: "bbbb", At: e.now().Add(-90 * time.Second).Format(time.RFC3339Nano), Via: proto.SpawnViaHook, State: proto.SpawnStateWaiting, SessionID: "agent-session", TurnID: "turn-1", Transcript: transcript},
	} {
		if err := spawnAppend(root, ev); err != nil {
			t.Fatal(err)
		}
	}
	row := chatDelegationOne(t, e, "parent", &chatDelegationsCache{})
	if row.Verdict != proto.VerdictNeedsUser || row.Checking || row.Unread {
		t.Fatal("needs_user flags")
	}
	code, out, stderr := runCLI(t, e, "await", "blocked", "--timeout", "0", "--json")
	if code != 0 || len(delegateCLIResult(t, out).Results) != 1 {
		t.Fatalf("needs_user delivery %d %s", code, stderr)
	}
	if _, err := root.Lstat("result.json"); !os.IsNotExist(err) {
		t.Fatal("needs_user saved result envelope")
	}
	if _, err := root.Lstat(proto.SpawnAnnouncedFile); !os.IsNotExist(err) {
		t.Fatal("needs_user claimed final result")
	}
}

func TestChatDelegationsCacheWaitsForEndSnapshot(t *testing.T) {
	out := turnOutcome{Ended: true, Reply: "STATUS: done\nCandidate."}
	calls := 0
	registerFakeTurnAgent(t, fakeTurnAgent{outcome: &out, calls: &calls})
	e, root, m, now := tuiFixture(t)
	m.Round = 1
	if err := spawnWriteJSON(root, proto.SpawnMetaFile, m); err != nil {
		t.Fatal(err)
	}
	if err := spawnWriteJSON(root, delegateReceiptFile, delegateReceipt{Caller: &delegation.Caller{Conversation: "parent"}}); err != nil {
		t.Fatal(err)
	}
	appendTurnEvents(t, root, turnEvent(proto.SpawnPhaseStart, "t1"))
	*now = now.Add(5 * time.Second)
	var cache chatDelegationsCache
	row := chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictClaimed || row.SettledAt != now.Format(time.RFC3339Nano) || calls != 1 || cache.rounds[m.ID].files != nil {
		t.Fatal("missing candidate conclusion")
	}
	// With identical files, the adapter retracts its old conclusion at the next
	// five-second probe. Until end.json exists this must follow the CLI's fold.
	out = turnOutcome{}
	*now = now.Add(5 * time.Second)
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictWorking || calls != 2 {
		t.Fatal("unconfirmed conclusion froze the transcript probe")
	}
	out = turnOutcome{Ended: true, Reply: "STATUS: done\nFinal."}
	*now = now.Add(5 * time.Second)
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictClaimed || calls != 3 {
		t.Fatal("new conclusion not observed")
	}
	at := now.Format(time.RFC3339Nano)
	if err := spawnWriteJSON(root, proto.SpawnEndFile, proto.FactsSnapshot{At: at}); err != nil {
		t.Fatal(err)
	}
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.SettledAt != at {
		t.Fatal("end snapshot not read")
	}
	out = turnOutcome{}
	*now = now.Add(5 * time.Second)
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictWorking || calls != 4 || cache.rounds[m.ID].files != nil {
		t.Fatal("legacy end cached an unpinned conclusion")
	}
	if err := spawnWriteJSON(root, proto.SpawnEndFile, proto.FactsSnapshot{At: at, Settlement: &proto.DelegationSettlement{Exit: 0, TranscriptReply: "STATUS: done\nFinal."}}); err != nil {
		t.Fatal(err)
	}
	row = chatDelegationOne(t, e, "parent", &cache)
	if row.Verdict != proto.VerdictClaimed || calls != 4 || cache.rounds[m.ID].files == nil {
		t.Fatal("pinned round was re-folded instead of cached")
	}
}

func TestChatDelegationsAttributionFromReopenedRoot(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		caller, announced      delegation.Caller
		wantTask, wantReported string
		drop                   bool
	}{
		{name: "updated tasks", caller: delegation.Caller{Conversation: "parent", Task: "new-task"}, announced: delegation.Caller{Conversation: "parent", Task: "new-report"}, wantTask: "new-task", wantReported: "new-report"},
		{name: "reporter only", caller: delegation.Caller{Conversation: "other", Task: "other-task"}, announced: delegation.Caller{Conversation: "parent", Task: "new-report"}, wantReported: "new-report"},
		{name: "different conversation", caller: delegation.Caller{Conversation: "other", Task: "other-task"}, announced: delegation.Caller{Conversation: "other", Task: "other-report"}, drop: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := delegateCLIEnv(t)
			m := delegateCLIMeta(e, 1801, "task")
			chatDelegationWrite(t, e, m, delegation.Caller{Conversation: "parent", Task: "old-task"}, delegation.Caller{Conversation: "parent", Task: "old-report"}, "STATUS: done\nOriginal.")
			var cache chatDelegationsCache
			chatDelegationOne(t, e, "parent", &cache)
			dir, _ := spawnPath(e, m.ID)
			getenv := e.Getenv
			// HOME is resolved for the directory listing, the pre-filter root, then
			// the row root. Replace the round just before that second open.
			reads := 0
			replaced := false
			readerEnv := e
			readerEnv.Getenv = func(key string) string {
				if key == "HOME" {
					reads++
					if reads == 3 {
						if err := os.Rename(dir, dir+"-old"); err != nil {
							t.Fatal(err)
						}
						chatDelegationWrite(t, e, m, tc.caller, tc.announced, "STATUS: done\nReplacement.")
						replaced = true
					}
				}
				return getenv(key)
			}
			got := readChatDelegations(readerEnv, "parent", &cache)
			if !replaced || !got.Valid() {
				t.Fatal("root replacement not exercised")
			}
			if tc.drop {
				if !got.Empty() || len(cache.rounds) != 0 {
					t.Fatal("round from another conversation retained")
				}
			} else if len(got.Rounds) != 1 || got.Rounds[0].Task != tc.wantTask || got.Rounds[0].Reported != tc.wantReported || got.Rounds[0].Claim == nil || got.Rounds[0].Claim.Summary != "Replacement." {
				t.Fatal("row used attribution from the pre-filter root")
			}
		})
	}
}

func TestChatDelegationsInvalidReceiptHasNoCaller(t *testing.T) {
	for _, reported := range []bool{false, true} {
		t.Run(fmt.Sprintf("reported=%t", reported), func(t *testing.T) {
			e := delegateCLIEnv(t)
			m := delegateCLIMeta(e, 1802, "task")
			announced := delegation.Caller{}
			if reported {
				announced = delegation.Caller{Conversation: "parent", Task: "report-task"}
			}
			chatDelegationWrite(t, e, m, delegation.Caller{}, announced, "STATUS: done\nSummary.")
			root, err := spawnDirectory(e, m.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			invalid := []byte(`{"wait":42,"caller":{"conversation":"parent","task":"invalid-task"}}`)
			if err := spawnAtomic(root, delegateReceiptFile, invalid); err != nil {
				t.Fatal(err)
			}
			got := readChatDelegations(e, "parent", &chatDelegationsCache{})
			if !got.Valid() {
				t.Fatal("invalid snapshot")
			}
			if reported {
				if len(got.Rounds) != 1 || got.Rounds[0].Task != "" || got.Rounds[0].Reported != "report-task" {
					t.Fatal("failed receipt decode contributed caller")
				}
			} else if !got.Empty() {
				t.Fatal("failed receipt decode selected a round")
			}
		})
	}
}
