package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func batchItems(root string, rel ...string) *[]view.BrowseItem {
	var items []view.BrowseItem
	for _, r := range rel {
		kind := view.BrowseItemFile
		if fi, err := os.Lstat(filepath.Join(root, r)); err == nil && fi.IsDir() {
			kind = view.BrowseItemDir
		}
		items = append(items, view.BrowseItem{Path: filepath.Join(root, r), Kind: kind})
	}
	return &items
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// TestBrowseMove moves entries into a folder by renaming: nothing is
// replaced, a folder does not go into itself, what cannot be moved stays and
// is told, and a file open in a tab follows.
func TestBrowseMove(t *testing.T) {
	a, p, _, tab, root := writeFixture(t, nil)
	b := tab.browse
	file, err := a.openFileTab("one", filepath.Join(root, "a.txt"), 0, true)
	if err != nil {
		t.Fatal(err)
	}
	until(t, p.drain, func() bool { return file.file.State != view.FileLoading })
	b.Picked = map[string]bool{filepath.Join(root, "a.txt"): true, filepath.Join(root, "b.txt"): true}
	move := func(dest string, rel ...string) {
		t.Helper()
		a.do(view.Action{Kind: view.DoBrowseMove, Tab: tab.id, Items: batchItems(root, rel...), Path: filepath.Join(root, dest)})
		until(t, p.drain, func() bool { return b.Op == nil || b.Op.State != view.BrowseOpRunning })
	}
	move("sub", "a.txt", "b.txt")
	if b.Op != nil || !exists(filepath.Join(root, "sub/a.txt")) || !exists(filepath.Join(root, "sub/b.txt")) || exists(filepath.Join(root, "a.txt")) {
		t.Fatalf("moved: op %+v", b.Op)
	}
	if len(b.Picked) != 0 || file.file.Path != filepath.Join(root, "sub/a.txt") || tab.write.stop != nil {
		t.Fatalf("after: picked %v, tab at %q", b.Picked, file.file.Path)
	}
	until(t, p.drain, func() bool { return !slices.Contains(names(b.Entries), "a.txt") })
	// To where they are: nothing to do, and nothing said.
	move("sub", "sub/a.txt")
	if b.Op != nil {
		t.Fatalf("a move to the same folder: %+v", b.Op)
	}
	// A name taken stays where it was; so does a folder asked into itself.
	if err := os.WriteFile(filepath.Join(root, "x"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	move("sub", "x")
	op := b.Op
	if op == nil || op.Kind != view.BrowseOpMove || op.State != view.BrowseOpFailed || op.Failed != 1 || op.FailedWhy != view.BrowseFailExists ||
		op.Name != "x" || !slices.Equal(op.Failures, []string{"x"}) {
		t.Fatalf("taken: %+v", op)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "sub/x")); string(got) != "sub/x" || !exists(filepath.Join(root, "x")) {
		t.Fatalf("the taken name was replaced: %q", got)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	if err := os.Mkdir(filepath.Join(root, "sub/deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	move("sub/deep", "sub", "x")
	if op = b.Op; op == nil || op.Failed != 1 || op.FailedWhy != view.BrowseFailInside || !exists(filepath.Join(root, "sub/deep/x")) || !exists(filepath.Join(root, "sub/y")) {
		t.Fatalf("into itself: %+v", op)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	// Several reasons are not named as one; one that is gone is told so.
	if err := os.WriteFile(filepath.Join(root, "y"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	gone := view.BrowseItem{Path: filepath.Join(root, "nothing"), Kind: view.BrowseItemFile}
	items := append(*batchItems(root, "y"), gone)
	a.do(view.Action{Kind: view.DoBrowseMove, Tab: tab.id, Items: &items, Path: filepath.Join(root, "sub")})
	until(t, p.drain, func() bool { return b.Op != nil && b.Op.State != view.BrowseOpRunning })
	if op = b.Op; op.Failed != 2 || op.FailedWhy != view.BrowseFailMixed || op.Count != 2 || op.Name != "" {
		t.Fatalf("mixed: %+v", op)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	// Paths that are not the browser's own are not taken.
	for _, bad := range []view.Action{
		{Kind: view.DoBrowseMove, Tab: tab.id, Items: &[]view.BrowseItem{{Path: "y"}}, Path: filepath.Join(root, "sub")},
		{Kind: view.DoBrowseMove, Tab: tab.id, Items: &[]view.BrowseItem{{Path: "/"}}, Path: filepath.Join(root, "sub")},
		{Kind: view.DoBrowseMove, Tab: tab.id, Items: &[]view.BrowseItem{{Path: root + "/sub/../y"}}, Path: filepath.Join(root, "sub")},
		{Kind: view.DoBrowseMove, Tab: tab.id, Items: batchItems(root, "y"), Path: "sub"},
		{Kind: view.DoBrowseMove, Tab: tab.id, Path: filepath.Join(root, "sub")},
	} {
		a.do(bad)
		p.drain()
		if b.Op != nil || !exists(filepath.Join(root, "y")) {
			t.Fatalf("%+v was taken: %+v", bad, b.Op)
		}
	}
}

// TestBrowseCopyJob copies as a job of serve's: into the folder chosen,
// with a numbered name only beside the originals; its progress, what it
// made, what it skipped and why it left entries are told.
func TestBrowseCopyJob(t *testing.T) {
	f := &diffServe{fsJobs: make(chan proto.FSJob, 8)}
	job := "fj_1"
	var runErr error
	f.fsRun = func(proto.FSRunParams) (proto.FSRunResult, error) { return proto.FSRunResult{Job: job}, runErr }
	a, p, _, tab, root := writeFixture(t, f)
	b := tab.browse
	last := func() proto.FSRunParams {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.fsRuns) == 0 {
			return proto.FSRunParams{}
		}
		return f.fsRuns[len(f.fsRuns)-1]
	}
	started := func(id string) {
		t.Helper()
		until(t, p.drain, func() bool { return tab.write.job == id })
	}
	b.Picked = map[string]bool{filepath.Join(root, "a.txt"): true}
	a.do(view.Action{Kind: view.DoBrowseCopy, Tab: tab.id, Items: batchItems(root, "a.txt", "sub"), Path: filepath.Join(root, "sub")})
	op := b.Op
	if op == nil || op.Kind != view.BrowseOpCopy || op.State != view.BrowseOpRunning || op.Count != 2 || len(b.Picked) != 0 {
		t.Fatalf("op %+v", op)
	}
	started("fj_1")
	if got := last(); got.Op != proto.FSRunCopy || got.To != filepath.Join(root, "sub") || got.Suffix || !slices.Equal(got.Items, []proto.FSItem{
		{Path: filepath.Join(root, "a.txt"), Kind: proto.FSKindFile}, {Path: filepath.Join(root, "sub"), Kind: proto.FSKindDir}}) {
		t.Fatalf("run %+v", got)
	}
	f.fsJobs <- proto.FSJob{Job: "fj_1", Op: proto.FSRunCopy, State: proto.FSJobRunning, Entries: 3, Bytes: 4096}
	until(t, p.drain, func() bool { return op.Bytes == 4096 && op.Entries == 3 })
	f.fsJobs <- proto.FSJob{Job: "fj_1", Op: proto.FSRunCopy, State: proto.FSJobFailed, Entries: 1, Bytes: 5000, Failed: 1,
		Made:     []string{filepath.Join(root, "sub/a.txt")},
		Failures: []proto.FSFailure{{Path: filepath.Join(root, "sub"), Reason: proto.FSFailInside}}}
	until(t, p.drain, func() bool { return op.State == view.BrowseOpFailed })
	if op.FailedWhy != view.BrowseFailInside || op.Failed != 1 || b.TreeSelect != filepath.Join(root, "sub/a.txt") && b.TreeCursor != filepath.Join(root, "sub/a.txt") {
		t.Fatalf("failed %+v, select %q", op, b.TreeSelect)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	// A copy beside the original takes a numbered name, as does a copy to
	// the folder its entries are all in.
	job = "fj_2"
	a.do(view.Action{Kind: view.DoBrowseDuplicate, Tab: tab.id, Items: batchItems(root, "sub")})
	started("fj_2")
	if got := last(); got.To != root || !got.Suffix || len(got.Items) != 1 || got.Items[0].Kind != proto.FSKindDir {
		t.Fatalf("duplicate %+v", got)
	}
	// What it skipped is told after it ended well.
	f.fsJobs <- proto.FSJob{Job: "fj_2", Op: proto.FSRunCopy, State: proto.FSJobDone, Entries: 3, Skipped: 2, Made: []string{filepath.Join(root, "sub-1")}}
	until(t, p.drain, func() bool { return b.Op != nil && b.Op.State == view.BrowseOpNoted })
	if b.Op.Skipped != 2 || b.Op.Kind != view.BrowseOpCopy {
		t.Fatalf("noted %+v", b.Op)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	if b.Op != nil {
		t.Fatal("the note stayed")
	}
	job = "fj_3"
	a.do(view.Action{Kind: view.DoBrowseCopy, Tab: tab.id, Items: batchItems(root, "a.txt", "b.txt"), Path: root})
	started("fj_3")
	if got := last(); !got.Suffix || got.To != root {
		t.Fatalf("beside %+v", got)
	}
	f.fsJobs <- proto.FSJob{Job: "fj_3", Op: proto.FSRunCopy, State: proto.FSJobDone, Entries: 2}
	until(t, p.drain, func() bool { return b.Op == nil })
	// Duplicate is of one entry.
	a.do(view.Action{Kind: view.DoBrowseDuplicate, Tab: tab.id, Items: batchItems(root, "a.txt", "b.txt")})
	p.drain()
	if b.Op != nil {
		t.Fatalf("several duplicated: %+v", b.Op)
	}
	// The folder it was to go in is gone.
	runErr = proto.Errorf(proto.CodeNotFound, "destination directory is unavailable")
	a.do(view.Action{Kind: view.DoBrowseCopy, Tab: tab.id, Items: batchItems(root, "a.txt"), Path: filepath.Join(root, "nowhere")})
	until(t, p.drain, func() bool { return b.Op != nil && b.Op.State == view.BrowseOpFailed })
	if b.Op.Problem != view.BrowseGone || b.Op.Name != "a.txt" {
		t.Fatalf("no destination: %+v", b.Op)
	}
}

// TestBrowseCopyNeedsServe: without the helper a copy is not tried over
// SFTP, and says what it needs.
func TestBrowseCopyNeedsServe(t *testing.T) {
	a, p, _, tab, root := writeFixture(t, nil)
	a.do(view.Action{Kind: view.DoBrowseDuplicate, Tab: tab.id, Items: batchItems(root, "a.txt")})
	p.drain()
	op := tab.browse.Op
	if op == nil || op.State != view.BrowseOpFailed || op.Kind != view.BrowseOpCopy || op.Problem != view.BrowseNoHelper {
		t.Fatalf("op %+v", op)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 3 {
		t.Fatalf("%d entries", len(entries))
	}
}

// TestBrowseUpload uploads files of this computer into a folder: chosen in
// the system's dialog, dropped, or pasted. Nothing is replaced, a big one
// is asked about first, and a failure or Stop leaves none of them.
func TestBrowseUpload(t *testing.T) {
	a, p, _, tab, root := writeFixture(t, nil)
	b := tab.browse
	sub := filepath.Join(root, "sub")
	settle := func() {
		t.Helper()
		until(t, p.drain, func() bool {
			return !tab.write.choosing && (b.Op == nil || b.Op.State != view.BrowseOpRunning)
		})
	}
	// Chosen: several, any kind.
	p.mu.Lock()
	p.chooseFiles = func(multiple bool, accept []string) ([]LocalFile, error) {
		if !multiple || len(accept) != 0 {
			t.Errorf("asked for multiple %v, accept %v", multiple, accept)
		}
		return []LocalFile{localFile("n.txt", "new"), localFile("x", "other")}, nil
	}
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoBrowseUpload, Tab: tab.id, Path: sub})
	// One dialog at a time.
	a.do(view.Action{Kind: view.DoBrowseUpload, Tab: tab.id, Path: sub})
	settle()
	if b.Op != nil {
		t.Fatalf("op %+v", b.Op)
	}
	p.mu.Lock()
	asked := len(p.chooseAsked)
	p.mu.Unlock()
	if asked != 1 {
		t.Fatalf("%d dialogs", asked)
	}
	got, _ := os.ReadFile(filepath.Join(sub, "n.txt"))
	old, _ := os.ReadFile(filepath.Join(sub, "x"))
	entries, _ := os.ReadDir(sub)
	if string(got) != "new" || string(old) != "sub/x" || len(entries) != 4 {
		t.Fatalf("uploaded %q, the taken name %q, %d entries", got, old, len(entries))
	}
	// As the server's other programs make theirs, not private to the user.
	probe := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(probe, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	want, _ := os.Stat(probe)
	if fi, err := os.Stat(filepath.Join(sub, "n.txt")); err != nil || fi.Mode().Perm() != want.Mode().Perm() {
		t.Fatalf("mode %v, want %v (%v)", fi.Mode(), want.Mode(), err)
	}
	if b.TreeSelect != filepath.Join(sub, "n.txt") && b.TreeCursor != filepath.Join(sub, "n.txt") {
		t.Fatalf("select %q", b.TreeSelect)
	}
	// Dropped: the paths become files; pasted: the clipboard's, and
	// nothing at all when it holds none.
	var asks [][]string
	p.mu.Lock()
	p.localFiles = func(paths []string) ([]LocalFile, error) {
		asks = append(asks, paths)
		return []LocalFile{localFile(filepath.Base(paths[0]), "dropped")}, nil
	}
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoBrowseDropFiles, Tab: tab.id, Path: root, Files: &[]string{"C:\\d\\drop.txt"}})
	settle()
	a.do(view.Action{Kind: view.DoBrowsePaste, Tab: tab.id, Path: root})
	settle()
	if b.Op != nil || len(asks) != 1 {
		t.Fatalf("an empty clipboard: op %+v, %d asks", b.Op, len(asks))
	}
	p.mu.Lock()
	p.clipboardFiles = func() ([]string, error) { return []string{"/tmp/clip.bin"}, nil }
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoBrowsePaste, Tab: tab.id, Path: root})
	settle()
	if b.Op != nil || len(asks) != 2 || !exists(filepath.Join(root, "clip.bin")) {
		t.Fatalf("pasted: op %+v, asks %v", b.Op, asks)
	}
	if n, _ := os.ReadDir(root); len(n) != 5 {
		t.Fatalf("%d entries in the folder", len(n))
	}
	// A big one is asked about, and declined goes nowhere.
	p.mu.Lock()
	p.localFiles = func(paths []string) ([]LocalFile, error) {
		return []LocalFile{{Name: "big.iso", Size: proto.PickConfirmBytes + 1, Open: func() (io.ReadCloser, error) {
			t.Error("a declined upload was read")
			return nil, errors.New("no")
		}}}, nil
	}
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoBrowseDropFiles, Tab: tab.id, Path: root, Files: &[]string{"big.iso"}})
	settle()
	p.mu.Lock()
	confirms := slices.Clone(p.confirmAsked)
	p.mu.Unlock()
	if b.Op != nil || !slices.Equal(confirms, []int64{proto.PickConfirmBytes + 1}) || exists(filepath.Join(root, "big.iso")) {
		t.Fatalf("declined: op %+v, asked %v", b.Op, confirms)
	}
	// A file that cannot be read fails all of them, and none is left.
	p.mu.Lock()
	p.localFiles = func(paths []string) ([]LocalFile, error) {
		return []LocalFile{localFile("ok.txt", "fine"), {Name: "bad.txt", Size: 3, Open: func() (io.ReadCloser, error) { return nil, errors.New("gone") }}}, nil
	}
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoBrowseDropFiles, Tab: tab.id, Path: root, Files: &[]string{"ok.txt", "bad.txt"}})
	settle()
	op := b.Op
	if op == nil || op.Kind != view.BrowseOpUpload || op.State != view.BrowseOpFailed || op.Problem != view.BrowseLocalRead || op.Count != 2 ||
		exists(filepath.Join(root, "ok.txt")) || exists(filepath.Join(root, "bad.txt")) {
		t.Fatalf("unreadable: %+v", op)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	// Paths that cannot be read at all.
	p.mu.Lock()
	p.localFiles = func([]string) ([]LocalFile, error) { return nil, errors.New("not files") }
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoBrowseDropFiles, Tab: tab.id, Path: root, Files: &[]string{"dir"}})
	settle()
	if op = b.Op; op == nil || op.State != view.BrowseOpFailed || op.Problem != view.BrowseLocalRead {
		t.Fatalf("not files: %+v", op)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	// A folder among them: folders are not uploaded, and it says so.
	p.mu.Lock()
	p.localFiles = func([]string) ([]LocalFile, error) { return nil, ErrLocalDirectory }
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoBrowseDropFiles, Tab: tab.id, Path: root, Files: &[]string{"dir", "a.txt"}})
	settle()
	if op = b.Op; op == nil || op.State != view.BrowseOpFailed || op.Problem != view.BrowseLocalFolder || op.Count != 2 {
		t.Fatalf("a folder: %+v", op)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	// Stop ends one that runs, and what it wrote is removed.
	pr, pw := io.Pipe()
	p.mu.Lock()
	p.localFiles = func([]string) ([]LocalFile, error) {
		return []LocalFile{{Name: "slow.bin", Size: 1 << 20, Open: func() (io.ReadCloser, error) { return pr, nil }}}, nil
	}
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoBrowseDropFiles, Tab: tab.id, Path: root, Files: &[]string{"slow.bin"}})
	until(t, p.drain, func() bool { return b.Op != nil && b.Op.State == view.BrowseOpRunning })
	op = b.Op
	if op.Total != 1<<20 || op.Name != "slow.bin" {
		t.Fatalf("running %+v", op)
	}
	go func() { _, _ = pw.Write(make([]byte, 64<<10)) }()
	until(t, p.drain, func() bool { return op.Bytes > 0 })
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	if b.Op != op {
		t.Fatal("a running upload was dismissed")
	}
	a.do(view.Action{Kind: view.DoBrowseOpCancel, Tab: tab.id})
	until(t, p.drain, func() bool { return op.State != view.BrowseOpRunning })
	_ = pw.Close()
	if op.State != view.BrowseOpCanceled || exists(filepath.Join(root, "slow.bin")) || tab.write.stop != nil {
		t.Fatalf("stopped: %+v", op)
	}
}
