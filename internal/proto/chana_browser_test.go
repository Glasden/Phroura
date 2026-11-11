package proto

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Concrete JSON examples from protocol.md §5.5: browser.attach and
// browser.handoff.
func TestBrowserVectors(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		value any
	}{
		{`{"wait":60}`, &BrowserAttachParams{}},
		{`{"cdpUrl":"ws://127.0.0.1:41873/devtools/browser/Zk3x9…","session":"phroura-5f0c2a91d4e7b836","created":true}`, &BrowserAttachResult{}},
		{`{"why":"登录 GitHub 后交还，我接着改仓库设置","wait":60}`, &BrowserHandoffParams{}},
		{`{"handedBack":true}`, &BrowserHandoffResult{}},
		{`{"host":"192.168.1.20"}`, &BrowserNavigateResult{}},
	} {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatalf("%s: %v", tc.raw, err)
		}
		if v, ok := tc.value.(interface{ Validate() *Error }); ok {
			if err := v.Validate(); err != nil {
				t.Fatalf("%s: %v", tc.raw, err)
			}
		}
		b, _ := json.Marshal(tc.value)
		var before, after any
		json.Unmarshal([]byte(tc.raw), &before)
		json.Unmarshal(b, &after)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("%s != %s", tc.raw, b)
		}
	}
}

func TestBrowserValidate(t *testing.T) {
	for _, p := range []interface{ Validate() *Error }{
		BrowserAttachParams{Wait: -1},
		BrowserAttachParams{Wait: 601},
		BrowserHandoffParams{},
		BrowserHandoffParams{Why: " \n"},
		BrowserHandoffParams{Why: strings.Repeat("登", MaxHandoffWhy+1)},
		BrowserHandoffParams{Why: "\xff"},
		BrowserHandoffParams{Why: "x", Wait: 601},
	} {
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Errorf("%#v: %v", p, err)
		}
	}
	for _, p := range []interface{ Validate() *Error }{
		BrowserAttachParams{},
		BrowserAttachParams{Wait: 600},
		BrowserHandoffParams{Why: strings.Repeat("登", MaxHandoffWhy), Wait: 600},
	} {
		if err := p.Validate(); err != nil {
			t.Errorf("%#v: %v", p, err)
		}
	}
}

func TestBrowserSessionName(t *testing.T) {
	a := BrowserSessionName("/tmp/tmux-1000/default", "$3", "2025-11-11T02:40:00Z")
	if !regexp.MustCompile(`^phroura-[0-9a-f]{16}$`).MatchString(a) {
		t.Fatal(a)
	}
	if a != BrowserSessionName("/tmp/tmux-1000/default", "$3", "2025-11-11T02:40:00Z") {
		t.Fatal("not stable")
	}
	for _, b := range []string{
		BrowserSessionName("/tmp/tmux-1000/other", "$3", "2025-11-11T02:40:00Z"),
		BrowserSessionName("/tmp/tmux-1000/default", "$4", "2025-11-11T02:40:00Z"),
		BrowserSessionName("/tmp/tmux-1000/default", "$3", "2025-11-11T02:40:01Z"),
	} {
		if a == b {
			t.Fatal("identity fields do not all count")
		}
	}
}

func TestIsLocalNetworkHost(t *testing.T) {
	for host, want := range map[string]bool{
		"10.1.2.3":         true,
		"172.16.0.1":       true,
		"172.31.255.255":   true,
		"172.32.0.1":       false,
		"192.168.1.20":     true,
		"169.254.169.254":  true,
		"100.100.1.1":      true,
		"fd12::1":          true,
		"fe80::1":          true,
		"::ffff:10.0.0.1":  true,
		"nas":              true,
		"NAS.":             true,
		"printer.local":    true,
		"router.lan":       true,
		"svc.internal":     true,
		"box.home.arpa":    true,
		"8.8.8.8":          false,
		"2001:4860::8888":  false,
		"example.com":      false,
		"github.com.":      false,
		"localhost":        false,
		"127.0.0.1":        false,
		"::1":              false,
		"notlocal.example": false,
		"":                 false,
	} {
		if got := IsLocalNetworkHost(host); got != want {
			t.Errorf("%q: %v, want %v", host, got, want)
		}
	}
}
