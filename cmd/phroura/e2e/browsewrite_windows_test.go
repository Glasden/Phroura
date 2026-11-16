package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"phroura/internal/drive"
)

// TestBrowseUpload uploads a file of this computer into a folder of the
// server from the file browser (ADR-0059): chosen in the system's dialog,
// which the header's New menu opens, it arrives whole, and a second one of
// the same name replaces nothing.
func TestBrowseUpload(t *testing.T) {
	w := newBrowseWrites(t)
	local := filepath.Join(t.TempDir(), "b.txt")
	if err := os.WriteFile(local, []byte("from windows\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Click(drive.ByLabel(tx.BrowseNew()).Role("button"))
	item := drive.ByLabel(tx.BrowseUploadHere())
	w.Shown("Upload files, in the menu", item)
	x, y, ok := w.One(item).Center()
	if !ok {
		t.Fatal("the menu's item has no bounds")
	}
	pickFileAt(t, w.terminal, local, x, y)
	// The name is taken: the upload gets a number, the file there stays.
	w.has("the upload beside the file of its name", `[ "$(cat b.txt)" = b ] && [ "$(ls | grep -c '^b-1')" = 1 ]`)
	w.has("its bytes, as they were", `[ "$(od -An -c b-1.txt | tr -d ' \n')" = 'fromwindows\r\n' ]`)
	w.Shown("its row", drive.ByKey("b-1.txt"))
}
