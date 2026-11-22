package app

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pkg/sftp"

	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// writeFixture is a browser on a real directory, behind a real SFTP server,
// with serve as f plays it: a.txt, b.txt and the folder sub holding x and y.
func writeFixture(t *testing.T, f *diffServe) (*App, *fakePlatform, *connection, *browseTab, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "b.txt", "sub/x", "sub/y"} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, p, c := fileApp(t, &fileServer{})
	if f != nil {
		a.o.ServeDial = f.dial
		a.startServe(c, "/helper")
		readyFileServe(t, p, c)
	}
	_ = c.files.Close()
	c.files = fsx.New(nil, fsx.Options{Dial: func(context.Context) (*sftp.Client, func(), error) {
		cc, peer := net.Pipe()
		srv, err := sftp.NewServer(peer)
		if err != nil {
			cc.Close()
			peer.Close()
			return nil, nil, err
		}
		go func() { defer peer.Close(); _ = srv.Serve() }()
		sc, err := fsx.NewClientPipe(cc, cc)
		return sc, func() { cc.Close(); sc.Close() }, err
	}})
	t.Cleanup(func() { _ = c.files.Close() })
	browseTimers(a)
	a.serverHome = "/home/u"
	a.m.Shown, a.rightSession = "one", "one"
	a.sessionDirs = map[string]string{"one": root}
	a.AfterFrame()
	a.openBrowse("one", root, "")
	tab := a.browseFor("one")
	until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded })
	return a, p, c, tab, root
}

func names(entries []view.Entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}

// typeName commits name in the row that is open.
func typeName(t *testing.T, a *App, p *fakePlatform, tab *browseTab, name string) *view.BrowseEdit {
	t.Helper()
	e := tab.browse.Edit
	if e == nil {
		t.Fatal("no name is being typed")
	}
	e.Name = name
	a.do(view.Action{Kind: view.DoBrowseEditCommit, Tab: tab.id})
	until(t, p.drain, func() bool { return !e.Busy })
	return e
}

// TestBrowseWriteNewAndRename makes a file and a folder and renames, by the
// names typed: trimmed, never over what is there, the new file opened and
// the cursor on what was made.
func TestBrowseWriteNewAndRename(t *testing.T) {
	a, p, _, tab, root := writeFixture(t, nil)
	b := tab.browse
	do := func(kind view.ActionKind, rel string) {
		a.do(view.Action{Kind: kind, Tab: tab.id, Path: filepath.Join(root, rel)})
	}
	do(view.DoBrowseNewFile, "")
	if b.Edit == nil || b.Edit.Kind != view.BrowseNewFile || b.Edit.Dir != root {
		t.Fatalf("edit %+v", b.Edit)
	}
	// A name that cannot be is told without asking the server.
	for name, want := range map[string]view.BrowseProblem{"": view.BrowseBadName, "..": view.BrowseBadName, "a/b": view.BrowseBadName,
		"a\nb": view.BrowseBadName, strings.Repeat("x", 256): view.BrowseLongName, "a.txt": view.BrowseExists} {
		if e := typeName(t, a, p, tab, name); e.Problem != want || b.Edit != e {
			t.Fatalf("%q: problem %d, want %d", name, e.Problem, want)
		}
	}
	typeName(t, a, p, tab, "  notes.md ")
	until(t, p.drain, func() bool { return slices.Contains(names(b.Entries), "notes.md") })
	if b.Edit != nil || b.TreeSelect != filepath.Join(root, "notes.md") && b.TreeCursor != filepath.Join(root, "notes.md") {
		t.Fatalf("after: edit %+v, select %q", b.Edit, b.TreeSelect)
	}
	if fi, err := os.Stat(filepath.Join(root, "notes.md")); err != nil || fi.Size() != 0 || !fi.Mode().IsRegular() {
		t.Fatalf("made: %v %v", fi, err)
	}
	// The new file opens, from the browser, to be edited.
	right := a.rightPane("one")
	file, _ := a.rightTabs[right.Tabs[right.Chosen].ID].(*fileTab)
	if file != nil {
		until(t, p.drain, func() bool { return file.file.State != view.FileLoading })
		if file.file.Edit == nil || file.file.Dirty() {
			t.Fatalf("the new file is not being edited: %+v", file.file.Edit)
		}
	}
	if file == nil || file.file.Path != filepath.Join(root, "notes.md") || right.Tabs[right.Chosen].Opener != tab.id {
		t.Fatalf("chosen tab %+v", right.Tabs[right.Chosen])
	}
	do(view.DoBrowseNewDir, "")
	typeName(t, a, p, tab, "docs")
	until(t, p.drain, func() bool { return slices.Contains(names(b.Entries), "docs") })
	if fi, err := os.Stat(filepath.Join(root, "docs")); err != nil || !fi.IsDir() {
		t.Fatalf("folder: %v %v", fi, err)
	}
	// Renaming: the same name leaves it, a taken one is refused and both
	// stay as they are, a free one takes the open tab along.
	do(view.DoBrowseRename, "notes.md")
	if b.Edit == nil || b.Edit.Old != "notes.md" || b.Edit.Name != "notes.md" || b.Edit.IsDir {
		t.Fatalf("rename row %+v", b.Edit)
	}
	a.do(view.Action{Kind: view.DoBrowseEditCommit, Tab: tab.id})
	if b.Edit != nil {
		t.Fatal("the same name asked the server")
	}
	do(view.DoBrowseRename, "notes.md")
	if e := typeName(t, a, p, tab, "a.txt"); e.Problem != view.BrowseExists {
		t.Fatalf("taken name: %d", e.Problem)
	}
	if data, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || string(data) != "a.txt" {
		t.Fatalf("a.txt was replaced: %q %v", data, err)
	}
	typeName(t, a, p, tab, "todo.md")
	until(t, p.drain, func() bool {
		return slices.Contains(names(b.Entries), "todo.md") && file.file.State != view.FileLoading
	})
	if file.file.Path != filepath.Join(root, "todo.md") || slices.Contains(names(b.Entries), "notes.md") {
		t.Fatalf("after rename: tab %q, entries %v", file.file.Path, names(b.Entries))
	}
	for _, model := range right.Tabs {
		if model.ID == file.id && model.Title != "todo.md" {
			t.Fatalf("title %q", model.Title)
		}
	}
	// An entry that is not listed has no row to rename it in.
	do(view.DoBrowseRename, "missing")
	if b.Edit != nil {
		t.Fatal("renaming what is not listed")
	}
	// Escape leaves the name; going elsewhere does too.
	do(view.DoBrowseNewFile, "")
	a.do(view.Action{Kind: view.DoBrowseEditCancel, Tab: tab.id})
	if b.Edit != nil {
		t.Fatal("cancel kept the row")
	}
	do(view.DoBrowseNewFile, "")
	a.do(view.Action{Kind: view.DoBrowseGo, Tab: tab.id, Path: filepath.Join(root, "sub")})
	if b.Edit != nil {
		t.Fatal("the row went along to another folder")
	}
}

// TestBrowseWriteNewInAFolder makes the row in a folder under the one shown:
// the list goes there, the tree opens it; nothing outside the folder shown.
func TestBrowseWriteNewInAFolder(t *testing.T) {
	a, p, _, tab, root := writeFixture(t, nil)
	b := tab.browse
	sub := filepath.Join(root, "sub")
	a.do(view.Action{Kind: view.DoBrowseNewFile, Tab: tab.id, Path: filepath.Dir(root)})
	if b.Edit != nil {
		t.Fatal("a row outside the folder shown")
	}
	a.m.Settings.BrowseTree = true
	a.do(view.Action{Kind: view.DoBrowseNewDir, Tab: tab.id, Path: sub})
	if b.Dir != root || !b.Expanded[sub] || b.Edit == nil || b.Edit.Dir != sub {
		t.Fatalf("tree: dir %q expanded %v edit %+v", b.Dir, b.Expanded, b.Edit)
	}
	typeName(t, a, p, tab, "deep")
	until(t, p.drain, func() bool {
		s := b.Subdirs[sub]
		return s != nil && slices.Contains(names(s.Entries), "deep")
	})
	a.m.Settings.BrowseTree = false
	a.do(view.Action{Kind: view.DoBrowseNewFile, Tab: tab.id, Path: sub})
	if b.Dir != sub || b.Edit == nil || b.Edit.Dir != sub {
		t.Fatalf("list: dir %q edit %+v", b.Dir, b.Edit)
	}
	until(t, p.drain, func() bool { return b.State == view.BrowseLoaded })
	if b.Edit == nil {
		t.Fatal("the row went as the folder listed")
	}
}

// TestBrowseWriteChmod sets the nine bits of one entry, and says so when it
// cannot.
func TestBrowseWriteChmod(t *testing.T) {
	a, p, _, tab, root := writeFixture(t, nil)
	b := tab.browse
	perm := func(name string) uint32 {
		for _, e := range b.Entries {
			if e.Name == name {
				return e.Perm
			}
		}
		return 0
	}
	if perm("a.txt") != 0o644 {
		t.Fatalf("listed perm %o", perm("a.txt"))
	}
	a.do(view.Action{Kind: view.DoBrowseChmod, Tab: tab.id, Path: filepath.Join(root, "a.txt"), Perm: 0o750})
	until(t, p.drain, func() bool { return perm("a.txt") == 0o750 })
	if fi, _ := os.Stat(filepath.Join(root, "a.txt")); fi.Mode().Perm() != 0o750 || b.Op != nil {
		t.Fatalf("mode %v, op %+v", fi.Mode(), b.Op)
	}
	// More than the nine bits is not this dialog's.
	a.do(view.Action{Kind: view.DoBrowseChmod, Tab: tab.id, Path: filepath.Join(root, "a.txt"), Perm: 0o4755})
	p.drain()
	if fi, _ := os.Stat(filepath.Join(root, "a.txt")); fi.Mode().Perm() != 0o750 || fi.Mode()&os.ModeSetuid != 0 {
		t.Fatalf("mode %v", fi.Mode())
	}
	a.do(view.Action{Kind: view.DoBrowseChmod, Tab: tab.id, Path: filepath.Join(root, "gone"), Perm: 0o600})
	until(t, p.drain, func() bool { return b.Op != nil })
	if op := b.Op; op.Kind != view.BrowseOpChmod || op.State != view.BrowseOpFailed || op.Problem != view.BrowseGone || op.Name != "gone" {
		t.Fatalf("op %+v", op)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	if b.Op != nil {
		t.Fatal("dismissed line stayed")
	}
}

// setRun changes how the server answers fs.run.
func setRun(f *diffServe, job string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fsRun = func(proto.FSRunParams) (proto.FSRunResult, error) { return proto.FSRunResult{Job: job}, err }
}

func removeItems(root string, kinds map[string]view.BrowseItemKind, order ...string) *[]view.BrowseItem {
	var items []view.BrowseItem
	for _, name := range order {
		items = append(items, view.BrowseItem{Path: filepath.Join(root, name), Kind: kinds[name]})
	}
	return &items
}

// TestBrowseRemoveJob removes only what the dialog asked about and the
// user confirmed, as a job of serve's whose progress and end the line
// under the list tells.
func TestBrowseRemoveJob(t *testing.T) {
	f := &diffServe{fsJobs: make(chan proto.FSJob, 8)}
	f.fsRun = func(proto.FSRunParams) (proto.FSRunResult, error) { return proto.FSRunResult{Job: "fj_1"}, nil }
	a, p, _, tab, root := writeFixture(t, f)
	b := tab.browse
	kinds := map[string]view.BrowseItemKind{"sub": view.BrowseItemDir, "a.txt": view.BrowseItemFile, "l": view.BrowseItemLink}
	runs := func() []proto.FSRunParams {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Clone(f.fsRuns)
	}
	// Nothing is removed that was not asked about.
	a.do(view.Action{Kind: view.DoBrowseRemove, Tab: tab.id})
	p.drain()
	if b.Op != nil || len(runs()) != 0 {
		t.Fatal("a removal without its dialog")
	}
	a.do(view.Action{Kind: view.DoBrowseRemoveAsk, Tab: tab.id, Items: removeItems(root, kinds, "sub")})
	r := b.Remove
	if r == nil || !r.Open || len(r.Items) != 1 || len(runs()) != 0 {
		t.Fatalf("dialog %+v", r)
	}
	until(t, p.drain, func() bool { return r.Counted })
	if r.Inside != 2 {
		t.Fatalf("inside %d", r.Inside)
	}
	// Asked again for others: the first dialog's items are not what goes.
	a.do(view.Action{Kind: view.DoBrowseRemoveAsk, Tab: tab.id, Items: removeItems(root, kinds, "sub", "a.txt", "l")})
	b.Remove.Open = false
	a.do(view.Action{Kind: view.DoBrowseRemove, Tab: tab.id})
	op := b.Op
	if op == nil || op.State != view.BrowseOpRunning || op.Count != 3 || op.Name != "" {
		t.Fatalf("op %+v", op)
	}
	until(t, p.drain, func() bool { return tab.write.job == "fj_1" })
	want := proto.FSRunParams{Op: proto.FSRunRemove, Items: []proto.FSItem{
		{Path: filepath.Join(root, "sub"), Kind: proto.FSKindDir}, {Path: filepath.Join(root, "a.txt"), Kind: proto.FSKindFile},
		{Path: filepath.Join(root, "l"), Kind: proto.FSKindLink}}}
	if got := runs(); len(got) != 1 || got[0].Op != want.Op || !slices.Equal(got[0].Items, want.Items) {
		t.Fatalf("runs %+v", got)
	}
	// One at a time, and a second click on a dialog that is gone does nothing.
	a.do(view.Action{Kind: view.DoBrowseRemove, Tab: tab.id})
	a.do(view.Action{Kind: view.DoBrowseRemoveAsk, Tab: tab.id, Items: removeItems(root, kinds, "a.txt")})
	p.drain()
	if len(runs()) != 1 || b.Remove.Open {
		t.Fatalf("a second removal: %d runs", len(runs()))
	}
	f.fsJobs <- proto.FSJob{Job: "fj_1", Op: proto.FSRunRemove, State: proto.FSJobRunning, Entries: 1200}
	until(t, p.drain, func() bool { return op.Entries == 1200 })
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	if b.Op != op {
		t.Fatal("a running removal was dismissed")
	}
	a.do(view.Action{Kind: view.DoBrowseOpCancel, Tab: tab.id})
	until(t, p.drain, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return slices.Equal(f.fsCancels, []string{"fj_1"}) })
	f.fsJobs <- proto.FSJob{Job: "fj_1", Op: proto.FSRunRemove, State: proto.FSJobFailed, Entries: 1300, ElapsedMs: 9, Failed: 5, Failures: []proto.FSFailure{
		{Path: filepath.Join(root, "sub/x"), Reason: proto.FSFailPermission}, {Path: "/elsewhere/y", Reason: proto.FSFailPermission},
		{Path: filepath.Join(root, "a.txt"), Reason: proto.FSFailPermission}, {Path: filepath.Join(root, "l"), Reason: proto.FSFailPermission}}}
	until(t, p.drain, func() bool { return op.State == view.BrowseOpFailed })
	if op.Entries != 1300 || op.Failed != 5 || op.FailedWhy != view.BrowseFailPermission || op.Problem != view.BrowseOK ||
		!slices.Equal(op.Failures, []string{"sub/x", "/elsewhere/y", "a.txt"}) || tab.write.job != "" || len(a.fsJobs) != 0 {
		t.Fatalf("failed op %+v, job %q", op, tab.write.job)
	}
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	if b.Op != nil {
		t.Fatal("dismissed line stayed")
	}
	// One that removed all leaves no line, and the folder lists anew.
	if err := os.Remove(filepath.Join(root, "b.txt")); err != nil {
		t.Fatal(err)
	}
	setRun(f, "fj_2", nil)
	a.do(view.Action{Kind: view.DoBrowseRemoveAsk, Tab: tab.id, Items: removeItems(root, kinds, "b.txt")})
	a.do(view.Action{Kind: view.DoBrowseRemove, Tab: tab.id})
	if b.Op == nil || b.Op.Name != "b.txt" {
		t.Fatalf("op %+v", b.Op)
	}
	f.fsJobs <- proto.FSJob{Job: "fj_2", Op: proto.FSRunRemove, State: proto.FSJobDone, Entries: 1}
	until(t, p.drain, func() bool { return b.Op == nil && !slices.Contains(names(b.Entries), "b.txt") })
	// Mixed reasons have no one word; a timeout is the job's own.
	setRun(f, "fj_3", nil)
	a.do(view.Action{Kind: view.DoBrowseRemoveAsk, Tab: tab.id, Items: removeItems(root, kinds, "sub")})
	a.do(view.Action{Kind: view.DoBrowseRemove, Tab: tab.id})
	op = b.Op
	f.fsJobs <- proto.FSJob{Job: "fj_3", Op: proto.FSRunRemove, State: proto.FSJobFailed, Reason: proto.FSJobTimeout, Failed: 2, Failures: []proto.FSFailure{
		{Path: filepath.Join(root, "sub/x"), Reason: proto.FSFailChanged}, {Path: filepath.Join(root, "sub/y"), Reason: "later"}}}
	until(t, p.drain, func() bool { return op.State == view.BrowseOpFailed })
	if op.Problem != view.BrowseTimeout || op.FailedWhy != view.BrowseFailMixed || op.Name != "sub" {
		t.Fatalf("timeout op %+v", op)
	}
}

// TestBrowseRemoveStoppedLostAndRefused covers a removal's other ends: Stop
// before serve answered, serve gone, serve busy, and no serve at all.
func TestBrowseRemoveStoppedLostAndRefused(t *testing.T) {
	gate := make(chan struct{})
	f := &diffServe{fsJobs: make(chan proto.FSJob, 8)}
	f.fsRun = func(proto.FSRunParams) (proto.FSRunResult, error) { <-gate; return proto.FSRunResult{Job: "fj_7"}, nil }
	a, p, c, tab, root := writeFixture(t, f)
	b := tab.browse
	kinds := map[string]view.BrowseItemKind{"sub": view.BrowseItemDir}
	start := func() *view.BrowseOp {
		t.Helper()
		a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
		a.do(view.Action{Kind: view.DoBrowseRemoveAsk, Tab: tab.id, Items: removeItems(root, kinds, "sub")})
		a.do(view.Action{Kind: view.DoBrowseRemove, Tab: tab.id})
		if b.Op == nil || b.Op.State != view.BrowseOpRunning {
			t.Fatalf("op %+v", b.Op)
		}
		return b.Op
	}
	// Stop before the job has an ID: stopped as soon as it has.
	op := start()
	a.do(view.Action{Kind: view.DoBrowseOpCancel, Tab: tab.id})
	close(gate)
	until(t, p.drain, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return slices.Equal(f.fsCancels, []string{"fj_7"}) })
	f.fsJobs <- proto.FSJob{Job: "fj_7", Op: proto.FSRunRemove, State: proto.FSJobCanceled, Entries: 4}
	until(t, p.drain, func() bool { return op.State == view.BrowseOpCanceled })
	if op.Entries != 4 || op.Problem != view.BrowseOK {
		t.Fatalf("canceled op %+v", op)
	}
	// Serve gone before the end: how far it got is not known.
	setRun(f, "fj_8", nil)
	op = start()
	until(t, p.drain, func() bool { return tab.write.job == "fj_8" })
	a.fsJobsLost(c)
	if op.State != view.BrowseOpFailed || op.Problem != view.BrowseLost || tab.write.job != "" || len(a.fsJobs) != 0 {
		t.Fatalf("lost op %+v", op)
	}
	// Serve at its limit.
	setRun(f, "", proto.Errorf(proto.CodeBusy, "too many"))
	op = start()
	until(t, p.drain, func() bool { return op.State == view.BrowseOpFailed })
	if op.Problem != view.BrowseBusy {
		t.Fatalf("busy op %+v", op)
	}
	// Paths that are not plain ones are not asked about.
	a.do(view.Action{Kind: view.DoBrowseOpDismiss, Tab: tab.id})
	for _, bad := range []string{"/", "relative", root + "/sub/..", root + "/sub/"} {
		b.Remove = nil
		a.do(view.Action{Kind: view.DoBrowseRemoveAsk, Tab: tab.id, Items: &[]view.BrowseItem{{Path: bad, Kind: view.BrowseItemDir}}})
		if b.Remove != nil || b.Op != nil {
			t.Fatalf("%q was asked about", bad)
		}
	}
}

// TestBrowseRemoveNeedsServe asks nothing without serve: removing is its.
func TestBrowseRemoveNeedsServe(t *testing.T) {
	a, _, _, tab, root := writeFixture(t, nil)
	b := tab.browse
	a.do(view.Action{Kind: view.DoBrowseRemoveAsk, Tab: tab.id, Items: &[]view.BrowseItem{{Path: filepath.Join(root, "a.txt")}}})
	if b.Remove != nil || b.Op == nil || b.Op.State != view.BrowseOpFailed || b.Op.Problem != view.BrowseNoHelper || b.Op.Name != "a.txt" {
		t.Fatalf("remove %+v, op %+v", b.Remove, b.Op)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
}

// TestBrowseWritesOnlyFromTheUser keeps the writes of the browser, and the
// folder picker's new folder (§9.13), where the user's actions come in
// (AGENTS.md invariant 4, ADR-0059): nothing else in the app, so nothing an
// agent's request reaches, makes, renames, removes or changes the mode of a
// server file.
func TestBrowseWritesOnlyFromTheUser(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	write := regexp.MustCompile(`\.(CreateFile|Mkdir|MkdirParents|Rename|Chmod|FSRun|UploadInto)\(`)
	entry := regexp.MustCompile(`\b(browseWriteAction|pickerMkdir)\(`)
	entries := map[string]int{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if name != "browse_write.go" && name != "browse_batch.go" && name != "picker.go" {
			if m := write.Find(src); m != nil {
				t.Errorf("%s writes a server file (%s): only browse_write.go, browse_batch.go and picker.go do, from the user's actions", name, m)
			}
		}
		for _, line := range strings.Split(string(src), "\n") {
			if m := entry.FindStringSubmatch(line); m != nil && !strings.HasPrefix(line, "func ") {
				entries[m[1]]++
				if name != "app.go" {
					t.Errorf("%s calls %s: only App.do does", name, m[1])
				}
			}
		}
	}
	for _, f := range []string{"browseWriteAction", "pickerMkdir"} {
		if entries[f] != 1 {
			t.Errorf("%s is called %d times, want once, from App.do", f, entries[f])
		}
	}
}
