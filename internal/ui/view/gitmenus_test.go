package view

import (
	"path"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// menuTest runs model, recording what it sends, and chooses items of the
// menus a secondary click on a row opens.
type menuTest struct {
	t   *testing.T
	tt  *ui.Tester
	m   *Model
	got []Action
}

func newMenuTest(t *testing.T, model func(testing.TB, lang, time.Time) *Model, edit func(m *Model)) *menuTest {
	t.Helper()
	mt := &menuTest{t: t}
	mt.tt, mt.m, _ = run(t, func(now time.Time) *Model {
		m := model(t, "en", now)
		if edit != nil {
			edit(m)
		}
		m.Do = func(a Action) { mt.got = append(mt.got, a) }
		return m
	})
	mt.tt.Frame()
	return mt
}

// open opens row's menu by a secondary click on it.
func (mt *menuTest) open(row string) {
	mt.t.Helper()
	mt.tt.Frame()
	if err := mt.tt.RightClick(row); err != nil {
		mt.t.Fatalf("%s: %v in %q", row, err, mt.tt.Texts())
	}
	mt.tt.Frame()
}

// choose opens row's menu and clicks item in it, and returns what that sent.
func (mt *menuTest) choose(row, item string) []Action {
	mt.t.Helper()
	mt.open(row)
	mt.got = nil
	if err := mt.tt.Click(item); err != nil {
		mt.t.Fatalf("%s: %v in %q", item, err, mt.tt.Texts())
	}
	mt.tt.Frame()
	mt.tt.Advance(time.Second)
	mt.tt.Frame()
	got := mt.got
	mt.got = nil
	return got
}

// chooseKeys opens row's menu and chooses in it by keys, as the rows' own
// buttons of the same names lie under it, and returns what that sent.
func (mt *menuTest) chooseKeys(row string, keys ...ui.Key) []Action {
	mt.t.Helper()
	mt.open(row)
	mt.got = nil
	for _, k := range keys {
		mt.tt.Key(0, k)
		mt.tt.Frame()
	}
	mt.tt.Key(0, ui.KeyEnter)
	mt.tt.Frame()
	mt.tt.Advance(time.Second)
	mt.tt.Frame()
	got := mt.got
	mt.got = nil
	return got
}

// close shuts a menu that shows.
func (mt *menuTest) close() {
	mt.tt.Key(0, ui.KeyEscape)
	mt.tt.Frame()
	mt.tt.Advance(time.Second)
	mt.tt.Frame()
}

// A commit's menu copies its hash, short hash, subject and message, inserts
// its hash, and compares the working tree with it, leaving the history and
// the full window (§9.8). A new branch from it only where the tab runs git.
func TestCommitMenu(t *testing.T) {
	tx := locales.In("en")
	mt := newMenuTest(t, inHistory(false), nil)
	d := mt.m.Right.Tabs[1].Diff
	row, hash := "修复登录页的跳转", fixtureHash("c9")
	for _, tc := range []struct {
		item string
		want Action
	}{
		{tx.CommitCopyHash(), Action{Kind: DoCopyText, Name: hash}},
		{tx.CommitCopyShort(), Action{Kind: DoCopyText, Name: hash[:shortHash]}},
		{tx.CommitCopySubject(), Action{Kind: DoCopyText, Name: row}},
		{tx.CommitCopyMessage(), Action{Kind: DoHistoryCopy, Tab: "diff-atlas", Name: hash}},
		{tx.CommitInsertHash(), Action{Kind: DoInsertCommit, Name: hash}},
	} {
		if got := mt.choose(row, tc.item); !slices.Equal(got, []Action{tc.want}) {
			t.Fatalf("%s: %+v, want %+v", tc.item, got, tc.want)
		}
	}
	if d.Mode != DiffHistory || d.Compare != nil {
		t.Fatalf("a copy changed the view: mode %v, compare %v", d.Mode, d.Compare)
	}
	mt.open(row)
	if mt.tt.HasText(tx.GitBranchNewFrom()) {
		t.Fatal("a new branch is offered where the tab doesn't run git")
	}
	mt.close()

	// Over the full window too, which it leaves for the changes.
	mt.tt.Click(tx.HistoryZoom())
	mt.tt.Frame()
	if mt.m.ZoomedHistory() == "" {
		t.Fatal("the history did not open over the window")
	}
	got := mt.choose(row, tx.CommitCompareFrom())
	want := []Action{{Kind: DoDiffMode, Tab: "diff-atlas"}, {Kind: DoDiffBase, Tab: "diff-atlas", Name: hash}}
	if !slices.Equal(got, want) || d.Mode != DiffChanges || mt.m.ZoomedHistory() != "" {
		t.Fatalf("compare: %+v, mode %v, zoomed %q", got, d.Mode, mt.m.ZoomedHistory())
	}
	// The base shows as the commit's short hash, not 40 digits cut short.
	d.Base = hash
	mt.tt.Frame()
	if !mt.tt.HasText(tx.DiffBase(hash[:shortHash])) {
		t.Fatalf("the base: %q", mt.tt.Texts())
	}
}

// A commit opened from the clean working tree's list is left for the
// changes since it, as History's are.
func TestCommitMenuFromCommit(t *testing.T) {
	tx := locales.In("en")
	mt := newMenuTest(t, inCommit, func(m *Model) { m.Right.Tabs[1].Diff.Mode = DiffChanges })
	d := mt.m.Right.Tabs[1].Diff
	hash := d.Compare.Head
	got := mt.choose(tx.CommitCopyHash(), tx.CommitCompareFrom())
	want := []Action{{Kind: DoCompareClose, Tab: "diff-atlas"}, {Kind: DoDiffBase, Tab: "diff-atlas", Name: hash}}
	if !slices.Equal(got, want) {
		t.Fatalf("compare: %+v, want %+v", got, want)
	}
}

// Where the tab runs git, a new branch from a commit opens the dialog at
// it; not while a write runs.
func TestCommitMenuNewBranch(t *testing.T) {
	tx := locales.In("en")
	mt := newMenuTest(t, inHistory(false), func(m *Model) { m.Right.Tabs[1].Diff.Runs = true })
	d := mt.m.Right.Tabs[1].Diff
	row, hash := "修复登录页的跳转", fixtureHash("c9")
	if got := mt.choose(row, tx.GitBranchNewFrom()); len(got) != 0 || !d.branch.newOpen || d.branch.newBase != hash {
		t.Fatalf("new branch: %+v, open %v at %q", got, d.branch.newOpen, d.branch.newBase)
	}
	d.branch.newOpen = false
	d.Job = &GitJob{Op: proto.GitRunFetch, State: GitJobRunning}
	if got := mt.choose(row, tx.GitBranchNewFrom()); len(got) != 0 || d.branch.newOpen {
		t.Fatalf("a new branch while a write runs: %+v, open %v", got, d.branch.newOpen)
	}
}

// The commit shown: its short hash copies the whole hash and opens the
// commit's menu; the button by the message copies the message, read anew.
func TestCommitViewCopies(t *testing.T) {
	tx := locales.In("en")
	mt := newMenuTest(t, inCommit, nil)
	d := mt.m.Right.Tabs[1].Diff
	hash := d.Compare.Head
	click := func(label string) []Action {
		t.Helper()
		mt.got = nil
		if err := mt.tt.Click(label); err != nil {
			t.Fatalf("%s: %v in %q", label, err, mt.tt.Texts())
		}
		mt.tt.Frame()
		return mt.got
	}
	if got := click(tx.CommitCopyHash()); !slices.Equal(got, []Action{{Kind: DoCopyText, Name: hash}}) {
		t.Fatalf("hash: %+v", got)
	}
	if got := click(tx.CommitCopyMessage()); !slices.Equal(got, []Action{{Kind: DoHistoryCopy, Tab: "diff-atlas", Name: hash}}) {
		t.Fatalf("message: %+v", got)
	}
	if got := mt.choose(tx.CommitCopyHash(), tx.CommitCopyShort()); !slices.Equal(got, []Action{{Kind: DoCopyText, Name: hash[:shortHash]}}) {
		t.Fatalf("the hash's menu: %+v", got)
	}
}

// The insert says where it goes: the Chat's box while the shown session
// shows its Chat, and not while a send is on its way (§9.16).
func TestInsertItemFollowsTheChat(t *testing.T) {
	tx := locales.In("en")
	mt := newMenuTest(t, inHistory(false), func(m *Model) {
		m.Chats = map[string]*ChatPane{m.Shown: {Available: true, On: true, Agent: proto.AgentClaude, Phase: ChatLive}}
	})
	row, hash := "修复登录页的跳转", fixtureHash("c9")
	if got := mt.choose(row, tx.CommitInsertHashChat()); !slices.Equal(got, []Action{{Kind: DoInsertCommit, Name: hash}}) {
		t.Fatalf("insert in Chat: %+v", got)
	}
	mt.m.Chats[mt.m.Shown].Sending = true
	if got := mt.choose(row, tx.CommitInsertHashChat()); len(got) != 0 {
		t.Fatalf("inserted while sending: %+v", got)
	}
	mt.m.Chats[mt.m.Shown].Sending = false
	mt.m.Chats[mt.m.Shown].On = false
	mt.open(row)
	if !mt.tt.HasText(tx.CommitInsertHash()) || mt.tt.HasText(tx.CommitInsertHashChat()) {
		t.Fatalf("the terminal's insert: %q", mt.tt.Texts())
	}
}

// A changed file's menu opens it and its folder, copies and inserts its
// paths, and does what its row's buttons do, the discard asked first; in
// the tree as in the list.
func TestFileMenu(t *testing.T) {
	tx := locales.In("en")
	for _, tree := range []bool{false, true} {
		mt := newMenuTest(t, diffEdit(writable), func(m *Model) { m.Settings.DiffTree = tree })
		d := mt.m.Right.Tabs[1].Diff
		rel := "src/routes/search/+page.svelte"
		full := path.Join(d.Repo, rel)
		project := projectOfRepo(mt.m, worktreeMainPath(d))
		for _, tc := range []struct {
			item string
			want Action
		}{
			{tx.GitFileOpen(), Action{Kind: DoOpenPath, Tab: "diff-atlas", Path: full}},
			{tx.GitFileFolder(), Action{Kind: DoBrowseProject, Project: project, Dir: path.Dir(full)}},
			{tx.MenuCopyRelPath(), Action{Kind: DoCopyText, Name: rel}},
			{tx.MenuCopyFullPath(), Action{Kind: DoCopyText, Name: full}},
			{tx.MenuInsertPath(), Action{Kind: DoInsertPath, Path: full}},
		} {
			if got := mt.choose("+page.svelte", tc.item); !slices.Equal(got, []Action{tc.want}) {
				t.Fatalf("tree %v, %s: %+v, want %+v", tree, tc.item, got, tc.want)
			}
		}
		// Stage, then Discard last: the rows' buttons of those names lie under
		// the menu.
		got := mt.chooseKeys("+page.svelte", ui.KeyEnd, ui.KeyUp)
		if len(got) != 1 || got[0].Kind != DoGitStage || got[0].Dir != d.Repo || got[0].Changes == nil ||
			len(*got[0].Changes) != 1 || (*got[0].Changes)[0].Path != rel {
			t.Fatalf("tree %v, stage: %+v", tree, got)
		}
		if got := mt.chooseKeys("+page.svelte", ui.KeyEnd); len(got) != 0 || !d.confirm.open {
			t.Fatalf("tree %v, discard did not ask: %+v", tree, got)
		}
		d.confirm.open = false
		mt.tt.Frame()
		// A staged file unstages; it has nothing to stage or discard. The
		// rows' own buttons are there, hidden, before and after the menu opens.
		count := func(s string) int {
			n := 0
			for _, x := range mt.tt.Texts() {
				if x == s {
					n++
				}
			}
			return n
		}
		stage, discard, unstage := count(tx.GitStage()), count(tx.GitDiscard()), count(tx.GitUnstage())
		mt.open("TagFilter.svelte")
		if count(tx.GitUnstage()) <= unstage || count(tx.GitStage()) != stage || count(tx.GitDiscard()) != discard {
			t.Fatalf("tree %v, staged: %q", tree, mt.tt.Texts())
		}
		mt.close()
		got = mt.chooseKeys("TagFilter.svelte", ui.KeyEnd)
		if len(got) != 1 || got[0].Kind != DoGitUnstage || got[0].Changes == nil || (*got[0].Changes)[0].Path != "src/lib/components/TagFilter.svelte" {
			t.Fatalf("tree %v, unstage: %+v", tree, got)
		}
		// A deleted file has nothing to open.
		d.Files[4].Status = 'D'
		if got := mt.choose("tag-filter.md", tx.GitFileOpen()); len(got) != 0 {
			t.Fatalf("tree %v, opened a deleted file: %+v", tree, got)
		}
	}
}

// Comparing with a revision, the files are only read: their menu has no
// writes.
func TestFileMenuReadOnly(t *testing.T) {
	tx := locales.In("en")
	mt := newMenuTest(t, diffEdit(writable), func(m *Model) {
		d := m.Right.Tabs[1].Diff
		d.Split, d.Base = false, "main"
	})
	mt.open("+page.svelte")
	if !mt.tt.HasText(tx.MenuCopyRelPath()) || mt.tt.HasText(tx.GitStage()) || mt.tt.HasText(tx.GitDiscard()) {
		t.Fatalf("read-only menu: %q", mt.tt.Texts())
	}
}

// A branch's menu copies its name.
func TestGitBranchCopyName(t *testing.T) {
	tx := locales.In("en")
	tt, _, got := gitBranchTest(t, nil)
	gitClick(t, tt, got, tx.DiffWorktreeChoose())
	rowMenu(t, tt, "release/1.4")
	gitClick(t, tt, got, tx.GitBranchCopyName())
	if !slices.Equal(*got, []Action{{Kind: DoCopyText, Name: "release/1.4"}}) {
		t.Fatalf("copy name: %+v", *got)
	}
}

func TestTakeInserts(t *testing.T) {
	for _, tc := range []struct {
		name, draft string
		caret       int
		inserts     []string
		want        string
		wantCaret   int
	}{
		{"empty", "", 0, []string{"a.go"}, "a.go ", 5},
		{"end", "see", 3, []string{"a.go"}, "see a.go ", 9},
		{"end-space", "see ", 4, []string{"a.go"}, "see a.go ", 9},
		{"middle", "look at please", 7, []string{"a.go"}, "look at a.go please", 12},
		{"word", "ab", 1, []string{"x"}, "a x b", 4},
		{"start", "please", 0, []string{"a.go"}, "a.go please", 5},
		{"two", "", 0, []string{"a", "b"}, "a b ", 4},
		{"wide", "看看", 2, []string{"文件"}, "看看 文件 ", 6},
		{"past-end", "ab", 9, []string{"x"}, "ab x ", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, caret := takeInserts(tc.draft, tc.caret, tc.inserts)
			if got != tc.want || caret != tc.wantCaret {
				t.Fatalf("takeInserts = %q, %d; want %q, %d", got, caret, tc.want, tc.wantCaret)
			}
		})
	}
}

// The Chat's box takes what was inserted at its caret and leaves the caret
// after it; nothing while a send is on its way (§9.16).
func TestChatBoxTakesInserts(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRun(t, chatIdle)
	p := m.Chats[m.Shown]
	if !tt.Focused(tx.ChatComposer()) {
		t.Fatal("the box doesn't have the keyboard")
	}
	tt.Type("look at please")
	tt.Frame()
	for range len(" please") {
		tt.Key(0, ui.KeyLeft)
	}
	tt.Frame()
	if !p.Insert("src/a.go") {
		t.Fatal("the box took nothing")
	}
	tt.Frame()
	tt.Type("!")
	tt.Frame()
	if p.Draft != "look at src/a.go! please" || len(p.Inserts) != 0 {
		t.Fatalf("draft %q, inserts %q", p.Draft, p.Inserts)
	}
	p.Sending = true
	if p.Insert("b.go") || len(p.Inserts) != 0 {
		t.Fatalf("took an insert while sending: %q", p.Inserts)
	}
}
