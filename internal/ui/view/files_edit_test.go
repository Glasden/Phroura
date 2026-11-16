package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/ui/locales"
)

// editRun is the window with search.ts open, as edit leaves its file, and
// the actions the view sends.
func editRun(t *testing.T, edit func(f *File)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	got := &[]Action{}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := fileModel(t, "en", now)
		f := m.Right.Tabs[len(m.Right.Tabs)-1].File
		f.Target = false
		if edit != nil {
			edit(f)
		}
		m.Do = func(a Action) { *got = append(*got, a) }
		return m
	})
	tt.Frame()
	return tt, m, got
}

func typeLine(f *File) { f.Code.Buffer.Edit(editor.Edit{Text: "// typed\n"}) }

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

// sent are the kinds of the actions sent for the file's tab since the last
// asking.
func sent(got *[]Action) []ActionKind {
	var out []ActionKind
	for _, a := range *got {
		if a.Tab == "file-search" || a.Kind == DoUnsavedDiscard {
			out = append(out, a.Kind)
		}
	}
	*got = nil
	return out
}

// TestFileEditButton: a text that can be edited has the Edit button, one
// that cannot says why and sends nothing, and what is not a text to edit
// has none (§9.11.3, ADR-0059).
func TestFileEditButton(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := editRun(t, nil)
	f := m.Right.Tabs[len(m.Right.Tabs)-1].File
	if !f.Code.ReadOnly || tt.HasText(tx.FileSave()) {
		t.Fatal("editable before the user asked")
	}
	click(t, tt, tx.FileEdit())
	if k := sent(got); !slices.Equal(k, []ActionKind{DoFileEdit}) {
		t.Fatalf("edit: %v", k)
	}
	for reason, label := range map[FileReadOnly]string{FileReadOnlyPart: tx.FileEditNoLarge(), FileReadOnlyHidden: tx.FileEditNoHidden(),
		FileReadOnlyExact: tx.FileEditNoExact()} {
		f.ReadOnly = reason
		tt.Frame()
		if err := tt.Click(label); err == nil {
			tt.Frame()
		}
		if k := sent(got); len(k) != 0 {
			t.Errorf("read-only %d: sent %v", reason, k)
		}
		if _, ok := tt.Find(label); !ok {
			t.Errorf("read-only %d: no %q", reason, label)
		}
	}
	f.ReadOnly = FileViewOnly
	tt.Frame()
	if _, ok := tt.Find(tx.FileEdit()); ok {
		t.Error("an Edit button on what is not edited here")
	}
}

// TestFileEditing: while editing the text takes typing, Save and Ctrl+S
// send the save only with something to save, and Done asks before losing
// what was typed.
func TestFileEditing(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := editRun(t, func(f *File) { f.Edit = &FileEdit{} })
	f := m.Right.Tabs[len(m.Right.Tabs)-1].File
	if f.Code.ReadOnly || f.Dirty() {
		t.Fatalf("read-only %v, dirty %v", f.Code.ReadOnly, f.Dirty())
	}
	// Nothing typed: nothing to save, by the button or the key.
	if err := tt.Click(tx.FileSave()); err == nil {
		tt.Frame()
	}
	// The caret into the text, above the footer.
	foot, ok := tt.Find(tx.FileFooter("TypeScript", "LF", "1.4 KB"))
	if !ok {
		t.Fatalf("no footer: %q", tt.Texts())
	}
	tt.ClickAt(foot.X+120, foot.Y-240)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyS)
	tt.Frame()
	if k := sent(got); len(k) != 0 {
		t.Fatalf("clean: sent %v", k)
	}
	// Typed in the text.
	tt.Type("x")
	tt.Frame()
	if !f.Dirty() || !tt.HasText(tx.FileUnsaved()) {
		t.Fatalf("typing: dirty %v, %q", f.Dirty(), tt.Texts())
	}
	tt.Key(ui.Ctrl, ui.KeyS)
	tt.Frame()
	if k := sent(got); !slices.Equal(k, []ActionKind{DoFileSave}) {
		t.Fatalf("ctrl+s: %v", k)
	}
	click(t, tt, tx.FileSave())
	if k := sent(got); !slices.Equal(k, []ActionKind{DoFileSave}) {
		t.Fatalf("save: %v", k)
	}
	// Saving: no second save, and no leaving.
	f.Edit.Saving = true
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyS)
	tt.Frame()
	if err := tt.Click(tx.FileEditDone()); err == nil {
		tt.Frame()
	}
	if k := sent(got); len(k) != 0 || !tt.HasText(tx.FileSaving()) || m.Right.leave.open {
		t.Fatalf("saving: sent %v", k)
	}
	f.Edit.Saving = false
	tt.Frame()
	// Done asks: Cancel stays, Don't save leaves, Save saves and leaves.
	click(t, tt, tx.FileEditDone())
	if k := sent(got); len(k) != 0 || !tt.HasText(tx.FileLeaveTitle("search.ts")) {
		t.Fatalf("done: sent %v, %q", k, tt.Texts())
	}
	click(t, tt, tx.DialogCancel())
	tt.Frame()
	if k := sent(got); len(k) != 0 || m.Right.leave.open {
		t.Fatalf("cancel: %v", k)
	}
	click(t, tt, tx.FileEditDone())
	click(t, tt, tx.FileLeaveDiscard())
	if k := sent(got); !slices.Equal(k, []ActionKind{DoFileEditEnd}) {
		t.Fatalf("don't save: %v", k)
	}
	click(t, tt, tx.FileEditDone())
	// Save has the focus: Enter loses nothing.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if k := sent(got); !slices.Equal(k, []ActionKind{DoFileSaveEnd}) {
		t.Fatalf("enter: %v", k)
	}
	// With nothing to lose, Done leaves at once.
	f.MarkSaved()
	tt.Frame()
	click(t, tt, tx.FileEditDone())
	if k := sent(got); !slices.Equal(k, []ActionKind{DoFileEditEnd}) || m.Right.leave.open {
		t.Fatalf("clean done: %v", k)
	}
}

// TestFileCloseAsks: a tab with unsaved text closes only by the user's
// answer; until then it stays.
func TestFileCloseAsks(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := editRun(t, func(f *File) { f.Edit = &FileEdit{}; typeLine(f) })
	n := len(m.Right.Tabs)
	closeTab := func() {
		t.Helper()
		if err := tt.RightClick("search.ts"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		// The center's tabs have "Close tab" buttons too: the keys choose it.
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Frame()
	}
	closeTab()
	if k := sent(got); len(k) != 0 || len(m.Right.Tabs) != n || !tt.HasText(tx.FileLeaveTitle("search.ts")) {
		t.Fatalf("close: sent %v, tabs %d, %q", k, len(m.Right.Tabs), tt.Texts())
	}
	// Save has the focus. (The header's Save lies under the dialog.)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if k := sent(got); !slices.Equal(k, []ActionKind{DoFileSaveClose}) || len(m.Right.Tabs) != n {
		t.Fatalf("save: %v, tabs %d", k, len(m.Right.Tabs))
	}
	closeTab()
	click(t, tt, tx.FileLeaveDiscard())
	if k := sent(got); !slices.Equal(k, []ActionKind{DoCloseTab}) || len(m.Right.Tabs) != n-1 {
		t.Fatalf("don't save: %v, tabs %d", k, len(m.Right.Tabs))
	}
	// The tab gone, the dialog asks about nothing.
	m.Right.askLeave("file-search", leaveClose)
	tt.Frame()
	if m.Right.leave.open {
		t.Fatal("asks about a tab that is gone")
	}
}

// TestFileSaveNotices: each way a save did not happen says so, with what
// can be done; reading the file again asks first.
func TestFileSaveNotices(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := editRun(t, func(f *File) { f.Edit = &FileEdit{}; typeLine(f) })
	f := m.Right.Tabs[len(m.Right.Tabs)-1].File
	for _, tc := range []struct {
		problem FileSaveProblem
		text    string
		button  string
		want    ActionKind
	}{
		{FileSaveChanged, tx.FileSaveChanged(), tx.FileSaveOverwrite(), DoFileSaveOver},
		{FileSaveGone, tx.FileSaveGone(), tx.FileSaveAnyway(), DoFileSaveOver},
		{FileSaveDenied, tx.FileSaveDenied(), "", 0},
		{FileSaveOffline, tx.FileSaveOffline(), tx.FileSaveRetry(), DoFileSave},
		{FileSavePartial, tx.FileSavePartial(), tx.FileSaveRetry(), DoFileSaveOver},
		{FileSaveFailed, tx.FileSaveFailed(), tx.FileSaveRetry(), DoFileSave},
	} {
		f.Edit.Problem = tc.problem
		tt.Frame()
		if !tt.HasText(tc.text) {
			t.Errorf("problem %d: no %q", tc.problem, tc.text)
		}
		if tc.button == "" {
			continue
		}
		click(t, tt, tc.button)
		if k := sent(got); !slices.Equal(k, []ActionKind{tc.want}) {
			t.Errorf("problem %d: %v", tc.problem, k)
		}
	}
	f.Edit.Problem = FileSaveChanged
	tt.Frame()
	click(t, tt, tx.FileReload())
	if k := sent(got); len(k) != 0 || !tt.HasText(tx.FileReloadTitle("search.ts")) {
		t.Fatalf("reload: sent %v", k)
	}
	// Cancel has the focus; the notice's own Reload lies under the dialog.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if k := sent(got); len(k) != 0 || m.Right.leave.open {
		t.Fatalf("enter gave the text up: %v", k)
	}
	click(t, tt, tx.FileReload())
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if k := sent(got); !slices.Equal(k, []ActionKind{DoFileReload}) {
		t.Fatalf("reload confirmed: %v", k)
	}
}

// TestUnsavedDialog: what the app asks before losing unsaved text names
// the files, and only Don't save goes on.
func TestUnsavedDialog(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := editRun(t, func(f *File) { f.Edit = &FileEdit{}; typeLine(f) })
	m.Unsaved = &Unsaved{Open: true, Names: []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt", "f.txt", "seventh.txt", "eighth.txt"}}
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.UnsavedTitle(8)) || !tt.HasText("a.txt") || tt.HasText("seventh.txt") || !tt.HasText(tx.UnsavedMore(2)) {
		t.Fatalf("dialog: %q", tt.Texts())
	}
	// Cancel has the focus: Enter gives nothing up.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if k := sent(got); len(k) != 0 || m.Unsaved.Open {
		t.Fatalf("enter: %v, open %v", k, m.Unsaved.Open)
	}
	m.Unsaved.Open = true
	tt.Frame()
	tt.Frame()
	click(t, tt, tx.UnsavedDiscard())
	if k := sent(got); !slices.Equal(k, []ActionKind{DoUnsavedDiscard}) || m.Unsaved.Open {
		t.Fatalf("discard: %v", k)
	}
}
