package proto

import "testing"

func TestGitIgnoredValidation(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "a\x00b", "\xff"} {
		p := GitIgnoredParams{Dir: "/repo", Names: []string{name}}
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Fatalf("accepted %q: %v", name, e)
		}
	}
	for _, p := range []GitIgnoredParams{{Dir: "repo", Names: []string{"x"}}, {Dir: "/repo\x00", Names: []string{"x"}}, {Dir: "/repo"}, {Dir: "/repo", Names: make([]string, MaxGitIgnoredNames+1)}} {
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Fatalf("accepted invalid parameters: %v", e)
		}
	}
	names := make([]string, MaxGitIgnoredNames)
	for i := range names {
		names[i] = "valid"
	}
	for _, p := range []GitIgnoredParams{{Dir: "/repo", Names: names}, {Dir: "/repo", Names: []string{"-flag", ":name", "line\nname", "back\\slash", "中文", "..."}}} {
		if e := p.Validate(); e != nil {
			t.Fatal(e)
		}
	}
}
