package app

import (
	"bytes"
	"context"
	"image"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"

	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// The images the agent read show in its Chat as tiles (ADR-0039): the app takes each
// from the server as its tile is built, made small for it, and keeps what it took, in
// memory only (AGENTS.md invariant 3), for the full-window view and the clipboard.

const (
	// chatImagesMost and chatImagesBytes bound what a Chat keeps of its images, the
	// first taken going first: a tile on the screen whose image went asks for it again.
	chatImagesMost  = 64
	chatImagesBytes = 32 << 20
	// chatThumbHeight is how many pixels tall a tile's image is made, enough for a
	// tile on a screen of twice the density at a Chat zoomed in.
	chatThumbHeight = 240
	// chatImageSide is the largest an image's side may be, as the right pane's
	// (decodeFileImage): decoding one larger takes too much memory.
	chatImageSide = 8000
	// chatImagePause is how long a Chat waits after a failure the server may get
	// over before it asks for an image again.
	chatImagePause = 2 * time.Second
)

// chatImages is what the app does with a Chat's images. UI thread.
type chatImages struct {
	// data are the images taken, as the server sent them, and order the keys of
	// them, the first taken first.
	data  map[view.ChatImageKey][]byte
	order []view.ChatImageKey
	bytes int
	// queue is the images asked for and not yet taken, in the order asked; busy
	// says that one is on its way, paused that the Chat waits after a failure.
	queue  []view.ChatImageKey
	busy   bool
	paused bool
	// serial goes up as the images are let go of, for what comes back late.
	serial int
	// full is the image decoded whole for the full-window view, while one is.
	full   view.ChatImageKey
	fullOn bool
}

// chatImage takes the view's asking for an image of name's Chat, a tool's result's or,
// with no ToolID, a message of the user's (ADR-0041): it is on its way from then, and
// comes as soon as the Chat can ask the server. UI thread.
func (a *App) chatImage(name, tab string, k *view.ChatImageKey) {
	cs := a.chatRecord(name, tab)
	if cs == nil || k == nil || len(k.ToolID) > proto.MaxChatToolBytes || k.Offset < 0 || k.N < 0 {
		return
	}
	if cs.pane.Images[*k] != nil {
		return
	}
	if cs.pane.Images == nil {
		cs.pane.Images = map[view.ChatImageKey]*view.ChatImage{}
	}
	cs.pane.Images[*k] = &view.ChatImage{State: view.ChatImageLoading}
	if data := cs.images.data[*k]; data != nil {
		// Taken already, and the pane let go of it as it let go of its rows.
		a.chatImageDecode(cs, *k, data)
		return
	}
	cs.images.queue = append(cs.images.queue, *k)
	a.chatImagesPump(cs)
}

// chatImagesDrop lets go of all a Chat has of its images, as its rows go: what comes
// back of them is dropped.
func (a *App) chatImagesDrop(cs *chatState) {
	cs.images = chatImages{serial: cs.images.serial + 1}
	cs.pane.Images = nil
}

// chatImagesPump asks the server for the next image a Chat waits for, if it can: one at
// a time, each piece a call of the Chat's queue, so that the Chat's other calls go
// between them.
func (a *App) chatImagesPump(cs *chatState) {
	st := &cs.images
	c := a.current
	if st.busy || st.paused || len(st.queue) == 0 || a.shutdown || cs.id == "" || !cs.known || c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	k := st.queue[0]
	st.queue = st.queue[1:]
	st.busy = true
	id, serial, q := cs.id, st.serial, c.chatQueue
	p := proto.ChatImageParams{SubscriptionID: id, Offset: k.Offset, ToolID: k.ToolID, Image: k.N}
	var data []byte
	var mediaType string
	var size int64
	var piece func()
	piece = func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		res, err := q.serve.Image(ctx, p)
		cancel()
		switch {
		case err == nil && data != nil && (res.MediaType != mediaType || res.Size != size):
			// The record line is fixed once written: another image now is not one.
			err = proto.Errorf(proto.CodeInvalidParams, "chat image changed")
		case err == nil && data == nil:
			mediaType, size, data = res.MediaType, res.Size, make([]byte, 0, res.Size)
		}
		if err == nil {
			data = append(data, res.Data...)
			if int64(len(data)) < size {
				p.From = int64(len(data))
				q.add(a.worker, piece)
				return
			}
		}
		a.o.Platform.Post(func() { a.chatImageTaken(cs, id, serial, k, mediaType, data, err) })
	}
	q.add(a.worker, piece)
}

// chatImageTaken takes what came back for an image. UI thread.
func (a *App) chatImageTaken(cs *chatState, id string, serial int, k view.ChatImageKey, mediaType string, data []byte, err error) {
	st := &cs.images
	if a.shutdown || st.serial != serial {
		return
	}
	st.busy = false
	defer a.chatImagesPump(cs)
	im := cs.pane.Images[k]
	if im == nil {
		return
	}
	if cs.id != id {
		// The subscription went as the image came: the next one asks again.
		st.queue = append([]view.ChatImageKey{k}, st.queue...)
		return
	}
	if err != nil {
		a.logf("chat image failed (%s)", codeReason(err))
		if e, ok := proto.AsError(err); ok && chatImageFinal(e.Code) {
			im.State = view.ChatImageFailed
			a.AfterFrame()
			return
		}
		// The tile asks for it again, once the Chat is done waiting.
		delete(cs.pane.Images, k)
		st.paused = true
		a.after(chatImagePause, func() {
			if st.serial == serial {
				st.paused = false
				a.AfterFrame()
			}
		})
		a.AfterFrame()
		return
	}
	if format, _, _, ok := fsx.ImageConfig(data); !ok || "image/"+format != mediaType {
		im.State = view.ChatImageFailed
		a.AfterFrame()
		return
	}
	a.chatImageKeep(cs, k, data)
	a.chatImageDecode(cs, k, data)
}

// chatImageFinal says that asking again for an image would get the same answer.
func chatImageFinal(code int) bool {
	return code == proto.CodeNotFound || code == proto.CodeInvalidParams || code == proto.CodeUnsupported || code == proto.CodeTooLarge
}

// chatImageKeep keeps an image taken, letting go of the first taken while there are
// too many: never the one the full-window view shows.
func (a *App) chatImageKeep(cs *chatState, k view.ChatImageKey, data []byte) {
	st := &cs.images
	if st.data == nil {
		st.data = map[view.ChatImageKey][]byte{}
	}
	st.data[k] = data
	st.order = append(st.order, k)
	st.bytes += len(data)
	for i := 0; i < len(st.order) && (len(st.order) > chatImagesMost || st.bytes > chatImagesBytes); {
		old := st.order[i]
		if old == k || st.fullOn && old == st.full {
			i++
			continue
		}
		st.bytes -= len(st.data[old])
		delete(st.data, old)
		delete(cs.pane.Images, old)
		st.order = slices.Delete(st.order, i, i+1)
	}
}

// chatImageDecode makes an image taken small for its tile, off the UI thread.
func (a *App) chatImageDecode(cs *chatState, k view.ChatImageKey, data []byte) {
	serial := cs.images.serial
	a.worker(func() {
		im := chatThumb(data)
		a.o.Platform.Post(func() {
			if a.shutdown || cs.images.serial != serial || cs.pane.Images[k] == nil {
				return
			}
			cs.pane.Images[k] = im
			a.AfterFrame()
		})
	})
}

// chatThumb decodes an image as the right pane's view does (ui.DecodeBitmap), upright,
// and makes it chatThumbHeight tall at most, cropped about its middle to what its tile
// shows of it (view.chatShotSize): no narrower than three quarters of its height, nor
// wider than twice it.
func chatThumb(data []byte) *view.ChatImage {
	failed := &view.ChatImage{State: view.ChatImageFailed}
	format, w, h, ok := fsx.ImageConfig(data)
	if !ok || w > chatImageSide || h > chatImageSide {
		return failed
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return failed
	}
	if o := jpegOrientation(data); o > 1 {
		img = orientImage(img, o)
	}
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	crop := b
	if w > 2*h {
		cw := 2 * h
		crop = image.Rect(b.Min.X+(w-cw)/2, b.Min.Y, b.Min.X+(w-cw)/2+cw, b.Max.Y)
	} else if 4*w < 3*h {
		ch := w * 4 / 3
		crop = image.Rect(b.Min.X, b.Min.Y+(h-ch)/2, b.Max.X, b.Min.Y+(h-ch)/2+ch)
	}
	th := min(crop.Dy(), chatThumbHeight)
	tw := max(1, crop.Dx()*th/crop.Dy())
	thumb := image.NewRGBA(image.Rect(0, 0, tw, th))
	draw.CatmullRom.Scale(thumb, thumb.Rect, img, crop, draw.Src, nil)
	return &view.ChatImage{State: view.ChatImageReady, Thumb: ui.NewBitmap(thumb), Width: w, Height: h, Format: format, Size: int64(len(data))}
}

// chatImageFull decodes an image whole for the full-window view, and lets go of any
// other decoded whole; nil lets go of them all, as the view closes. UI thread.
func (a *App) chatImageFull(name, tab string, k *view.ChatImageKey) {
	cs := a.chatRecord(name, tab)
	if cs == nil {
		return
	}
	st := &cs.images
	for key, im := range cs.pane.Images {
		if k == nil || key != *k {
			im.Full = nil
		}
	}
	st.fullOn = false
	if k == nil {
		return
	}
	im, data := cs.pane.Images[*k], st.data[*k]
	if im == nil || im.State != view.ChatImageReady || data == nil {
		return
	}
	st.full, st.fullOn = *k, true
	if im.Full != nil {
		return
	}
	key, serial := *k, st.serial
	a.worker(func() {
		bitmap, err := ui.DecodeBitmap(data)
		a.o.Platform.Post(func() {
			im := cs.pane.Images[key]
			if a.shutdown || st.serial != serial || !st.fullOn || st.full != key || im == nil {
				return
			}
			if err != nil {
				im.State, im.Thumb = view.ChatImageFailed, nil
			} else {
				im.Full = bitmap
			}
			a.AfterFrame()
		})
	})
}

// chatImageCopy puts an image of a Chat on the clipboard as the right pane's view does
// (copyImage): the bytes taken, one copy at a time. UI thread.
func (a *App) chatImageCopy(name, tab string, k *view.ChatImageKey) {
	if cs := a.chatRecord(name, tab); cs != nil && k != nil {
		a.copyImageData(cs.images.data[*k])
	}
}
