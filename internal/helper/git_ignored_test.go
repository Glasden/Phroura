package helper

import (
	"os"
	"path"
	"reflect"
	"testing"

	"phroura/internal/proto"
)

func TestGitIgnored(t *testing.T) {
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, ".gitignore"), "*.log\ndist/\nonlydir/\nlinkdir/\n.git\n:odd\n-flag\n")
	for _, name := range []string{"app.log", "tracked.log", "main.go", "onlydir", ":odd", "-flag", "line\nname.log"} {
		writeTestFile(t, path.Join(repo, name), "x")
	}
	if err := os.Mkdir(path.Join(repo, "dist"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dist", path.Join(repo, "linkdir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dist", path.Join(repo, "link.log")); err != nil {
		t.Fatal(err)
	}
	testGit(t, e, repo, "add", "-f", "--", "tracked.log")
	p := newServePeer(t, e)
	if !p.hello(t).Git.Available {
		t.Fatal("git missing from hello")
	}
	names := []string{"dist", "app.log", "main.go", "tracked.log", "onlydir", "linkdir", "link.log", ".git", "missing", ":odd", "-flag", "line\nname.log", "app.log"}
	var got proto.GitIgnoredResult
	if err := p.call(proto.MethodGitIgnored, proto.GitIgnoredParams{Dir: repo, Names: names}, &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"dist", "app.log", "link.log", ":odd", "-flag", "line\nname.log"}
	if !reflect.DeepEqual(got.Ignored, want) {
		t.Fatalf("ignored=%q want=%q", got.Ignored, want)
	}
	// 同一规则作用于子目录；目录专用规则不匹配普通文件或链接。
	if err := os.Mkdir(path.Join(repo, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(repo, "src/app.log"), "x")
	if err := p.call(proto.MethodGitIgnored, proto.GitIgnoredParams{Dir: path.Join(repo, "src"), Names: []string{"app.log"}}, &got); err != nil || !reflect.DeepEqual(got.Ignored, []string{"app.log"}) {
		t.Fatalf("nested=%+v err=%v", got, err)
	}
	if err := p.call(proto.MethodGitIgnored, proto.GitIgnoredParams{Dir: repo, Names: []string{"main.go"}}, &got); err != nil || got.Ignored == nil || len(got.Ignored) != 0 {
		t.Fatalf("empty=%+v err=%v", got, err)
	}
	requireCode(t, p.call(proto.MethodGitIgnored, proto.GitIgnoredParams{Dir: t.TempDir(), Names: []string{"x"}}, &got), proto.CodeNotFound)
	for _, name := range []string{"a/b", ".."} {
		requireCode(t, p.call(proto.MethodGitIgnored, proto.GitIgnoredParams{Dir: repo, Names: []string{name}}, &got), proto.CodeInvalidParams)
	}
}

func TestGitIgnoredWithoutGit(t *testing.T) {
	e := testMethodEnv(t)
	t.Setenv("PATH", t.TempDir())
	e.LookPath = nil
	p := newServePeer(t, e)
	if p.hello(t).Git.Available {
		t.Fatal("git available with empty PATH")
	}
	var got proto.GitIgnoredResult
	requireCode(t, p.call(proto.MethodGitIgnored, proto.GitIgnoredParams{Dir: t.TempDir(), Names: []string{"x"}}, &got), proto.CodeUnsupported)
	// 可选工具缺失不影响 serve 的其它方法。
	var sessions proto.SessionsListResult
	if err := p.call(proto.MethodSessionsList, proto.SessionsListParams{}, &sessions); err != nil {
		t.Fatal(err)
	}
}
