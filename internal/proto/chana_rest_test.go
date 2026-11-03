package proto

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Concrete JSON examples from protocol.md §5.5: preview.screenshot,
// tunnel.*, file.pick, clipboard.write and notify.
func TestChannelARestVectors(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		value    any
		validate bool
	}{
		// The example lists all three ways of choosing at once.
		{`{"previewId":"pv_3","url":"http://localhost:5173/admin","delayMs":500,"out":"/home/u/proj/.phroura/shot.png","wait":0}`, &PreviewScreenshotParams{}, false},
		{`{"previewId":"pv_3","delayMs":500,"out":"/home/u/proj/.phroura/shot.png","wait":0}`, &PreviewScreenshotParams{}, true},
		{`{"path":"/home/u/.phroura/shots/20261031-203000-pv_3.png","width":2560,"height":1600,"scale":2.0,"url":"http://localhost:5173/admin"}`, &PreviewScreenshotResult{}, false},
		{`{"remotePort":8000,"remoteHost":"localhost","localPort":8000,"wait":0}`, &TunnelOpenParams{}, true},
		{`{"id":"tn_2","remoteHost":"localhost","remotePort":8000,"localPort":8000,"created":true,"warnings":[]}`, &TunnelOpenResult{}, false},
		{`{}`, &TunnelListParams{}, false},
		{`{"tunnels":[{"id":"tn_2","remoteHost":"localhost","remotePort":8000,"localPort":8000,"createdBy":"agent","session":"ph-web-1","connections":2}]}`, &TunnelListResult{}, false},
		{`{"id":"tn_2"}`, &TunnelCloseParams{}, true},
		{`{"remotePort":8000}`, &TunnelCloseParams{}, true},
		{`{"id":"tn_2"}`, &TunnelCloseResult{}, false},
		{`{"why":"需要设计稿来还原页面","multiple":false,"accept":[".png",".jpg",".pdf"],"dest":"/home/u/proj/assets","wait":60}`, &FilePickParams{}, true},
		{`{"requestId":"rq_8","files":[{"name":"design.png","path":"/home/u/proj/assets/design.png","size":482133}]}`, &FilePickResult{}, false},
		{`{"text":"postgres://…","label":"数据库连接串","wait":0}`, &ClipboardWriteParams{}, true},
		{`{}`, &ClipboardWriteResult{}, false},
		{`{"body":"测试全部通过","title":"ph-web-1","level":"success"}`, &NotifyParams{}, true},
		{`{"shown":"system"}`, &NotifyResult{}, false},
	} {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatalf("%s: %v", tc.raw, err)
		}
		if v, ok := tc.value.(interface{ Validate() *Error }); ok && tc.validate {
			if err := v.Validate(); err != nil {
				t.Fatalf("%s: %v", tc.raw, err)
			}
		}
		b, err := json.Marshal(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		var before, after any
		json.Unmarshal([]byte(tc.raw), &before)
		json.Unmarshal(b, &after)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("%s != %s", tc.raw, b)
		}
	}
	// Nil lists still encode as arrays.
	b, _ := json.Marshal(TunnelListResult{Tunnels: []TunnelEntry{}})
	if string(b) != `{"tunnels":[]}` {
		t.Fatal(string(b))
	}
}

func TestChannelARestValidation(t *testing.T) {
	neg, big, zero := -1, 10001, 0
	bad := []interface{ Validate() *Error }{
		PreviewScreenshotParams{PreviewID: "pv_1", URL: "http://localhost:1/"},
		PreviewScreenshotParams{PreviewID: "tn_1"},
		PreviewScreenshotParams{PreviewID: "pv_"},
		PreviewScreenshotParams{URL: "file:///etc/passwd"},
		PreviewScreenshotParams{URL: "http:///x"},
		PreviewScreenshotParams{DelayMs: &neg},
		PreviewScreenshotParams{DelayMs: &big},
		PreviewScreenshotParams{Out: "shot.png"},
		PreviewScreenshotParams{Out: "/a/shot.jpg"},
		PreviewScreenshotParams{Out: "/a/.png"},
		PreviewScreenshotParams{Out: "/a\x00.png"},
		PreviewScreenshotParams{Wait: 601},
		TunnelOpenParams{},
		TunnelOpenParams{RemotePort: 65536},
		TunnelOpenParams{RemotePort: 80, LocalPort: -1},
		TunnelOpenParams{RemotePort: 80, LocalPort: 65536},
		TunnelOpenParams{RemotePort: 80, RemoteHost: "evil.com:22"},
		TunnelOpenParams{RemotePort: 80, RemoteHost: "fe80::1%eth0"},
		TunnelOpenParams{RemotePort: 80, RemoteHost: "a_b.example"},
		TunnelOpenParams{RemotePort: 80, RemoteHost: "-a.example"},
		TunnelOpenParams{RemotePort: 80, Wait: -1},
		TunnelCloseParams{},
		TunnelCloseParams{ID: "tn_1", RemotePort: 80},
		TunnelCloseParams{ID: "pv_1"},
		TunnelCloseParams{RemotePort: -1},
		TunnelCloseParams{RemotePort: 65536},
		TunnelCloseParams{ID: "tn_1", Wait: 601},
		FilePickParams{},
		FilePickParams{Why: "   "},
		FilePickParams{Why: strings.Repeat("x", 501)},
		FilePickParams{Why: "w", Accept: []string{"png"}},
		FilePickParams{Why: "w", Accept: []string{".p/ng"}},
		FilePickParams{Why: "w", Accept: []string{"." + strings.Repeat("a", 17)}},
		FilePickParams{Why: "w", Accept: make([]string, 21)},
		FilePickParams{Why: "w", Dest: "assets"},
		FilePickParams{Why: "w", Dest: "/a\x00"},
		FilePickParams{Why: "w", Wait: 601},
		ClipboardWriteParams{},
		ClipboardWriteParams{Text: strings.Repeat("x", MaxClipboardBytes+1)},
		ClipboardWriteParams{Text: "\xff"},
		ClipboardWriteParams{Text: "x", Label: strings.Repeat("标", 101)},
		ClipboardWriteParams{Text: "x", Wait: -1},
		ClipboardWriteParams{Text: "x", Wait: 601},
		NotifyParams{},
		NotifyParams{Body: " \n"},
		NotifyParams{Body: strings.Repeat("字", 1001)},
		NotifyParams{Body: "b", Title: " "},
		NotifyParams{Body: "b", Title: strings.Repeat("t", 101)},
		NotifyParams{Body: "b", Level: "debug"},
		NotifyParams{Body: "\xff"},
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Errorf("%#v: %v", p, err)
		}
	}
	good := []interface{ Validate() *Error }{
		PreviewScreenshotParams{},
		PreviewScreenshotParams{URL: "https://example.com", DelayMs: &zero, Out: "/a/B.PNG", Wait: 600},
		TunnelOpenParams{RemotePort: 5432, RemoteHost: "10.0.3.12."},
		TunnelOpenParams{RemotePort: 1, RemoteHost: "DB.Internal", LocalPort: 15432},
		TunnelOpenParams{RemotePort: 65535, RemoteHost: "::"},
		TunnelCloseParams{RemotePort: 65535, Wait: 600},
		FilePickParams{Why: strings.Repeat("字", 500), Accept: []string{".gz", ".c++"}, Dest: "/"},
		ClipboardWriteParams{Text: strings.Repeat("x", MaxClipboardBytes), Label: strings.Repeat("标", 100)},
		ClipboardWriteParams{Text: "\n", Wait: 600},
		NotifyParams{Body: strings.Repeat("字", 1000), Title: strings.Repeat("t", 100), Level: NotifyError},
	}
	for _, p := range good {
		if err := p.Validate(); err != nil {
			t.Errorf("%#v: %v", p, err)
		}
	}
}

func TestNormalizeHost(t *testing.T) {
	for in, want := range map[string]string{
		"LOCALHOST.": "localhost", "0.0.0.0": "127.0.0.1", "::": "::1", "10.0.3.12.": "10.0.3.12",
		"DB.Internal": "db.internal", "::FFFF:127.0.0.1": "::ffff:127.0.0.1", "2001:DB8::1": "2001:db8::1",
	} {
		got, err := NormalizeHost(in)
		if err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	// Normalization never decides loopback: a trailing dot or a mapped
	// address stays outside it however it normalizes (§5.5).
	for _, h := range []string{"127.0.0.1.", "::ffff:127.0.0.1"} {
		if IsLoopbackHost(h) {
			t.Errorf("%q is loopback", h)
		}
	}
	if (TunnelOpenParams{RemotePort: 1}).Host() != "localhost" {
		t.Fatal("default host")
	}
}
