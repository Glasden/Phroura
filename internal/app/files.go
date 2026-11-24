package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/chanb"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/view"
)

const fileReadTimeout = 15 * time.Second
const textLimit = 1 << 20

type fileTab struct {
	rightTabState
	file                         *view.File
	image                        *view.Image
	connection                   *connection
	generation, changeGeneration uint64
	tail                         bool
	stop                         func()
	stamp                        *fileStamp
	changeNamed                  bool // a named event survives overlapping anonymous checks
	// keepTop is the line, from 1, at the top of the text as the user
	// reloaded it, for the text read again (§9.11.3); 0 for none.
	keepTop int
	// sum is the SHA-256 of the file's bytes as the text was read or last
	// saved, for a text that can be edited: a save writes only over these
	// (ADR-0059). wrote is when the tab last saved it: stamp is of that.
	sum   *[sha256.Size]byte
	wrote time.Time
	// editOnLoad: the user made the file just now, and the text is theirs
	// to edit once it is read.
	editOnLoad bool
	// imageData is the bytes of the image shown, which its bitmap holds on
	// to anyway, for copying it (DESIGN §9.11.4); nil while none shows.
	imageData []byte
}

func (tab *fileTab) release(_ *App) {
	tab.generation++
	if tab.stop != nil {
		tab.stop()
		tab.stop = nil
	}
}

// openFile receives a known server file from outside the tabs.
func (a *App) openFile(owner, p string, line int, user bool) {
	if user {
		a.openUserFile(owner, p, line, nil, view.OpenInAsk, a.now())
	} else {
		_, _ = a.openFileTab(owner, p, line, false)
	}
}

func (a *App) openUserFile(owner, p string, line int, from rightTab, where string, started time.Time) {
	if a.shutdown || !serverPath(p) {
		return
	}
	p = path.Clean(p)
	a.AfterFrame()
	// The right island in sight, for what a doc of the center opens.
	right := a.rightFor(owner, from)
	existing := func() *fileTab {
		if owner != unownedOwner {
			if tab := a.fileIn(centerOwner, p); tab != nil {
				return tab
			}
		}
		return a.fileIn(right, p)
	}
	finish := func(tab *fileTab) {
		a.showDocument(tab)
		a.zoomOpened(tab.owner, tab)
		a.noteUserOpener(tab, from)
	}
	if tab := existing(); tab != nil {
		a.targetFile(tab, line, true)
		finish(tab)
		return
	}
	if where == view.OpenInAsk {
		where = a.m.Settings.OpenIn
	}
	if owner == unownedOwner {
		where = view.OpenInRight
	}
	a.askOpenWhere(started, textsafe.Line(path.Base(p), 48), where, func(where string) {
		if tab := existing(); tab != nil {
			a.targetFile(tab, line, true)
			finish(tab)
			return
		}
		pane := right
		if where == view.OpenInCenter {
			pane = centerOwner
		}
		_, root := a.projectDirOf(owner)
		if file, ok := from.(*fileTab); ok {
			root = file.file.Root
		}
		if tab, err := a.newFileTab(pane, owner, p, root, line, true); err == nil {
			finish(tab)
		}
	})
}

func (a *App) fileIn(owner, p string) *fileTab {
	for _, model := range a.rightPane(owner).Tabs {
		if tab, ok := a.rightTabs[model.ID].(*fileTab); ok && tab.file.Path == p {
			return tab
		}
	}
	return nil
}

func (a *App) openFileTab(owner, p string, line int, user bool) (*fileTab, error) {
	if a.shutdown || !serverPath(p) {
		return nil, proto.Errorf(proto.CodeNotReady, "file view is unavailable")
	}
	p = path.Clean(p)
	a.AfterFrame()
	if !user {
		if tab := a.fileIn(centerOwner, p); tab != nil {
			a.targetFile(tab, line, false)
			return tab, nil
		}
	}
	tab := a.fileIn(owner, p)
	if tab != nil {
		a.targetFile(tab, line, user)
	} else {
		_, root := a.projectDirOf(owner)
		var err error
		tab, err = a.newFileTab(owner, owner, p, root, line, user)
		if err != nil {
			return nil, err
		}
	}
	if user {
		a.showDocument(tab)
		a.zoomOpened(owner, tab)
	}
	return tab, nil
}

func (a *App) targetFile(tab *fileTab, line int, user bool) {
	// An agent leaves the caret and scroll position of an edited file alone.
	if !user && (line <= 0 || tab.file.Edit != nil) {
		return
	}
	tab.file.Line, tab.file.Column, tab.file.Target = max(0, line), 0, true
	if line > 0 && tab.tail && tab.file.Edit == nil {
		tab.tail, tab.keepTop = false, 0
		a.readFile(tab, user)
	}
}

func (a *App) newFileTab(owner, session, p, root string, line int, user bool) (*fileTab, error) {
	tab := &fileTab{rightTabState: rightTabState{id: a.nextTab("f", &a.nextFile), owner: owner},
		file: &view.File{Path: p, Root: root, Line: max(0, line), Target: true}, tail: fsx.LogLike(path.Base(p)) && line <= 0}
	if owner == centerOwner {
		tab.session = session
	}
	model := view.RightTab{ID: tab.id, Kind: view.TabFile, Title: path.Base(p), Agent: !user, File: tab.file}
	if imagePath(p) {
		tab.image = &view.Image{Path: p, Root: root}
		model.Kind, model.File, model.Image = view.TabImage, nil, tab.image
	}
	if err := a.registerRightTab(tab, model); err != nil {
		return nil, err
	}
	a.readFile(tab, user)
	a.subscribeFile(tab, a.current)
	return tab, nil
}

// zoomOpened shows an image the user just opened over the window, when they
// asked for that (DESIGN §9.11.4). At once, while it still loads: one that
// came up later could take the keys from what they went on typing. Only the
// user's opens come here; an agent's never do (AGENTS.md invariant 4).
func (a *App) zoomOpened(owner string, tab *fileTab) {
	if tab.image != nil && a.m.Settings.AutoZoomImage && owner == a.rightSession {
		a.m.ZoomImage(tab.id)
	}
}

func (a *App) fileAction(act view.Action) {
	tab, _ := a.rightTabs[act.Tab].(*fileTab)
	if tab == nil {
		return
	}
	switch act.Kind {
	case view.DoFileReload:
		if tab.file.Dirty() && (a.current == nil || !a.live(a.current) || a.current.files == nil) {
			// Nothing to read: the text typed is not given up for that.
			tab.file.Edit.Problem = view.FileSaveOffline
			return
		}
		tab.keepTop = 0
		if tab.file.State == view.FileLoaded && tab.file.Code != nil && tab.file.Code.Buffer != nil {
			if top := topLine(tab.file.Code); top > 0 {
				tab.keepTop = top + 1
			}
		}
		a.readFile(tab, true)
	case view.DoFilePart:
		tab.tail = !tab.tail
		tab.keepTop = 0
		// Back to the head, back to the line a link went to; the tail
		// leaves it be (view.File.Line).
		tab.file.Target = !tab.tail && tab.file.Line > 0
		a.readFile(tab, true)
	case view.DoFileReveal:
		if browse, err := a.openBrowseTab(tab.sessionName(), path.Dir(tab.file.Path), path.Base(tab.file.Path), true); err == nil {
			a.openedFrom(browse, tab)
		}
	case view.DoFileDiff:
		a.openDiffFrom(tab, path.Dir(tab.file.Path), tab.file.Path, view.OpenInRight, a.now())
	case view.DoFileDownload:
		a.downloadFile(tab.file.Path)
	case view.DoImageCopy:
		a.copyImage(tab)
	}
}

// topLine is the line, from 0, at the top of st as it is scrolled.
func topLine(st *editor.State) int {
	y := st.ScrollY()
	lo, hi := 0, max(st.Buffer.LineCount()-1, 0)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if st.LineTop(mid) <= y {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

func fileError(err error) (view.FileState, string) {
	switch {
	case errors.Is(err, fsx.ErrNotFound):
		return view.FileNotFound, ""
	case errors.Is(err, fsx.ErrPermission):
		return view.FileNoPermission, ""
	case errors.Is(err, fsx.ErrNotRegular):
		return view.FileNotRegular, ""
	case errors.Is(err, fsx.ErrNoSFTP):
		return view.FileNoSFTP, ""
	default:
		return view.FileFailed, ""
	}
}

func fileKind(k fsx.Kind) string {
	switch k {
	case fsx.FIFO:
		return "FIFO"
	case fsx.Socket:
		return "socket"
	case fsx.Device:
		return "device"
	default:
		return "other"
	}
}

type fileResult struct {
	file      view.File
	image     view.Image
	imageData []byte // the bytes of the image decoded
	directory bool
	stamp     *fileStamp
	sum       *[sha256.Size]byte // of a text that can be edited
}

// fileStamp describes the entry when reading began, before any content I/O.
type fileStamp struct {
	modTime time.Time
	size    int64
	target  string
}

func (s fileStamp) matches(info fsx.Info) bool {
	return s.modTime.Equal(info.ModTime) && s.size == info.Size && s.target == info.Target
}

// loadFile does all server I/O, text processing and image decoding in a worker.
func loadFile(ctx context.Context, client *fsx.Client, p string, tail, image bool) fileResult {
	var out fileResult
	fail := func(err error) fileResult {
		out.stamp = nil
		out.file.State, out.file.Failure = fileError(err)
		var nr *fsx.NotRegularError
		if errors.As(err, &nr) {
			out.file.Kind = fileKind(nr.Kind)
		}
		out.image.State, out.image.Failure = out.file.State, out.file.Failure
		return out
	}
	info, err := client.Stat(ctx, p)
	if err != nil {
		return fail(err)
	}
	out.stamp = &fileStamp{modTime: info.ModTime, size: info.Size, target: info.Target}
	out.file.Symlink, out.file.Size, out.image.Size = info.Target, info.Size, info.Size
	kind := info.Kind
	if kind == fsx.Symlink {
		if info.TargetErr != nil {
			return fail(info.TargetErr)
		}
		kind = info.TargetKind
	}
	if kind == fsx.Dir {
		out.directory = true
		return out
	}
	if kind != fsx.File {
		return fail(&fsx.NotRegularError{Kind: kind})
	}
	limit := int64(textLimit)
	if image {
		limit = imageLimit
		// Lstat's size is the link text's length. ReadFile checks the target too.
		if info.Kind != fsx.Symlink && info.Size > limit {
			out.image.State = view.FileTooLarge
			out.file.State = out.image.State
			return out
		}
	}
	content, err := client.ReadFile(ctx, p, fsx.ReadOptions{Max: limit, Tail: tail && !image})
	if err != nil {
		return fail(err)
	}
	out.file.Size, out.image.Size = content.Info.Size, content.Info.Size
	if image {
		out.image = decodeFileImage(content)
		out.file.State = out.image.State
		if out.image.State == view.FileFailed {
			out.stamp = nil
		}
		if out.image.State == view.FileLoaded {
			out.imageData = content.Data
		}
		return out
	}
	headCut, tailCut := content.Truncated && !tail, content.Truncated && tail
	if content.Truncated {
		out.file.Part = view.PartHead
		if tail {
			out.file.Part = view.PartTail
		}
	}
	switch fsx.Classify(content.Data, headCut, tailCut) {
	case fsx.Binary:
		out.file.State = view.FileBinary
	case fsx.UnknownEncoding:
		out.file.State = view.FileUnknownEncoding
	default:
		raw := fsx.TextOf(content.Data, headCut, tailCut)
		out.file.CRLF = strings.Contains(raw, "\r\n")
		text, hidden := textsafe.Code(raw)
		buf := editor.NewBuffer(text)
		lang := editor.LanguageFor(path.Base(p))
		buf.SetLanguage(lang)
		if lang != nil {
			out.file.Lang = lang.Name
		}
		out.file.State, out.file.Hidden = view.FileLoaded, hidden
		out.file.Code = &editor.State{Buffer: buf, ReadOnly: true}
		out.file.ReadOnly = fileReadOnly(content.Data, content.Truncated, buf.String(), hidden, out.file.CRLF)
		if out.file.ReadOnly == view.FileEditable {
			sum := sha256.Sum256(content.Data)
			out.sum = &sum
		}
	}
	return out
}

func (a *App) readFile(tab *fileTab, user bool) {
	// Unsaved text is replaced only by the user's choice (ADR-0059).
	if tab.file.Dirty() && !user {
		return
	}
	editing := tab.file.Edit != nil
	tab.file.Edit = nil
	tab.generation++
	tab.stamp = nil
	tab.changeNamed = false
	generation := tab.generation
	tab.file.State, tab.file.Change = view.FileLoading, view.FileUnchanged
	tab.file.ChangedAt = time.Time{}
	if tab.image != nil {
		tab.image.State, tab.image.Change = view.FileLoading, view.FileUnchanged
		tab.image.ChangedAt = time.Time{}
	}
	c := a.current
	if c == nil || !a.live(c) || c.files == nil {
		tab.file.State, tab.file.Failure = view.FileFailed, ""
		if tab.image != nil {
			tab.image.State, tab.image.Failure = tab.file.State, tab.file.Failure
		}
		return
	}
	p, tail, image := tab.file.Path, tab.tail, tab.image != nil
	a.worker(func() {
		// Closing a tab discards this result; it must not cancel shared SFTP I/O.
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		result := loadFile(ctx, c.files, p, tail, image)
		a.o.Platform.Post(func() {
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation {
				return
			}
			if result.directory && user {
				owner := tab.sessionName()
				a.destroyRightTab(tab.id)
				a.openBrowse(owner, p, "")
				return
			}
			if result.directory {
				result.file.State, result.file.Kind = view.FileNotRegular, "directory"
				result.image.State = result.file.State
			}
			result.file.Path, result.file.Root = p, tab.file.Root
			tab.stamp, tab.sum, tab.wrote = result.stamp, result.sum, time.Time{}
			if (editing || tab.editOnLoad) && result.file.State == view.FileLoaded && result.file.ReadOnly == view.FileEditable {
				// Read again while being edited, it still is; made by the
				// user just now, it is from the start.
				result.file.Edit = &view.FileEdit{}
			}
			tab.editOnLoad = false
			result.file.Line, result.file.Column, result.file.Target = tab.file.Line, tab.file.Column, tab.file.Target
			result.file.CanDiff = fileCanDiff(c)
			result.file.Change, result.file.ChangedAt = tab.file.Change, tab.file.ChangedAt
			// The user's choice of the preview or the source outlives a reading
			// again, as an agent writing the file brings (ADR-0107).
			result.file.KeepView(tab.file)
			*tab.file = result.file
			if tab.file.State == view.FileLoaded {
				tab.file.KeepTop = tab.keepTop
			}
			tab.keepTop = 0
			if image {
				result.image.Path, result.image.Root = p, tab.image.Root
				result.image.Actual, result.image.Seen = tab.image.Actual, tab.image.Seen
				result.image.Change, result.image.ChangedAt = tab.image.Change, tab.image.ChangedAt
				*tab.image = result.image
				tab.imageData = result.imageData
			}
			if result.stamp != nil {
				a.subscribeFile(tab, c)
			}
		})
	})
}

func fileCanDiff(c *connection) bool {
	if c != nil {
		if s := c.serveClient(); s != nil {
			h, ready := s.Hello()
			return ready && h.Git.Available
		}
	}
	return false
}

func (a *App) subscribeFile(tab *fileTab, c *connection) {
	if c == nil || !a.live(c) || c.files == nil {
		return
	}
	if tab.connection == c && tab.stop != nil {
		if w := c.watches[path.Dir(tab.file.Path)]; w != nil {
			if w.failed {
				w.failed = false
				a.startWatch(c, w)
			}
			return
		}
	}
	if tab.stop != nil {
		tab.stop()
	}
	tab.connection = c
	tab.stop = a.watchDir(c, path.Dir(tab.file.Path), func(e chanb.FSEvent) {
		if e.Ended {
			if tab.stop != nil {
				tab.stop()
				tab.stop = nil
			}
			tab.connection = nil
		}
		named := slices.Contains(e.Paths, path.Base(tab.file.Path))
		if e.Overflow || e.Ended || named {
			a.checkFileChange(tab, c, named)
		}
	})
}

func (a *App) checkFileChange(tab *fileTab, c *connection, named bool) {
	tab.changeGeneration++
	tab.changeNamed = tab.changeNamed || named
	changeGeneration, generation, p := tab.changeGeneration, tab.generation, tab.file.Path
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		info, err := c.files.Stat(ctx, p)
		a.o.Platform.Post(func() {
			if !a.live(c) || a.rightTabs[tab.id] != tab || tab.generation != generation || tab.changeGeneration != changeGeneration {
				return
			}
			change := view.FileChanged
			if errors.Is(err, fsx.ErrNotFound) {
				change = view.FileRemoved
			} else if err != nil {
				return
			} else {
				a.subscribeFile(tab, c)
				// The tab's own save is told of too, shortly after it.
				own := !tab.wrote.IsZero() && a.now().Sub(tab.wrote) < ownWriteWindow
				if (!tab.changeNamed || own) && tab.stamp != nil && tab.stamp.matches(info) {
					// As read, or as the tab itself wrote it.
					tab.changeNamed = false
					return
				}
			}
			tab.changeNamed = false
			tab.file.Change, tab.file.ChangedAt, tab.file.CanDiff = change, a.now(), fileCanDiff(c)
			if tab.image != nil {
				tab.image.Change, tab.image.ChangedAt = change, tab.file.ChangedAt
			}
		})
	})
}

func (a *App) filesDisconnected(c *connection) {
	a.browsesDisconnected(c)
	a.diffsDisconnected(c)
	a.autosDisconnected(c)
	for _, registered := range a.rightTabs {
		if tab, ok := registered.(*fileTab); ok && tab.connection == c {
			tab.generation++
			if tab.stop != nil {
				tab.stop()
				tab.stop = nil
			}
			tab.connection = nil
		}
	}
}

func (a *App) filesReady(c *connection) {
	for _, registered := range a.rightTabs {
		if tab, ok := registered.(*fileTab); ok {
			replaced := tab.connection != c
			a.subscribeFile(tab, c)
			tab.file.CanDiff = fileCanDiff(c)
			if replaced && tab.file.State == view.FileLoading {
				a.readFile(tab, false)
			}
			if replaced {
				a.checkFileChange(tab, c, false)
			}
		}
	}
}
