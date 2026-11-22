package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

func pickedPaths(b *Browse) []string {
	var out []string
	for p := range b.Picked {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// TestPickSelection checks the selection's own rules: Ctrl adds to what the
// cursor chose, Shift takes the rows from the last click, what is no longer
// listed goes, and a folder takes what is in it along.
func TestPickSelection(t *testing.T) {
	rows := []pickedRow{{"/r/d", Entry{Name: "d", Dir: true}}, {"/r/d/x", Entry{Name: "x"}}, {"/r/a", Entry{Name: "a"}},
		{"/r/b", Entry{Name: "b"}}, {"/r/l", Entry{Name: "l", Link: true}}}
	b := &Browse{}
	b.pickToggle(rows, 3, "/r/a")
	if got := pickedPaths(b); !slices.Equal(got, []string{"/r/a", "/r/b"}) {
		t.Fatalf("Ctrl with a cursor: %v", got)
	}
	b.pickToggle(rows, 3, "/r/a")
	b.pickToggle(rows, 9, "")
	if got := pickedPaths(b); !slices.Equal(got, []string{"/r/a"}) || b.several("/r/a") {
		t.Fatalf("taken out: %v", got)
	}
	// From the last click, in either direction; then from the same row again.
	b.pickRange(rows, 0, "")
	if got := pickedPaths(b); !slices.Equal(got, []string{"/r/a", "/r/b", "/r/d", "/r/d/x"}) {
		t.Fatalf("range up: %v", got)
	}
	b.pickRange(rows, 4, "")
	if got := pickedPaths(b); !slices.Equal(got, []string{"/r/b", "/r/l"}) || !b.several("/r/l") || b.several("/r/a") {
		t.Fatalf("range down: %v", got)
	}
	// Without a click before, from the cursor.
	b.ClearPicks()
	b.pickRange(rows, 2, "/r/d")
	if got := pickedPaths(b); !slices.Equal(got, []string{"/r/a", "/r/d", "/r/d/x"}) {
		t.Fatalf("range from the cursor: %v", got)
	}
	items := b.pickItems(rows)
	if !slices.Equal(items, []BrowseItem{{Path: "/r/d", Kind: BrowseItemDir}, {Path: "/r/a", Kind: BrowseItemFile}}) {
		t.Fatalf("items %+v", items)
	}
	b.pickAll(rows)
	if items = b.pickItems(rows); len(b.Picked) != 5 || len(items) != 4 || items[3] != (BrowseItem{Path: "/r/l", Kind: BrowseItemLink}) {
		t.Fatalf("all: %+v", items)
	}
	b.prunePicks(rows[2:4])
	if got := pickedPaths(b); !slices.Equal(got, []string{"/r/a", "/r/b"}) {
		t.Fatalf("pruned: %v", got)
	}
}

// TestBrowsePick selects entries with Ctrl and Shift, the keys and the
// menu, in the list and in the tree, and acts on them from the bar, the
// menu of a selected row and Delete.
func TestBrowsePick(t *testing.T) {
	tx := locales.In("en")
	root := "/home/dev/atlas-web"
	for _, tree := range []bool{false, true} {
		var got []Action
		b := rootBrowse(time.Now())
		b.Git = nil
		tt, m := browseRun(t, b, &got)
		m.Settings.BrowseTree = tree
		tt.Frame()
		click := func(mods ui.Modifiers, name string) {
			t.Helper()
			if err := tt.ClickWith(mods, name); err != nil {
				t.Fatalf("tree %v: %v", tree, err)
			}
			tt.Frame()
			tt.Frame()
		}
		key := func(mods ui.Modifiers, k ui.Key) {
			tt.Key(mods, k)
			tt.Frame()
			tt.Frame()
		}
		click(ui.Ctrl, "README.md")
		if len(got) != 0 || !slices.Equal(pickedPaths(b), []string{root + "/README.md"}) || tt.HasText(tx.BrowsePicked(1)) {
			t.Fatalf("tree %v: Ctrl+click: %v, actions %+v", tree, pickedPaths(b), got)
		}
		click(ui.Ctrl, "tests")
		if len(got) != 0 || len(b.Picked) != 2 || !tt.HasText(tx.BrowsePicked(2)) {
			t.Fatalf("tree %v: two: %v in %q", tree, pickedPaths(b), tt.Texts())
		}
		click(ui.Shift, "vite.config.ts")
		if len(got) != 0 || len(b.Picked) != 8 || !b.Picked[root+"/tests"] || !b.Picked[root+"/package.json"] || b.Picked[root+"/static"] {
			t.Fatalf("tree %v: Shift+click: %v", tree, pickedPaths(b))
		}
		// Delete asks about all of them, as listed; F2 is one entry's.
		key(0, ui.KeyF2)
		if len(got) != 0 {
			t.Fatalf("tree %v: F2 on several: %+v", tree, got)
		}
		key(0, ui.KeyDelete)
		a := lastAction(t, got)
		if a.Kind != DoBrowseRemoveAsk || a.Items == nil || len(*a.Items) != 8 || (*a.Items)[0] != (BrowseItem{Path: root + "/tests", Kind: BrowseItemDir}) {
			t.Fatalf("tree %v: Delete: %+v", tree, a)
		}
		got = nil
		key(0, ui.KeyEscape)
		if len(b.Picked) != 0 || tt.HasText(tx.BrowsePicked(8)) {
			t.Fatalf("tree %v: Esc left %v", tree, pickedPaths(b))
		}
		key(ui.Ctrl, ui.KeyA)
		if len(b.Picked) != 12 {
			t.Fatalf("tree %v: Ctrl+A: %d", tree, len(b.Picked))
		}
		// The menu of a selected row is the selection's.
		if err := tt.RightClick("src"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText(tx.BrowseCopyPaths()) || tt.HasText(tx.BrowseRename()) || tt.HasText(tx.BrowseNewFile()) || len(b.Picked) != 12 {
			t.Fatalf("tree %v: the selection's menu: %q", tree, tt.Texts())
		}
		key(0, ui.KeyDown)
		key(0, ui.KeyEnter)
		d := m.forms.pick.dest
		if a = lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: root}) || !m.forms.pick.open || d == nil || d.copying || d.tab != browseTab || len(d.items) != 12 {
			t.Fatalf("tree %v: Move to: %+v, picker %+v", tree, a, m.forms.pick)
		}
		m.forms.pick, got = dirPick{}, nil
		// The row the menu opened on is the cursor's: Ctrl adds to it. A row
		// outside the selection has its own menu, and the selection goes.
		b.ClearPicks()
		click(ui.Ctrl, "README.md")
		click(ui.Ctrl, "tests")
		if !slices.Equal(pickedPaths(b), []string{root + "/README.md", root + "/src", root + "/tests"}) {
			t.Fatalf("tree %v: Ctrl from the cursor: %v", tree, pickedPaths(b))
		}
		if err := tt.RightClick("static"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if len(b.Picked) != 0 || !tt.HasText(tx.BrowseRename()) || !tt.HasText(tx.BrowseDuplicate()) || tt.HasText(tx.BrowseCopyPaths()) {
			t.Fatalf("tree %v: a row's own menu: %v, %q", tree, pickedPaths(b), tt.Texts())
		}
		key(0, ui.KeyEscape)
		// The bar.
		click(ui.Ctrl, "README.md")
		click(ui.Ctrl, "tests")
		if err := tt.Click(tx.BrowseCopyTo()); err != nil {
			t.Fatalf("tree %v: %v in %q", tree, err, tt.Texts())
		}
		tt.Frame()
		if d = m.forms.pick.dest; d == nil || !d.copying || !slices.Equal(d.items, []BrowseItem{
			{Path: root + "/static", Kind: BrowseItemDir}, {Path: root + "/tests", Kind: BrowseItemDir}, {Path: root + "/README.md", Kind: BrowseItemFile}}) {
			t.Fatalf("tree %v: Copy to: %+v", tree, d)
		}
		m.forms.pick, got = dirPick{}, nil
		if err := tt.Click(tx.BrowsePickClear()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if len(b.Picked) != 0 || tt.HasText(tx.BrowsePicked(3)) {
			t.Fatalf("tree %v: cleared: %v", tree, pickedPaths(b))
		}
		// The arrows alone choose one row; with Shift they extend.
		click(ui.Ctrl, "README.md")
		click(ui.Ctrl, "static")
		if len(b.Picked) < 2 {
			t.Fatalf("tree %v: %v", tree, pickedPaths(b))
		}
		key(0, ui.KeyDown)
		if len(b.Picked) != 0 {
			t.Fatalf("tree %v: an arrow kept %v", tree, pickedPaths(b))
		}
		click(ui.Ctrl, "README.md")
		key(ui.Shift, ui.KeyDown)
		key(ui.Shift, ui.KeyDown)
		if !slices.Equal(pickedPaths(b), []string{root + "/README.md", root + "/svelte.config.js", root + "/tsconfig.json"}) {
			t.Fatalf("tree %v: Shift+Down: %v", tree, pickedPaths(b))
		}
		key(ui.Shift, ui.KeyUp)
		if len(b.Picked) != 2 {
			t.Fatalf("tree %v: Shift+Up: %v", tree, pickedPaths(b))
		}
		// Ctrl+V pastes the files copied on this computer into the folder.
		got = nil
		key(ui.Ctrl, ui.KeyV)
		if a = lastAction(t, got); a != (Action{Kind: DoBrowsePaste, Tab: browseTab, Path: root}) {
			t.Fatalf("tree %v: Ctrl+V: %+v", tree, a)
		}
		// What is no longer listed is not selected.
		b.ClearPicks()
		click(ui.Ctrl, "README.md")
		click(ui.Ctrl, "tests")
		b.Entries = slices.DeleteFunc(b.Entries, func(e Entry) bool { return e.Name == "tests" })
		tt.Frame()
		if b.Picked[root+"/tests"] || !b.Picked[root+"/README.md"] {
			t.Fatalf("tree %v: gone entry kept: %v", tree, pickedPaths(b))
		}
	}
}

// TestBrowseDrop checks where files dragged from this computer go: into the
// folder whose row they are dropped on, else into the folder shown.
func TestBrowseDrop(t *testing.T) {
	tx := locales.In("en")
	root := "/home/dev/atlas-web"
	for _, tree := range []bool{false, true} {
		var got []Action
		b := rootBrowse(time.Now())
		tt, m := browseRun(t, b, &got)
		m.Settings.BrowseTree = tree
		tt.Frame()
		drop := func(on string) Action {
			t.Helper()
			r, ok := tt.Find(on)
			if !ok {
				t.Fatalf("tree %v: no %q", tree, on)
			}
			got = nil
			if !tt.DropFiles(r.X+r.W/2, r.Y+r.H/2, `C:\a b\one.png`, `C:\two.txt`) {
				t.Fatalf("tree %v: nothing took the drop on %q", tree, on)
			}
			tt.Frame()
			if len(got) != 1 || got[0].Files == nil || !slices.Equal(*got[0].Files, []string{`C:\a b\one.png`, `C:\two.txt`}) {
				t.Fatalf("tree %v: drop on %q: %+v", tree, on, got)
			}
			return got[0]
		}
		if a := drop("tests"); a.Kind != DoBrowseDropFiles || a.Tab != browseTab || a.Path != root+"/tests" {
			t.Errorf("tree %v: on a folder: %+v", tree, a)
		}
		if a := drop("README.md"); a.Kind != DoBrowseDropFiles || a.Path != root {
			t.Errorf("tree %v: on a file: %+v", tree, a)
		}
		b.Entries, b.Total = nil, 0
		tt.Frame()
		if a := drop(tx.BrowseEmpty()); a.Path != root {
			t.Errorf("tree %v: in an empty folder: %+v", tree, a)
		}
	}
}

// TestBrowsePickDest checks the folder picker as it chooses where entries
// go: its title and button say what it does, entries are not moved to
// where they are, and the folder chosen goes with them.
func TestBrowsePickDest(t *testing.T) {
	tx := locales.In("en")
	root := "/home/dev/atlas-web"
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := browseModel(t, "en", now, rootBrowse(now))
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	items := []BrowseItem{{Path: root + "/tests", Kind: BrowseItemDir}, {Path: root + "/README.md", Kind: BrowseItemFile}}
	open := func(copying bool) {
		t.Helper()
		got = nil
		m.askDest(browseTab, copying, items, root)
		if a := lastAction(t, got); a != (Action{Kind: DoPickerGo, Path: root}) {
			t.Fatalf("opening: %+v", a)
		}
		m.Picker = &DirPicker{Home: "/home/dev"}
		listPicker(tt, m, root, "src", "static", "tests")
		got = nil
	}
	m.askDest(browseTab, false, nil, root)
	if m.forms.pick.open {
		t.Fatal("a picker for nothing")
	}
	open(false)
	if !tt.HasText(tx.BrowseMoveTitle(2)) || !tt.HasText(tx.BrowseMoveHere()) || tt.HasText(tx.PickerHere()) || tt.HasText(tx.PickerTitle()) {
		t.Fatalf("moving: %q", tt.Texts())
	}
	// Where they are: nothing to move.
	_ = tt.Click(tx.BrowseMoveHere())
	tt.Frame()
	if len(got) != 0 || !m.forms.pick.open {
		t.Fatalf("moved to where they are: %+v", got)
	}
	// A folder that is not there is not made to move into (§9.13).
	m.Picker.Dir, m.Picker.State, m.Picker.Dirs = root+"/nope", BrowseNotFound, nil
	tt.Frame()
	tt.Frame()
	_ = tt.Click(tx.BrowseMoveHere())
	tt.Frame()
	tt.Frame()
	if len(got) != 0 || !m.forms.pick.open || tt.HasText(tx.PickerMissing()) || tt.HasText(tx.PickerCreateTitle("nope")) {
		t.Fatalf("missing destination: %+v, %q", got, tt.Texts())
	}
	listPicker(tt, m, root+"/src", "lib", "routes")
	if err := tt.Click(tx.BrowseMoveHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	a := lastAction(t, got)
	if a.Kind != DoBrowseMove || a.Tab != browseTab || a.Path != root+"/src" || a.Items == nil || !slices.Equal(*a.Items, items) {
		t.Fatalf("Move here: %+v", a)
	}
	// It closes, and opens nothing it did not come from.
	if m.forms.pick.open || m.dialogOpen() || tt.HasText(tx.NewSessionRun()) || tt.HasText(tx.ProjectsWithSessions()) {
		t.Fatalf("after: %+v, %q", m.forms.pick, tt.Texts())
	}
	// A copy may go beside the originals.
	open(true)
	if !tt.HasText(tx.BrowseCopyTitle(2)) || tt.HasText(tx.BrowseMoveHere()) {
		t.Fatalf("copying: %q", tt.Texts())
	}
	if err := tt.Click(tx.BrowseCopyHere()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a = lastAction(t, got); a.Kind != DoBrowseCopy || a.Path != root || a.Items == nil || len(*a.Items) != 2 {
		t.Fatalf("Copy here: %+v", a)
	}
	// Closed without choosing, it sends nothing.
	open(false)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	for _, a := range got {
		if a.Kind == DoBrowseMove || a.Kind == DoBrowseCopy {
			t.Fatalf("given up, yet: %+v", a)
		}
	}
	if m.forms.pick.open || tt.HasText(tx.NewSessionRun()) {
		t.Fatalf("given up: %+v", m.forms.pick)
	}
}

// TestBrowseOpLineBatch checks what the line under the list says of a move,
// a copy and an upload.
func TestBrowseOpLineBatch(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	b := rootBrowse(time.Now())
	tt := writeRun(t, b, false, &got)
	for name, c := range map[string]struct {
		op   BrowseOp
		want []string
		stop bool
	}{
		"moving":         {BrowseOp{Kind: BrowseOpMove, State: BrowseOpRunning, Count: 3}, []string{tx.BrowseOpMovingMany(3)}, true},
		"move failed":    {BrowseOp{Kind: BrowseOpMove, State: BrowseOpFailed, Name: "x", Count: 1, Failed: 1, FailedWhy: BrowseFailExists, Failures: []string{"x"}}, []string{tx.BrowseOpMoveFailed("x"), tx.BrowseOpMoveLeft(1) + " · " + tx.BrowseFailExists()}, false},
		"move cross":     {BrowseOp{Kind: BrowseOpMove, State: BrowseOpFailed, Count: 2, Failed: 2, FailedWhy: BrowseFailCross}, []string{tx.BrowseOpMoveFailedMany(2), tx.BrowseFailCross()}, false},
		"move canceled":  {BrowseOp{Kind: BrowseOpMove, State: BrowseOpCanceled, Count: 2}, []string{tx.BrowseOpMoveCanceled()}, false},
		"copying":        {BrowseOp{Kind: BrowseOpCopy, State: BrowseOpRunning, Name: "node_modules", Count: 1, Entries: 1200, Bytes: 5 << 20}, []string{tx.BrowseOpCopying("node_modules"), tx.BrowseOpCopied(1200, size("en", 5<<20))}, true},
		"copy skipped":   {BrowseOp{Kind: BrowseOpCopy, State: BrowseOpNoted, Count: 1, Skipped: 2}, []string{tx.BrowseOpCopySkipped(2)}, false},
		"copy failed":    {BrowseOp{Kind: BrowseOpCopy, State: BrowseOpFailed, Count: 4, Failed: 3, FailedWhy: BrowseFailMixed}, []string{tx.BrowseOpCopyFailedMany(4), tx.BrowseOpCopyLeft(3)}, false},
		"copy no space":  {BrowseOp{Kind: BrowseOpCopy, State: BrowseOpFailed, Name: "big", Count: 1, Failed: 1, FailedWhy: BrowseFailSpace}, []string{tx.BrowseOpCopyFailed("big"), tx.BrowseFailSpace()}, false},
		"copy no helper": {BrowseOp{Kind: BrowseOpCopy, State: BrowseOpFailed, Name: "a", Count: 1, Problem: BrowseNoHelper}, []string{tx.BrowseProblemNoHelperCopy()}, false},
		"copy lost":      {BrowseOp{Kind: BrowseOpCopy, State: BrowseOpFailed, Count: 2, Problem: BrowseLost}, []string{tx.BrowseProblemLostCopy()}, false},
		"uploading":      {BrowseOp{Kind: BrowseOpUpload, State: BrowseOpRunning, Count: 2, Bytes: 1 << 20, Total: 8 << 20}, []string{tx.BrowseOpUploadingMany(2), tx.BrowseOpUploadProgress(size("en", 1<<20), size("en", 8<<20))}, true},
		"upload failed":  {BrowseOp{Kind: BrowseOpUpload, State: BrowseOpFailed, Name: "a.png", Count: 1, Problem: BrowseLocalRead}, []string{tx.BrowseOpUploadFailed("a.png"), tx.BrowseProblemLocalRead() + " " + tx.BrowseOpUploadNothing()}, false},
		"upload folder":  {BrowseOp{Kind: BrowseOpUpload, State: BrowseOpFailed, Count: 2, Problem: BrowseLocalFolder}, []string{tx.BrowseOpUploadFailedMany(2), tx.NoticeUploadFolder() + " " + tx.BrowseOpUploadNothing()}, false},
		"upload stopped": {BrowseOp{Kind: BrowseOpUpload, State: BrowseOpCanceled, Count: 2}, []string{tx.BrowseOpUploadCanceled(), tx.BrowseOpUploadNothing()}, false},
	} {
		op := c.op
		b.Op = &op
		tt.Frame()
		tt.Frame()
		for _, s := range c.want {
			if !tt.HasText(s) {
				t.Errorf("%s: no %q in %q", name, s, tt.Texts())
			}
		}
		if tt.HasText(tx.BrowseOpStop()) != c.stop || tt.HasText(tx.BrowseOpDismiss()) == c.stop {
			t.Errorf("%s: Stop shown %v", name, !c.stop)
		}
	}
}
