package app

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	"image/png"

	"phroura/internal/ui/view"
)

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// copyImage puts the image tab shows on the clipboard (DESIGN §9.11.4): the
// bytes it read, so that what is copied is what shows, even when the file
// changed since or the connection is down. One copy at a time; the user's
// click is the only way here. UI thread.
func (a *App) copyImage(tab *fileTab) {
	a.copyImageData(tab.imageData)
}

// copyImageData puts data, an image's bytes, on the clipboard, as a PNG. UI thread.
func (a *App) copyImageData(data []byte) {
	if a.shutdown || data == nil || a.copyingImage {
		return
	}
	a.copyingImage = true
	a.worker(func() {
		// Off the UI thread: converting takes a while for a large image, and
		// another program may hold the clipboard.
		encoded, err := clipboardPNG(data)
		if err == nil {
			err = a.o.Platform.WriteClipboardImage(encoded)
		}
		if err != nil {
			a.logf("image copy failed (%T)", err)
		}
		a.o.Platform.Post(func() {
			a.copyingImage = false
			if err != nil {
				a.notify(view.NoticeError, view.NoticeImageCopyFailed)
				return
			}
			a.notify(view.NoticeSuccess, view.NoticeImageCopied)
		})
	})
}

// clipboardPNG is the PNG the clipboard takes for an image decoded as its tab
// decodes it (ui.DecodeBitmap): a PNG as it is, anything else converted, a
// GIF's first frame, a JPEG upright as its EXIF orientation says.
func clipboardPNG(data []byte) ([]byte, error) {
	if bytes.HasPrefix(data, pngSignature) {
		return data, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if o := jpegOrientation(data); o > 1 {
		img = orientImage(img, o)
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// jpegOrientation is a JPEG's EXIF orientation, 1 to 8, or 0 without one.
func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return 0
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xff {
			return 0
		}
		marker, size := data[i+1], int(binary.BigEndian.Uint16(data[i+2:]))
		if marker == 0xda || size < 2 || i+2+size > len(data) { // the image data starts
			return 0
		}
		segment := data[i+4 : i+2+size]
		if marker == 0xe1 && len(segment) > 14 && string(segment[:6]) == "Exif\x00\x00" {
			return tiffOrientation(segment[6:])
		}
		i += 2 + size
	}
	return 0
}

// tiffOrientation reads the Orientation tag of the first IFD of TIFF data, of
// at least 8 bytes.
func tiffOrientation(tiff []byte) int {
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 0
	}
	n := int(order.Uint16(tiff[ifd:]))
	for e := ifd + 2; e+12 <= len(tiff) && n > 0; e, n = e+12, n-1 {
		if order.Uint16(tiff[e:]) == 0x0112 && order.Uint16(tiff[e+2:]) == 3 { // Orientation, a SHORT
			if o := int(order.Uint16(tiff[e+8:])); o >= 1 && o <= 8 {
				return o
			}
			return 0
		}
	}
	return 0
}

// orientImage turns and flips img as EXIF orientation o says it is to show.
func orientImage(img image.Image, o int) image.Image {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(src, src.Rect, img, img.Bounds().Min, draw.Src)
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			default:
				sx, sy = x, y
			}
			copy(out.Pix[out.PixOffset(x, y):out.PixOffset(x, y)+4], src.Pix[src.PixOffset(sx, sy):])
		}
	}
	return out
}
