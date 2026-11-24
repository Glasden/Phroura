package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"time"

	"github.com/egoist/mygo/transfer"

	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// ErrLocalDirectory distinguishes folders from unreadable local files.
var ErrLocalDirectory = errors.New("local directories cannot be uploaded")

type pasteBatch struct {
	tab                               *terminalTab
	connection                        *connection
	ctx                               context.Context
	cancel                            context.CancelFunc
	ready, started, visible, canceled bool
	timer                             func()
	files                             []view.PickedFile
	uploads                           []fsx.UploadFile
}

// uploadInput is what to paste for the uploaded paths, a paste each: Codex
// attaches an image only when a paste holds its path alone (measured on
// 0.162.1), while a shell and Claude Code read the same either way.
func uploadInput(paths []string) ([]string, bool) {
	if len(paths) == 0 {
		return nil, false
	}
	inputs := make([]string, len(paths))
	for i, p := range paths {
		input, ok := proto.ChatAttachmentInput(p)
		if !ok {
			return nil, false
		}
		inputs[i] = input
	}
	return inputs, true
}

// terminalPaste counts as typing once something goes into the terminal (§6.31):
// text now, files and images when pasteFinished pastes their paths.
func (a *App) terminalPaste(tab *terminalTab, d transfer.Data) bool {
	if files, _ := d.Files(); len(files) > 0 {
		a.pasteFiles(tab, files)
		return true
	}
	text, _ := d.Read(transfer.Text)
	if len(bytes.TrimSpace(text)) > 0 {
		a.noteTerminalInput(tab.connection, a.tabName(tab))
		return false
	}
	if png, _ := d.Read(transfer.PNG); len(png) > 0 {
		name := "paste-" + a.now().Format("150405") + ".png"
		a.preparePaste(tab, func() ([]LocalFile, error) { return []LocalFile{imageFile(name, png)}, nil }, false)
		return true
	}
	if len(text) > 0 {
		// Only whitespace, which the terminal pastes all the same.
		a.noteTerminalInput(tab.connection, a.tabName(tab))
	}
	return false
}

func imageFile(name string, data []byte) LocalFile {
	return LocalFile{Name: name, Size: int64(len(data)), Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }}
}

func (a *App) pasteFiles(tab *terminalTab, paths []string) {
	if len(paths) == 0 {
		return
	}
	paths = slices.Clone(paths)
	a.preparePaste(tab, func() ([]LocalFile, error) { return a.o.Platform.LocalFiles(paths) }, false)
}

func (a *App) pasteClipboardImage() {
	name := "paste-" + a.now().Format("150405") + ".png"
	a.preparePaste(a.terminals[a.m.Shown], func() ([]LocalFile, error) {
		data, err := a.o.Platform.ClipboardImage()
		if err != nil || len(data) == 0 {
			return nil, err
		}
		return []LocalFile{imageFile(name, data)}, nil
	}, true)
}

// Reserve a queue position before doing local I/O: a slower file dialog or
// clipboard read must not let a later paste overtake this one.
func (a *App) preparePaste(tab *terminalTab, prepare func() ([]LocalFile, error), clipboard bool) {
	if a.shutdown || tab == nil || a.tabName(tab) == "" {
		return
	}
	// The terminal's paste comes outside a frame: the view has yet to see
	// what this says.
	defer a.o.Platform.Post(func() {})
	c := tab.connection
	if c == nil || !a.live(c) || c.files == nil {
		a.notify(view.NoticeError, view.NoticeUploadOffline)
		return
	}
	ctx, cancel := context.WithCancel(c.ctx)
	b := &pasteBatch{tab: tab, connection: c, ctx: ctx, cancel: cancel}
	a.pastes = append(a.pastes, b)
	a.syncPasteCard()
	a.worker(func() {
		files, err := prepare()
		var total int64
		for _, f := range files {
			total += f.Size
		}
		chosen := err == nil && len(files) > 0
		noImage := clipboard && !chosen
		if chosen && ctx.Err() == nil && total > proto.PickConfirmBytes {
			chosen = a.o.Platform.ConfirmUpload(total)
		}
		a.o.Platform.Post(func() {
			if !a.hasPaste(b) || a.shutdown {
				return
			}
			if !a.live(c) {
				a.dropPastes(nil, c, true)
				return
			}
			if ctx.Err() != nil {
				a.removePaste(b)
				a.startPaste()
				return
			}
			if !chosen {
				switch {
				case noImage:
					a.notify(view.NoticeError, view.NoticeUploadNoImage)
				case errors.Is(err, ErrLocalDirectory):
					a.notify(view.NoticeError, view.NoticeUploadFolder)
				case err != nil:
					a.notify(view.NoticeError, view.NoticeUploadRead)
				}
				if err != nil {
					a.logf("paste preparation failed (%T)", err)
				}
				a.removePaste(b)
			} else {
				for _, f := range files {
					b.files = append(b.files, view.PickedFile{Name: f.Name, Size: f.Size})
					b.uploads = append(b.uploads, fsx.UploadFile{Name: f.Name, Open: f.Open})
				}
				b.ready = true
			}
			a.startPaste()
		})
	})
}

func (a *App) hasPaste(b *pasteBatch) bool { return slices.Contains(a.pastes, b) }

func (a *App) removePaste(b *pasteBatch) {
	b.cancel()
	if b.timer != nil {
		b.timer()
		b.timer = nil
	}
	a.pastes = slices.DeleteFunc(a.pastes, func(p *pasteBatch) bool { return p == b })
	a.syncPasteCard()
}

func (a *App) startPaste() {
	if a.shutdown || a.pasteRunning != nil || len(a.pastes) == 0 || !a.pastes[0].ready {
		return
	}
	b := a.pastes[0]
	if !a.live(b.connection) {
		a.dropPastes(nil, b.connection, true)
		return
	}
	a.pasteRunning, b.started = b, true
	b.timer = a.after(300*time.Millisecond, func() {
		if !a.shutdown && a.hasPaste(b) && a.live(b.connection) && !b.canceled {
			b.visible = true
			a.syncPasteCard()
		}
	})
	day := a.now().Format("20060102")
	a.worker(func() {
		uploaded, err := a.uploadTo(b.ctx, b.connection.files, "", day, b.uploads, func(i int, done int64) {
			a.o.Platform.Post(func() {
				if !a.shutdown && a.live(b.connection) && a.hasPaste(b) && !b.canceled && i < len(b.files) {
					b.files[i].Done = done
					a.syncPasteCard()
				}
			})
		})
		a.o.Platform.Post(func() { a.pasteFinished(b, uploaded, err) })
	})
}

func (a *App) pasteFinished(b *pasteBatch, uploaded []fsx.Uploaded, err error) {
	files := make([]proto.PickedFile, len(uploaded))
	paths := make([]string, len(uploaded))
	for i, u := range uploaded {
		files[i] = proto.PickedFile{Name: u.Name, Path: u.Path, Size: u.Size}
		paths[i] = u.Path
	}
	present := a.hasPaste(b)
	live := a.live(b.connection)
	// An ended session's tab stays, its terminal dropping what it is given.
	name := a.tabName(b.tab)
	target := name != "" && b.tab.term != nil && !a.m.Ended[name]
	if err == nil {
		inputs, valid := uploadInput(paths)
		if !a.shutdown && present && live && target && !b.canceled && valid {
			for _, input := range inputs {
				a.pasteText(b.tab.term, input)
			}
			a.noteTerminalInput(b.connection, name)
		} else {
			a.removeUploads(b.connection, files)
			if !a.shutdown && present && live && target && !b.canceled && !valid {
				a.notify(view.NoticeError, view.NoticeUploadPath)
			}
		}
	}
	if !a.shutdown && present {
		switch {
		case !live:
			a.dropPastes(nil, b.connection, true)
		case b.canceled || !target:
		case errors.Is(err, fsx.ErrLocalRead):
			a.notify(view.NoticeError, view.NoticeUploadRead)
		case err != nil:
			a.m.Notices = append(a.m.Notices, view.Notice{Level: view.NoticeError, Text: view.NoticeUploadFailed, Arg: b.files[0].Name})
		}
		if err != nil && !b.canceled {
			a.logf("paste upload failed (%T)", err)
		}
	}
	a.removePaste(b)
	if a.pasteRunning == b {
		a.pasteRunning = nil
	}
	a.startPaste()
}

// Removed active batches retain the transfer slot until its worker returns,
// so cancellation cleanup finishes before the next batch starts uploading.
func (a *App) dropPastes(tab *terminalTab, c *connection, offline bool) {
	dropped := false
	for _, b := range slices.Clone(a.pastes) {
		if (tab == nil || b.tab == tab) && (c == nil || b.connection == c) {
			dropped = true
			b.canceled = true
			a.removePaste(b)
		}
	}
	if dropped && offline && !a.shutdown {
		a.notify(view.NoticeError, view.NoticeUploadOffline)
	}
	a.syncPasteCard()
	a.startPaste()
}

func (a *App) syncPasteCard() {
	a.m.Upload = nil
	if a.shutdown || len(a.pastes) == 0 {
		return
	}
	b := a.pastes[0]
	name := a.tabName(b.tab)
	if !b.started || !b.visible || b.canceled || name == "" || !slices.Contains(a.m.VisibleSessions(), name) {
		return
	}
	a.m.Upload = &view.UploadCard{Session: name, Files: b.files, Queued: len(a.pastes) - 1}
}
