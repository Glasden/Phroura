package fsx

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func webpHeader(chunk string, payload []byte) []byte {
	b := make([]byte, 20+len(payload)+len(payload)%2)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:8], uint32(len(b)-8))
	copy(b[8:], "WEBP")
	copy(b[12:], chunk)
	binary.LittleEndian.PutUint32(b[16:20], uint32(len(payload)))
	copy(b[20:], payload)
	return b
}

func bmpHeader(dib uint32, w, h int32) []byte {
	b := make([]byte, 14+dib)
	copy(b, "BM")
	binary.LittleEndian.PutUint32(b[14:18], dib)
	if dib == 12 {
		binary.LittleEndian.PutUint16(b[18:20], uint16(w))
		binary.LittleEndian.PutUint16(b[20:22], uint16(h))
		binary.LittleEndian.PutUint16(b[22:24], 1)
		binary.LittleEndian.PutUint16(b[24:26], 24)
	} else {
		binary.LittleEndian.PutUint32(b[18:22], uint32(w))
		binary.LittleEndian.PutUint32(b[22:26], uint32(h))
		binary.LittleEndian.PutUint16(b[26:28], 1)
		binary.LittleEndian.PutUint16(b[28:30], 24)
	}
	return b
}

func TestImageConfig(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 2, 3))
	for _, tt := range []struct {
		format string
		encode func(*bytes.Buffer) error
	}{
		{"png", func(b *bytes.Buffer) error { return png.Encode(b, im) }},
		{"jpeg", func(b *bytes.Buffer) error { return jpeg.Encode(b, im, nil) }},
		{"gif", func(b *bytes.Buffer) error { return gif.Encode(b, im, nil) }},
	} {
		t.Run(tt.format, func(t *testing.T) {
			var b bytes.Buffer
			if err := tt.encode(&b); err != nil {
				t.Fatal(err)
			}
			format, w, h, ok := ImageConfig(b.Bytes())
			if !ok || format != tt.format || w != 2 || h != 3 {
				t.Fatalf("%s %dx%d %v", format, w, h, ok)
			}
			if tt.format == "png" {
				head := bytes.Clone(b.Bytes())
				binary.BigEndian.PutUint32(head[16:20], 60000)
				binary.BigEndian.PutUint32(head[20:24], 60000)
				binary.BigEndian.PutUint32(head[29:33], crc32.ChecksumIEEE(head[12:29]))
				format, w, h, ok = ImageConfig(head)
				if !ok || format != "png" || w != 60000 || h != 60000 {
					t.Fatalf("huge PNG: %s %dx%d %v", format, w, h, ok)
				}
			}
		})
	}
	for _, tt := range []struct {
		name   string
		data   []byte
		format string
		w, h   int
	}{
		{"vp8", webpHeader("VP8 ", []byte{0, 0, 0, 0x9d, 1, 0x2a, 2, 0, 3, 0}), "webp", 2, 3},
		{"vp8l", webpHeader("VP8L", []byte{0x2f, 1, 0x80, 0, 0}), "webp", 2, 3},
		{"vp8x", webpHeader("VP8X", []byte{0, 0, 0, 0, 1, 0, 0, 2, 0, 0}), "webp", 2, 3},
		{"core BMP", bmpHeader(12, 2, 3), "bmp", 2, 3},
		{"info BMP", bmpHeader(40, 2, 3), "bmp", 2, 3},
		{"v5 BMP", bmpHeader(124, 2, 3), "bmp", 2, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			format, w, h, ok := ImageConfig(tt.data)
			if !ok || format != tt.format || w != tt.w || h != tt.h {
				t.Fatalf("%s %dx%d %v", format, w, h, ok)
			}
			for i := 0; i < len(tt.data)-1; i++ {
				// Must tolerate every short header without panicking. A header
				// can be complete before padding or trailing metadata arrives.
				ImageConfig(tt.data[:i])
			}
		})
	}
	for _, data := range [][]byte{
		nil, []byte("<svg width='2' height='3'></svg>"), []byte("text"),
		bmpHeader(40, 0, 3), bmpHeader(40, -1, 3), bmpHeader(40, 2, -3),
		webpHeader("VP8 ", []byte{0, 0, 0, 0x9d, 1, 0x2a, 0, 0, 3, 0}),
		webpHeader("VP8L", []byte{0x2f, 1, 0x80, 0, 0xe0}),
		webpHeader("VP8X", []byte{0, 0, 0}),
		webpHeader("XXXX", []byte{1, 2, 3}),
	} {
		if format, _, _, ok := ImageConfig(data); ok {
			t.Errorf("accepted invalid %x as %s", data, format)
		}
	}
}
