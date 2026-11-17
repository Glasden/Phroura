package app

import (
	"bytes"
	"image"
	"image/png"
	"math/rand/v2"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// noisyPNG is a PNG of w×h random pixels, which compress to nothing: as large as an
// image that comes in pieces.
func noisyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(r.Uint32())
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// serveImage has the fake serve answer chat.image with data, in pieces as §6.17 says.
func (f *chatServe) serveImage(mediaType string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.image = func(p proto.ChatImageParams) (proto.ChatImageResult, error) {
		size := int64(len(data))
		if p.From >= size {
			return proto.ChatImageResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid chat image range")
		}
		return proto.ChatImageResult{MediaType: mediaType, Size: size, From: p.From, Data: data[p.From:min(p.From+proto.ChatImageChunk, size)]}, nil
	}
}

func (f *chatServe) imageCalls() []proto.ChatImageParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.ChatImageParams(nil), f.images...)
}

// TestChatImageComesInPieces: an image the view asks for comes from the subscription,
// piece after piece, into a tile's image made small, and the bytes stay for the
// full-window view and the clipboard. Asking again asks the server nothing.
func TestChatImageComesInPieces(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	data := noisyPNG(t, 640, 480)
	if len(data) <= 2*proto.ChatImageChunk {
		t.Fatalf("the image is %d bytes, too small to come in three pieces", len(data))
	}
	h.f.serveImage("image/png", data)
	k := view.ChatImageKey{Offset: 200, ToolID: "toolu_1"}
	h.a.do(view.Action{Kind: view.DoChatImage, Session: "one", Image: &k})
	if im := pane.Images[k]; im == nil || im.State != view.ChatImageLoading {
		t.Fatalf("not on its way: %+v", im)
	}
	until(t, h.p.drain, func() bool { return pane.Images[k] != nil && pane.Images[k].State == view.ChatImageReady })
	im := pane.Images[k]
	if im.Thumb == nil || im.Width != 640 || im.Height != 480 || im.Format != "png" || im.Size != int64(len(data)) {
		t.Fatalf("image %+v", im)
	}
	if w, hh := im.Thumb.Size(); hh != chatThumbHeight || w != 320 {
		t.Fatalf("thumbnail %d×%d", w, hh)
	}
	calls := h.f.imageCalls()
	id := h.f.subscribes()[0].SubscriptionID
	if len(calls) != 3 || calls[0].From != 0 || calls[1].From != proto.ChatImageChunk || calls[2].From != 2*proto.ChatImageChunk {
		t.Fatalf("pieces %+v", calls)
	}
	for _, c := range calls {
		if c.SubscriptionID != id || c.Offset != 200 || c.ToolID != "toolu_1" || c.Image != 0 {
			t.Fatalf("piece %+v", c)
		}
	}
	h.a.do(view.Action{Kind: view.DoChatImage, Session: "one", Image: &k})
	h.p.drain()
	if len(h.f.imageCalls()) != 3 {
		t.Fatal("asked the server again")
	}

	// Whole for the full-window view, and let go of as it closes.
	h.a.do(view.Action{Kind: view.DoChatImageFull, Session: "one", Image: &k})
	until(t, h.p.drain, func() bool { return pane.Images[k].Full != nil })
	if w, hh := pane.Images[k].Full.Size(); w != 640 || hh != 480 {
		t.Fatalf("whole %d×%d", w, hh)
	}
	h.a.do(view.Action{Kind: view.DoChatImageFull, Session: "one"})
	if pane.Images[k].Full != nil {
		t.Fatal("kept whole after the view closed")
	}

	// The clipboard takes the bytes as they came.
	h.a.do(view.Action{Kind: view.DoChatImageCopy, Session: "one", Image: &k})
	until(t, h.p.drain, func() bool { return !h.a.copyingImage })
	h.p.mu.Lock()
	copied := h.p.clipboardImages
	h.p.mu.Unlock()
	if len(copied) != 1 || !bytes.Equal(copied[0], data) {
		t.Fatalf("copied %d images, not the one taken", len(copied))
	}

	// Another record: what was taken of this one goes.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:3", Start: 0, End: 10})
	until(t, h.p.drain, func() bool { return pane.Images == nil })
	if h.a.chats["one"].images.data != nil {
		t.Fatal("kept the bytes of another record")
	}
}

// TestChatUserImage: an image of a message of the user's is asked for by the message's
// row and no toolId (ADR-0041), as a tool's result's is otherwise.
func TestChatUserImage(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	data := noisyPNG(t, 32, 24)
	h.f.serveImage("image/png", data)
	k := view.ChatImageKey{Offset: 300, N: 1}
	h.a.do(view.Action{Kind: view.DoChatImage, Session: "one", Image: &k})
	until(t, h.p.drain, func() bool { return pane.Images[k] != nil && pane.Images[k].State == view.ChatImageReady })
	calls := h.f.imageCalls()
	if len(calls) != 1 || calls[0].Offset != 300 || calls[0].ToolID != "" || calls[0].Image != 1 {
		t.Fatalf("asked %+v", calls)
	}
}

// TestChatImageFailures: what the server can't give is said once and not asked for
// again; a failure it may get over is asked for again after a while; bytes that are
// not the image they claim fail; nothing of it goes to the log but the reason.
func TestChatImageFailures(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	var logged []string
	h.a.o.Logf = func(format string, args ...any) { logged = append(logged, format) }

	missing := view.ChatImageKey{Offset: 200, ToolID: "secret-tool"}
	h.a.do(view.Action{Kind: view.DoChatImage, Session: "one", Image: &missing})
	until(t, h.p.drain, func() bool { return pane.Images[missing].State == view.ChatImageFailed })

	h.f.mu.Lock()
	h.f.image = func(proto.ChatImageParams) (proto.ChatImageResult, error) {
		return proto.ChatImageResult{}, proto.Errorf(proto.CodeBusy, "busy")
	}
	h.f.mu.Unlock()
	k := view.ChatImageKey{Offset: 200, ToolID: "toolu_2"}
	h.a.do(view.Action{Kind: view.DoChatImage, Session: "one", Image: &k})
	until(t, h.p.drain, func() bool { return len(h.f.imageCalls()) == 2 && pane.Images[k] == nil })
	if !h.a.chats["one"].images.paused {
		t.Fatal("no wait after the failure")
	}
	// The tile asks again at once; the Chat waits.
	data := noisyPNG(t, 8, 8)
	h.f.serveImage("image/png", data)
	h.a.do(view.Action{Kind: view.DoChatImage, Session: "one", Image: &k})
	h.p.drain()
	if len(h.f.imageCalls()) != 2 {
		t.Fatal("asked again without waiting")
	}
	h.fireTimers()
	until(t, h.p.drain, func() bool { return pane.Images[k].State == view.ChatImageReady })

	lie := view.ChatImageKey{Offset: 200, ToolID: "toolu_3"}
	h.f.serveImage("image/jpeg", data)
	h.a.do(view.Action{Kind: view.DoChatImage, Session: "one", Image: &lie})
	until(t, h.p.drain, func() bool { return pane.Images[lie].State == view.ChatImageFailed })

	for _, l := range logged {
		if bytes.Contains([]byte(l), []byte("secret")) {
			t.Fatalf("logged %q", l)
		}
	}
}

// TestChatImageWaitsForTheSubscription: asked for while the Chat has no subscription,
// an image comes once it has one; one whose subscription goes as it comes is asked
// for again on the next.
func TestChatImageWaitsForTheSubscription(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.f.serveImage("image/png", noisyPNG(t, 8, 8))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.p.drain()
	k := view.ChatImageKey{Offset: 200, ToolID: "toolu_1"}
	h.a.chatImage("one", "", &k)
	h.p.drain()
	if len(h.f.imageCalls()) != 0 || pane.Images[k].State != view.ChatImageLoading {
		t.Fatal("asked with no subscription")
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	id := h.f.subscribes()[1].SubscriptionID
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 100, End: 300, Rows: []proto.ChatRow{
		{Offset: 100, Kind: proto.ChatKindUser, Text: "hello"}, {Offset: 200, Kind: proto.ChatKindText, Text: "hi"}}})
	until(t, h.p.drain, func() bool { return pane.Images[k] != nil && pane.Images[k].State == view.ChatImageReady })
	if calls := h.f.imageCalls(); len(calls) != 1 || calls[0].SubscriptionID != id {
		t.Fatalf("calls %+v", calls)
	}
}

// TestChatImagesKeepSoMany: past chatImagesMost the first taken go, from the pane too,
// but never the one the full-window view shows.
func TestChatImagesKeepSoMany(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	cs := h.a.chats["one"]
	pane.Images = map[view.ChatImageKey]*view.ChatImage{}
	key := func(i int) view.ChatImageKey { return view.ChatImageKey{Offset: int64(i), ToolID: "t"} }
	for i := range chatImagesMost {
		pane.Images[key(i)] = &view.ChatImage{State: view.ChatImageReady}
		h.a.chatImageKeep(cs, key(i), []byte{1})
	}
	cs.images.full, cs.images.fullOn = key(0), true
	pane.Images[key(chatImagesMost)] = &view.ChatImage{State: view.ChatImageReady}
	h.a.chatImageKeep(cs, key(chatImagesMost), []byte{1})
	if len(cs.images.data) != chatImagesMost || cs.images.data[key(0)] == nil || cs.images.data[key(1)] != nil || pane.Images[key(1)] != nil {
		t.Fatalf("kept %d, the first %v, the second %v", len(cs.images.data), cs.images.data[key(0)] != nil, cs.images.data[key(1)] != nil)
	}
	big := make([]byte, chatImagesBytes)
	pane.Images[key(1000)] = &view.ChatImage{State: view.ChatImageReady}
	h.a.chatImageKeep(cs, key(1000), big)
	// All the others go but the one shown whole; the newest stays even alone too large.
	if len(cs.images.data) != 2 || cs.images.data[key(1000)] == nil || cs.images.data[key(0)] == nil {
		t.Fatalf("kept %d", len(cs.images.data))
	}
}

// TestChatThumbCrops: a tile's image is made at most chatThumbHeight tall, cropped to
// what its tile shows of it; what doesn't decode, or is too large, fails.
func TestChatThumbCrops(t *testing.T) {
	encode := func(w, h int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	for _, tc := range []struct{ w, h, tw, th int }{
		{1000, 100, 200, 100}, // wider than twice its height: cropped to 2:1
		{100, 1000, 100, 133}, // narrower than three quarters: cropped to 3:4
		{1600, 1200, 320, 240},
		{40, 30, 40, 30}, // small stays as it is
	} {
		im := chatThumb(encode(tc.w, tc.h))
		if im.State != view.ChatImageReady || im.Width != tc.w || im.Height != tc.h {
			t.Fatalf("%d×%d: %+v", tc.w, tc.h, im)
		}
		if w, h := im.Thumb.Size(); w != tc.tw || h != tc.th {
			t.Errorf("%d×%d made %d×%d, want %d×%d", tc.w, tc.h, w, h, tc.tw, tc.th)
		}
	}
	if im := chatThumb([]byte("no image")); im.State != view.ChatImageFailed {
		t.Fatal("decoded what is no image")
	}
	if im := chatThumb(encode(chatImageSide+1, 1)); im.State != view.ChatImageFailed {
		t.Fatal("decoded one too large")
	}
}
