package fsx

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

type ContentKind int

const (
	Text ContentKind = iota
	Binary
	UnknownEncoding
)

// Classify accepts the boundary flags used by TextOf. Only incomplete UTF-8
// at a cut boundary is tolerated; malformed sequences inside data are not.
func Classify(data []byte, truncatedEnd, startsMidFile bool) ContentKind {
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
		return UnknownEncoding
	}
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return Binary
	}
	if startsMidFile {
		n := 0
		for n < len(data) && n < 3 && data[n]&0xc0 == 0x80 {
			n++
		}
		data = data[n:]
	}
	if truncatedEnd {
		data = trimIncompleteEnd(data)
	}
	if !utf8.Valid(data) {
		return UnknownEncoding
	}
	return Text
}

func trimIncompleteEnd(data []byte) []byte {
	for i := len(data) - 1; i >= 0 && i >= len(data)-3; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				return data[:i]
			}
			break
		}
	}
	return data
}

// TextOf removes the UTF-8 BOM and partial characters/lines at cut boundaries.
// Callers must classify first; this does not sanitize text for display.
func TextOf(data []byte, truncatedEnd, startsMidFile bool) string {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if startsMidFile {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		} else {
			return ""
		}
	}
	if truncatedEnd {
		data = trimIncompleteEnd(data)
	}
	return string(data)
}

func LogLike(name string) bool {
	name = strings.ToLower(name)
	if strings.HasSuffix(name, ".log") || strings.HasSuffix(name, ".out") || strings.HasSuffix(name, ".err") {
		return true
	}
	i := strings.LastIndex(name, ".log.")
	if i < 0 || i+5 == len(name) {
		return false
	}
	for _, c := range name[i+5:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
