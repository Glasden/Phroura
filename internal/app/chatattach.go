package app

import (
	"context"
	"errors"
	"io"
	"path"
	"slices"
	"strings"
	"sync"

	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// Preparation and transfer each keep their order within a Chat. A removed
// transfer keeps its slot until cancellation has cleaned up its partial file.
type chatAttachState struct {
	next, revision int
	pending        []chatAttachPreparation
	preparing      bool
	files          map[int]*chatAttachFile
	running        *chatAttachFile
	deleting       []*chatAttachFile
	cleaning       bool
}

type chatAttachPreparation struct {
	c       *connection
	prepare func() ([]LocalFile, error)
}

type chatAttachFile struct {
	id    int
	local LocalFile
	c     *connection
	// Apps belong to one SSH target, across reconnects. Keep the target with
	// the path too, so a path can never be sent to a different host.
	host, day string
	uploaded  proto.PickedFile
	ctx       context.Context
	cancel    context.CancelFunc
}

func (a *App) chatAttach(action view.Action) {
	cs, c := a.chats[action.Session], a.current
	if a.shutdown {
		return
	}
	if cs != nil {
		spec, _ := proto.LookupAgent(cs.agent)
		if !spec.ChatAttachments {
			return
		}
	}
	if cs == nil || !cs.pane.On || c == nil || !a.live(c) || c.files == nil {
		a.notify(view.NoticeError, view.NoticeUploadOffline)
		return
	}
	var prepare func() ([]LocalFile, error)
	switch action.Kind {
	case view.DoChatAttach:
		prepare = func() ([]LocalFile, error) { return a.o.Platform.ChooseFiles(true, nil) }
	case view.DoChatAttachFiles:
		var paths []string
		if action.Files != nil {
			paths = slices.Clone(*action.Files)
		}
		prepare = func() ([]LocalFile, error) { return a.o.Platform.LocalFiles(paths) }
	case view.DoChatAttachPaste:
		name := "paste-" + a.now().Format("150405") + ".png"
		prepare = func() ([]LocalFile, error) {
			paths, err := a.o.Platform.ClipboardFiles()
			if err != nil {
				return nil, err
			}
			if len(paths) > 0 {
				return a.o.Platform.LocalFiles(paths)
			}
			data, err := a.o.Platform.ClipboardImage()
			if err != nil || len(data) == 0 {
				return nil, err
			}
			return []LocalFile{imageFile(name, data)}, nil
		}
	default:
		return
	}
	cs.attach.pending = append(cs.attach.pending, chatAttachPreparation{c, prepare})
	a.chatAttachPrepare(cs)
}

func (a *App) chatAttachPrepare(cs *chatState) {
	if a.shutdown || cs.attach.preparing || len(cs.attach.pending) == 0 {
		return
	}
	pending := cs.attach.pending[0]
	cs.attach.pending = cs.attach.pending[1:]
	cs.attach.preparing = true
	room := view.ChatAttachMost - len(cs.pane.Attachments)
	a.worker(func() {
		files, err := pending.prepare()
		most := len(files) > room
		if most {
			files = files[:room]
		}
		var total int64
		for _, f := range files {
			total += f.Size
		}
		chosen := err == nil && len(files) > 0 && pending.c.ctx.Err() == nil
		if chosen && total > proto.PickConfirmBytes {
			chosen = a.o.Platform.ConfirmUpload(total)
		}
		a.o.Platform.Post(func() {
			cs.attach.preparing = false
			spec, _ := proto.LookupAgent(cs.agent)
			if a.shutdown || !spec.ChatAttachments {
				return
			}
			if _, ok := a.chatName(cs); !ok {
				return
			}
			defer a.AfterFrame()
			defer a.chatAttachPrepare(cs)
			if !a.live(pending.c) || pending.c.files == nil {
				a.notify(view.NoticeError, view.NoticeUploadOffline)
				return
			}
			if most {
				a.m.Notices = append(a.m.Notices, view.Notice{Level: view.NoticeError, Text: view.NoticeChatAttachMost, Count: view.ChatAttachMost})
			}
			if !chosen {
				switch {
				case errors.Is(err, ErrLocalDirectory):
					a.notify(view.NoticeError, view.NoticeUploadFolder)
				case err != nil:
					a.notify(view.NoticeError, view.NoticeUploadRead)
				}
				if err != nil {
					a.logf("chat attachment preparation failed (%T)", err)
				}
				return
			}
			if cs.attach.files == nil {
				cs.attach.files = map[int]*chatAttachFile{}
			}
			day := a.now().Format("20060102")
			for _, f := range files {
				cs.attach.next++
				id := cs.attach.next
				ctx, cancel := context.WithCancel(pending.c.ctx)
				cs.attach.files[id] = &chatAttachFile{id: id, local: f, c: pending.c, host: a.o.Host, day: day, ctx: ctx, cancel: cancel}
				cs.pane.Attachments = append(cs.pane.Attachments, view.ChatAttachment{ID: id, Name: f.Name, Size: f.Size, Image: chatAttachImage(f.Name), State: view.ChatAttachUploading})
				a.chatAttachDecode(cs, id, f)
			}
			cs.attach.revision++
			a.chatAttachStart(cs)
		})
	})
}

func chatAttachImage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

// Decoding belongs to the draft, independently of transfer order or outcome.
// A failed or completed upload must not cancel a thumbnail still being read.
func (a *App) chatAttachDecode(cs *chatState, id int, f LocalFile) {
	if !chatAttachImage(f.Name) || f.Size > imageLimit {
		return
	}
	a.worker(func() {
		thumb := chatAttachThumb(a.ctx, f)
		a.o.Platform.Post(func() {
			if a.shutdown {
				return
			}
			if _, ok := a.chatName(cs); !ok {
				return
			}
			if card := chatAttachCard(cs, id); card != nil {
				card.Thumb, card.Format = thumb.Bitmap, thumb.Format
				a.AfterFrame()
			}
		})
	})
}

// chatAttachThumb decodes an image attached, whole, for its card and the full-window
// view (ADR-0041): Bitmap is nil if it can't be.
func chatAttachThumb(ctx context.Context, f LocalFile) view.Image {
	if !chatAttachImage(f.Name) || f.Size > imageLimit {
		return view.Image{}
	}
	data := chatAttachRead(ctx, f)
	if data == nil {
		return view.Image{}
	}
	return decodeFileImage(fsx.Content{Info: fsx.Info{Size: int64(len(data))}, Data: data})
}

// chatAttachRead reads an attachment's file on this machine, imageLimit bytes and one
// more at most: nil if it can't. Off the UI thread.
func chatAttachRead(ctx context.Context, f LocalFile) []byte {
	reader, err := f.Open()
	if err != nil || reader == nil {
		return nil
	}
	closeReader := sync.OnceValue(reader.Close)
	stop := context.AfterFunc(ctx, func() { _ = closeReader() })
	defer stop()
	defer closeReader()
	data, err := io.ReadAll(io.LimitReader(reader, imageLimit+1))
	if err != nil {
		return nil
	}
	return data
}

// chatAttachCopy puts an image attached in name's Chat on the clipboard, as the
// full-window view asks (ADR-0041): its file's bytes, read again off the UI thread,
// as the right pane's copy takes a file's. UI thread.
func (a *App) chatAttachCopy(name string, id int) {
	cs := a.chats[name]
	if cs == nil || a.shutdown || a.copyingImage {
		return
	}
	f := cs.attach.files[id]
	if f == nil || !chatAttachImage(f.local.Name) || f.local.Size > imageLimit {
		return
	}
	local := f.local
	a.worker(func() {
		data := chatAttachRead(a.ctx, local)
		a.o.Platform.Post(func() {
			if data == nil || len(data) > imageLimit {
				a.notify(view.NoticeError, view.NoticeImageCopyFailed)
				return
			}
			a.copyImageData(data)
		})
	})
}

func chatAttachCard(cs *chatState, id int) *view.ChatAttachment {
	for i := range cs.pane.Attachments {
		if cs.pane.Attachments[i].ID == id {
			return &cs.pane.Attachments[i]
		}
	}
	return nil
}

func (a *App) chatAttachStart(cs *chatState) {
	if a.shutdown || cs.attach.running != nil || cs.attach.cleaning {
		return
	}
	if len(cs.attach.deleting) > 0 {
		deleting := cs.attach.deleting
		cs.attach.deleting = nil
		cs.attach.cleaning = true
		c := deleting[0].c
		if a.current != nil && a.live(a.current) && deleting[0].host == a.o.Host {
			c = a.current
		}
		a.worker(func() {
			for _, f := range deleting {
				target := f.c
				if f.host == deleting[0].host {
					target = c
				}
				a.removeUploadPaths(target, []string{f.uploaded.Path})
			}
			a.o.Platform.Post(func() {
				cs.attach.cleaning = false
				a.chatAttachStart(cs)
			})
		})
		return
	}
	for i := range cs.pane.Attachments {
		card := &cs.pane.Attachments[i]
		if card.State != view.ChatAttachUploading {
			continue
		}
		f := cs.attach.files[card.ID]
		if f == nil {
			card.State = view.ChatAttachFailed
			continue
		}
		if !a.live(f.c) || f.ctx.Err() != nil {
			card.State = view.ChatAttachFailed
			f.cancel()
			continue
		}
		cs.attach.running = f
		a.worker(func() {
			uploaded, err := a.uploadTo(f.ctx, f.c.files, "", f.day, []fsx.UploadFile{{Name: f.local.Name, Open: f.local.Open}}, func(_ int, done int64) {
				a.o.Platform.Post(func() {
					if a.shutdown || cs.attach.files[f.id] != f {
						return
					}
					if card := chatAttachCard(cs, f.id); card != nil && card.State == view.ChatAttachUploading {
						card.Done = done
						a.AfterFrame()
					}
				})
			})
			a.o.Platform.Post(func() { a.chatAttachFinished(cs, f, uploaded, err) })
		})
		return
	}
}

func (a *App) chatAttachFinished(cs *chatState, f *chatAttachFile, uploaded []fsx.Uploaded, err error) {
	canceled := f.ctx.Err() != nil
	f.cancel()
	if cs.attach.running == f {
		cs.attach.running = nil
	}
	card := chatAttachCard(cs, f.id)
	present := cs.attach.files[f.id] == f && card != nil
	_, exists := a.chatName(cs)
	if err == nil && len(uploaded) == 1 {
		u := uploaded[0]
		f.uploaded = proto.PickedFile{Name: u.Name, Path: u.Path, Size: u.Size}
		if !a.shutdown && exists && present && a.live(f.c) && !canceled {
			card.Done, card.State = u.Size, view.ChatAttachReady
		} else {
			cs.attach.deleting = append(cs.attach.deleting, f)
			if present {
				card.State = view.ChatAttachFailed
			}
		}
	} else if present {
		card.State = view.ChatAttachFailed
	}
	if err != nil && present {
		a.logf("chat attachment upload failed (%T)", err)
	}
	a.chatAttachStart(cs)
	if !a.shutdown && exists {
		a.AfterFrame()
	}
}

func (a *App) chatAttachRemove(name string, id int) {
	cs := a.chats[name]
	if cs == nil {
		return
	}
	if f := cs.attach.files[id]; f != nil {
		f.cancel()
		if f.uploaded.Path != "" {
			cs.attach.deleting = append(cs.attach.deleting, f)
		}
		delete(cs.attach.files, id)
	}
	cs.pane.Attachments = slices.DeleteFunc(cs.pane.Attachments, func(card view.ChatAttachment) bool { return card.ID == id })
	cs.attach.revision++
	a.chatAttachStart(cs)
	a.AfterFrame()
}

func (a *App) chatAttachDrop(cs *chatState) {
	for _, f := range cs.attach.files {
		f.cancel()
		if f.uploaded.Path != "" {
			cs.attach.deleting = append(cs.attach.deleting, f)
		}
	}
	cs.attach.files, cs.attach.pending = nil, nil
	cs.pane.Attachments = nil
	cs.attach.revision++
	a.chatAttachStart(cs)
}

// chatAttachInputs is what a send pastes for the box's attachments, one path a paste
// in the order added, or false when they can't go. imageWait, the agent's
// ChatImageWait, marks the image paths the send waits for (ADR-0042). UI thread.
func (a *App) chatAttachInputs(cs *chatState, spec proto.AgentSpec) ([]chatInput, bool) {
	paths, ok := a.chatAttachPaths(cs)
	if !ok || len(paths) == 0 {
		return nil, ok
	}
	texts, ok := uploadInput(paths)
	if !ok {
		a.chatSendRefused(cs, view.ChatSendFailed)
		return nil, false
	}
	inputs := make([]chatInput, len(texts))
	for i, text := range texts {
		inputs[i] = chatInput{text: text, image: spec.ChatImageWait && spec.ChatImagePath(paths[i])}
	}
	return inputs, true
}

// chatAttachPaths returns the uploaded server paths in the order the user added them.
func (a *App) chatAttachPaths(cs *chatState) ([]string, bool) {
	if !view.ChatAttachReadyAll(cs.pane.Attachments) {
		return nil, false
	}
	var paths []string
	valid := true
	for i := range cs.pane.Attachments {
		card := &cs.pane.Attachments[i]
		f := cs.attach.files[card.ID]
		if f == nil || f.host != a.o.Host {
			card.State = view.ChatAttachFailed
			valid = false
			continue
		}
		paths = append(paths, f.uploaded.Path)
	}
	if !valid {
		a.AfterFrame()
		return nil, false
	}
	return paths, true
}
