package helper

import (
	"testing"

	"phroura/internal/proto"
)

func TestNormalizePreviewTarget(t *testing.T) {
	ok := []struct{ in, want string }{
		{"5173", "http://localhost:5173/"},
		{":5173", "http://localhost:5173/"},
		{"localhost:5173", "http://localhost:5173/"},
		{" 5173 ", "http://localhost:5173/"},
		{"1", "http://localhost:1/"},
		{"65535", "http://localhost:65535/"},
		{"127.0.0.1:3000/admin?x=1", "http://127.0.0.1:3000/admin?x=1"},
		{":5173/admin", "http://localhost:5173/admin"},
		{"[::1]:8080", "http://[::1]:8080/"},
		{"0.0.0.0:8000/", "http://0.0.0.0:8000/"},
		{"localhost:5173/?next=http://x", "http://localhost:5173/?next=http://x"},
		{"localhost:5173?x=1", "http://localhost:5173/?x=1"},
		{"http://localhost:5173", "http://localhost:5173/"},
		{"http://localhost:5173/admin", "http://localhost:5173/admin"},
		{"http://localhost:3000/a?b=c#d", "http://localhost:3000/a?b=c#d"},
		{"https://example.com", "https://example.com/"},
		{"https://example.com?q=1", "https://example.com/?q=1"},
		{"http://example.com#top", "http://example.com/#top"},
		{"HTTPS://Example.com/Path", "HTTPS://Example.com/Path"},
		{"http://[::1]:5173", "http://[::1]:5173/"},
	}
	for _, tt := range ok {
		got, err := NormalizePreviewTarget(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("%q: got %q %v, want %q", tt.in, got, err, tt.want)
			continue
		}
		// What the CLI sends passes the terminal's checks.
		p := proto.PreviewOpenParams{URL: got}
		if _, e := p.Validate(); e != nil {
			t.Errorf("%q: %q fails Validate: %v", tt.in, got, e)
		}
	}

	bad := []string{
		"", "abc", "0", "00", "70000", "65536", "99999999999999999999", "-1", ":", ":0", ":abc",
		"localhost", "example.com/path", "localhost:0", "localhost:abc", "localhost:70000",
		"ftp://x", "file:///etc/passwd", "javascript:alert(1)", "ws://localhost:5173/",
		"http://", "http:///path", "https://:5173/", "http://localhost:0/", "http://localhost:99999/",
		"http://local host:5173/", "http://localhost:5173/\x7f",
	}
	for _, in := range bad {
		if got, err := NormalizePreviewTarget(in); err == nil {
			t.Errorf("%q: got %q, want an error", in, got)
		}
	}
}
