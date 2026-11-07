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

	// targetAt is when the view went to Line, from which the line's mark
	// fades (§9.11.3).
	targetAt time.Time
	// tailShown is the text whose end the view went to, for a tail read.
	tailShown *editor.State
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

// DirPicker is the "Choose folder…" browser of the new session popover
// (§9.13): directories only, from home.
type DirPicker struct {
	Home, Dir string
	State     BrowseState
	Skeleton  bool
	Dirs      []string // Dir's subdirectories' names, sorted
	// Recent are the projects' directories sessions.list knows, with how
	// many conversations each has.
	Recent []RecentDir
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

// RecentDir is a project's directory the picker offers.
type RecentDir struct {
	Dir      string
	Sessions int
}
