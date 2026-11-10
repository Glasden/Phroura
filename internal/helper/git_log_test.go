package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

// All history fixtures fix both author and committer dates, independently of
// the host configuration. The production runner deliberately strips GIT_*.
func historyCommit(t *testing.T, e Env, repo, message string, timestamp int64) string {
	t.Helper()
	testGit(t, e, repo, "add", "--", ".")
	executable, err := e.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-C", repo, "-c", "user.name=Original Author", "-c", "user.email=test@example.invalid", "-c", "commit.gpgSign=false", "-c", "core.hooksPath=/dev/null", "commit", "--allow-empty", "--cleanup=verbatim", "-F", "-")
	cmd.Stdin = strings.NewReader(message)
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if !strings.HasPrefix(key, "GIT_") && key != "XDG_CONFIG_HOME" {
			cmd.Env = append(cmd.Env, v)
		}
	}
	stamp := time.Unix(timestamp, 0).UTC().Format(time.RFC3339)
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture commit: %v %s", err, out)
	}
	return strings.TrimSpace(testGit(t, e, repo, "rev-parse", "HEAD"))
}

func historyLog(t *testing.T, s *serveState, p proto.GitLogParams) proto.GitLogResult {
	t.Helper()
	value, err := s.gitLog(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	return value.(proto.GitLogResult)
}

func TestGitLogPagesTextRefsAndLocal(t *testing.T) {
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, "file"), "one\n")
	first := historyCommit(t, e, repo, "first\n", 1700000000)
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/main", first)
	testGit(t, e, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	writeTestFile(t, path.Join(repo, "file"), "two\n")
	second := historyCommit(t, e, repo, "subject\twith tab\n\nbody\ttext\nsecond line\n", 1700000010)
	testGit(t, e, repo, "branch", "aaa")
	testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=t@example.invalid", "tag", "-a", "v1", "-m", "annotated", second)
	writeTestFile(t, path.Join(repo, ".mailmap"), "Mapped <mapped@example.invalid> Original Author <test@example.invalid>\n")
	s := serveState{cli: &cli{env: e}}
	got := historyLog(t, &s, proto.GitLogParams{Repo: repo, Limit: 1, Body: true})
	if len(got.Commits) != 1 || !got.More {
		t.Fatalf("page=%+v", got)
	}
	c := got.Commits[0]
	if c.Hash != second || !reflect.DeepEqual(c.Parents, []string{first}) || c.Subject != "subject\twith tab" || c.Author != "Original Author" || c.Time != "2023-11-14T22:13:30Z" || c.Body == nil || *c.Body != "body\ttext\nsecond line" || !c.Local {
		t.Fatalf("commit=%+v body=%v", c, c.Body)
	}
	wantRefs := []proto.GitRef{{Name: "main", Kind: proto.GitRefBranch, Head: true}, {Name: "aaa", Kind: proto.GitRefBranch}, {Name: "v1", Kind: proto.GitRefTag}}
	if !reflect.DeepEqual(c.Refs, wantRefs) {
		t.Fatalf("refs=%+v", c.Refs)
	}
	next := historyLog(t, &s, proto.GitLogParams{Repo: repo, Skip: 1, Limit: 1})
	if next.More || next.State != got.State || len(next.Commits) != 1 || next.Commits[0].Hash != first || next.Commits[0].Body != nil || next.Commits[0].Local || len(next.Commits[0].Parents) != 0 || len(next.Commits[0].Refs) != 1 {
		t.Fatalf("next=%+v", next)
	}
	empty := historyLog(t, &s, proto.GitLogParams{Repo: repo, Skip: proto.MaxGitLogSkip})
	if len(empty.Commits) != 0 || empty.More {
		t.Fatalf("past end=%+v", empty)
	}
	historyCommit(t, e, repo, "third\n", 1700000020)
	if historyLog(t, &s, proto.GitLogParams{Repo: repo}).State == got.State {
		t.Fatal("state did not follow HEAD")
	}
}

func TestGitLogAllIncludesWorktreesAndExcludesTags(t *testing.T) {
	e, repo := tempGit(t)
	first := historyCommit(t, e, repo, "root\n", 1700000000)
	linked := path.Join(t.TempDir(), "linked\n中文")
	testGit(t, e, repo, "worktree", "add", "--detach", linked, first)
	detached := historyCommit(t, e, linked, "detached\n", 1700000010)
	// An unreachable tag must decorate, but must not introduce a traversal start.
	tagOnly := historyCommit(t, e, repo, "tag-only\n", 1700000020)
	testGit(t, e, repo, "tag", "only", tagOnly)
	testGit(t, e, repo, "update-ref", "refs/heads/main", first)
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/other", detached)
	s := serveState{cli: &cli{env: e}}
	got := historyLog(t, &s, proto.GitLogParams{Repo: repo, All: true})
	if len(got.Commits) != 2 || got.Commits[0].Hash != detached || got.Commits[1].Hash != first {
		t.Fatalf("all=%+v", got)
	}
	starts := []string{first, detached}
	sort.Strings(starts)
	digest := sha256.Sum256([]byte(strings.Join(starts, "\n")))
	if got.State != hex.EncodeToString(digest[:]) {
		t.Fatalf("state=%s", got.State)
	}
	for _, c := range got.Commits {
		for _, r := range c.Refs {
			if r.Head && r.Name != "main" {
				t.Fatalf("head ref=%+v", r)
			}
		}
	}
	single := historyLog(t, &s, proto.GitLogParams{Repo: linked, Rev: tagOnly, Body: true, Limit: 1})
	if single.Commits[0].Hash != tagOnly || single.Commits[0].Body == nil || *single.Commits[0].Body != "" {
		t.Fatalf("explicit=%+v", single)
	}
}

func TestGitLogUnbornErrorsAndValidation(t *testing.T) {
	e, repo := tempGit(t)
	p := newServePeer(t, e)
	p.hello(t)
	for _, all := range []bool{false, true} {
		var got proto.GitLogResult
		if err := p.call(proto.MethodGitLog, proto.GitLogParams{Repo: repo, All: all}, &got); err != nil || got.Commits == nil || len(got.Commits) != 0 || got.More || len(got.State) != 64 {
			t.Fatalf("unborn=%+v %v", got, err)
		}
	}
	requireCode(t, p.call(proto.MethodGitLog, proto.GitLogParams{Repo: repo, Rev: "missing"}, nil), proto.CodeNotFound)
	requireCode(t, p.call(proto.MethodGitLog, proto.GitLogParams{Repo: t.TempDir()}, nil), proto.CodeNotFound)
	for _, q := range []proto.GitLogParams{{Repo: repo, All: true, Rev: "HEAD"}, {Repo: repo, Skip: -1}, {Repo: repo, Skip: proto.MaxGitLogSkip + 1}, {Repo: repo, Limit: proto.MaxGitLogLimit + 1}, {Repo: repo, Rev: "-x"}, {Repo: "relative"}} {
		requireCode(t, p.call(proto.MethodGitLog, q, nil), proto.CodeInvalidParams)
	}
}

func TestGitLogTextAndResponseLimits(t *testing.T) {
	author := strings.Repeat("字", 100) + "\xff"
	message := strings.Repeat("🌱", 200) + "\xff\n" + strings.Repeat("文", 6000)
	out := []byte(strings.Repeat("a", 40) + "\x00\x00" + author + "\x001700000000\x00" + message + "\x00")
	commits, err := parseGitLog(out, true)
	if err != nil {
		t.Fatal(err)
	}
	c := commits[0]
	if len(c.Subject) > proto.MaxGitSubject || len(c.Author) > proto.MaxGitAuthor || !utf8.ValidString(c.Subject) || !utf8.ValidString(c.Author) || c.Body == nil || len(*c.Body) > proto.MaxGitBody || !utf8.ValidString(*c.Body) || !c.BodyTruncated {
		t.Fatalf("limits=%+v", c)
	}
	empty, err := parseGitLog([]byte(strings.Repeat("a", 40)+"\x00\x00Author\x001700000000\x00subject\x00"), true)
	if err != nil || empty[0].Body == nil || *empty[0].Body != "" {
		t.Fatalf("empty body=%+v %v", empty, err)
	}
	text, truncated := gitLogText("a\xffb", 100)
	if text != "a�b" || truncated {
		t.Fatalf("invalid bytes=%q", text)
	}
	body := strings.Repeat("\x01", proto.MaxGitBody)
	r := proto.GitLogResult{Commits: make([]proto.GitCommit, proto.MaxGitLogLimit)}
	for i := range r.Commits {
		r.Commits[i] = proto.GitCommit{Hash: strconv.Itoa(i), Body: &body}
	}
	limitGitLog(&r)
	encoded, _ := json.Marshal(r)
	if len(encoded) > maxGitResultSize || !r.More || len(r.Commits) == 0 || len(r.Commits) >= proto.MaxGitLogLimit || r.Commits[0].Hash != "0" {
		t.Fatalf("response limit count=%d size=%d", len(r.Commits), len(encoded))
	}
}

func TestGitLogRefsLimitAndNoRemoteLocal(t *testing.T) {
	e, repo := tempGit(t)
	h := historyCommit(t, e, repo, "root\n", 1700000000)
	for i := 0; i < proto.MaxGitCommitRefs+2; i++ {
		testGit(t, e, repo, "branch", fmt.Sprintf("b%02d", i))
	}
	s := serveState{cli: &cli{env: e}}
	got := historyLog(t, &s, proto.GitLogParams{Repo: repo})
	c := got.Commits[0]
	if c.Local || len(c.Refs) != proto.MaxGitCommitRefs || !c.RefsTruncated || !c.Refs[0].Head || c.Refs[1].Name != "b00" || c.Hash != h {
		t.Fatalf("refs limit=%+v", c)
	}
}

func TestGitLogDateOrderAndLocalLimit(t *testing.T) {
	e, repo := tempGit(t)
	root := historyCommit(t, e, repo, "root\n", 1700000000)
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/main", root)
	// Produce a long chain using plumbing, with the same fixed metadata. No
	// working tree writes are needed for these empty commits.
	g, _ := newGitRunner(e, repo)
	var stream strings.Builder
	for i := 1; i <= proto.MaxGitLocalCommits+1; i++ {
		fmt.Fprintf(&stream, "commit refs/heads/main\nmark :%d\ncommitter Test <t@example.invalid> 1700000000 +0000\ndata 6\nempty\n", i)
		if i == 1 {
			fmt.Fprintf(&stream, "from %s\n", root)
		} else {
			fmt.Fprintf(&stream, "from :%d\n", i-1)
		}
		stream.WriteString("\n")
	}
	if _, err := g.runInput(context.Background(), strings.NewReader(stream.String()), "fast-import", "--quiet"); err != nil {
		t.Fatal(err)
	}
	s := serveState{cli: &cli{env: e}}
	got := historyLog(t, &s, proto.GitLogParams{Repo: repo, Limit: 2})
	if !got.LocalTruncated || !got.More || len(got.Commits) != 2 || !got.Commits[0].Local || got.Commits[0].Parents[0] != got.Commits[1].Hash {
		t.Fatalf("local/topology=%+v", got)
	}
	defaultPage := historyLog(t, &s, proto.GitLogParams{Repo: repo})
	maxPage := historyLog(t, &s, proto.GitLogParams{Repo: repo, Limit: proto.MaxGitLogLimit})
	if len(defaultPage.Commits) != proto.DefaultGitLogLimit || len(maxPage.Commits) != proto.MaxGitLogLimit {
		t.Fatal("default or maximum page size")
	}
	last := historyLog(t, &s, proto.GitLogParams{Repo: repo, Skip: proto.MaxGitLocalCommits, Limit: 1})
	if last.Commits[0].Local {
		t.Fatal("marked beyond local cap")
	}
}

func TestGitReadWithoutGit(t *testing.T) {
	e := testMethodEnv(t)
	t.Setenv("PATH", t.TempDir())
	e.LookPath = nil
	p := newServePeer(t, e)
	p.hello(t)
	requireCode(t, p.call(proto.MethodGitLog, proto.GitLogParams{Repo: t.TempDir()}, nil), proto.CodeUnsupported)
	requireCode(t, p.call(proto.MethodGitRefs, proto.GitRefsParams{Repo: t.TempDir()}, nil), proto.CodeUnsupported)
}

func TestGitLogRepositoryTextEncodingAndBoundaries(t *testing.T) {
	e, repo := tempGit(t)
	historyCommit(t, e, repo, "seed\n", 1700000000)
	raw := testGit(t, e, repo, "cat-file", "commit", "HEAD")
	header, _, _ := strings.Cut(raw, "\n\n")
	longAuthor := strings.Repeat("字", 50) + "\xff"
	header = strings.Replace(header, "author Original Author <", "author "+longAuthor+" <", 1)
	message := strings.Repeat("🌱", 130) + "\xff\n" + strings.Repeat("文", 6000)
	g, _ := newGitRunner(e, repo)
	out, err := g.runInput(context.Background(), strings.NewReader(header+"\n\n"+message), "hash-object", "-t", "commit", "-w", "--stdin")
	if err != nil {
		t.Fatal(err)
	}
	h := strings.TrimSpace(string(out))
	testGit(t, e, repo, "update-ref", "refs/heads/main", h)
	s := serveState{cli: &cli{env: e}}
	c := historyLog(t, &s, proto.GitLogParams{Repo: repo, Body: true}).Commits[0]
	if len(c.Subject) != proto.MaxGitSubject || len(c.Author) > proto.MaxGitAuthor || len(c.Author) < proto.MaxGitAuthor-3 || c.Body == nil || len(*c.Body) > proto.MaxGitBody || len(*c.Body) < proto.MaxGitBody-3 || !c.BodyTruncated || !utf8.ValidString(c.Subject) || !utf8.ValidString(c.Author) || !utf8.ValidString(*c.Body) {
		t.Fatalf("repository text limits subject=%d author=%d truncated=%t", len(c.Subject), len(c.Author), c.BodyTruncated)
	}
	// A malformed byte below the truncation boundary must be replaced.
	raw = strings.Replace(header, "author "+longAuthor+" <", "author A\xffB <", 1) + "\n\nsubject\xff\nbody\xff\n"
	out, err = g.runInput(context.Background(), strings.NewReader(raw), "hash-object", "-t", "commit", "-w", "--stdin")
	if err != nil {
		t.Fatal(err)
	}
	testGit(t, e, repo, "update-ref", "refs/heads/main", strings.TrimSpace(string(out)))
	c = historyLog(t, &s, proto.GitLogParams{Repo: repo, Body: true}).Commits[0]
	if c.Author != "A�B" || c.Subject != "subject�" || c.Body == nil || *c.Body != "body�" {
		t.Fatalf("replacement=%+v body=%v", c, c.Body)
	}
}
