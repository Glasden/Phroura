package app

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"golang.org/x/image/bmp"

	"phroura/internal/ui/view"
)

// cornerImage is a 3×2 image red at its top left corner, white elsewhere.
func cornerImage() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for y := range 2 {
		for x := range 3 {
			img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	img.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withOrientation adds an EXIF segment with orientation o to a JPEG.
func withOrientation(t *testing.T, jpg []byte, o uint16) []byte {
	t.Helper()
	var tiff bytes.Buffer
	tiff.WriteString("II")
	binary.Write(&tiff, binary.LittleEndian, uint16(42))
	binary.Write(&tiff, binary.LittleEndian, uint32(8))
	binary.Write(&tiff, binary.LittleEndian, uint16(1))
	binary.Write(&tiff, binary.LittleEndian, uint16(0x0112))
	binary.Write(&tiff, binary.LittleEndian, uint16(3))
	binary.Write(&tiff, binary.LittleEndian, uint32(1))
	binary.Write(&tiff, binary.LittleEndian, uint32(o))
	binary.Write(&tiff, binary.LittleEndian, uint32(0))
	segment := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	var out bytes.Buffer
	out.Write(jpg[:2])
	out.Write([]byte{0xff, 0xe1})
	binary.Write(&out, binary.BigEndian, uint16(len(segment)+2))
	out.Write(segment)
	out.Write(jpg[2:])
	return out.Bytes()
}

func TestClipboardPNG(t *testing.T) {
	asPNG := encodePNG(t, cornerImage())
	got, err := clipboardPNG(asPNG)
	if err != nil || !bytes.Equal(got, asPNG) {
		t.Fatalf("a PNG did not pass as it is: %v", err)
	}
	var gifData, bmpData, jpgData bytes.Buffer
	if err := gif.Encode(&gifData, cornerImage(), nil); err != nil {
		t.Fatal(err)
	}
	if err := bmp.Encode(&bmpData, cornerImage()); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpgData, cornerImage(), &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAAwA0JaQAA3AA/vuUAAA=")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		w, h int
	}{{"gif", gifData.Bytes(), 3, 2}, {"bmp", bmpData.Bytes(), 3, 2}, {"jpeg", jpgData.Bytes(), 3, 2}, {"webp", webp, 1, 1}} {
		out, err := clipboardPNG(tc.data)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("%s: not a PNG: %v", tc.name, err)
		}
		if b := img.Bounds(); b.Dx() != tc.w || b.Dy() != tc.h {
			t.Fatalf("%s: %v", tc.name, b)
		}
	}
	if _, err := clipboardPNG([]byte("not an image")); err == nil {
		t.Fatal("no error for what is no image")
	}
}

// TestClipboardPNGUpright checks that a JPEG copies upright, as its tab shows
// it, for each EXIF orientation: where the top left corner of what was shot,
// red, ends up.
func TestClipboardPNGUpright(t *testing.T) {
	// A block rather than a pixel: JPEG blurs colors over a few pixels.
	shot := image.NewRGBA(image.Rect(0, 0, 30, 20))
	for y := range 20 {
		for x := range 30 {
			c := color.RGBA{255, 255, 255, 255}
			if x < 10 && y < 10 {
				c = color.RGBA{255, 0, 0, 255}
			}
			shot.SetRGBA(x, y, c)
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, shot, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	const left, top, right, bottom = 5, 5, -6, -6 // from the far edge when negative
	for _, tc := range []struct {
		o          uint16
		w, h, x, y int
	}{
		{1, 30, 20, left, top}, {2, 30, 20, right, top}, {3, 30, 20, right, bottom}, {4, 30, 20, left, bottom},
		{5, 20, 30, left, top}, {6, 20, 30, right, top}, {7, 20, 30, right, bottom}, {8, 20, 30, left, bottom},
	} {
		data := withOrientation(t, jpg.Bytes(), tc.o)
		if got := jpegOrientation(data); got != int(tc.o) {
			t.Fatalf("orientation %d read as %d", tc.o, got)
		}
		out, err := clipboardPNG(data)
		if err != nil {
			t.Fatalf("%d: %v", tc.o, err)
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("%d: %v", tc.o, err)
		}
		if b := img.Bounds(); b.Dx() != tc.w || b.Dy() != tc.h {
			t.Fatalf("%d: %v", tc.o, b)
		}
		x, y := tc.x, tc.y
		if x < 0 {
			x += tc.w
		}
		if y < 0 {
			y += tc.h
		}
		r, g, _, _ := img.At(x, y).RGBA()
		if r>>8 < 200 || g>>8 > 60 {
			t.Errorf("orientation %d: no red at (%d,%d)", tc.o, x, y)
		}
	}
	for _, bad := range [][]byte{nil, {0xff}, {0xff, 0xd8}, []byte("\xff\xd8\xff\xe1\xff\xff"), []byte("\xff\xd8\xff\xe1\x00\x02")} {
		if got := jpegOrientation(bad); got != 0 {
			t.Errorf("%q: %d", bad, got)
		}
	}
}

// TestCopyImage checks what is copied: the bytes the tab shows, even after
// the file changed on the server, only when it shows, and what the user is
// told. A failure says nothing of the error or the path in the log
// (AGENTS.md invariant 3 and DESIGN §9.11.4).
func TestCopyImage(t *testing.T) {
	first := encodePNG(t, cornerImage())
	f := &fileServer{data: map[string][]byte{"/secret-name.png": first, "/bad.png": []byte("no image")}}
	a, p, _ := fileApp(t, f)
	a.openFile("one", "/secret-name.png", 0, true)
	id := a.rightPane("one").Tabs[0].ID
	tab := a.rightTabs[id].(*fileTab)
	until(t, p.drain, func() bool { return tab.image.State == view.FileLoaded })
	f.setFile("/secret-name.png", encodePNG(t, image.NewRGBA(image.Rect(0, 0, 1, 1))))

	a.do(view.Action{Kind: view.DoImageCopy, Tab: id})
	until(t, p.drain, func() bool { return !a.copyingImage })
	p.mu.Lock()
	copied := p.clipboardImages
	p.mu.Unlock()
	if len(copied) != 1 || !bytes.Equal(copied[0], first) {
		t.Fatalf("copied %d images, not what shows", len(copied))
	}
	if !hasUploadNotice(a, view.NoticeImageCopied) {
		t.Fatal("no toast for the copy")
	}

	a.m.Notices = nil
	sentinel := errors.New("sentinel /secret-name.png")
	p.mu.Lock()
	p.clipboardErr = sentinel
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoImageCopy, Tab: id})
	if !a.copyingImage {
		t.Fatal("the copy did not start")
	}
	// A second click while one copies does nothing more.
	a.do(view.Action{Kind: view.DoImageCopy, Tab: id})
	until(t, p.drain, func() bool { return !a.copyingImage })
	if !hasUploadNotice(a, view.NoticeImageCopyFailed) || hasUploadNotice(a, view.NoticeImageCopied) {
		t.Fatal("no toast for the failure")
	}

	// Nothing to copy while no image shows.
	a.openFile("one", "/bad.png", 0, true)
	bad := a.rightPane("one").Tabs[1]
	badTab := a.rightTabs[bad.ID].(*fileTab)
	until(t, p.drain, func() bool { return badTab.image.State == view.FileFailed })
	a.do(view.Action{Kind: view.DoImageCopy, Tab: bad.ID})
	if a.copyingImage {
		t.Fatal("copying what did not decode")
	}
}

// TestAutoZoomOnOpen checks that an image the user opens goes over the window
// when the setting is on, at once, again when they open it again, and not in
// a session out of sight.
func TestAutoZoomOnOpen(t *testing.T) {
	f := &fileServer{data: map[string][]byte{"/a.png": encodePNG(t, cornerImage()), "/a.txt": []byte("text")}}
	a, p, _ := fileApp(t, f)
	a.m.Shown = "one"
	a.AfterFrame()

	a.openFile("one", "/a.png", 0, true)
	if a.m.ZoomedImage() != "" {
		t.Fatal("enlarged with the setting off")
	}
	a.m.Settings.AutoZoomImage = true
	a.openFile("one", "/a.txt", 0, true)
	if a.m.ZoomedImage() != "" {
		t.Fatal("a text file enlarged")
	}
	a.openFile("other", "/a.png", 0, true)
	if a.m.ZoomedImage() != "" {
		t.Fatal("a session out of sight enlarged")
	}
	a.openFile("one", "/a.png", 0, false)
	if a.m.ZoomedImage() != "" {
		t.Fatal("what is not the user's enlarged")
	}
	// Open already: opening it again enlarges it.
	a.openFile("one", "/a.png", 0, true)
	id := a.m.ZoomedImage()
	if id == "" || a.rightTabs[id].(*fileTab).image == nil {
		t.Fatalf("not enlarged: %q", id)
	}
	// New: at once, before it read.
	f.setFile("/b.png", f.file("/a.png"))
	gate := make(chan struct{})
	f.setGate(gate)
	defer close(gate)
	a.openFile("one", "/b.png", 0, true)
	id = a.m.ZoomedImage()
	tab, _ := a.rightTabs[id].(*fileTab)
	if tab == nil || tab.file.Path != "/b.png" || tab.image.State != view.FileLoading {
		t.Fatalf("not enlarged at once: %q", id)
	}
	p.drain()
}
