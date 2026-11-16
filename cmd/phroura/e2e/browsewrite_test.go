package e2e

import (
	"strings"
	"testing"

	"phroura/internal/drive"
)

// browseWrites is a window on the project's folder with what the scenarios
// of the file browser's writes share.
type browseWrites struct {
	*terminal
	t *testing.T
	r *rig
	// dir is the project's folder, as the server spells it.
	dir string
}

// newBrowseWrites makes the project with files to write on, and opens its
// folder: b.txt, c.txt, src/a.txt and docs/x.
func newBrowseWrites(t *testing.T) *browseWrites {
	t.Helper()
	r := newRig(t)
	r.srv.project()
	r.srv.must("cd " + projDir + "; mkdir src docs; echo a > src/a.txt; echo b > b.txt; echo c > c.txt; echo x > docs/x; chmod 644 b.txt")
	dir := strings.TrimSpace(r.srv.must("cd " + projDir + "; pwd"))
	w := r.connect(projSession)
	folder := tabOf("proj")
	w.chosen("the project's folder", folder)
	w.Click(folder)
	w.Shown("a file's row", drive.ByKey("b.txt"))
	return &browseWrites{terminal: w, t: t, r: r, dir: dir}
}

// has waits until test holds in the project's folder on the server.
func (w *browseWrites) has(desc, test string) {
	w.t.Helper()
	w.r.srv.until(desc, func() bool {
		_, code, err := w.r.srv.run("cd " + projDir + " && " + test)
		return err == nil && code == 0
	})
}

// at is the middle of the row of the entry at rel.
func (w *browseWrites) at(rel string) (x, y float64) {
	w.t.Helper()
	x, y, ok := w.One(drive.ByKey(rel)).Center()
	if !ok {
		w.t.Fatalf("the row of %s has no bounds", rel)
	}
	return x, y
}

// menu opens the menu of the entry at rel, as the secondary button does,
// and chooses item. The menu is drawn in the window, not the system's.
func (w *browseWrites) menu(rel, item string) {
	w.t.Helper()
	x, y := w.at(rel)
	w.input(drive.PointerMove(x, y), drive.Event{Type: "click", X: x, Y: y, Button: "right"})
	w.Shown("the menu's "+item, drive.ByLabel(item))
	w.Click(drive.ByLabel(item))
}

// ctrl clicks the row of the entry at rel with Ctrl held.
func (w *browseWrites) ctrl(rel string) {
	w.t.Helper()
	x, y := w.at(rel)
	// The move apart from the click: together the click finds no row.
	w.input(drive.PointerMove(x, y), drive.Click(x, y, "ctrl"))
}

// TestBrowseWrites runs the file browser's writes against a real server
// (ADR-0059, DESIGN §9.11.5): a file made by a name typed in place and
// saved from the editor, a rename, a mode, and with the real helper a copy
// beside the original and a folder removed; several chosen with Ctrl and
// moved to the folder the picker names.
func TestBrowseWrites(t *testing.T) {
	w := newBrowseWrites(t)
	folder := tabOf("proj")

	// A new file: its name typed in the list, then open and being edited.
	w.Click(drive.ByLabel(tx.BrowseNew()).Role("button"))
	w.Click(drive.ByLabel(tx.BrowseNewFile()))
	if err := w.C.Type("notes.md"); err != nil {
		t.Fatal(err)
	}
	w.Key("Enter")
	w.has("the new file", "test -f notes.md && ! test -s notes.md")
	w.chosen("the new file's tab", tabOf("notes.md"))
	save := drive.ByLabel(tx.FileSave()).Role("button")
	w.Shown("Save, the file being edited", save)

	// Typed and saved with Ctrl+S: the server has the text.
	x, y, ok := w.One(save).Center()
	if !ok {
		t.Fatal("Save has no bounds")
	}
	w.ClickAt(x-160, y+120)
	if err := w.C.Type("hello"); err != nil {
		t.Fatal(err)
	}
	w.Key("CmdOrCtrl+S")
	w.has("the text saved", `[ "$(cat notes.md)" = hello ]`)
	// Done is the user's again once the save has ended.
	done := drive.ByLabel(tx.FileEditDone()).Role("button")
	w.WaitFor("the save's end", func(tree *drive.Tree) bool {
		n, err := tree.One(done)
		return err == nil && !n.Has("disabled")
	})
	w.Click(done)
	w.Shown("Edit, the file read again", drive.ByLabel(tx.FileEdit()).Role("button"))

	// A rename in place, from the row's menu.
	w.Click(folder)
	w.Shown("the file's row", drive.ByKey("c.txt"))
	w.menu("c.txt", tx.BrowseRename())
	w.Key("CmdOrCtrl+A")
	if err := w.C.Type("d.txt"); err != nil {
		t.Fatal(err)
	}
	w.Key("Enter")
	w.has("the file renamed", "test -f d.txt && ! test -e c.txt")
	w.Shown("the row renamed", drive.ByKey("d.txt"))

	// Its mode, from the dialog's boxes.
	w.menu("b.txt", tx.BrowsePermissions())
	w.Click(drive.ByLabel(tx.BrowsePermBox(tx.BrowsePermOwner(), tx.BrowsePermExec())))
	w.Click(drive.ByLabel(tx.BrowsePermApply()).Role("button"))
	w.has("the mode", `[ "$(stat -c %a b.txt)" = 744 ]`)

	// A copy beside it, made by the helper: its content and its mode.
	w.menu("b.txt", tx.BrowseDuplicate())
	w.has("the copy", `[ "$(cat b-1.txt)" = b ] && [ "$(stat -c %a b-1.txt)" = 744 ]`)
	w.Shown("the copy's row", drive.ByKey("b-1.txt"))
	w.has("no temporary copy left", `[ -z "$(ls -A | grep phroura-copy)" ]`)

	// Several chosen with Ctrl, and moved to the folder the picker names.
	w.ctrl("b.txt")
	w.ctrl("d.txt")
	move := drive.ByLabel(tx.BrowseMoveTo()).Role("button")
	w.Shown("the selection's bar", move)
	w.Click(move)
	here := drive.ByLabel(tx.BrowseMoveHere()).Role("button")
	w.Shown("the picker, for a move", here)
	w.Key("CmdOrCtrl+A")
	if err := w.C.Type(w.dir + "/src"); err != nil {
		t.Fatal(err)
	}
	w.Click(here)
	w.has("the files moved", "test -f src/b.txt && test -f src/d.txt && ! test -e b.txt && ! test -e d.txt")
	w.Gone("the row of a file moved", drive.ByKey("d.txt"))
	w.Gone("the selection's bar", move)

	// A folder removed with what is in it, by the helper, once confirmed.
	w.menu("docs", tx.BrowseRemove())
	w.Shown("the dialog", drive.ByLabel(tx.DialogCancel()).Role("button"))
	w.has("nothing removed unasked", "test -f docs/x")
	w.Click(drive.ByLabel(tx.BrowseRemove()).Role("button"))
	w.has("the folder removed", "! test -e docs")
	w.Gone("the folder's row", drive.ByKey("docs"))
}
