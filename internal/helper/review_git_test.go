package helper

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestGitIgnoresInheritedRepository(t *testing.T) {
	e, repo := tempGit(t)
	other := t.TempDir()
	testGit(t, e, other, "init", "-b", "other")
	for _, dir := range []string{repo, other} {
		writeTestFile(t, path.Join(dir, "file"), "base\n")
		testGit(t, e, dir, "add", "--", "file")
		testGit(t, e, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "base")
	}
	writeTestFile(t, path.Join(repo, "file"), "requested\n")
	writeTestFile(t, path.Join(other, "file"), "other\n")
	t.Setenv("GIT_DIR", path.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", path.Join(other, ".git/index"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.bare")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	s := serveState{cli: &cli{env: e}}
	got, err := s.gitChanges(context.Background(), proto.GitChangesParams{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	if got.(proto.GitChangesResult).Root != repo {
		t.Fatal("inherited GIT_DIR redirected request")
	}
	versions, err := s.gitFileVersions(context.Background(), proto.GitFileVersionsParams{Repo: repo, Path: "file"})
	if err != nil {
		t.Fatal(err)
	}
	if r := versions.(proto.GitFileVersionsResult); r.New == nil || *r.New != "requested\n" {
		t.Fatal("inherited worktree redirected request")
	}
}
func TestGitUnbornAndStageZero(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			e, repo := tempGit(t)
			if format == "sha256" {
				repo = t.TempDir()
				g, _ := newGitRunner(e, repo)
				if _, err := g.run(context.Background(), "init", "-b", "main", "--object-format=sha256"); err != nil {
					t.Skip("git lacks SHA-256 repositories")
				}
			}
			writeTestFile(t, path.Join(repo, "untracked"), "new\n")
			writeTestFile(t, path.Join(repo, "1:foo"), "index\n")
			testGit(t, e, repo, "add", "--", "1:foo")
			writeTestFile(t, path.Join(repo, "1:foo"), "worktree\n")
			s := serveState{cli: &cli{env: e}}
			got, err := s.gitChanges(context.Background(), proto.GitChangesParams{Repo: repo})
			if err != nil {
				t.Fatal(err)
			}
			changes := got.(proto.GitChangesResult)
			if changes.Head != nil || changes.Branch != "main" || len(changes.Files) != 3 {
				t.Fatalf("unborn=%+v", changes)
			}
			for _, file := range changes.Files {
				if file.Status != "A" && file.Status != "?" {
					t.Fatalf("unborn file=%+v", file)
				}
			}
			for _, staged := range []bool{false, true} {
				got, err := s.gitFileVersions(context.Background(), proto.GitFileVersionsParams{Repo: repo, Path: "1:foo", Staged: staged})
				if err != nil {
					t.Fatal(err)
				}
				r := got.(proto.GitFileVersionsResult)
				want := "worktree\n"
				if staged {
					want = "index\n"
				}
				if r.Old != nil || r.New == nil || *r.New != want {
					t.Fatalf("stage zero=%+v", r)
				}
			}
			_, err = s.gitChanges(context.Background(), proto.GitChangesParams{Repo: repo, Base: "missing"})
			requireCode(t, err, proto.CodeNotFound)
		})
	}
}
func TestGitResponseLimits(t *testing.T) {
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, "file"), "base\n")
	testGit(t, e, repo, "add", "--", "file")
	testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "base")
	s := serveState{cli: &cli{env: e}}
	for _, tc := range []struct {
		value     string
		truncated bool
	}{{strings.Repeat("a", maxGitContent), false}, {strings.Repeat("a", maxGitContent+1), true}, {strings.Repeat("\x01", maxGitContent), true}} {
		writeTestFile(t, path.Join(repo, "file"), tc.value)
		got, err := s.gitFileVersions(context.Background(), proto.GitFileVersionsParams{Repo: repo, Path: "file"})
		if err != nil {
			t.Fatal(err)
		}
		r := got.(proto.GitFileVersionsResult)
		encoded, _ := json.Marshal(r)
		if r.Truncated != tc.truncated || len(encoded) > maxGitResultSize {
			t.Fatalf("content limits: truncated=%v bytes=%d", r.Truncated, len(encoded))
		}
		if strings.HasPrefix(tc.value, "\x01") && (r.Old != nil || r.New != nil) {
			t.Fatal("oversized encoded response kept a side")
		}
	}
	result := proto.GitChangesResult{Files: make([]proto.GitChange, maxGitFiles+1)}
	limitGitChanges(&result)
	if len(result.Files) != maxGitFiles || !result.Truncated {
		t.Fatal("file count limit failed")
	}
	for i := range result.Files {
		result.Files[i].Path = strings.Repeat("\x01", 1024)
	}
	limitGitChanges(&result)
	encoded, _ := json.Marshal(result)
	if len(encoded) > maxGitResultSize || len(result.Files) >= maxGitFiles || !result.Truncated {
		t.Fatal("encoded changes limit failed")
	}
	empty := proto.GitChangesResult{Files: []proto.GitChange{}}
	encoded, _ = json.Marshal(empty)
	if strings.Contains(string(encoded), "truncated") || !strings.Contains(string(encoded), `"head":null`) {
		t.Fatalf("wire=%s", encoded)
	}
	// Exercise the actual status path, not just the final result limiter.
	for i := 0; i < maxGitFiles+1; i++ {
		writeTestFile(t, path.Join(repo, "file-"+strconv.Itoa(i)), "x\n")
	}
	got, err := s.gitChanges(context.Background(), proto.GitChangesParams{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	result = got.(proto.GitChangesResult)
	if len(result.Files) != maxGitFiles || !result.Truncated {
		t.Fatalf("files=%d truncated=%v", len(result.Files), result.Truncated)
	}
}
func TestGitChangesNeverRunsCleanFilters(t *testing.T) {
	e, repo := tempGit(t)
	marker := path.Join(t.TempDir(), "ran")
	testGit(t, e, repo, "config", "filter.test.clean", "touch "+marker+"; tr a-z A-Z")
	writeTestFile(t, path.Join(repo, ".gitattributes"), "file filter=test\n")
	writeTestFile(t, path.Join(repo, "file"), "lower\n")
	testGit(t, e, repo, "add", "--", ".")
	testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "filtered")
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	// Stale stat information makes git read the file again, through its
	// filter when one is configured.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(path.Join(repo, "file"), later, later); err != nil {
		t.Fatal(err)
	}
	s := serveState{cli: &cli{env: e}}
	for _, split := range []bool{false, true} {
		if _, err := s.gitChanges(context.Background(), proto.GitChangesParams{Repo: repo, Split: split}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("split=%v: the repository's clean filter ran (ADR-0121)", split)
		}
	}
	// The same read outside serve runs it: the test still sets the trap.
	testGit(t, e, repo, "diff", "--numstat", "HEAD")
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("plain git did not run the filter; the test proves nothing")
	}
}

func TestGitUnicodeRevision(t *testing.T) {
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, "file"), "base\n")
	testGit(t, e, repo, "add", "--", "file")
	testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "base")
	name := "分支🌱"
	testGit(t, e, repo, "branch", "--", name)
	params := proto.GitChangesParams{Repo: repo, Base: name}
	if err := params.Validate(); err != nil {
		t.Fatal(err)
	}
	s := serveState{cli: &cli{env: e}}
	if _, err := s.gitChanges(context.Background(), params); err != nil {
		t.Fatal(err)
	}
}
