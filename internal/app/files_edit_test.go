package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"phroura/internal/ui/view"
)

// editFixture opens the file name of a writeFixture, holding text, as the
// user does, and waits for it.
func editFixture(t *testing.T, text string) (*App, *fakePlatform, *connection, *fileTab, string) {
	t.Helper()
	a, p, c, _, root := writeFixture(t, nil)
	file := filepath.Join(root, "note.txt")
	if err := os.WriteFile(file, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
	tab, err := a.openFileTab("one", file, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	until(t, p.drain, func() bool { return tab.file.State != view.FileLoading })
	return a, p, c, tab, file
}

// typed replaces the tab's text, as typing does.
func typed(tab *fileTab, text string) { tab.file.Code.Buffer.Set(text) }

func saved(t *testing.T, p *fakePlatform, tab *fileTab) {
	t.Helper()
	until(t, p.drain, func() bool { return tab.file.Edit == nil || !tab.file.Edit.Saving })
}

func onDisk(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestFileEditSave edits a text and saves it in place: the file keeps its
// mode and its line endings, the tab is the user's, and its own write is
// not told as a change.
func TestFileEditSave(t *testing.T) {
	a, p, c, tab, file := editFixture(t, "one\r\ntwo\r\n")
	f := tab.file
	if f.ReadOnly != view.FileEditable || f.Edit != nil || !f.CRLF || !f.Code.ReadOnly {
		t.Fatalf("loaded: read-only %d, edit %v, crlf %v", f.ReadOnly, f.Edit, f.CRLF)
	}
	// Saving what is not being edited does nothing.
	a.do(view.Action{Kind: view.DoFileSave, Tab: tab.id})
	a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	if f.Edit == nil || f.Dirty() {
		t.Fatalf("edit %+v, dirty %v", f.Edit, f.Dirty())
	}
	typed(tab, "one\ntwo\nthree\n")
	if !f.Dirty() {
		t.Fatal("typing left it clean")
	}
	a.do(view.Action{Kind: view.DoFileSave, Tab: tab.id})
	if !f.Edit.Saving {
		t.Fatal("not saving")
	}
	// A second save while one runs is dropped.
	a.do(view.Action{Kind: view.DoFileSave, Tab: tab.id})
	saved(t, p, tab)
	if f.Edit == nil || f.Edit.Problem != view.FileSaveOK || f.Dirty() || f.Size != int64(len("one\r\ntwo\r\nthree\r\n")) {
		t.Fatalf("after save: %+v, dirty %v, size %d", f.Edit, f.Dirty(), f.Size)
	}
	if got := onDisk(t, file); got != "one\r\ntwo\r\nthree\r\n" {
		t.Fatalf("on disk %q", got)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// The watch tells of the write: it is the tab's own.
	a.checkFileChange(tab, c, true)
	for range 50 {
		p.drain()
		time.Sleep(time.Millisecond)
	}
	if f.Change != view.FileUnchanged {
		t.Fatalf("own write told as change %d", f.Change)
	}
	// Saving again with nothing typed writes nothing; Done leaves editing.
	a.do(view.Action{Kind: view.DoFileSaveEnd, Tab: tab.id})
	if f.Edit != nil {
		t.Fatal("still editing")
	}
}

// TestFileEditConflict: a file someone else wrote since it was read is not
// written over, until the user says so; one that is gone is not made anew
// until they say so.
func TestFileEditConflict(t *testing.T) {
	a, p, _, tab, file := editFixture(t, "mine\n")
	f := tab.file
	a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	typed(tab, "mine, edited\n")
	if err := os.WriteFile(file, []byte("theirs\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	a.do(view.Action{Kind: view.DoFileSaveClose, Tab: tab.id})
	saved(t, p, tab)
	if a.rightTabs[tab.id] != tab || f.Edit == nil || f.Edit.Problem != view.FileSaveChanged || !f.Dirty() {
		t.Fatalf("conflict: %+v, dirty %v", f.Edit, f.Dirty())
	}
	if got := onDisk(t, file); got != "theirs\n" {
		t.Fatalf("written over: %q", got)
	}
	a.do(view.Action{Kind: view.DoFileSaveOver, Tab: tab.id})
	saved(t, p, tab)
	if f.Edit.Problem != view.FileSaveOK || f.Dirty() || onDisk(t, file) != "mine, edited\n" {
		t.Fatalf("overwrite: %+v, %q", f.Edit, onDisk(t, file))
	}
	// Gone.
	typed(tab, "again\n")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	a.do(view.Action{Kind: view.DoFileSave, Tab: tab.id})
	saved(t, p, tab)
	if f.Edit.Problem != view.FileSaveGone || !f.Dirty() {
		t.Fatalf("gone: %+v", f.Edit)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("made anew unasked")
	}
	a.do(view.Action{Kind: view.DoFileSaveOver, Tab: tab.id})
	saved(t, p, tab)
	if f.Edit.Problem != view.FileSaveOK || onDisk(t, file) != "again\n" {
		t.Fatalf("save anyway: %+v", f.Edit)
	}
	// Saved and closed.
	typed(tab, "last\n")
	a.do(view.Action{Kind: view.DoFileSaveClose, Tab: tab.id})
	until(t, p.drain, func() bool { return a.rightTabs[tab.id] == nil })
	if onDisk(t, file) != "last\n" {
		t.Fatalf("on disk %q", onDisk(t, file))
	}
}

// TestFileEditProblems: no permission and no connection are told, and the
// text typed stays.
func TestFileEditProblems(t *testing.T) {
	a, p, c, tab, file := editFixture(t, "text\n")
	f := tab.file
	a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	typed(tab, "more\n")
	if os.Getuid() != 0 {
		if err := os.Chmod(file, 0o440); err != nil {
			t.Fatal(err)
		}
		a.do(view.Action{Kind: view.DoFileSave, Tab: tab.id})
		saved(t, p, tab)
		if f.Edit.Problem != view.FileSaveDenied || !f.Dirty() {
			t.Fatalf("denied: %+v", f.Edit)
		}
		if err := os.Chmod(file, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	files := c.files
	c.files = nil
	a.do(view.Action{Kind: view.DoFileSave, Tab: tab.id})
	if f.Edit.Saving || f.Edit.Problem != view.FileSaveOffline {
		t.Fatalf("offline: %+v", f.Edit)
	}
	// Reading it again with nothing to read from gives nothing up.
	a.do(view.Action{Kind: view.DoFileReload, Tab: tab.id})
	if f.Edit == nil || !f.Dirty() || f.State != view.FileLoaded {
		t.Fatalf("offline reload lost the text: %+v", f.Edit)
	}
	c.files = files
	a.do(view.Action{Kind: view.DoFileSave, Tab: tab.id})
	saved(t, p, tab)
	if f.Edit.Problem != view.FileSaveOK || onDisk(t, file) != "more\n" {
		t.Fatalf("retry: %+v %q", f.Edit, onDisk(t, file))
	}
}

// TestFileEditableOnlyWhenExact: a text is edited only when it is all
// there and writes back to the bytes read.
func TestFileEditableOnlyWhenExact(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		want view.FileReadOnly
	}{
		"plain":   {"a\nb", view.FileEditable},
		"empty":   {"", view.FileEditable},
		"crlf":    {"a\r\nb\r\n", view.FileEditable},
		"mixed":   {"a\r\nb\n", view.FileReadOnlyExact},
		"hidden":  {"a\u202eb\n", view.FileReadOnlyHidden},
		"latin1":  {"caf\xe9\n", view.FileReadOnlyExact},
		"toolong": {strings.Repeat("0123456789abcde\n", textLimit/16+1), view.FileReadOnlyPart},
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _, tab, _ := editFixture(t, tc.text)
			if tab.file.State != view.FileLoaded {
				t.Skipf("state %d", tab.file.State)
			}
			if tab.file.ReadOnly != tc.want {
				t.Fatalf("read-only %d, want %d", tab.file.ReadOnly, tc.want)
			}
			a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
			if (tab.file.Edit != nil) != (tc.want == view.FileEditable) {
				t.Fatalf("edit %v", tab.file.Edit)
			}
		})
	}
}

// TestFileEditIsTheUsers: what an agent opens leaves a text being edited
// where it is, and no read that the user did not ask for replaces it.
func TestFileEditIsTheUsers(t *testing.T) {
	a, p, c, tab, file := editFixture(t, "one\ntwo\n")
	f := tab.file
	a.rightPane("one").Tabs[0].Pinned = false
	a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	typed(tab, "one\ntwo\nmine\n")
	if got, err := a.openFileTab("one", file, 2, false); err != nil || got != tab || f.Line != 0 || !f.Dirty() {
		t.Fatalf("agent open: %v, line %d", err, f.Line)
	}
	a.readFile(tab, false)
	a.filesRenamed(file, file+".bak")
	if tab.file.Path != file+".bak" || !tab.file.Dirty() || tab.file.Edit == nil || tab.file.State != view.FileLoaded {
		t.Fatalf("after rename: %q, %+v", tab.file.Path, tab.file.Edit)
	}
	a.filesRenamed(file+".bak", file)
	// A change on the server is told; the text stays until the user reloads.
	if err := os.WriteFile(file, []byte("theirs\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	a.checkFileChange(tab, c, true)
	until(t, p.drain, func() bool { return f.Change == view.FileChanged })
	if !f.Dirty() || f.Code.Buffer.String() != "one\ntwo\nmine\n" {
		t.Fatal("the change replaced the text")
	}
	// "Close others" from another tab leaves it.
	other, err := a.openFileTab("one", filepath.Join(filepath.Dir(file), "a.txt"), 0, true)
	if err != nil {
		t.Fatal(err)
	}
	a.do(view.Action{Kind: view.DoCloseOtherTabs, Tab: other.id})
	if a.rightTabs[tab.id] != tab {
		t.Fatal("closing the others closed unsaved text")
	}
	// The user's reload gives it up, and it is still being edited.
	a.do(view.Action{Kind: view.DoFileReload, Tab: tab.id})
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
	if tab.file.Dirty() || tab.file.Edit == nil || tab.file.Code.Buffer.String() != "theirs\n" {
		t.Fatalf("reload: %+v %q", tab.file.Edit, tab.file.Code.Buffer.String())
	}
	// Leaving with changes reads the file again.
	typed(tab, "typed\n")
	a.do(view.Action{Kind: view.DoFileEditEnd, Tab: tab.id})
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
	if tab.file.Edit != nil || tab.file.Code.Buffer.String() != "theirs\n" || onDisk(t, file) != "theirs\n" {
		t.Fatalf("done: %q", tab.file.Code.Buffer.String())
	}
}

// TestUnsavedAsk: what would lose unsaved text asks first, and goes on
// only by the user's answer; a session that ends on its own leaves its
// unsaved files in the Unassigned tab.
func TestUnsavedAsk(t *testing.T) {
	a, p, _, tab, file := editFixture(t, "text\n")
	ran := 0
	if !a.UnsavedAsk(func() { ran++ }) || a.m.Unsaved != nil {
		t.Fatal("asked with nothing unsaved")
	}
	a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	typed(tab, "unsaved\n")
	if a.UnsavedAsk(func() { ran++ }) || a.m.Unsaved == nil || !a.m.Unsaved.Open || len(a.m.Unsaved.Names) != 1 || a.m.Unsaved.Names[0] != "note.txt" {
		t.Fatalf("unsaved %+v", a.m.Unsaved)
	}
	// Cancelled: nothing ran, the text is there. Asked again, and given up.
	a.m.Unsaved.Open = false
	if ran != 0 || !tab.file.Dirty() {
		t.Fatal("ran unasked")
	}
	a.closeSession("one")
	if a.m.Unsaved == nil || !a.m.Unsaved.Open || !tab.file.Dirty() {
		t.Fatal("closing the session did not ask")
	}
	a.m.Unsaved.Open = false
	a.do(view.Action{Kind: view.DoInstallUpdate})
	a.do(view.Action{Kind: view.DoClearUnowned})
	// The session ends on its own: the file waits, unassigned.
	a.clearSessionRightTabs("one")
	if a.rightTabs[tab.id] != tab || tab.owner != unownedOwner || len(a.m.Unowned) != 1 || !tab.file.Dirty() {
		t.Fatalf("kept: owner %q, unowned %d", tab.owner, len(a.m.Unowned))
	}
	a.do(view.Action{Kind: view.DoClearUnowned})
	if a.m.Unsaved == nil || !a.m.Unsaved.Open || a.rightTabs[tab.id] != tab {
		t.Fatal("clearing the unassigned did not ask")
	}
	a.do(view.Action{Kind: view.DoUnsavedDiscard})
	p.drain()
	if a.rightTabs[tab.id] != nil || len(a.m.Unowned) != 0 || onDisk(t, file) != "text\n" {
		t.Fatal("discard did not go on, or wrote")
	}
	// The answer is for one asking only.
	a.do(view.Action{Kind: view.DoUnsavedDiscard})
}

// TestShellUnsavedClose: closing the window, quitting and another host wait
// for the answer about unsaved text.
func TestShellUnsavedClose(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	a, _, _, tab, _ := editFixture(t, "text\n")
	// The shell's window is the fixture's app's.
	a.o.Platform = p
	adopt(s, a)
	s.Model().Settings.CloseAction = view.CloseQuit
	a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	typed(tab, "unsaved\n")
	if s.BeforeClose() || a.m.Unsaved == nil || !a.m.Unsaved.Open {
		t.Fatal("closed over unsaved text")
	}
	a.m.Unsaved.Open = false
	if s.BeforeQuit() || !a.m.Unsaved.Open {
		t.Fatal("quit over unsaved text")
	}
	a.m.Unsaved.Open = false
	s.do(view.Action{Kind: view.DoCloseWindow})
	p.drain()
	if p.closes != 0 || !a.m.Unsaved.Open {
		t.Fatal("the close dialog's choice closed over unsaved text")
	}
	s.do(view.Action{Kind: view.DoUnsavedDiscard})
	p.drain()
	if p.closes != 1 || !s.BeforeClose() || !s.BeforeQuit() {
		t.Fatalf("closes %d after the answer", p.closes)
	}
}

// TestFileEditOnlyFromTheUser keeps saving where the user's actions come in
// (AGENTS.md invariant 4, ADR-0059): nothing else in the app, so nothing
// an agent's request reaches, writes a file's content.
func TestFileEditOnlyFromTheUser(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	// Platform.SaveFile is the local save dialog, not this.
	write := regexp.MustCompile(`\bfiles\.SaveFile\(|fsx\.SaveOptions`)
	entry := regexp.MustCompile(`\b(fileEditAction|fileSave|fileEdit)\(`)
	entries := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if name != "files_edit.go" && write.Match(src) {
			t.Errorf("%s saves a file: only files_edit.go does, from the user's actions", name)
		}
		if name == "files_edit.go" {
			continue
		}
		for _, line := range strings.Split(string(src), "\n") {
			if entry.MatchString(line) {
				entries++
				if name != "app.go" || !strings.Contains(line, "fileEditAction(") {
					t.Errorf("%s reaches editing (%s): only App.do does, by fileEditAction", name, strings.TrimSpace(line))
				}
			}
		}
	}
	if entries != 1 {
		t.Errorf("fileEditAction is called %d times, want once, from App.do", entries)
	}
}
