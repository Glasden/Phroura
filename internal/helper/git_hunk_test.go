package helper

import (
	"context"
	"os"
	"path"
	"strings"
	"testing"
)

// Ported from spike G-hunk, with explicit viewer ranges and no UI dependency.
// Each case checks real git apply, including every final-newline transition.
func TestHunkPatchNewlinesEmptyAndPaths(t *testing.T) {
	cases := []struct {
		name, old, new string
		a, b           span
	}{
		{"drop newline", "a\nb\n", "a\nb", span{2, 3}, span{2, 2}},
		{"add newline", "a\nb", "a\nb\n", span{2, 2}, span{2, 3}},
		{"change last line", "a\nb", "a\nc", span{1, 2}, span{1, 2}},
		{"append no newline", "a\nb", "a\nb\nc", span{2, 2}, span{2, 3}},
		{"empty to text", "", "a\n", span{0, 0}, span{0, 2}},
		{"text to empty", "a\n", "", span{0, 2}, span{0, 0}},
		{"middle", "a\nb\nc\n", "a\nB\nc\n", span{1, 2}, span{1, 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, repo := tempGit(t)
			for _, name := range []string{"file", "dir with space/file name", "quote\"d", "中文/文件", "-dash", "tab\tname", `back\slash`} {
				writeTestFile(t, path.Join(repo, name), tc.old)
				testGit(t, e, repo, "add", "--", name)
				patch, err := hunkPatch(name, tc.old, tc.new, tc.a, tc.b, 3)
				if err != nil {
					t.Fatal(err)
				}
				g, _ := newGitRunner(e, repo)
				_, err = g.runInput(context.Background(), strings.NewReader(patch), "apply", "--cached", "--whitespace=nowarn", "-")
				if err != nil {
					t.Fatalf("%q: %v patch=%s", name, err, patch)
				}
				if got := testGit(t, e, repo, "show", ":0:"+name); got != tc.new {
					t.Fatalf("%q got=%q want=%q", name, got, tc.new)
				}
				// Reverse the viewer selection, but apply forwards to the index.
				patch, err = hunkPatch(name, tc.new, tc.old, tc.b, tc.a, 3)
				if err != nil {
					t.Fatal(err)
				}
				_, err = g.runInput(context.Background(), strings.NewReader(patch), "apply", "--cached", "--whitespace=nowarn", "-")
				if err != nil {
					t.Fatalf("reverse %q: %v", name, err)
				}
				if got := testGit(t, e, repo, "show", ":0:"+name); got != tc.old {
					t.Fatal("reverse produced wrong bytes")
				}
				if err := os.Remove(path.Join(repo, name)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
func TestHunkPatchRejectsInvalidAndNoop(t *testing.T) {
	for _, s := range []span{{-1, 1}, {2, 1}, {0, 9}} {
		if _, err := hunkPatch("file", "a", "b", s, span{0, 1}, 3); err == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
	if _, err := hunkPatch("file", "same", "same", span{0, 1}, span{0, 1}, 3); err == nil {
		t.Fatal("accepted noop")
	}
}
