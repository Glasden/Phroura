package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// branchy is the search worktree on a server whose git writes, two
// commits ahead of its upstream, fetched twelve minutes ago, its branches
// read: five local ones (main checked out in the main worktree) and two
// remote-tracking ones no local branch is named after.
func branchy(d *Diff, now time.Time) {
	writable(d)
	inWorktree(d)
	d.Runs, d.Branch = true, "feat/search"
	d.FetchedAt = now.Add(-12 * time.Minute)
	hash := func(c byte) string { return string(slices.Repeat([]byte{c}, 40)) }
	d.Refs = DiffRefs{Default: "main", Remotes: []string{"origin"}, Branches: []DiffBranch{
		{Name: "main", Hash: hash('a'), Worktree: "/home/dev/atlas-web", Upstream: "origin/main", Time: now.Add(-3 * time.Hour)},
		{Name: "feat/search", Hash: hash('c'), Worktree: d.Repo, Upstream: "origin/feat/search", Time: now.Add(-20 * time.Minute)},
		{Name: "fix/login", Hash: hash('d'), Upstream: "origin/fix/login", Time: now.Add(-26 * time.Hour)},
		{Name: "release/1.4", Hash: hash('e'), Time: now.Add(-9 * 24 * time.Hour)},
		{Name: "spike/tags-index", Hash: hash('f'), Time: now.Add(-15 * 24 * time.Hour)},
		{Name: "origin/main", Remote: true, Hash: hash('a'), Time: now.Add(-3 * time.Hour)},
		{Name: "origin/feat/search", Remote: true, Hash: hash('b'), Time: now.Add(-50 * time.Minute)},
		{Name: "origin/fix/login", Remote: true, Hash: hash('d'), Time: now.Add(-26 * time.Hour)},
		{Name: "origin/feat/tag-cloud", Remote: true, Hash: hash('1'), Time: now.Add(-5 * time.Hour)},
		{Name: "origin/renovate/vite-6", Remote: true, Hash: hash('2'), Time: now.Add(-2 * 24 * time.Hour)},
	}}
}

// branchModel is the Git tab of branchy, then edit.
func branchModel(edit func(d *Diff, now time.Time)) func(t testing.TB, l lang, now time.Time) *Model {
	return func(t testing.TB, l lang, now time.Time) *Model {
		m := diffModel(t, l, now)
		d := m.Right.Tabs[1].Diff
		branchy(d, now)
		if edit != nil {
			edit(d, now)
		}
		return m
	}
}

// clickIn clicks label in whichever of the screens' languages it is.
func clickIn(tt *ui.Tester, label func(locales.Messages) string) {
	for _, l := range []string{"en", "zh-Hans", "en-XA"} {
		if tt.Click(label(locales.In(l))) == nil {
			break
		}
	}
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
}

var gitBranchScreens = []screen{
	{name: "git-branches", w: 1440, h: 900, model: branchModel(nil),
		act: func(tt *ui.Tester) { clickIn(tt, locales.Messages.DiffWorktreeChoose) },
		want: func(tx locales.Messages) []string {
			return []string{tx.GitBranchesTitle(), tx.GitBranchNew(), "fix/login", tx.GitBranchInWorktree("atlas-web"),
				"origin/feat/tag-cloud", tx.GitBranchRemote()}
		}},
	{name: "git-sync-menu", w: 1440, h: 900, model: branchModel(nil),
		act: func(tt *ui.Tester) {
			clickIn(tt, func(tx locales.Messages) string { return tx.GitAhead(2, "origin/feat/search") })
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.GitPushCount(2, "origin/feat/search"), tx.GitPull(), tx.GitFetch(), tx.AgoMinutes(12)}
		}},
	{name: "git-branch-new", w: 1440, h: 900,
		model: branchModel(func(d *Diff, _ time.Time) {
			d.AgentHere = true
			d.branch = gitBranchUI{newOpen: true, newRepo: d.Repo, newName: "feat/tag-cloud", newBase: "origin/feat/tag-cloud", newSwitch: true}
		}),
		act: func(tt *ui.Tester) { tt.Advance(time.Second); tt.Frame() },
		want: func(tx locales.Messages) []string {
			return []string{tx.GitBranchNewTitle(), tx.GitBranchTracks("origin/feat/tag-cloud"), tx.GitBranchSwitchAfter(),
				tx.GitBranchAgentHere(), tx.GitBranchCreateAction()}
		}},
	{name: "git-branch-unmerged", w: 1440, h: 900,
		model: branchModel(func(d *Diff, _ time.Time) {
			d.Job = &GitJob{Op: proto.GitRunBranchDelete, State: GitJobFailed, Reason: proto.GitJobUnmerged, Exit: -1,
				Branch: "spike/tags-index", BranchHash: "f0e1d2c3b4a5968778695a4b3c2d1e0f9a8b7c6d"}
		}),
		want: func(tx locales.Messages) []string {
			return []string{tx.GitJobBranchDeleteFailed(), tx.GitJobBranchUnmerged(), tx.GitJobDeleteAnyway()}
		}},
	{name: "git-branch-ask-delete", w: 1440, h: 900,
		model: branchModel(func(d *Diff, _ time.Time) {
			d.branch.askDelete("diff-atlas", d, "spike/tags-index", "f0e1d2c3b4a5968778695a4b3c2d1e0f9a8b7c6d")
		}),
		act: func(tt *ui.Tester) { tt.Advance(time.Second); tt.Frame() },
		want: func(tx locales.Messages) []string {
			return []string{tx.GitAskDeleteTitle("spike/tags-index"), tx.GitAskDeleteAction()}
		}},
	{name: "git-push-auth", w: 1440, h: 900,
		model: branchModel(func(d *Diff, _ time.Time) {
			d.Job = &GitJob{Op: proto.GitRunPush, State: GitJobFailed, Reason: proto.GitJobAuth, Exit: 128, Terminal: true, open: true,
				Push:   &GitPush{Remote: "origin", Branch: "feat/search", Ref: "refs/heads/feat/search"},
				Output: "git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.\n"}
		}),
		want: func(tx locales.Messages) []string {
			return []string{tx.GitJobPushFailed(), tx.GitJobAuth(), tx.GitJobTerminal()}
		}},
	{name: "git-branch-deleted", w: 1440, h: 900,
		model: branchModel(func(d *Diff, _ time.Time) {
			d.Mode = DiffHistory
			d.Job = &GitJob{Op: proto.GitRunBranchDelete, State: GitJobDone, Exit: 0,
				Branch: "spike/tags-index", BranchHash: "f0e1d2c3b4a5968778695a4b3c2d1e0f9a8b7c6d"}
		}),
		want: func(tx locales.Messages) []string {
			return []string{tx.GitJobBranchDeleted("spike/tags-index"), tx.GitJobBranchWas("f0e1d2c")}
		}},
}

func TestGitBranchScreens(t *testing.T) { runScreens(t, gitBranchScreens) }

// gitBranchTest runs the Git tab of branchy, then edit, recording what it
// sends.
func gitBranchTest(t *testing.T, edit func(d *Diff, now time.Time)) (*ui.Tester, *Diff, *[]Action) {
	t.Helper()
	got := &[]Action{}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := branchModel(edit)(t, "en", now)
		m.Do = func(a Action) { *got = append(*got, a) }
		return m
	})
	tt.Frame()
	return tt, m.Right.Tabs[1].Diff, got
}

func gitClick(t *testing.T, tt *ui.Tester, got *[]Action, label string) {
	t.Helper()
	*got = nil
	if err := tt.Click(label); err != nil {
		t.Fatalf("%s: %v in %q", label, err, tt.Texts())
	}
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
}

// rowMenu clicks the menu button on name's row in the open popover: at the
// row's height, under the right end of "New branch…".
func rowMenu(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	tx := locales.In("en")
	r, ok1 := tt.Find(name)
	nb, ok2 := tt.Find(tx.GitBranchNew())
	if !ok1 || !ok2 {
		t.Fatalf("no %q or New branch in %q", name, tt.Texts())
	}
	tt.ClickAt(nb.X+nb.W+6, r.Y+r.H/2)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
}

// The popover's branches: it reads them as it opens; a branch's row
// switches to it, the one checked out does nothing, one checked out in
// another worktree shows that worktree, and a remote-tracking one makes a
// branch tracking it and switches; the menu deletes with the hash shown.
func TestGitBranchActions(t *testing.T) {
	tx := locales.In("en")
	tt, d, got := gitBranchTest(t, nil)
	repo := d.Repo
	open := func() {
		t.Helper()
		gitClick(t, tt, got, tx.DiffWorktreeChoose())
		if !slices.Contains(*got, Action{Kind: DoDiffRefs, Tab: "diff-atlas"}) {
			t.Fatalf("opening did not read the branches: %+v", *got)
		}
	}
	open()
	gitClick(t, tt, got, "fix/login")
	if !slices.Equal(*got, []Action{{Kind: DoGitSwitch, Tab: "diff-atlas", Dir: repo, Name: "fix/login"}}) {
		t.Fatalf("switch: %+v", *got)
	}
	// The rows above fix/login, by its own and the next one's places: the
	// names are in the header and the worktrees too.
	rowAbove := func(n float32) {
		t.Helper()
		a, ok1 := tt.Find("fix/login")
		b, ok2 := tt.Find("release/1.4")
		if !ok1 || !ok2 {
			t.Fatalf("no rows in %q", tt.Texts())
		}
		*got = nil
		tt.ClickAt(a.X+a.W/2, a.Y+a.H/2-n*(b.Y-a.Y))
		tt.Frame()
	}
	open()
	rowAbove(2)
	if len(*got) != 0 {
		t.Fatalf("the branch checked out: %+v", *got)
	}
	open()
	rowAbove(1)
	if !slices.Equal(*got, []Action{{Kind: DoDiffWorktree, Tab: "diff-atlas", Path: "/home/dev/atlas-web"}}) {
		t.Fatalf("a branch in another worktree: %+v", *got)
	}
	open()
	gitClick(t, tt, got, "origin/feat/tag-cloud "+tx.GitBranchRemote())
	want := Action{Kind: DoGitBranchCreate, Tab: "diff-atlas", Dir: repo, Name: "feat/tag-cloud", Base: "origin/feat/tag-cloud", Track: true, On: true}
	if !slices.Equal(*got, []Action{want}) {
		t.Fatalf("a remote-tracking branch: %+v", *got)
	}
	open()
	rowMenu(t, tt, "release/1.4")
	gitClick(t, tt, got, tx.GitBranchDelete())
	if !slices.Equal(*got, []Action{{Kind: DoGitBranchDelete, Tab: "diff-atlas", Dir: repo, Name: "release/1.4", Head: d.Refs.Branches[3].Hash}}) {
		t.Fatalf("delete: %+v", *got)
	}
	// The filter narrows the rows.
	open()
	gitClick(t, tt, got, tx.GitBranchFilter())
	tt.Type("vite")
	tt.Frame()
	if tt.HasText("fix/login") || !tt.HasText("origin/renovate/vite-6") {
		t.Fatalf("filter: %q", tt.Texts())
	}
}

// Where an agent works, a switch and a pull ask first, and Enter in the
// question goes nowhere; while the working tree is in the middle of a
// merge, nothing switches.
func TestGitBranchAgentAndOperation(t *testing.T) {
	tx := locales.In("en")
	tt, d, got := gitBranchTest(t, func(d *Diff, _ time.Time) { d.AgentHere = true; d.Ahead, d.Behind = 0, 3 })
	repo := d.Repo
	gitClick(t, tt, got, tx.DiffWorktreeChoose())
	gitClick(t, tt, got, "fix/login")
	if len(*got) != 0 || !d.branch.askOpen || !tt.HasText(tx.GitAskSwitchTitle("fix/login")) {
		t.Fatalf("switch did not ask: %+v %q", *got, tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(*got) != 0 || d.branch.askOpen {
		t.Fatalf("Enter switched or kept the question: %+v", *got)
	}
	gitClick(t, tt, got, tx.DiffWorktreeChoose())
	gitClick(t, tt, got, "fix/login")
	gitClick(t, tt, got, tx.GitAskSwitchAction())
	if !slices.Equal(*got, []Action{{Kind: DoGitSwitch, Tab: "diff-atlas", Dir: repo, Name: "fix/login"}}) {
		t.Fatalf("confirmed switch: %+v", *got)
	}
	gitClick(t, tt, got, tx.GitBehind(3, "origin/feat/search"))
	gitClick(t, tt, got, tx.GitPullCount(3))
	if len(*got) != 0 || !tt.HasText(tx.GitAskPullTitle(3)) {
		t.Fatalf("pull did not ask: %+v %q", *got, tt.Texts())
	}
	gitClick(t, tt, got, tx.GitAskPullAction())
	if !slices.Equal(*got, []Action{{Kind: DoGitPull, Tab: "diff-atlas", Dir: repo}}) {
		t.Fatalf("confirmed pull: %+v", *got)
	}
	d.Operation = proto.GitOpMerge
	tt.Frame()
	gitClick(t, tt, got, tx.DiffWorktreeChoose())
	if !tt.HasText(tx.GitBranchOperation(tx.GitOpMerge())) {
		t.Fatalf("no word of the merge: %q", tt.Texts())
	}
	_ = tt.Click("fix/login")
	tt.Frame()
	if slices.ContainsFunc(*got, func(a Action) bool { return a.Kind == DoGitSwitch }) || d.branch.askOpen {
		t.Fatalf("switched in a merge: %+v", *got)
	}
}

// The sync menu puts first what there is to do, pushes to the upstream
// or publishes to a remote, and fetches; nothing goes from the button.
func TestGitSyncMenu(t *testing.T) {
	tx := locales.In("en")
	tt, d, got := gitBranchTest(t, nil)
	repo := d.Repo
	gitClick(t, tt, got, tx.GitAhead(2, "origin/feat/search"))
	if len(*got) != 0 {
		t.Fatalf("the button sent: %+v", *got)
	}
	push, ok1 := tt.Find(tx.GitPushCount(2, "origin/feat/search"))
	pull, ok2 := tt.Find(tx.GitPull())
	if !ok1 || !ok2 || push.Y > pull.Y {
		t.Fatalf("push not first: %q", tt.Texts())
	}
	gitClick(t, tt, got, tx.GitPushCount(2, "origin/feat/search"))
	if !slices.Equal(*got, []Action{{Kind: DoGitPush, Tab: "diff-atlas", Dir: repo}}) {
		t.Fatalf("push: %+v", *got)
	}
	gitClick(t, tt, got, tx.GitAhead(2, "origin/feat/search"))
	gitClick(t, tt, got, tx.GitFetch())
	if !slices.Equal(*got, []Action{{Kind: DoGitFetch, Tab: "diff-atlas", Dir: repo}}) {
		t.Fatalf("fetch: %+v", *got)
	}
	// Diverged: neither, only the word.
	d.Behind = 1
	tt.Frame()
	gitClick(t, tt, got, tx.GitAhead(2, "origin/feat/search")+" · "+tx.GitBehind(1, "origin/feat/search"))
	if !tt.HasText(tx.GitSyncDiverged()) || tt.HasText(tx.GitPullCount(1)) {
		t.Fatalf("diverged: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	// No upstream: publish, reading the remotes as it opens.
	d.Upstream, d.Ahead, d.Behind = "", -1, -1
	tt.Frame()
	gitClick(t, tt, got, tx.GitSyncUnpublished())
	if !slices.Equal(*got, []Action{{Kind: DoDiffRefs, Tab: "diff-atlas"}}) {
		t.Fatalf("publish menu did not read the remotes: %+v", *got)
	}
	gitClick(t, tt, got, tx.GitPublishTo("origin"))
	if !slices.Equal(*got, []Action{{Kind: DoGitPush, Tab: "diff-atlas", Dir: repo, Name: "origin"}}) {
		t.Fatalf("publish: %+v", *got)
	}
	// Detached, or on a server whose git does not write: the counts only.
	d.Upstream, d.Ahead, d.Behind = "origin/feat/search", 2, 0
	d.Runs = false
	tt.Frame()
	*got = nil
	_ = tt.Click(tx.GitAhead(2, "origin/feat/search"))
	tt.Frame()
	if tt.HasText(tx.GitFetch()) {
		t.Fatalf("a menu without writes: %q", tt.Texts())
	}
}

// A branch git kept as not merged is deleted anyway only through the
// danger question, at the commit it was asked for at.
func TestGitDeleteAnyway(t *testing.T) {
	tx := locales.In("en")
	const h = "f0e1d2c3b4a5968778695a4b3c2d1e0f9a8b7c6d"
	tt, d, got := gitBranchTest(t, func(d *Diff, _ time.Time) {
		d.Job = &GitJob{Op: proto.GitRunBranchDelete, State: GitJobFailed, Reason: proto.GitJobUnmerged, Exit: -1, Branch: "spike/tags-index", BranchHash: h}
	})
	gitClick(t, tt, got, tx.GitJobDeleteAnyway())
	if len(*got) != 0 || !tt.HasText(tx.GitAskDeleteBody("spike/tags-index", "f0e1d2c")) {
		t.Fatalf("did not ask: %+v %q", *got, tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(*got) != 0 {
		t.Fatalf("Enter deleted: %+v", *got)
	}
	gitClick(t, tt, got, tx.GitJobDeleteAnyway())
	gitClick(t, tt, got, tx.GitAskDeleteAction())
	if !slices.Equal(*got, []Action{{Kind: DoGitBranchDelete, Tab: "diff-atlas", Dir: d.Repo, Name: "spike/tags-index", Head: h, Force: true}}) {
		t.Fatalf("delete anyway: %+v", *got)
	}
}

// The new-branch dialog makes a branch where it is told, tracking a
// remote-tracking start, switching to it unless told not to; a name taken
// or git would not take is not sent.
func TestGitNewBranch(t *testing.T) {
	tx := locales.In("en")
	tt, d, got := gitBranchTest(t, nil)
	gitClick(t, tt, got, tx.DiffWorktreeChoose())
	gitClick(t, tt, got, tx.GitBranchNew())
	tt.Type("fix/login")
	tt.Frame()
	if !tt.HasText(tx.GitBranchNameTaken("fix/login")) {
		t.Fatalf("taken: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(*got) != 0 {
		t.Fatalf("sent a taken name: %+v", *got)
	}
	d.branch.newName, d.branch.newBase = "feat/tag-cloud", "origin/feat/tag-cloud"
	tt.Frame()
	if !tt.HasText(tx.GitBranchTracks("origin/feat/tag-cloud")) {
		t.Fatalf("no upstream word: %q", tt.Texts())
	}
	gitClick(t, tt, got, tx.GitBranchSwitchAfter())
	gitClick(t, tt, got, tx.GitBranchCreateAction())
	want := Action{Kind: DoGitBranchCreate, Tab: "diff-atlas", Dir: d.Repo, Name: "feat/tag-cloud", Base: "origin/feat/tag-cloud", Track: true}
	if !slices.Equal(*got, []Action{want}) {
		t.Fatalf("create: %+v", *got)
	}
}
