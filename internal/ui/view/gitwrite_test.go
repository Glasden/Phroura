package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// writable is the search change against HEAD, grouped by the index, on a
// server whose git writes (ADR-0031 stage 2): two files staged, one of
// them changed again since, the page chosen, and a note not yet tracked.
func writable(d *Diff) {
	d.Base, d.Upstream, d.Ahead, d.Behind = "HEAD", "origin/feat/search", 2, 0
	d.Split, d.Write = true, true
	d.Files = []DiffFile{
		{Status: 'A', Path: "src/lib/components/TagFilter.svelte", Added: 73, Staged: true},
		{Status: 'M', Path: "src/lib/search.ts", Added: 12, Removed: 3, Staged: true},
		{Status: 'M', Path: "src/routes/search/+page.svelte", Added: 46, Removed: 12},
		{Status: 'M', Path: "src/lib/search.ts", Added: 2, Removed: 1},
		{Status: '?', Path: "notes/tag-filter.md", Added: 18},
	}
	d.Chosen = 2
	d.Body.Hunks = true
	d.Commit = CommitBox{Message: "搜索页加上按标签过滤", Amendable: true}
}

// failedSign is writable after a commit whose signing asked for a
// passphrase serve cannot type, its output shown.
func failedSign(d *Diff) {
	writable(d)
	d.Job = &GitJob{Op: proto.GitRunCommit, State: GitJobFailed, Reason: proto.GitJobSign, Exit: 128, Terminal: true, open: true,
		Output: "husky - pre-commit hook passed\nerror: gpg failed to sign the data:\n[GNUPG:] KEY_CONSIDERED 6F1E2C4B0A7D93E8 2\n[GNUPG:] PINENTRY_LAUNCHED 4127 curses 1.2.1 - xterm-256color - - 1000/1000 0\ngpg: signing failed: Inappropriate ioctl for device\n[GNUPG:] FAILURE sign 83918950\nfatal: failed to write commit object\n"}
}

// conflicted is a merge stopped on a conflict, an agent at work in the
// worktree.
func conflicted(d *Diff) {
	writable(d)
	d.Operation = "merge"
	d.Files = append([]DiffFile{{Status: 'U', Path: "src/lib/search.ts", Added: 9, Removed: 4}}, d.Files[:1]...)
	d.Files = append(d.Files, DiffFile{Status: 'M', Path: "src/routes/search/+page.svelte", Added: 46, Removed: 12})
	d.Chosen, d.AgentHere = 2, true
}

// hoverUnstaged puts the pointer on the unstaged group's heading, a row
// above the page's: its name is the mode's too in English.
func hoverUnstaged(tt *ui.Tester) bool {
	a, ok1 := tt.Find("TagFilter.svelte")
	b, ok2 := tt.Find("search.ts")
	r, ok3 := tt.Find("+page.svelte")
	if !ok1 || !ok2 || !ok3 {
		return false
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2-(b.Y-a.Y))
	tt.Frame()
	return true
}

var gitWriteScreens = []screen{
	{name: "git-write", w: 1440, h: 900, model: diffEdit(writable),
		// The pointer on the page's row: its buttons in place of its counts.
		act: func(tt *ui.Tester) {
			if r, ok := tt.Find("+page.svelte"); ok {
				tt.Move(r.X+r.W/2, r.Y+r.H/2)
				tt.Frame()
			}
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.GitGroupStaged(), tx.GitGroupUnstaged(), "TagFilter.svelte", tx.GitCommitStaged(2), tx.GitCommitAmend(), tx.GitStage()}
		}},
	{name: "git-write-hunk", w: 1440, h: 900, model: diffEdit(writable),
		// The pointer on the hunk of lines 9 to 11: its bar.
		act: func(tt *ui.Tester) {
			tt.Move(1150, 548)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
		},
		want: func(tx locales.Messages) []string { return []string{tx.GitHunkStage(), tx.GitHunkDiscard()} }},
	{name: "git-write-tree", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := diffEdit(writable)(t, l, now)
			m.Settings.DiffTree = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.GitGroupStaged(), tx.GitGroupUnstaged(), "components", "tag-filter.md"}
		}},
	{name: "git-write-failed", w: 1440, h: 900, model: diffEdit(failedSign),
		want: func(tx locales.Messages) []string {
			return []string{tx.GitJobCommitFailed(), tx.GitJobSign(), tx.GitJobTerminal()}
		}},
	{name: "git-write-discard", w: 1440, h: 900, model: diffEdit(writable),
		act: func(tt *ui.Tester) {
			// The unstaged group's heading shows its buttons for the pointer.
			hoverUnstaged(tt)
			for _, label := range []string{locales.In("en").GitDiscardAll(), locales.In("zh-Hans").GitDiscardAll(), locales.In("en-XA").GitDiscardAll()} {
				if tt.Click(label) == nil {
					break
				}
			}
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.GitDiscardTitle(3), tx.GitDiscardUntracked(1), tx.GitDiscardAction()}
		}},
	{name: "git-write-conflict", w: 1440, h: 900, model: diffEdit(conflicted),
		want: func(tx locales.Messages) []string {
			return []string{tx.GitGroupConflicts(), tx.GitCommitConflicts(1), tx.GitCommitAgent()}
		}},
	{name: "git-write-narrow", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := diffEdit(func(d *Diff) {
				writable(d)
				d.Job = &GitJob{Op: proto.GitRunCommit, State: GitJobDone, Hash: "4f2a9c1e8b7d", Files: 3}
			})(t, l, now)
			m.Panes.Right = 360
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.GitGroupStaged(), tx.GitJobCommitted("4f2a9c1", 3)}
		}},
}

func TestGitWriteScreens(t *testing.T) { runScreens(t, gitWriteScreens) }

// The groups' buttons act on the files as the list shows them at the
// click: a heading's on its group, a row's on its file. A discard asks
// first, and Enter in the dialog keeps the files.
func TestGitWriteButtons(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffEdit(writable)(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	hover := func(s string) {
		t.Helper()
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Frame()
	}
	click := func(label string) {
		t.Helper()
		got = nil
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		tt.Frame()
	}
	files := func(a Action) []string {
		var out []string
		if a.Changes != nil {
			for _, f := range *a.Changes {
				out = append(out, f.Path)
			}
		}
		return out
	}
	// Hidden buttons take no clicks.
	if err := tt.Click(tx.GitUnstageAll()); err == nil && len(got) != 0 {
		t.Fatalf("hidden button clicked: %+v", got)
	}
	hover(tx.GitGroupStaged())
	click(tx.GitUnstageAll())
	if len(got) != 1 || got[0].Kind != DoGitUnstage || !slices.Equal(files(got[0]), []string{"src/lib/components/TagFilter.svelte", "src/lib/search.ts"}) {
		t.Fatalf("unstage all: %+v", got)
	}
	hover("+page.svelte")
	click(tx.GitStage())
	if len(got) != 1 || got[0].Kind != DoGitStage || !slices.Equal(files(got[0]), []string{"src/routes/search/+page.svelte"}) || got[0].Dir != d.Repo {
		t.Fatalf("stage: %+v", got)
	}
	if !hoverUnstaged(tt) {
		t.Fatalf("no rows in %q", tt.Texts())
	}
	click(tx.GitDiscardAll())
	if len(got) != 0 || !d.confirm.open {
		t.Fatalf("discard did not ask: %+v", got)
	}
	tt.Advance(time.Second)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(got) != 0 || d.confirm.open {
		t.Fatalf("Enter discarded or kept the dialog: %+v open=%v", got, d.confirm.open)
	}
	if !hoverUnstaged(tt) {
		t.Fatalf("no rows in %q", tt.Texts())
	}
	click(tx.GitDiscardAll())
	tt.Advance(time.Second)
	tt.Frame()
	click(tx.GitDiscardAction())
	if len(got) != 1 || got[0].Kind != DoGitDiscard || len(files(got[0])) != 3 || got[0].Dir == "" || got[0].Dir != d.Repo {
		t.Fatalf("discard: %+v, tab on %q", got, d.Repo)
	}
	// The tab turns to another worktree while the dialog asks: the files it
	// names are not there, and it goes without a word.
	if !hoverUnstaged(tt) {
		t.Fatalf("no rows in %q", tt.Texts())
	}
	click(tx.GitDiscardAll())
	repo := d.Repo
	d.Repo = "/elsewhere"
	tt.Advance(time.Second)
	tt.Frame()
	if _, ok := tt.Find(tx.GitDiscardAction()); ok || d.confirm.open || len(got) != 0 {
		t.Fatalf("dialog stayed for another worktree: open=%v %+v", d.confirm.open, got)
	}
	d.Repo = repo
	// While a job runs the buttons wait.
	d.Job = &GitJob{Op: proto.GitRunStage, State: GitJobRunning}
	hover("+page.svelte")
	got = nil
	_ = tt.Click(tx.GitStage())
	tt.Frame()
	if len(got) != 0 {
		t.Fatalf("clicked while running: %+v", got)
	}
}

// The commit box commits on its button and on Ctrl+Enter, only with a
// message, never while a conflict is left.
func TestGitWriteCommitBox(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffEdit(writable)(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	if err := tt.Click(tx.GitCommitStaged(2)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0].Kind != DoGitCommit {
		t.Fatalf("button: %+v", got)
	}
	got = nil
	if err := tt.Click(tx.GitCommitMessage()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyEnter)
	tt.Frame()
	if len(got) != 1 || got[0].Kind != DoGitCommit {
		t.Fatalf("Ctrl+Enter: %+v", got)
	}
	got = nil
	d.Commit.Message = " \n"
	tt.Frame()
	_ = tt.Click(tx.GitCommitStaged(2))
	tt.Frame()
	if len(got) != 0 {
		t.Fatalf("empty message committed: %+v", got)
	}
	// Amend turned on asks for the last message; with nothing staged the
	// button says it amends.
	d.Commit.Message = ""
	d.Files = slices.DeleteFunc(d.Files, func(f DiffFile) bool { return f.Staged })
	d.Chosen = 0
	tt.Frame()
	if !tt.HasText(tx.GitCommitAll(3)) {
		t.Fatalf("nothing staged: %q", tt.Texts())
	}
	if err := tt.Click(tx.GitCommitAmend()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !d.Commit.Amend || len(got) != 1 || got[0].Kind != DoGitAmend || !tt.HasText(tx.GitCommitAmend()) {
		t.Fatalf("amend: %v %+v", d.Commit.Amend, got)
	}
}

// The keyboard reaches a row's buttons as it does the pointer: on the row,
// Tab goes to them, and Enter acts on the row's file.
func TestGitWriteKeyboard(t *testing.T) {
	var got []Action
	tt, _, _ := run(t, func(now time.Time) *Model {
		m := diffEdit(writable)(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	tt.Frame()
	if err := tt.Click("src/lib/components/TagFilter.svelte"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// The pointer away: the buttons show for the keyboard alone.
	tt.Move(10, 10)
	tt.Frame()
	got = nil
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !tt.Focused(tx.GitUnstage()) {
		t.Fatalf("Tab from the row did not reach its button: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(got) != 1 || got[0].Kind != DoGitUnstage || got[0].Changes == nil || len(*got[0].Changes) != 1 ||
		(*got[0].Changes)[0].Path != "src/lib/components/TagFilter.svelte" {
		t.Fatalf("Enter on the button: %+v", got)
	}
}

// A hunk's buttons give back the versions of the body they were shown on,
// even when the dialog that asks first stayed open while it was read again,
// and the worktree they were clicked in.
func TestGitWriteHunkVersions(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffEdit(writable)(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	d.Body.OldID, d.Body.NewID = "o1", "n1"
	bar := func() {
		t.Helper()
		tt.Move(1150, 548)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		if _, ok := tt.Find(tx.GitHunkDiscard()); !ok {
			t.Fatalf("no hunk bar in %q", tt.Texts())
		}
	}
	bar()
	if err := tt.Click(tx.GitHunkDiscard()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	d.Body.OldID, d.Body.NewID = "o2", "n2"
	if err := tt.Click(tx.GitDiscardAction()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0].Kind != DoGitHunk || got[0].Hunk == nil || got[0].Hunk.Op != proto.GitRunDiscard ||
		got[0].Hunk.OldID != "o1" || got[0].Hunk.NewID != "n1" || got[0].Dir != d.Repo {
		t.Fatalf("discard hunk: %+v %+v", got, got[0].Hunk)
	}
	got = nil
	bar()
	// The row's hidden button has the same name: the bar's is the one just
	// right of its Discard.
	r, _ := tt.Find(tx.GitHunkDiscard())
	tt.ClickAt(r.X+r.W+20, r.Y+r.H/2)
	tt.Frame()
	if len(got) != 1 || got[0].Hunk == nil || got[0].Hunk.Op != proto.GitRunStage || got[0].Hunk.OldID != "o2" || got[0].Hunk.NewID != "n2" {
		t.Fatalf("stage hunk: %+v", got)
	}
}

// The hunk at the caret takes the bar's actions from the keyboard: Alt+S
// stages it, Alt+D asks to discard it; outside every hunk a key says so.
func TestGitWriteHunkKeys(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffEdit(writable)(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	// The caret on line 10, in the hunk of lines 9 to 11 (git-write-hunk).
	tt.ClickAt(1150, 548)
	tt.Frame()
	got = nil
	tt.Key(ui.Alt, ui.KeyS)
	tt.Frame()
	if len(got) != 1 || got[0].Kind != DoGitHunk || got[0].Hunk == nil || got[0].Hunk.Op != proto.GitRunStage ||
		got[0].Path != "src/routes/search/+page.svelte" || got[0].Dir != d.Repo {
		t.Fatalf("Alt+S: %+v", got)
	}
	got = nil
	tt.Key(ui.Alt, ui.KeyD)
	tt.Frame()
	if len(got) != 0 || !d.confirm.open || d.confirm.hunk == nil {
		t.Fatalf("Alt+D did not ask: %+v", got)
	}
	d.confirm.open = false
	tt.Frame()
	// The caret on line 2, outside every hunk: eight lines of 18 up.
	tt.ClickAt(1150, 548-8*18)
	tt.Frame()
	got = nil
	tt.Key(ui.Alt, ui.KeyS)
	tt.Frame()
	if len(got) != 0 || !slices.Contains(tt.Announcements(), tx.GitHunkNone()) {
		t.Fatalf("outside a hunk: %+v %q", got, tt.Announcements())
	}
}
