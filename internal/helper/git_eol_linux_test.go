//go:build linux

package helper

import (
	"context"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestGitWorktreeEOLModelAgainstGit(t *testing.T) {
	for _, tc := range []struct {
		autocrlf, coreEOL, attrs string
	}{
		{"", "", ""}, {"true", "", ""}, {"input", "", ""}, {"false", "", ""},
		{"", "crlf", ""}, {"true", "lf", ""}, {"input", "crlf", ""}, {"false", "crlf", ""},
		{"", "lf", "text"}, {"", "crlf", "text"}, {"true", "lf", "text"}, {"input", "crlf", "text"},
		{"false", "native", "text"}, {"true", "crlf", "-text"},
		{"true", "", "text=auto"}, {"false", "crlf", "text=auto"}, {"input", "crlf", "text=auto"}, {"", "lf", "text=auto"},
		{"", "", "eol=crlf"}, {"input", "lf", "eol=crlf"}, {"true", "crlf", "eol=lf"}, {"true", "crlf", "text eol=lf"},
		{"", "crlf", "crlf"}, {"true", "lf", "-crlf"}, {"true", "crlf", "crlf=input"}, {"false", "crlf", "crlf=input"},
		{"true", "", "text crlf=input"}, {"true", "crlf", "-text eol=crlf"},
		{"false", "crlf", "text=auto eol=lf"}, {"input", "", "text=auto eol=crlf"},
	} {
		t.Run("autocrlf="+tc.autocrlf+",eol="+tc.coreEOL+",attrs="+tc.attrs, func(t *testing.T) {
			e, repo, _ := gitWriteFixture(t)
			for key, value := range map[string]string{"core.autocrlf": tc.autocrlf, "core.eol": tc.coreEOL} {
				if value != "" {
					testGit(t, e, repo, "config", key, value)
				}
			}
			if tc.attrs != "" {
				writeTestFile(t, path.Join(repo, ".gitattributes"), "* "+tc.attrs+"\n")
			}
			const base = "one\ntwo\nthree\nfour\nfive\n"
			writeTestFile(t, path.Join(repo, "file"), base)
			testGit(t, e, repo, "add", "file")
			testGit(t, e, repo, "commit", "-m", "base")
			if got := testGit(t, e, repo, "show", ":0:file"); got != base {
				t.Fatalf("index does not contain LF fixture: %q", got)
			}
			writeTestFile(t, path.Join(repo, "file"), strings.Replace(base, "three", "THREE", 1))
			g, err := newGitRunner(e, repo)
			if err != nil {
				t.Fatal(err)
			}
			attrs := strings.Split(testGit(t, e, repo, "check-attr", "-z", "text", "crlf", "eol", "--", "file"), "\x00")
			model := gitWorktreeMayAddCR(attrs[2], attrs[5], attrs[8], tc.autocrlf, tc.coreEOL)
			const reversePatch = "--- a/file\n+++ b/file\n@@ -1,5 +1,5 @@\n one\n two\n-THREE\n+three\n four\n five\n"
			if _, err := g.runInput(context.Background(), strings.NewReader(reversePatch), "apply", "--whitespace=nowarn", "-"); err != nil {
				t.Fatal(err)
			}
			got := gitReadFile(t, repo, "file")
			actual := strings.ContainsRune(got, '\r')
			t.Logf("git_adds_CR=%v model_may_add_CR=%v", actual, model)
			if actual && !model {
				t.Fatal("model missed worktree CRLF conversion")
			}
			if strings.ReplaceAll(got, "\r\n", "\n") != base {
				t.Fatalf("reverse patch did not restore base: %q", got)
			}
		})
	}
}

func TestGitSplitEOLHunksAndDiscardRefusal(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		wantHunks    bool
	}{
		{"absent", "", true},
		{"true", "[core]\n\tautocrlf = true\n", false},
		{"valueless", "[core]\n\tautocrlf\n", false},
		{"empty", "[core]\n\tautocrlf =\n", true},
		{"last false", "[core]\n\tautocrlf\n\tautocrlf = false\n", true},
		{"last true", "[core]\n\tautocrlf = false\n\tautocrlf\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, repo, s := gitWriteFixture(t)
			writeTestFile(t, path.Join(repo, "file"), "one\ntwo\nthree\n")
			testGit(t, e, repo, "add", "file")
			testGit(t, e, repo, "commit", "-m", "base")
			writeTestFile(t, path.Join(repo, "file"), "ONE\ntwo\nthree\n")
			testGit(t, e, repo, "add", "file")
			const worktree = "ONE\nTWO\nthree\n"
			writeTestFile(t, path.Join(repo, "file"), worktree)
			configPath := path.Join(repo, ".git/config")
			config, err := os.ReadFile(configPath)
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, configPath, string(config)+tc.config)
			v := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true})
			staged := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true, Staged: true})
			if v.Hunks != tc.wantHunks || !staged.Hunks {
				t.Fatalf("worktree hunks=%v, staged hunks=%v, want %v/true", v.Hunks, staged.Hunks, tc.wantHunks)
			}
			if tc.wantHunks {
				return
			}
			params := proto.GitRunParams{Repo: repo, Op: "discard", Path: "file", Hunk: &proto.GitHunk{OldStart: 1, OldEnd: 2, NewStart: 1, NewEnd: 2}, Versions: &proto.GitVersions{Old: v.OldID, New: v.NewID}}
			p := newServePeer(t, e)
			p.hello(t)
			requireCode(t, p.call(proto.MethodGitRun, params, nil), proto.CodeInvalidParams)
			j := runGitTestJob(t, s, repo, params)
			if j.Reason != proto.GitJobChanged || j.Exit != nil {
				t.Fatalf("execution recheck: %+v", j)
			}
			if got := gitReadFile(t, repo, "file"); got != worktree {
				t.Fatalf("rejected discard changed worktree: %q", got)
			}
		})
	}
}

func TestGitEOLConfigFailureClosesHunks(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	writeTestFile(t, path.Join(repo, "file"), "base\n")
	testGit(t, e, repo, "add", "file")
	testGit(t, e, repo, "commit", "-m", "base")
	g, err := newGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ output, exit string }{{"", "2"}, {"core.autocrlf\\ntrue", "0"}} {
		wrapper := path.Join(t.TempDir(), "git")
		// Intercept just the EOL query, forwarding every other read to real Git.
		writeTestFile(t, wrapper, "#!/bin/sh\nfor arg do\n if [ \"$arg\" = '^core\\.(autocrlf|eol)$' ]; then printf '"+tc.output+"'; exit "+tc.exit+"; fi\ndone\nexec "+shellQuote(g.executable)+" \"$@\"\n")
		if err := os.Chmod(wrapper, 0700); err != nil {
			t.Fatal(err)
		}
		s.cli.env.LookPath = func(string) (string, error) { return wrapper, nil }
		v := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true})
		if v.Hunks {
			t.Fatal("config failure enabled worktree hunks")
		}
		staged := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true, Staged: true})
		if !staged.Hunks {
			t.Fatal("config failure disabled cached-only hunks")
		}
		if gitReadFile(t, repo, "file") != "base\n" {
			t.Fatal("metadata lookup changed worktree")
		}
	}
}
