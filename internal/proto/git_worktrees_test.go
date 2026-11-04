package proto

import (
	"strings"
	"testing"
)

func TestGitWorktreesValidation(t *testing.T) {
	for _, repo := range []string{"", "relative", "~/repo", "/repo\x00", "/\xff", "/" + strings.Repeat("a", 16384)} {
		p := GitWorktreesParams{Repo: repo}
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Fatalf("accepted %q: %v", repo, e)
		}
	}
	for _, repo := range []string{"/", "/repo/src", "/repo with spaces", "/repo\nname"} {
		p := GitWorktreesParams{Repo: repo}
		if e := p.Validate(); e != nil {
			t.Fatalf("rejected %q: %v", repo, e)
		}
	}
}
