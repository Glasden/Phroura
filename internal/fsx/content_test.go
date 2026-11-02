package fsx

import (
	"bytes"
	"testing"
)

func TestClassify(t *testing.T) {
	for _, tt := range []struct {
		name       string
		data       []byte
		end, start bool
		want       ContentKind
	}{
		{"empty", nil, false, false, Text},
		{"utf8", []byte("hello 世界 🌍"), false, false, Text},
		{"bom", []byte("\xef\xbb\xbfhello"), false, false, Text},
		{"nul", []byte("a\x00b"), false, false, Binary},
		{"last sniff byte", append(bytes.Repeat([]byte{'a'}, 7999), 0), false, false, Binary},
		{"after sniff window", append(bytes.Repeat([]byte{'a'}, 8000), 0), false, false, Text},
		{"utf16le", []byte{0xff, 0xfe, 'a', 0}, false, false, UnknownEncoding},
		{"utf16be", []byte{0xfe, 0xff, 0, 'a'}, false, false, UnknownEncoding},
		{"bad interior", []byte("a\xffb"), true, true, UnknownEncoding},
		{"bad suffix", []byte("a\xff"), true, false, UnknownEncoding},
		{"bad prefix", []byte("\xffa"), false, true, UnknownEncoding},
		{"four continuations", []byte("\x80\x80\x80\x80a"), false, true, UnknownEncoding},
		{"invalid incomplete", []byte("a\xed\xa0"), true, false, UnknownEncoding},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.data, tt.end, tt.start); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
	for _, runeText := range []string{"é", "世", "🌍"} {
		b := []byte(runeText)
		for i := 1; i < len(b); i++ {
			head := append([]byte("hello"), b[:i]...)
			if Classify(head, true, false) != Text || Classify(head, false, false) != UnknownEncoding {
				t.Errorf("head boundary %x", head)
			}
			if got := TextOf(head, true, false); got != "hello" {
				t.Errorf("TextOf head: %q", got)
			}
			tail := append(append([]byte(nil), b[i:]...), []byte("rest\nline\n")...)
			if Classify(tail, false, true) != Text || Classify(tail, false, false) != UnknownEncoding {
				t.Errorf("tail boundary %x", tail)
			}
			if got := TextOf(tail, false, true); got != "line\n" {
				t.Errorf("TextOf tail: %q", got)
			}
		}
	}
}

func TestTextOf(t *testing.T) {
	for _, tt := range []struct {
		data       string
		end, start bool
		want       string
	}{
		{"\xef\xbb\xbfhello", false, false, "hello"},
		{"hello\xef\xbb\xbfworld", false, false, "hello\xef\xbb\xbfworld"},
		{"last partial line", false, true, ""},
		{"partial\nnext\n", false, true, "next\n"},
		{"\nnext", false, true, "next"},
		{"partial\nnext\xf0\x9f", true, true, "next"},
		{"hello世", true, false, "hello世"},
	} {
		if got := TextOf([]byte(tt.data), tt.end, tt.start); got != tt.want {
			t.Errorf("TextOf(%q): %q, want %q", tt.data, got, tt.want)
		}
	}
}

func TestLogLike(t *testing.T) {
	for _, name := range []string{"server.log", "server.LOG", "app.log.0", "app.LoG.123", "a.out", "a.ERR"} {
		if !LogLike(name) {
			t.Errorf("not log: %q", name)
		}
	}
	for _, name := range []string{"log", "catalog", "app.log.", "app.log.old", "app.log.-1", "app.log.1.gz", "file.txt", "app.out.1"} {
		if LogLike(name) {
			t.Errorf("unexpected log: %q", name)
		}
	}
}
