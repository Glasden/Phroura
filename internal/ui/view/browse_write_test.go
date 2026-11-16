package view

import (
	"path"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// writeDo answers the browser's write actions as the app does, as far as
// the view shows it: the name's row comes and goes, the dialog opens.
func writeDo(b *Browse, got *[]Action) func(Action) {
	return func(a Action) {
		*got = append(*got, a)
		switch a.Kind {
		case DoBrowseNewFile:
			b.Edit = &BrowseEdit{Kind: BrowseNewFile, Dir: a.Path}
		case DoBrowseNewDir:
			b.Edit = &BrowseEdit{Kind: BrowseNewDir, Dir: a.Path}
		case DoBrowseRename:
			b.Edit = &BrowseEdit{Kind: BrowseRename, Dir: path.Dir(a.Path), Old: path.Base(a.Path), Name: path.Base(a.Path)}
		case DoBrowseEditCancel:
			b.Edit = nil
		case DoBrowseRemoveAsk:
			b.Remove = &BrowseRemove{Open: true, Items: *a.Items}
		case DoBrowseExpand:
			if b.Expanded == nil {
				b.Expanded = map[string]bool{}
			}
			b.Expanded[a.Path] = true
		}
	}
}

// writeRun draws b alone in an island, as a list or a tree, answering its
// write actions.
func writeRun(t *testing.T, b *Browse, tree bool, got *[]Action) *ui.Tester {
	t.Helper()
	var m *Model
	tt := uitest.New(t, en, 560, 760, func(c *ui.Context, tok *theme.Tokens) {
		if m == nil {
			m = sheetModel(t, "en", c.Now(), b)
			m.Settings.BrowseTree = tree
			m.Right.Tabs[0].ID = browseTab
			m.Do = writeDo(b, got)
		}
		browseSheet(c, tok, m)
	})
	tt.Frame()
	return tt
}

func kinds(got []Action) []ActionKind {
	var ks []ActionKind
	for _, a := range got {
		ks = append(ks, a.Kind)
	}
	return ks
}

func count(texts []string, s string) int {
	n := 0
	for _, x := range texts {
		if x == s {
			n++
		}
	}
	return n
}

// TestBrowseWriteMenu checks an entry's menu: a new file or folder goes in
// a folder and beside a file, Rename and Delete name the entry, and a link
// has no permissions to set. One menu opens, not the folder's under it.
func TestBrowseWriteMenu(t *testing.T) {
	tx := locales.In("en")
	for _, tree := range []bool{false, true} {
		var got []Action
		b := rootBrowse(time.Now())
		b.Git = nil
		b.Entries = append(b.Entries, Entry{Name: "zlink", Link: true})
		tt := writeRun(t, b, tree, &got)
		choose := func(name, item string) Action {
			t.Helper()
			got, b.Edit, b.Remove = nil, nil, nil
			if err := tt.RightClick(name); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			// The entry's menu alone, not the folder's as well.
			if n, one := count(tt.Texts(), tx.BrowseNewFile()), count(tt.Texts(), tx.BrowseRename()); n != one || one == 0 {
				t.Fatalf("tree %v: New file %d times, Rename %d, on %s", tree, n, one, name)
			}
			if err := tt.Click(item); err != nil {
				t.Fatalf("%s: %v in %q", item, err, tt.Texts())
			}
			tt.Frame()
			// The first: a name whose folder does not show is left at once.
			if len(got) == 0 {
				t.Fatalf("%s: no action", item)
			}
			a := got[0]
			b.Edit, b.Remove = nil, nil
			tt.Frame()
			return a
		}
		root := "/home/dev/atlas-web"
		if a := choose("README.md", tx.BrowseNewFile()); a.Kind != DoBrowseNewFile || a.Path != root {
			t.Errorf("tree %v: new file beside a file: %+v", tree, a)
		}
		if a := choose("tests", tx.BrowseNewDir()); a.Kind != DoBrowseNewDir || a.Path != root+"/tests" {
			t.Errorf("tree %v: new folder in a folder: %+v", tree, a)
		}
		if a := choose("README.md", tx.BrowseRename()); a.Kind != DoBrowseRename || a.Path != root+"/README.md" {
			t.Errorf("tree %v: rename: %+v", tree, a)
		}
		a := choose("tests", tx.BrowseRemove())
		if a.Kind != DoBrowseRemoveAsk || a.Items == nil || !slices.Equal(*a.Items, []BrowseItem{{Path: root + "/tests", Kind: BrowseItemDir}}) {
			t.Errorf("tree %v: delete: %+v", tree, a)
		}
		a = choose("zlink", tx.BrowseRemove())
		if a.Items == nil || !slices.Equal(*a.Items, []BrowseItem{{Path: root + "/zlink", Kind: BrowseItemLink}}) {
			t.Errorf("tree %v: delete a link: %+v", tree, a)
		}
		if err := tt.RightClick("zlink"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if tt.HasText(tx.BrowsePermissions()) || !tt.HasText(tx.BrowseRename()) {
			t.Errorf("tree %v: a link's menu: %q", tree, tt.Texts())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}
}

// TestBrowseFolderMenu checks the menu of the space under the rows: a new
// file or folder in the folder shown, and from the keyboard a row opens
// its own menu alone.
func TestBrowseFolderMenu(t *testing.T) {
	tx := locales.In("en")
	for _, tree := range []bool{false, true} {
		var got []Action
		b := searchBrowse(time.Now())
		tt := writeRun(t, b, tree, &got)
		tt.RightClickAt(280, 520)
		tt.Frame()
		if !tt.HasText(tx.BrowseNewFile()) || tt.HasText(tx.BrowseRename()) || tt.HasText(tx.MenuCopyFullPath()) {
			t.Fatalf("tree %v: the folder's menu: %q", tree, tt.Texts())
		}
		if err := tt.Click(tx.BrowseNewFile()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a := got[0]; a.Kind != DoBrowseNewFile || a.Path != b.Dir {
			t.Errorf("tree %v: %+v", tree, a)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		tt.Frame()
		if err := tt.Click("+page.svelte"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Key(ui.Shift, ui.KeyF10)
		tt.Frame()
		if n, one := count(tt.Texts(), tx.BrowseNewFile()), count(tt.Texts(), tx.BrowseRename()); n != one || one == 0 {
			t.Errorf("tree %v: Shift+F10 on a row: New file %d times, Rename %d", tree, n, one)
		}
	}
}

// TestBrowseNewButton checks the header's New: a file or a folder in the
// folder shown.
func TestBrowseNewButton(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := searchBrowse(time.Now())
	tt := writeRun(t, b, false, &got)
	if err := tt.Click(tx.BrowseNew()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.BrowseNewDir()); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseNewDir || a.Path != b.Dir || a.Tab != browseTab {
		t.Errorf("%+v", a)
	}
	tt.Frame()
	if !tt.Focused(tx.BrowseEditDirName()) {
		t.Errorf("the new folder's name is not being typed: %q", tt.Texts())
	}
}

// TestBrowseEditTakesTheKeys checks the row of a name being typed, in the
// list and in the tree: it has the focus as it comes from an entry's menu,
// the keys type into it instead of moving the cursor, Enter takes the name
// and Escape leaves it, the focus back on the rows.
func TestBrowseEditTakesTheKeys(t *testing.T) {
	tx := locales.In("en")
	for _, tree := range []bool{false, true} {
		var got []Action
		b := rootBrowse(time.Now())
		b.Git = nil
		tt := writeRun(t, b, tree, &got)
		if err := tt.RightClick("README.md"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(tx.BrowseNewFile()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if b.Edit == nil || !tt.Focused(tx.BrowseEditFileName()) {
			t.Fatalf("tree %v: the name's field has no focus: %+v, %q", tree, b.Edit, tt.Texts())
		}
		cursor := b.Cursor
		got = nil
		tt.Type("notes.md")
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		tt.Key(0, ui.KeyDelete)
		tt.Frame()
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		if b.Edit == nil || b.Edit.Name != "notes.m" || b.Cursor != cursor || len(got) != 0 {
			t.Fatalf("tree %v: typing: %+v, cursor %d (was %d), %v", tree, b.Edit, b.Cursor, cursor, kinds(got))
		}
		// A name refused says why until another is typed.
		b.Edit.Problem = BrowseExists
		tt.Frame()
		if !tt.HasText(tx.BrowseProblemExists()) {
			t.Errorf("tree %v: no problem in %q", tree, tt.Texts())
		}
		tt.Type("d")
		tt.Frame()
		tt.Frame()
		if tt.HasText(tx.BrowseProblemExists()) || b.Edit.Problem != BrowseOK {
			t.Errorf("tree %v: the problem stays for another name", tree)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if a := lastAction(t, got); a.Kind != DoBrowseEditCommit || a.Tab != browseTab || b.Edit.Name != "notes.md" {
			t.Errorf("tree %v: Enter: %+v, %q", tree, a, b.Edit.Name)
		}
		// While the server answers, Enter does not ask again.
		got, b.Edit.Busy = nil, true
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if len(got) != 0 {
			t.Errorf("tree %v: Enter while busy: %v", tree, kinds(got))
		}
		b.Edit.Busy = false
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if a := lastAction(t, got); a.Kind != DoBrowseEditCancel || b.Edit != nil {
			t.Errorf("tree %v: Escape: %+v, %+v", tree, a, b.Edit)
		}
		tt.Frame()
		tt.Frame()
		// The rows have the keys again.
		got = nil
		tt.Key(0, ui.KeyF2)
		tt.Frame()
		if a := lastAction(t, got); a.Kind != DoBrowseRename {
			t.Errorf("tree %v: F2 after Escape: %+v", tree, a)
		}
	}
}

// TestBrowseRenameInPlace checks F2: the cursor's entry gives its row to
// the field, its name in it; a click elsewhere leaves the name alone.
func TestBrowseRenameInPlace(t *testing.T) {
	tx := locales.In("en")
	for _, tree := range []bool{false, true} {
		var got []Action
		b := rootBrowse(time.Now())
		b.Git = nil
		tt := writeRun(t, b, tree, &got)
		if err := tt.Click("README.md"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		got = nil
		tt.Key(0, ui.KeyF2)
		tt.Frame()
		tt.Frame()
		a := lastAction(t, got)
		if a.Kind != DoBrowseRename || a.Path != "/home/dev/atlas-web/README.md" {
			t.Fatalf("tree %v: F2: %+v", tree, a)
		}
		if !tt.Focused(tx.BrowseEditNewName()) || b.Edit.Name != "README.md" {
			t.Fatalf("tree %v: no field on the entry: %q", tree, tt.Texts())
		}
		if n := count(tt.Texts(), "README.md"); n > 1 {
			t.Errorf("tree %v: the entry shows beside its field: %q", tree, tt.Texts())
		}
		got = nil
		if err := tt.Click("package.json"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if b.Edit != nil || !slices.Contains(kinds(got), DoBrowseEditCancel) || slices.Contains(kinds(got), DoBrowseEditCommit) {
			t.Errorf("tree %v: a click elsewhere: %v, %+v", tree, kinds(got), b.Edit)
		}
	}
}

// TestBrowseEditGone leaves the name whose row cannot show: a new entry's in
// a folder that is not open.
func TestBrowseEditGone(t *testing.T) {
	var got []Action
	b := rootBrowse(time.Now())
	b.Edit = &BrowseEdit{Kind: BrowseNewFile, Dir: "/home/dev/atlas-web/static"}
	tt := writeRun(t, b, true, &got)
	tt.Frame()
	if b.Edit != nil || !slices.Contains(kinds(got), DoBrowseEditCancel) {
		t.Errorf("%v, %+v", kinds(got), b.Edit)
	}
}

// TestBrowseTreeEditRows places the name's row: a new entry's first in its
// folder, also an empty one, and a renamed entry's in its place.
func TestBrowseTreeEditRows(t *testing.T) {
	b := treeBrowse(time.Now())
	at := func() (int, browseRow) {
		rows := browseTreeRows(b)
		i := slices.IndexFunc(rows, func(r browseRow) bool { return r.kind == browseRowEdit })
		if i < 0 {
			t.Fatalf("no row for %+v", b.Edit)
		}
		return i, rows[i]
	}
	b.Edit = &BrowseEdit{Kind: BrowseNewFile, Dir: treeRoot}
	if i, r := at(); i != 0 || r.depth != 0 {
		t.Errorf("at the top: row %d depth %d", i, r.depth)
	}
	b.Edit = &BrowseEdit{Kind: BrowseNewDir, Dir: treeRoot + "/src/routes"}
	rows := browseTreeRows(b)
	if i, r := at(); r.depth != 2 || rows[i-1].path != treeRoot+"/src/routes" || rows[r.parent].path != treeRoot+"/src/routes" {
		t.Errorf("in a folder: row %d %+v after %q", i, r, rows[i-1].path)
	}
	b.Edit = &BrowseEdit{Kind: BrowseNewFile, Dir: treeRoot + "/tests"}
	rows = browseTreeRows(b)
	if i, _ := at(); rows[i-1].path != treeRoot+"/tests" || (i+1 < len(rows) && rows[i+1].kind == browseRowEmpty) {
		t.Errorf("in an empty folder: %q", rowNames(rows))
	}
	b.Edit = &BrowseEdit{Kind: BrowseRename, Dir: treeRoot + "/src", Old: "app.css", Name: "app.css"}
	if _, r := at(); r.path != treeRoot+"/src/app.css" || r.depth != 1 {
		t.Errorf("renaming: %+v", r)
	}
	// The hidden entry being renamed stays in sight.
	b.HideHidden = true
	b.Edit = &BrowseEdit{Kind: BrowseRename, Dir: treeRoot, Old: ".gitignore", Name: ".gitignore"}
	if _, r := at(); r.path != treeRoot+"/.gitignore" {
		t.Errorf("renaming a hidden entry: %+v", r)
	}
}

// TestBrowseRemoveDialog checks the dialog before a removal: it names what
// goes, Cancel has the focus so that Enter removes nothing, and only
// Delete sends the removal.
func TestBrowseRemoveDialog(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := rootBrowse(time.Now())
	b.Git = nil
	tt := writeRun(t, b, false, &got)
	if err := tt.Click("node_modules"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got = nil
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseRemoveAsk || len(*a.Items) != 1 || (*a.Items)[0].Kind != BrowseItemDir {
		t.Fatalf("Delete: %+v", a)
	}
	b.Remove.Inside, b.Remove.Counted = 412, true
	tt.Frame()
	tt.Frame()
	for _, s := range []string{tx.BrowseRemoveTitleOne("node_modules"), tx.BrowseRemoveIn("~/atlas-web")} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	for _, want := range []string{tx.BrowseRemoveFolder(), tx.BrowseRemoveInside(412), tx.BrowseRemoveForGood()} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	if !tt.Focused(tx.DialogCancel()) {
		t.Error("Cancel has no focus")
	}
	got = nil
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if b.Remove.Open || len(got) != 0 {
		t.Fatalf("Enter: open %v, %v", b.Remove.Open, kinds(got))
	}
	// Again, and Delete this time.
	b.Remove = &BrowseRemove{Open: true, Items: []BrowseItem{
		{Path: "/home/dev/atlas-web/a", Kind: BrowseItemFile}, {Path: "/home/dev/atlas-web/b", Kind: BrowseItemLink}}}
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.BrowseRemoveTitleMany(2)) || !tt.HasText(tx.BrowseRemoveLink()) || !tt.HasText(tx.BrowseRemoveForGood()) || tt.HasText(tx.BrowseRemoveFolder()) {
		t.Errorf("two entries: %q", tt.Texts())
	}
	if err := tt.Click(tx.BrowseRemove()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseRemove || a.Tab != browseTab || len(got) != 1 {
		t.Errorf("Delete: %v", kinds(got))
	}
}

// TestBrowsePermDialog checks the permissions dialog: the boxes and the
// octal digits follow each other, and Apply sends the bits for the entry.
func TestBrowsePermDialog(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := rootBrowse(time.Now())
	b.Git = nil
	for i := range b.Entries {
		b.Entries[i].Perm = 0o644
	}
	tt := writeRun(t, b, false, &got)
	open := func() {
		t.Helper()
		if err := tt.RightClick("README.md"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(tx.BrowsePermissions()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	open()
	if !tt.HasText(tx.BrowsePermTitle("README.md")) || b.perm.octal != "644" || !tt.Focused(tx.BrowsePermOctal()) {
		t.Fatalf("octal %q, %q", b.perm.octal, tt.Texts())
	}
	if err := tt.Click(tx.BrowsePermBox(tx.BrowsePermOwner(), tx.BrowsePermExec())); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.BrowsePermBox(tx.BrowsePermOther(), tx.BrowsePermRead())); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if b.perm.octal != "740" {
		t.Errorf("after the boxes: %q", b.perm.octal)
	}
	got = nil
	if err := tt.Click(tx.BrowsePermApply()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseChmod || a.Path != "/home/dev/atlas-web/README.md" || a.Perm != 0o740 || b.perm.open {
		t.Errorf("Apply: %+v", a)
	}
	tt.Frame()
	// The digits: not all of them yet cannot be applied; Enter applies.
	open()
	got = nil
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("75")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(got) != 0 || !b.perm.open {
		t.Fatalf("two digits applied: %v", kinds(got))
	}
	tt.Type("5")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseChmod || a.Perm != 0o755 {
		t.Errorf("Enter: %+v", a)
	}
}

// TestBrowseOpLine checks the line of a write: a removal running can be
// stopped, one that failed says what is left and why, until dismissed.
func TestBrowseOpLine(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := rootBrowse(time.Now())
	b.Op = &BrowseOp{Kind: BrowseOpRemove, State: BrowseOpRunning, Name: "node_modules", Count: 1, Entries: 1200}
	tt := writeRun(t, b, false, &got)
	if !tt.HasText(tx.BrowseOpRemoving("node_modules")) || !tt.HasText(tx.BrowseOpRemoved(1200)) {
		t.Fatalf("running: %q", tt.Texts())
	}
	if err := tt.Click(tx.BrowseOpStop()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseOpCancel || a.Tab != browseTab {
		t.Errorf("Stop: %+v", a)
	}
	b.Op = &BrowseOp{Kind: BrowseOpRemove, State: BrowseOpFailed, Count: 3, Failed: 2, FailedWhy: BrowseFailPermission,
		Failures: []string{"/home/dev/atlas-web/tmp/cache/x", "/home/dev/atlas-web/out.log"}}
	tt.Frame()
	for _, s := range []string{tx.BrowseOpRemoveFailedMany(3), tx.BrowseOpRemoveLeft(2) + " · " + tx.BrowseFailPermission(), "/home/dev/atlas-web/out.log"} {
		if !tt.HasText(s) {
			t.Errorf("failed: no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText(tx.BrowseOpStop()) {
		t.Error("a removal that ended can be stopped")
	}
	if err := tt.Click(tx.BrowseOpDismiss()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, got); a.Kind != DoBrowseOpDismiss {
		t.Errorf("Dismiss: %+v", a)
	}
	b.Op = &BrowseOp{Kind: BrowseOpChmod, State: BrowseOpFailed, Name: "deploy.sh", Problem: BrowseDenied}
	tt.Frame()
	if !tt.HasText(tx.BrowseOpChmodFailed("deploy.sh")) || !tt.HasText(tx.BrowseProblemDenied()) {
		t.Errorf("chmod: %q", tt.Texts())
	}
	b.Op = &BrowseOp{Kind: BrowseOpRemove, State: BrowseOpFailed, Name: "tmp", Count: 1, Problem: BrowseNoHelper}
	tt.Frame()
	if !tt.HasText(tx.BrowseProblemNoHelper()) {
		t.Errorf("no helper: %q", tt.Texts())
	}
}
