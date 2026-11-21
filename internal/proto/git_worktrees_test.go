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

func TestValidWorktreeAndBranchNames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		valid bool
	}{
		{"auth", true},
		{"feat-1.2_a", true},
		{"a", true},
		{strings.Repeat("a", 64), true},
		{"", false},
		{strings.Repeat("a", 65), false},
		{"-bad", false},
		{".hidden", false},
		{"_under", false},
		{"a/b", false},
		{"a..b", false},
		{"bad.", false},
		{"bad.lock", false},
		{"sp ace", false},
	} {
		if got := ValidWorktreeName(tc.name); got != tc.valid {
			t.Errorf("ValidWorktreeName(%q) = %v, want %v", tc.name, got, tc.valid)
		}
	}
	for _, tc := range []struct {
		branch string
		valid  bool
	}{
		{"main", true},
		{"wt/auth", true},
		{"feat/中文-1", true},
		{"", false},
		{"HEAD", false},
		{"-b", false},
		{"/lead", false},
		{"trail/", false},
		{"a//b", false},
		{"a..b", false},
		{"a@{b}", false},
		{"a/.hidden", false},
		{"a.lock", false},
		{"a.lock/b", false},
		{"a:b", false},
		{"a b", false},
		{strings.Repeat("x", 256), false},
	} {
		if got := ValidGitBranch(tc.branch); got != tc.valid {
			t.Errorf("ValidGitBranch(%q) = %v, want %v", tc.branch, got, tc.valid)
		}
	}
}
