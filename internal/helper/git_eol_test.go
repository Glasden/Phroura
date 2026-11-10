package helper

import "testing"

func TestGitWorktreeMayAddCR(t *testing.T) {
	for _, tc := range []struct {
		name, text, crlf, eol, autocrlf, coreEOL string
		want                                     bool
	}{
		{"undefined false", "unspecified", "unspecified", "unspecified", "false", "crlf", false},
		{"undefined true", "unspecified", "unspecified", "unspecified", "true", "lf", true},
		{"undefined input", "unspecified", "unspecified", "unspecified", "INPUT", "crlf", false},
		{"text native", "set", "unspecified", "unspecified", "", "native", false},
		{"text crlf", "set", "unspecified", "unspecified", "false", "CRLF", true},
		{"text autocrlf", "set", "unspecified", "unspecified", "true", "lf", true},
		{"text input", "set", "unspecified", "unspecified", "input", "crlf", false},
		{"binary overrides eol", "unset", "set", "crlf", "true", "crlf", false},
		{"auto native", "auto", "unspecified", "unspecified", "false", "native", false},
		{"auto crlf", "auto", "unspecified", "unspecified", "false", "crlf", true},
		{"auto autocrlf", "auto", "unspecified", "unspecified", "true", "lf", true},
		{"auto input config", "auto", "unspecified", "unspecified", "input", "crlf", false},
		{"auto eol lf", "auto", "unspecified", "lf", "true", "crlf", false},
		{"auto eol crlf", "auto", "unspecified", "crlf", "input", "lf", true},
		{"text input attr", "input", "unspecified", "unspecified", "true", "crlf", false},
		{"eol overrides input attr", "input", "unspecified", "crlf", "input", "lf", true},
		{"undefined eol lf", "unspecified", "unspecified", "lf", "true", "crlf", false},
		{"undefined eol crlf", "unspecified", "unspecified", "crlf", "false", "lf", true},
		{"text eol lf", "set", "unspecified", "lf", "true", "crlf", false},
		{"text eol crlf", "set", "unspecified", "crlf", "input", "lf", true},
		{"legacy set", "unspecified", "set", "unspecified", "false", "crlf", true},
		{"legacy unset", "unspecified", "unset", "crlf", "true", "crlf", false},
		{"legacy auto", "unspecified", "auto", "unspecified", "true", "lf", true},
		{"legacy input", "unspecified", "input", "unspecified", "true", "crlf", false},
		{"unknown text falls back", "other", "set", "unspecified", "false", "crlf", true},
		{"unknown legacy falls back", "other", "other", "unspecified", "true", "lf", true},
		{"text overrides legacy", "set", "unset", "unspecified", "true", "lf", true},
		{"unknown eol ignored", "set", "unspecified", "CRLF", "false", "lf", false},
		{"unknown core eol native", "set", "unspecified", "unspecified", "false", "other", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := gitWorktreeMayAddCR(tc.text, tc.crlf, tc.eol, tc.autocrlf, tc.coreEOL); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
	for _, value := range []string{"", "false", "FALSE", "no", "NO", "off", "OFF", "0", "input", "InPuT"} {
		if gitWorktreeMayAddCR("unspecified", "unspecified", "unspecified", value, "crlf") {
			t.Errorf("autocrlf=%q must not enable conversion by itself", value)
		}
	}
	for _, value := range []string{"true", "TRUE", "yes", "on", "1", "2", "-1", "invalid"} {
		if !gitWorktreeMayAddCR("unspecified", "unspecified", "unspecified", value, "lf") {
			t.Errorf("autocrlf=%q must conservatively enable conversion", value)
		}
	}
}

func TestGitEOLConfig(t *testing.T) {
	for _, tc := range []struct {
		name, out, autocrlf, eol string
		ok                       bool
	}{
		{"absent", "", "", "", true},
		{"valueless", "core.autocrlf\x00", "true", "", true},
		{"empty", "core.autocrlf\n\x00", "", "", true},
		{"last wins", "core.autocrlf\ntrue\x00core.eol\ncrlf\x00core.autocrlf\ninput\x00core.eol\nlf\x00", "input", "lf", true},
		{"valueless last", "core.autocrlf\nfalse\x00core.autocrlf\x00", "true", "", true},
		{"empty last", "core.autocrlf\x00core.autocrlf\n\x00", "", "", true},
		{"missing terminator", "core.autocrlf\ntrue", "", "", false},
		{"unexpected key", "core.other\ntrue\x00", "", "", false},
		{"empty entry", "\x00", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, e, ok := gitEOLConfig([]byte(tc.out))
			if a != tc.autocrlf || e != tc.eol || ok != tc.ok {
				t.Fatalf("got (%q, %q, %v), want (%q, %q, %v)", a, e, ok, tc.autocrlf, tc.eol, tc.ok)
			}
		})
	}
}
