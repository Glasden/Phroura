package view

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/textsafe"
)

// FileState is what a file or image tab shows (§9.11.3, §9.11.4).
type FileState int

const (
	FileLoading FileState = iota
	FileLoaded
	// FileNotRegular: a FIFO, a device or a socket, which is never opened
	// (reading a FIFO hangs); File.Kind says which.
	FileNotRegular
	FileBinary          // not text: not shown, File.Size tells its size
	FileUnknownEncoding // text, but not UTF-8
	FileNoPermission
	FileNotFound
	// FileTooLarge: an image over 20 MB or 8000×8000 pixels, not decoded
	// (§9.11.4).
	FileTooLarge
	FileNoSFTP // the server has no SFTP: files cannot be read (§9.11.5)
	FileFailed // anything else: File.Failure says what, as the app words it
)

// FilePart is which part of a long file a tab shows (§9.11.3).
type FilePart int

const (
	PartAll  FilePart = iota
	PartHead          // the first bytes the viewer reads at most
	PartTail          // the last ones, as logs show
)

// FileChange is what happened to a file since its tab read it (§9.11.3).
type FileChange int

const (
	FileUnchanged FileChange = iota
	FileChanged
	FileRemoved // deleted or moved away
)

// File is a file viewer's tab (§9.11.3): a text file shown read-only.
type File struct {
	// Path is the file's absolute path on the server, as it came: the
	// server's, untrusted. Root is the session's project directory: the
	// header shows Path from it when Path is inside it.
	Path, Root string
	// Line is the line a link or file.open went to, from 1; 0 for none.
	// The header shows it and the view scrolls to it once, the first
	// frame the text is there, as its Target says. A tail (PartTail)
	// ignores it: its lines are not counted from the file's first.
	Line int
	// Column is where on Line the caret goes with it, from 1, in
	// characters, as file.open asks; 0 for the line's start.
	Column int
	// Symlink is what Path links to, as the link says, "" when it is no
	// link (§9.11.3).
	Symlink string
	State   FileState
	// Kind is a FileNotRegular file's kind, as "FIFO", in English: the
	// view words it.
	Kind    string
	Failure string
	Size    int64 // the file's size, in bytes
	// Part is which part of the file Code holds: the viewer reads at most
	// a megabyte (§9.11.3).
	Part FilePart
	// Lang names Code's language as the editor knows it, "" for plain
	// text; CRLF tells the file's line endings.
	Lang string
	CRLF bool
	// Code is the text, read-only, with the placeholders of hidden
	// characters (textsafe.Code); the app makes it with FileLoaded, and
	// the view sets its look (theme, font, backgrounds). Hidden are the
	// placeholders, which the view fills (§9.11.3).
	Code   *editor.State
	Hidden []textsafe.Hidden
	// Target asks the view to go to Line: the app sets it as it opens or
	// opens again a file at a line, and the view clears it as it has.
	Target bool
	// KeepTop asks the view to scroll Code so that this line, from 1, is
	// at the top on the first frame of the text: the app sets it as the
	// user reloads the file, so that reading goes on where it was
	// (§9.11.3), and the view clears it as it has. 0 asks nothing.
	KeepTop int
	// Change says the file changed on the server since Code was read, at
	// ChangedAt; CanDiff that git can show the change (§9.11.3).
	Change    FileChange
	ChangedAt time.Time
	CanDiff   bool
	// ReadOnly is whether the text can be edited, and why not (ADR-0059):
	// only a text that is all there, and that writes back to the very
	// bytes read, can.
	ReadOnly FileReadOnly
	// Edit is set while the user edits the text: Code is theirs then, and
	// nothing but their choice replaces it.
	Edit *FileEdit

	// dirty caches Dirty for the buffer's version dirtyAt-1.
	dirty   bool
	dirtyAt uint64

	// targetAt is when the view went to Line, from which the line's mark
	// fades (§9.11.3).
	targetAt time.Time
	// tailShown is the text whose end the view went to, for a tail read.
	tailShown *editor.State
	// md is what the viewer keeps of a Markdown file's preview (ADR-0107): its
	// text and why it cannot show as Markdown, as of the buffer's version mdAt-1.
	md      mdText
	mdText  string
	mdBlock mdBlock
	mdAt    uint64
}

// markdown is the text of a Markdown file as its preview shows it (ADR-0107 §1),
// and why it cannot: ok is false for a file that is not Markdown or not read.
// Past what shows as Markdown its text is not taken out of the buffer at all.
func (f *File) markdown() (s string, b mdBlock, ok bool) {
	if f.State != FileLoaded || f.Code == nil || f.Code.Buffer == nil || !mdIsFile(f.Path) {
		return "", mdOK, false
	}
	if v := f.Code.Buffer.Version() + 1; v != f.mdAt {
		f.mdText, f.mdBlock, f.mdAt = "", mdTooLong, v
		if f.Code.Buffer.Len() <= chatMarkdownMost {
			f.mdText = f.Code.Buffer.String()
			f.mdBlock = mdBlocked(f.mdText)
		}
	}
	return f.mdText, f.mdBlock, true
}

// FileReadOnly is why a file's text cannot be edited.
type FileReadOnly int

const (
	// FileViewOnly: not a text to edit here; the header has no button.
	FileViewOnly FileReadOnly = iota
	FileEditable
	FileReadOnlyPart   // only a part of it was read
	FileReadOnlyHidden // it holds characters shown as placeholders
	FileReadOnlyExact  // the text does not write back to the bytes read
)

// FileSaveProblem is why the text was not saved.
type FileSaveProblem int

const (
	FileSaveOK      FileSaveProblem = iota
	FileSaveChanged                 // the file's content is not what was read
	FileSaveGone                    // the file is not there
	FileSaveDenied
	FileSaveOffline
	FileSavePartial // the write broke off: the file may be incomplete
	FileSaveFailed
)

// FileEdit is a file's text being edited (§9.11.3, ADR-0059).
type FileEdit struct {
	// Saving: the app is writing the text. Problem is why the last save
	// did not happen, until the next one.
	Saving  bool
	Problem FileSaveProblem
}

// Dirty reports whether the text being edited has changes not saved.
func (f *File) Dirty() bool {
	if f == nil || f.Edit == nil || f.Code == nil || f.Code.Buffer == nil {
		return false
	}
	// Modified compares the texts once they differ: once a version.
	if v := f.Code.Buffer.Version() + 1; f.dirtyAt != v {
		f.dirty, f.dirtyAt = f.Code.Buffer.Modified(), v
	}
	return f.dirty
}

// KeepView carries into f, the file read anew, what the view keeps of old, the
// file as it was: the choice of the preview or the source of its Markdown and the
// preview's state (ADR-0107).
func (f *File) KeepView(old *File) {
	if old != nil {
		f.md = old.md
	}
}

// MarkSaved makes the text as it is the saved one.
func (f *File) MarkSaved() {
	if f.Code != nil && f.Code.Buffer != nil {
		f.Code.Buffer.MarkSaved()
	}
	f.dirtyAt = 0
}

// Image is an image's tab (§9.11.4).
type Image struct {
	Path, Root string
	State      FileState
	Failure    string
	Format     string // "png", "jpeg", …, as fsx.ImageConfig says
	Width      int    // in pixels
	Height     int
	Size       int64 // in bytes
	Bitmap     *ui.Bitmap
	// Actual shows the image at 100% rather than fitted to the tab; the
	// view owns it.
	Actual bool
	// Seen is whether the tab has shown; the view owns it. The first time
	// the user picks a tab an agent opened, it goes to the full-window view
	// when AutoZoomImage is on (§9.11.4).
	Seen      bool
	Change    FileChange
	ChangedAt time.Time

	// pan is how far the pointer dragged the image at 100%.
	pan ui.Point
}

// BrowseState is what a file browser shows (§9.11.5).
type BrowseState int

const (
	BrowseLoading BrowseState = iota
	BrowseLoaded
	BrowseNoPermission
	BrowseNotFound
	BrowseNoSFTP
	BrowseFailed
)

// Browse is the file browser's tab (§9.11.5), at most one per session.
type Browse struct {
	// Root is the session's project directory, the first crumb; Home the
	// user's home on the server, the "~" before it; Dir the directory
	// shown. All absolute, the server's.
	Root, Home, Dir string
	State           BrowseState
	Failure         string
	// Skeleton: loading for more than 300 ms, the rows show as skeletons.
	Skeleton bool
	// Entries are Dir's entries, folders first, then by name, as the app
	// sorts them; Total counts them all, more than len(Entries) when the
	// app listed only the first 2000.
	Entries []Entry
	Total   int
	// Git is the working tree's changes when Dir is in a git repository,
	// nil otherwise or when the server has no git.
	Git *BrowseGit
	// OtherWorktree is the worktree the second banner goes to: another of the
	// repository's with changes, the earliest made. nil when there is none.
	OtherWorktree *DiffWorktree
	// The view's own state: hiding hidden entries and those git ignores
	// (the More menu), the filter typed, the row the keys move.
	HideHidden  bool
	HideIgnored bool
	Filter      string
	Cursor      int
	// Select names the entry the app wants chosen, as Reveal in file
	// browser does (§9.11.3); the view moves Cursor to it and clears it.
	Select string

	// The tree (Settings.BrowseTree, §9.11.5), rooted at Dir, whose entries
	// are Entries.
	//
	// Expanded holds the directories shown open, by absolute path, whether
	// or not they are in view: closing a parent or going elsewhere keeps
	// them, for coming back. The app changes it (DoBrowseExpand,
	// DoBrowseCollapse, DoBrowseCollapseAll) and may be nil.
	Expanded map[string]bool
	// Subdirs are the listings of the open directories in view under Dir, by
	// absolute path, the app's: while the tree shows, an open directory
	// without one is about to have one. May be nil.
	Subdirs map[string]*BrowseDir
	// TreeCursor is the path of the row the keys move, the view's own.
	TreeCursor string
	// TreeSelect is the absolute path the app wants chosen, as Reveal in
	// file browser does (§9.11.3): the view moves TreeCursor to it once its
	// row is listed, and clears it. It stands until then, the directories on
	// the way loading.
	TreeSelect string

	// The browser's writes (ADR-0059), only ever the user's.
	//
	// Edit is the name being typed in a row, nil for none: a new file's or
	// folder's, or an entry's new one. The app opens and closes it; the
	// view types into it.
	Edit *BrowseEdit
	// Remove is what the dialog before a removal asks about, nil for none:
	// the entries as they were listed at the click. The app's.
	Remove *BrowseRemove
	// Op is what the line under the list tells of a write: a removal
	// running, or a write that failed. nil for none. The app's.
	Op *BrowseOp

	// Picked are the entries selected, by absolute path (ADR-0059): what
	// Ctrl and Shift with a click or the arrows chose, for the writes that
	// take several. Only entries listed stay in it; nil for none. The
	// view's, which the app empties as it goes elsewhere.
	Picked map[string]bool

	// perm is the permissions dialog, the view's own.
	perm browsePerm
	// pickAnchor is where a range of Picked starts from.
	pickAnchor string
}

// BrowseEditKind is what a name typed in the browser is for.
type BrowseEditKind int

const (
	BrowseNewFile BrowseEditKind = iota + 1
	BrowseNewDir
	BrowseRename
)

// BrowseProblem is why a write of the browser's did not happen.
type BrowseProblem int

const (
	BrowseOK           BrowseProblem = iota
	BrowseBadName                    // empty, "." or "..", or with a slash or a control character
	BrowseLongName                   // over 255 bytes
	BrowseExists                     // the name is taken
	BrowseDenied                     // no permission
	BrowseGone                       // the entry, or the folder it goes in, is not there
	BrowseOffline                    // not connected
	BrowseNoHelper                   // removing needs serve, which is not running
	BrowseBusy                       // serve runs as many removals as it takes
	BrowseTimeout                    // serve stopped it after ten minutes
	BrowseLost                       // the connection went before it ended
	BrowseLocalRead                  // a file of this computer could not be read
	BrowseLocalFolder                // a folder of this computer: folders are not uploaded
	BrowseOtherProblem               // anything else
)

// BrowseEdit is a name being typed in a row of the browser (§9.11.5,
// ADR-0059).
type BrowseEdit struct {
	Kind BrowseEditKind
	// Dir is the folder the new entry goes in, or the renamed one lies in:
	// absolute, the server's.
	Dir string
	// Old is the renamed entry's name, and IsDir that it is a folder.
	Old   string
	IsDir bool
	// Name is what is typed, the view's.
	Name string
	// Problem is why the name was not taken, as the app found on Enter;
	// the view clears it as Name changes. Busy: the app is at it.
	Problem BrowseProblem
	Busy    bool

	// The view's: told, that Problem shows, for the name shown; asked, that
	// the field was given the focus, and had, that it got it.
	told       bool
	shown      string
	asked, had bool
}

// BrowseItemKind is what an entry was when the browser listed it, which a
// removal checks again (protocol §6.24).
type BrowseItemKind int

const (
	BrowseItemFile BrowseItemKind = iota // anything but the two below
	BrowseItemDir
	BrowseItemLink // a symbolic link, to whatever
)

// BrowseItem is an entry a write acts on, as the list showed it at the
// click.
type BrowseItem struct {
	Path string // absolute, the server's
	Kind BrowseItemKind
}

// BrowseRemove is the dialog before a removal (§9.11.5, ADR-0059): Items
// as they were listed at the click, which are what is removed whatever the
// list shows by then.
type BrowseRemove struct {
	Open  bool
	Items []BrowseItem
	// Inside counts the entries directly in the one folder asked about,
	// once Counted; Capped that there are more than it counts.
	Inside  int
	Counted bool
	Capped  bool
}

// BrowseOpKind is the write the line under the list tells of.
type BrowseOpKind int

const (
	BrowseOpRemove BrowseOpKind = iota + 1
	BrowseOpChmod
	BrowseOpMove
	BrowseOpCopy
	BrowseOpUpload // files of this computer, into a folder
)

// BrowseOpState is how far that write is.
type BrowseOpState int

const (
	BrowseOpRunning BrowseOpState = iota
	BrowseOpFailed
	BrowseOpCanceled
	// BrowseOpNoted: it went as asked, with something to tell: a copy that
	// skipped special files.
	BrowseOpNoted
)

// BrowseOp is a write the line under the list tells of (§9.11.5): a
// removal while it runs, with Stop, and any write that failed, until it is
// dismissed. One that went as asked leaves no line: the list says it.
type BrowseOp struct {
	Kind  BrowseOpKind
	State BrowseOpState
	// Name is the one entry's name, the server's; "" for several, which
	// Count tells.
	Name  string
	Count int
	// Started is when it began, for the spinner; Entries how many entries
	// a removal removed so far.
	Started time.Time
	Entries int64
	// Bytes is what a copy or an upload wrote so far, of Total for an
	// upload; Skipped the special files a copy left out.
	Bytes, Total int64
	Skipped      int
	// Problem is why it failed as a whole. A removal that ran can instead
	// have left Failed entries behind: Failures names the first of them,
	// from the folder shown, and FailedWhy says why when they all failed
	// for one reason.
	Problem   BrowseProblem
	Failed    int
	Failures  []string
	FailedWhy BrowseFailure
}

// BrowseFailure is why a removal left an entry behind (protocol §6.24).
type BrowseFailure int

const (
	BrowseFailMixed     BrowseFailure = iota // several reasons, or one the view has no words for
	BrowseFailChanged                        // it is no longer what the list showed
	BrowseFailMount                          // another file system is mounted there
	BrowseFailProtected                      // the home folder, or one it lies in
	BrowseFailPermission
	BrowseFailInUse
	BrowseFailExists  // something of its name is where it was to go
	BrowseFailInside  // a folder into itself
	BrowseFailSpecial // a FIFO, a socket or a device
	BrowseFailSpace
	BrowseFailGone
	BrowseFailCross // a move the server refused without saying why
)

// browsePerm is the permissions dialog's state (§9.11.5): the entry it
// opened on, and the bits as they are checked and typed.
type browsePerm struct {
	open  bool
	path  string
	name  string
	dir   bool
	perm  uint32
	octal string
	focus bool
}

// BrowseDir is an open directory's listing in the file browser's tree
// (§9.11.5), with the meanings of Browse's fields of these names.
type BrowseDir struct {
	State BrowseState
	// Skeleton: loading for more than 300 ms.
	Skeleton bool
	Entries  []Entry
	Total    int
}

// Entry is one of a directory's entries.
type Entry struct {
	Name string // the server's, untrusted
	Dir  bool   // a directory, or a symlink to one
	Link bool   // a symlink
	Size int64
	Time time.Time // modified
	// Hidden: a dotfile; the view mutes its name.
	Hidden bool
	// Ignored: git ignores it (git.ignored); the view mutes its name, and
	// the More menu can hide it.
	Ignored bool
	// Git is its status letter in the working tree (M, A, D, R, ?), 0 for
	// none; Changed marks a directory with changes inside.
	Git     byte
	Changed bool
	// Perm is its nine permission bits, as 0o644; a symlink's own, which
	// say nothing.
	Perm uint32
}

// Item is the entry as a write takes it, at its path p.
func (e Entry) Item(p string) BrowseItem {
	switch {
	case e.Link:
		return BrowseItem{Path: p, Kind: BrowseItemLink}
	case e.Dir:
		return BrowseItem{Path: p, Kind: BrowseItemDir}
	}
	return BrowseItem{Path: p, Kind: BrowseItemFile}
}

// BrowseGit is the working tree's changes, the browser's banner while there
// are any (§9.11.5). None at all, in a repository, is a BrowseGit with no
// Changes; outside one, nil.
type BrowseGit struct {
	Changes int       // files changed
	Last    time.Time // the latest change's modification time
	// Counts by status letter: M, A, D, R, ?.
	Modified, Added, Deleted, Renamed, Untracked int
}

// DirPicker is the folder picker the new session popover opens (§9.13):
// directories only.
type DirPicker struct {
	Home, Dir string
	State     BrowseState
	Skeleton  bool
	Dirs      []string // Dir's subdirectories' names, sorted
	// Problem is why Dir, missing, was not made as the user asked
	// (DoPickerMkdir); BrowseOK otherwise.
	Problem BrowseProblem
	// Seq goes up with each listing the app starts in the picker and each
	// folder it makes: the view tells by it an answer to what it asked
	// from one that came before.
	Seq uint64
}

// PathCompletion is the listing of the layer of the path typed in the "+"
// menu (§9.11.1). Dir is the path typed up to its last slash, as the view
// asked for it ("" for the project's directory); Entries are its entries,
// directories first, without names that can't be typed.
type PathCompletion struct {
	Dir     string
	State   BrowseState
	Entries []Entry
}
