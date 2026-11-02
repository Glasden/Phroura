package fsx

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
)

// ImageConfig reads dimensions without decoding pixels or allocating by size.
// Supply the first 64 KiB, or the entire file if it is smaller. A JPEG whose
// dimensions occur beyond that prefix may require more bytes.
func ImageConfig(head []byte) (format string, width, height int, ok bool) {
	if len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP" {
		width, height, ok = webpConfig(head)
		if ok {
			return "webp", width, height, true
		}
		return "", 0, 0, false
	}
	if len(head) >= 2 && string(head[:2]) == "BM" {
		width, height, ok = bmpConfig(head)
		if ok {
			return "bmp", width, height, true
		}
		return "", 0, 0, false
	}
	c, format, err := image.DecodeConfig(bytes.NewReader(head))
	if err == nil && (format == "png" || format == "jpeg" || format == "gif") && c.Width > 0 && c.Height > 0 {
		return format, c.Width, c.Height, true
	}
	return "", 0, 0, false
}

func uint24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

func webpConfig(b []byte) (int, int, bool) {
	end := uint64(binary.LittleEndian.Uint32(b[4:8])) + 8
	for off := uint64(12); off+8 <= uint64(len(b)) && off+8 <= end; {
		id := string(b[off : off+4])
		n := uint64(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		start := off + 8
		if start+n > end {
			return 0, 0, false
		}
		p := b[start:min(start+n, uint64(len(b)))]
		switch id {
		case "VP8 ":
			if n < 10 || len(p) < 10 || p[0]&1 != 0 || !bytes.Equal(p[3:6], []byte{0x9d, 0x01, 0x2a}) {
				return 0, 0, false
			}
			w, h := int(binary.LittleEndian.Uint16(p[6:8])&0x3fff), int(binary.LittleEndian.Uint16(p[8:10])&0x3fff)
			return w, h, w > 0 && h > 0
		case "VP8L":
			if n < 5 || len(p) < 5 || p[0] != 0x2f || p[4]&0xe0 != 0 {
				return 0, 0, false
			}
			bits := binary.LittleEndian.Uint32(p[1:5])
			return int(bits&0x3fff) + 1, int(bits>>14&0x3fff) + 1, true
		case "VP8X":
			if n != 10 || len(p) < 10 {
				return 0, 0, false
			}
			return uint24(p[4:7]) + 1, uint24(p[7:10]) + 1, true
		}
		off = start + n + n%2
	}
	return 0, 0, false
}

func bmpConfig(b []byte) (int, int, bool) {
	if len(b) < 26 {
		return 0, 0, false
	}
	n := binary.LittleEndian.Uint32(b[14:18])
	if n == 12 { // BITMAPCOREHEADER
		w, h := int(binary.LittleEndian.Uint16(b[18:20])), int(binary.LittleEndian.Uint16(b[20:22]))
		return w, h, w > 0 && h > 0 && binary.LittleEndian.Uint16(b[22:24]) == 1
	}
	if n != 40 && n != 52 && n != 56 && n != 108 && n != 124 || uint64(len(b)) < 14+uint64(n) {
		return 0, 0, false
	}
	w, h := int64(int32(binary.LittleEndian.Uint32(b[18:22]))), int64(int32(binary.LittleEndian.Uint32(b[22:26])))
	if w <= 0 || h <= 0 || binary.LittleEndian.Uint16(b[26:28]) != 1 {
		return 0, 0, false
	}
	return int(w), int(h), true
}
