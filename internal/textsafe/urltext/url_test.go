package urltext

import (
	"net/url"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name, raw string
		want      URL
	}{
		{"userinfo", "http://localhost@evil.com/", URL{"http", "evil.com", "/", "", ""}},
		{"escaped userinfo", "http://local%40host:p%25ss@evil.com/", URL{"http", "evil.com", "/", "", ""}},
		{"credentials", "https://name:password@example.com/a?token=value#private", URL{"https", "example.com", "/a", "token=value", "private"}},
		{"punycode", "https://а.com/", URL{"https", "xn--80a.com", "/", "", ""}},
		{"Unicode domain", "https://例子.测试/", URL{"https", "xn--fsqu00a.xn--0zwm56d", "/", "", ""}},
		{"uppercase", "HTTPS://EXAMPLE.COM:443/a", URL{"https", "example.com:443", "/a", "", ""}},
		{"Unicode uppercase", "https://А.com/", URL{"https", "xn--80a.com", "/", "", ""}},
		{"IPv6", "http://[::1]:5173/", URL{"http", "[::1]:5173", "/", "", ""}},
		{"IPv6 lowercase", "http://[2001:DB8::A]/", URL{"http", "[2001:db8::a]", "/", "", ""}},
		{"IPv4 mapped IPv6", "http://[::ffff:192.0.2.1]/", URL{"http", "[::ffff:192.0.2.1]", "/", "", ""}},
		{"IPv4", "http://127.0.0.1:5173/", URL{"http", "127.0.0.1:5173", "/", "", ""}},
		{"ws", "ws://LOCALHOST:5173/socket", URL{"ws", "localhost:5173", "/socket", "", ""}},
		{"wss", "wss://LOCALHOST/socket", URL{"wss", "localhost", "/socket", "", ""}},
		{"underscore", "http://dev_host/", URL{"http", "dev_host", "/", "", ""}},
		{"hyphens", "https://r3---sn-abc.example.com/", URL{"https", "r3---sn-abc.example.com", "/", "", ""}},
		{"underscore with Unicode", "http://dev_例子.com/", URL{"http", "xn--dev_-3u6fl73d.com", "/", "", ""}},
		{"full-width mapped", "http://ｅｘａｍｐｌｅ.com/", URL{"http", "example.com", "/", "", ""}},
		{"ideographic full stop", "http://example。com/", URL{"http", "example.com", "/", "", ""}},
		// IDNA maps U+0130 to i and U+0307, as the browser does;
		// strings.ToLower would show "icloud.com".
		{"dotted capital I", "http://İcloud.com/", URL{"http", "xn--icloud-pyd.com", "/", "", ""}},
		{"root dot", "http://example.com./", URL{"http", "example.com.", "/", "", ""}},
		{"Unicode root dot", "http://例子.测试。/", URL{"http", "xn--fsqu00a.xn--0zwm56d.", "/", "", ""}},
		{"escaped components", "http://example.com/a%2Fb%0A?q=%09%26#x%0D%23", URL{"http", "example.com", "/a%2Fb%0A", "q=%09%26", "x%0D%23"}},
		{"Unicode path fragment", "http://example.com/中#文", URL{"http", "example.com", "/%E4%B8%AD", "", "%E6%96%87"}},
		{"empty path", "http://example.com", URL{"http", "example.com", "", "", ""}},
		{"empty markers", "http://example.com?#", URL{"http", "example.com", "", "", ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.raw)
			if err != nil || got != tt.want {
				t.Fatalf("got %#v, %v; want %#v", got, err, tt.want)
			}
			activity := tt.want.Scheme + "://" + tt.want.Host + tt.want.Path
			if got.Activity() != activity {
				t.Errorf("Activity = %q, want %q", got.Activity(), activity)
			}
			full := activity
			if tt.want.Query != "" {
				full += "?" + tt.want.Query
			}
			if tt.want.Fragment != "" {
				full += "#" + tt.want.Fragment
			}
			if got.String() != full {
				t.Errorf("String = %q, want %q", got.String(), full)
			}
		})
	}
}

func TestParseRejects(t *testing.T) {
	for _, raw := range []string{
		"", "example.com", "//example.com/", "http:///a", "http://:80/",
		"javascript:alert(1)", "ftp://example.com/", "file:///tmp/file",
		"http://good.com\\@evil.com/", "http://example.com/\tpath", "http://example.com/\npath",
		"http://example.com/\rpath", "http://example.com/\x00", "http://example.com/\x7f",
		"http://example.com/\u0080", "http://example.com/ space", "http://example.com/\u00a0",
		"http://example.com/\u2028", "http://example.com/\xff", "http://example.com/\u202e",
		"http://[example.com]/", "http://[127.0.0.1]/", "http://[::gg]/",
		"http://example.com:65536/", "http://example.com:abc/", "http://example.com:/",
		"http://xn--0/",
		// x/net/idna empties an "xn--" label, which the browser keeps.
		"http://trusted.example.xn--/", "http://xn--.com/", "http://例子.xn--/", "http://xn--.例子/",
		"http://例子..com/",
		// WHATWG rejects IPv6 zones.
		"http://[fe80::1%25eth0]:5173/", "http://[fe80::1%eth0]/",
		"http://%65vil.com/", "http://%25evil.com/", "http://evil%2ecom/",
		"http://127.1/", "http://0177.0.0.1/", "http://0x7f000001/", "http://2130706433/",
		"http://127.0.0.1./", "http://example.123/", "http://example.0xff/",
	} {
		t.Run(raw, func(t *testing.T) {
			got, err := Parse(raw)
			if err == nil || got != (URL{}) {
				t.Fatalf("got %#v, %v; want zero URL and error", got, err)
			}
		})
	}
	for _, r := range "\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069" {
		if _, err := Parse("http://example.com/" + string(r)); err == nil {
			t.Errorf("accepted bidi control U+%04X", r)
		}
	}
}

func TestPercentEncodedHost(t *testing.T) {
	// net/url rejects percent-encoded ASCII in a host rather than decoding it.
	// urltext deliberately rejects these hosts, including an escaped percent sign.
	if _, err := url.Parse("http://%65vil.com/"); err == nil {
		t.Fatal("net/url unexpectedly accepted an escaped ASCII hostname")
	}
	for _, raw := range []string{"http://%65vil.com/", "http://%25evil.com/", "http://%E4%BE%8B.com/"} {
		if _, err := Parse(raw); err == nil {
			t.Errorf("accepted percent-encoded hostname %q", raw)
		}
	}
}

func TestErrorDoesNotExposeInput(t *testing.T) {
	for _, raw := range []string{
		"http://username:sentinel-password@example.com:bad/?token=sentinel-query#sentinel-fragment",
		"http://username:sentinel-password@example.com/\t?token=sentinel-query",
	} {
		_, err := Parse(raw)
		if err == nil {
			t.Fatal("expected error")
		}
		for _, sensitive := range []string{"username", "sentinel-password", "sentinel-query", "sentinel-fragment"} {
			if strings.Contains(err.Error(), sensitive) {
				t.Fatal("error exposed input")
			}
		}
	}
}
