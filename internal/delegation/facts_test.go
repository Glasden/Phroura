package delegation

import (
	"context"
	"crypto/sha1"
	"fmt"
	"os"
	"os/exec"
	"path"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

type factsRepo struct {
	t   *testing.T
	dir string
	git Git
}

func newFactsRepo(t *testing.T) *factsRepo {
	t.Helper()
	exe, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is unavailable")
	}
	r := &factsRepo{t: t, dir: t.TempDir(), git: Git{Path: exe, Env: os.Environ()}}
	r.command("init", "-q")
	r.command("config", "user.name", "Test")
	r.command("config", "user.email", "test@example.invalid")
	r.command("config", "commit.gpgsign", "false")
	return r
}
func (r *factsRepo) command(args ...string) string {
	r.t.Helper()
	cmd := exec.Command(r.git.Path, append([]string{"-C", r.dir}, args...)...)
	cmd.Env = append(r.git.environment(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
func (r *factsRepo) write(name, body string) {
	r.t.Helper()
	if err := os.MkdirAll(path.Dir(path.Join(r.dir, name)), 0700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(r.dir, name), []byte(body), 0600); err != nil {
		r.t.Fatal(err)
	}
}
func (r *factsRepo) commit() {
	r.t.Helper()
	r.command("add", "--all")
	r.command("commit", "-qm", "fixture")
}
func (r *factsRepo) snapshot() proto.FactsSnapshot {
	r.t.Helper()
	s := r.git.Snapshot(context.Background(), r.dir, time.Now())
	if s.Error != "" {
		r.t.Fatal(s.Error)
	}
	return s
}
func (r *factsRepo) compare(base, end proto.FactsSnapshot, cwd string, writes []string) *proto.DelegationGit {
	r.t.Helper()
	g, err := r.git.Compare(context.Background(), base, end, cwd, writes)
	if err != nil {
		r.t.Fatal(err)
	}
	return g
}
func changedPaths(g *proto.DelegationGit) []string {
	out := []string{}
	for _, c := range g.Changed {
		out = append(out, c.Path)
	}
	return out
}
func findChange(t *testing.T, g *proto.DelegationGit, p string) proto.DelegationChange {
	t.Helper()
	for _, c := range g.Changed {
		if c.Path == p {
			return c
		}
	}
	t.Fatalf("missing change %q: %#v", p, g.Changed)
	return proto.DelegationChange{}
}
func assertCounts(t *testing.T, c proto.DelegationChange, a, d int) {
	t.Helper()
	if c.Added == nil || c.Deleted == nil || *c.Added != a || *c.Deleted != d {
		t.Fatalf("counts for %s: %+v want +%d -%d", c.Path, c, a, d)
	}
}

func TestFactsChanges(t *testing.T) {
	r := newFactsRepo(t)
	for name, body := range map[string]string{"modify": "old\n", "delete": "one\ntwo\n", "rename": "rename\n", "dirty-change": "start\n", "dirty-same": "start\n", "binary": "\x00old\n", "sub/inside": "inside\n", "outside": "outside\n", ".gitignore": "ignored\n"} {
		r.write(name, body)
	}
	r.commit()
	r.write("dirty-change", "before\n")
	r.write("dirty-same", "before\n")
	base := r.snapshot()
	r.write("modify", "new\nextra\n")
	r.write("new", "one\ntwo")
	r.write("binary", "\x00new\n")
	r.write("dirty-change", "after\n")
	r.write("ignored", "not tracked\n")
	r.write("sub/inside", "changed\n")
	r.write("outside", "changed\n")
	if err := os.Remove(path.Join(r.dir, "delete")); err != nil {
		t.Fatal(err)
	}
	r.command("mv", "rename", "renamed")
	end := r.snapshot()
	g := r.compare(base, end, r.dir, []string{"**"})
	want := []string{"binary", "delete", "dirty-change", "modify", "new", "outside", "rename", "renamed", "sub/inside"}
	if got := changedPaths(g); !reflect.DeepEqual(got, want) {
		t.Fatalf("changed=%v want %v", got, want)
	}
	if g.Partial || g.Head.Commits != 0 || g.Shared || g.Late || len(g.OutsideWrites) != 0 {
		t.Fatalf("facts=%+v", g)
	}
	if !reflect.DeepEqual(g.DirtyAtStart, []string{"dirty-change", "dirty-same"}) {
		t.Fatalf("dirty at start=%v", g.DirtyAtStart)
	}
	assertCounts(t, findChange(t, g, "modify"), 2, 1)
	assertCounts(t, findChange(t, g, "new"), 2, 0)
	assertCounts(t, findChange(t, g, "delete"), 0, 2)
	for _, p := range []string{"dirty-change", "binary"} {
		c := findChange(t, g, p)
		if c.Added != nil || c.Deleted != nil {
			t.Fatalf("expected unknown counts for %s", p)
		}
	}
	for _, tt := range []struct{ p, status string }{{"new", "A"}, {"delete", "D"}, {"rename", "D"}, {"renamed", "A"}, {"modify", "M"}} {
		if c := findChange(t, g, tt.p); c.Status != tt.status {
			t.Errorf("status %s=%s", tt.p, c.Status)
		}
	}
	if _, ok := end.Dirty["rename"]; !ok {
		t.Fatal("missing rename source")
	}
	if _, ok := end.Dirty["renamed"]; !ok {
		t.Fatal("missing rename target")
	}
	scoped := r.compare(base, end, path.Join(r.dir, "sub"), []string{"inside"})
	wantOutside := append([]string{}, want[:len(want)-1]...)
	if !reflect.DeepEqual(scoped.OutsideWrites, wantOutside) {
		t.Fatalf("outside=%v want %v", scoped.OutsideWrites, wantOutside)
	}
	readonly := r.compare(base, end, r.dir, nil)
	if !reflect.DeepEqual(readonly.OutsideWrites, want) {
		t.Fatalf("read-only outside=%v", readonly.OutsideWrites)
	}
}

func TestFactsCommitsAndReset(t *testing.T) {
	r := newFactsRepo(t)
	r.write("file", "first\n")
	r.commit()
	first := r.snapshot()
	r.write("file", "second\n")
	r.write("new", "new\n")
	r.commit()
	second := r.snapshot()
	g := r.compare(first, second, r.dir, []string{"**"})
	if g.Head.Commits != 1 || g.Head.Rewritten || g.Partial {
		t.Fatalf("commit facts=%+v", g)
	}
	if !reflect.DeepEqual(changedPaths(g), []string{"file", "new"}) {
		t.Fatalf("committed changes=%v", g.Changed)
	}
	assertCounts(t, findChange(t, g, "file"), 1, 1)
	r.command("reset", "--hard", first.Head)
	reset := r.snapshot()
	g = r.compare(second, reset, r.dir, nil)
	if !g.Head.Rewritten || g.Head.Commits != 0 || g.Partial {
		t.Fatalf("reset facts=%+v", g)
	}
	r.command("checkout", "--detach", "-q", first.Head)
	detached := r.snapshot()
	if detached.Branch != "" {
		t.Fatalf("detached branch=%q", detached.Branch)
	}
}

func TestFactsUnbornAndUnknown(t *testing.T) {
	r := newFactsRepo(t)
	base := r.snapshot()
	if base.Head != "" || base.Branch == "" {
		t.Fatalf("unborn=%+v", base)
	}
	r.write("new", "line\n")
	end := r.snapshot()
	g := r.compare(base, end, r.dir, nil)
	assertCounts(t, findChange(t, g, "new"), 1, 0)
	r.write("huge", strings.Repeat("x", maxFactsFile+1))
	end = r.snapshot()
	if end.Dirty["huge"] != proto.FactsUnknown || !end.Partial {
		t.Fatalf("large snapshot=%+v", end)
	}
	g = r.compare(base, end, r.dir, nil)
	if !g.Partial || findChange(t, g, "huge").Status != "A" {
		t.Fatal("unknown path not reported partial")
	}
	end.Late = true
	g = r.compare(base, end, r.dir, nil)
	if !g.Late {
		t.Fatal("late not copied")
	}
	// Identical unknown hashes still need a visible change, unlike known hashes.
	base.Dirty["new"] = proto.FactsUnknown
	end.Dirty["new"] = proto.FactsUnknown
	g = r.compare(base, end, r.dir, nil)
	if findChange(t, g, "new").Status != "M" {
		t.Fatal("unknown path omitted")
	}
}

func TestFactsSymlinks(t *testing.T) {
	r := newFactsRepo(t)
	link := path.Join(r.dir, "link")
	if err := os.Symlink("first-target", link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	r.commit()
	base := r.snapshot()
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("second-target", link); err != nil {
		t.Fatal(err)
	}
	end := r.snapshot()
	want := sha1.Sum([]byte("blob 13\x00second-target"))
	if got := end.Dirty["link"]; got != fmt.Sprintf("%x", want) {
		t.Fatalf("link hash=%s want %x", got, want)
	}
	g := r.compare(base, end, r.dir, []string{"link"})
	if findChange(t, g, "link").Status != "M" || g.Partial {
		t.Fatalf("symlink facts=%+v", g)
	}
}

func TestFactsBudget(t *testing.T) {
	r := newFactsRepo(t)
	for i := 0; i < 2100; i++ {
		r.write(fmt.Sprintf("f%04d", i), "x")
	}
	s := r.snapshot()
	if !s.Partial || len(s.Dirty) != maxFactsPaths {
		t.Fatalf("budget partial=%v paths=%d", s.Partial, len(s.Dirty))
	}
}
func TestFactsErrors(t *testing.T) {
	exe, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	for _, tt := range []struct {
		name string
		g    Git
		ctx  context.Context
		want string
	}{{"nonrepo", Git{Path: exe}, context.Background(), "not a git repository"}, {"unavailable", Git{Path: "/missing/git"}, context.Background(), "git is unavailable"}, {"no executable", Git{}, context.Background(), "git is unavailable"}} {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.g.Snapshot(tt.ctx, t.TempDir(), time.Now())
			if s.Error != tt.want || s.Root != "" || s.Dirty != nil {
				t.Fatalf("snapshot=%+v", s)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := (Git{Path: exe}).Snapshot(ctx, t.TempDir(), time.Now())
	if s.Error != "timed out" {
		t.Fatalf("cancel error=%q", s.Error)
	}
	g := Git{Path: exe}
	for _, tt := range []struct{ a, b proto.FactsSnapshot }{{proto.FactsSnapshot{Error: "missing base"}, proto.FactsSnapshot{}}, {proto.FactsSnapshot{}, proto.FactsSnapshot{Error: "missing end"}}, {proto.FactsSnapshot{Root: "/a"}, proto.FactsSnapshot{Root: "/b"}}} {
		if _, err := g.Compare(context.Background(), tt.a, tt.b, "/a", nil); err == nil {
			t.Fatal("invalid snapshots accepted")
		}
	}
}

func TestFactsRunNoRepoProgram(t *testing.T) {
	r := newFactsRepo(t)
	r.write("file", "before\n")
	r.write(".gitattributes", "* filter=mark diff=mark\n")
	r.commit()
	markers := t.TempDir()
	script := path.Join(markers, "program")
	body := "#!/bin/sh\n: > '" + path.Join(markers, "ran") + "'\nexit 1\n"
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"filter.mark.clean", "filter.mark.smudge", "filter.mark.process", "core.fsmonitor", "diff.mark.textconv", "diff.external"} {
		r.command("config", key, script)
	}
	r.command("config", "filter.mark.required", "true")
	hooks := path.Join(markers, "hooks")
	if err := os.Mkdir(hooks, 0700); err != nil {
		t.Fatal(err)
	}
	for _, hook := range []string{"post-index-change", "post-checkout", "pre-commit", "post-commit", "post-rewrite"} {
		if err := os.WriteFile(path.Join(hooks, hook), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	r.command("config", "core.hooksPath", hooks)
	base := r.snapshot()
	r.write("file", "after\n")
	end := r.snapshot()
	g := r.compare(base, end, r.dir, []string{"**"})
	if g.Partial || len(g.Changed) != 1 {
		t.Fatalf("facts=%+v", g)
	}
	if _, err := os.Stat(path.Join(markers, "ran")); !os.IsNotExist(err) {
		t.Fatalf("repository program ran: %v", err)
	}
}

func TestGitEnvironment(t *testing.T) {
	env := (Git{Env: []string{"PATH=/bin", "GIT_DIR=/wrong", "GIT_CONFIG_COUNT=1", "GIT_OPTIONAL_LOCKS=1", "GIT_NO_LAZY_FETCH=0", "LC_ALL=bad"}}).environment()
	sort.Strings(env)
	want := []string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C", "PATH=/bin"}
	sort.Strings(want)
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("environment=%v", env)
	}
}

func TestMatchWrites(t *testing.T) {
	for _, tt := range []struct {
		pattern, rel string
		want         bool
	}{
		{"**/x", "x", true}, {"**/x", "a/b/x", true}, {"a/**/x", "a/x", true}, {"a/**/x", "a/b/c/x", true}, {"a/**", "a", true}, {"a/**", "a/b/c", true}, {"a/", "a/b/c", true}, {"a/", "ab/c", false}, {"*.go", "a.go", true}, {"*.go", "sub/a.go", false}, {"a/*/x", "a/b/c/x", false}, {"a/*/x", "a/b/x", true}, {"a/[xy]?", "a/x1", true}, {"a/", "other", false}, {"**", "../x", false}, {"**", "/x", false}, {"../*", "x", false}, {"**", "", false},
	} {
		t.Run(tt.pattern+"_"+tt.rel, func(t *testing.T) {
			if got := MatchWrites([]string{tt.pattern}, tt.rel); got != tt.want {
				t.Fatalf("match=%v want %v", got, tt.want)
			}
		})
	}
	if MatchWrites(nil, "x") || !MatchWrites([]string{"x", "y"}, "y") {
		t.Fatal("pattern list mismatch")
	}
}

func TestFactsPartialCloneNoLazyFetch(t *testing.T) {
	r := newFactsRepo(t)
	r.write("file", "original\n")
	r.commit()
	base := r.snapshot()
	blob := r.command("rev-parse", "HEAD:file")
	r.write("file", "modified\n")
	end := r.snapshot()
	markerDir := t.TempDir()
	marker := path.Join(markerDir, "ssh-ran")
	script := path.Join(markerDir, "ssh-probe")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n: > '"+marker+"'\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	r.command("config", "core.sshCommand", script)
	r.command("config", "remote.origin.url", "ssh://example.invalid/repo")
	r.command("config", "remote.origin.promisor", "true")
	object := path.Join(r.dir, ".git/objects", blob[:2], blob[2:])
	if err := os.Remove(object); err != nil {
		t.Fatal(err)
	}
	s := r.git.Snapshot(context.Background(), r.dir, time.Now())
	if s.Error != "partial clone" || s.Root != "" || s.Dirty != nil {
		t.Fatalf("snapshot = %+v", s)
	}
	if _, err := r.git.Compare(context.Background(), base, end, r.dir, nil); err == nil || !strings.Contains(err.Error(), "partial clone") {
		t.Fatalf("compare error = %v", err)
	}
	if _, err := r.git.Toplevel(context.Background(), r.dir); err == nil || !strings.Contains(err.Error(), "partial clone") {
		t.Fatalf("toplevel error = %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("ssh program ran: %v", err)
	}
	if _, err := os.Stat(object); !os.IsNotExist(err) {
		t.Fatalf("object was fetched: %v", err)
	}
}

func TestFactsPartialCloneConfiguration(t *testing.T) {
	for _, tt := range []struct {
		key, value string
		partial    bool
	}{
		{"remote.origin.promisor", "true", true}, {"remote.some.name.promisor", "YeS", true},
		{"remote.origin.promisor", "ON", true}, {"remote.origin.promisor", "1", true},
		{"remote.origin.promisor", "false", false}, {"remote.origin.promisor", "no", false},
		{"remote.origin.promisor", "off", false}, {"remote.origin.promisor", "0", false},
		{"extensions.partialclone", "origin", true}, {"extensions.partialclone", "", false},
	} {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			r := newFactsRepo(t)
			r.command("config", tt.key, tt.value)
			s := r.git.Snapshot(context.Background(), r.dir, time.Now())
			if tt.partial {
				if s.Error != "partial clone" {
					t.Fatalf("error = %q", s.Error)
				}
			} else if s.Error != "" {
				t.Fatal(s.Error)
			}
		})
	}
}

func TestFactsConfigurationReadOnce(t *testing.T) {
	r := newFactsRepo(t)
	r.write("file", "first\n")
	r.commit()
	base := r.snapshot()
	r.write("file", "second\n")
	end := r.snapshot()
	dir := t.TempDir()
	log := path.Join(dir, "calls")
	wrapper := path.Join(dir, "git-wrapper")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + log + "'\nexec '" + r.git.Path + "' \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	g := r.git
	g.Path = wrapper
	for _, operation := range []string{"snapshot", "compare", "toplevel"} {
		t.Run(operation, func(t *testing.T) {
			if err := os.WriteFile(log, nil, 0600); err != nil {
				t.Fatal(err)
			}
			switch operation {
			case "snapshot":
				if s := g.Snapshot(context.Background(), r.dir, time.Now()); s.Error != "" {
					t.Fatal(s.Error)
				}
			case "compare":
				if _, err := g.Compare(context.Background(), base, end, r.dir, nil); err != nil {
					t.Fatal(err)
				}
			case "toplevel":
				if _, err := g.Toplevel(context.Background(), r.dir); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if strings.Count(string(data), " config -z --get-regexp ") != 1 || !strings.Contains(lines[0], " config -z --get-regexp ") {
				t.Fatalf("configuration calls = %s", data)
			}
			if !strings.Contains(lines[0], "extensions") || !strings.Contains(lines[0], "promisor") {
				t.Fatalf("separate configuration query: %s", lines[0])
			}
		})
	}
}

func TestFactsIntermediateSymlink(t *testing.T) {
	r := newFactsRepo(t)
	r.write("sub/file", "inside\n")
	r.commit()
	base := r.snapshot()
	outside := t.TempDir()
	if err := os.WriteFile(path.Join(outside, "file"), []byte("secret outside\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path.Join(r.dir, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path.Join(r.dir, "sub")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	end := r.snapshot()
	if got := end.Dirty["sub/file"]; got != proto.FactsAbsent {
		t.Fatalf("path beyond symlink = %q, want absent", got)
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := readRootContent(root, "sub/file"); !os.IsNotExist(err) {
		t.Fatalf("read beyond symlink: %v", err)
	}
	// Even a forged new-path candidate must not count content beyond the symlink.
	fakeEnd := end
	fakeEnd.Dirty = map[string]string{"sub/file": "different"}
	emptyBase := base
	emptyBase.Head = ""
	g := r.compare(emptyBase, fakeEnd, r.dir, nil)
	c := findChange(t, g, "sub/file")
	if c.Added != nil || c.Deleted != nil || g.Partial {
		t.Fatalf("outside line counts = %+v, partial=%v", c, g.Partial)
	}
}

func TestFactsFirstCommit(t *testing.T) {
	r := newFactsRepo(t)
	base := r.snapshot()
	r.write("first", "first commit\n")
	r.commit()
	end := r.snapshot()
	g := r.compare(base, end, r.dir, nil)
	if g.Head.Commits != 1 || g.Head.Rewritten || g.Partial || !reflect.DeepEqual(changedPaths(g), []string{"first"}) {
		t.Fatalf("first commit facts = %+v", g)
	}
	c := findChange(t, g, "first")
	if c.Status != "A" {
		t.Fatalf("status=%s", c.Status)
	}
	assertCounts(t, c, 1, 0)
}

func TestFactsComparePathBudget(t *testing.T) {
	for _, firstCommit := range []bool{false, true} {
		t.Run(fmt.Sprintf("first-commit=%v", firstCommit), func(t *testing.T) {
			r := newFactsRepo(t)
			if !firstCommit {
				r.write("base", "base\n")
				r.commit()
			}
			base := r.snapshot()
			for i := 0; i < 2101; i++ {
				r.write(fmt.Sprintf("f%04d", i), "x\n")
			}
			r.commit()
			end := r.snapshot()
			g := r.compare(base, end, r.dir, nil)
			if !g.Partial || len(g.Changed) != maxFactsPaths || len(g.OutsideWrites) != maxFactsPaths {
				t.Fatalf("compare budget partial=%v changed=%d outside=%d", g.Partial, len(g.Changed), len(g.OutsideWrites))
			}
			if g.Changed[0].Path != "f0000" || g.Changed[len(g.Changed)-1].Path != "f1999" {
				t.Fatal("candidates were not sorted before truncation")
			}
		})
	}
	t.Run("dirty-union", func(t *testing.T) {
		r := newFactsRepo(t)
		base := r.snapshot()
		end := base
		base.Dirty = map[string]string{}
		end.Dirty = map[string]string{}
		for i := 0; i < 2101; i++ {
			p := fmt.Sprintf("p%04d", i)
			if i%2 == 0 {
				base.Dirty[p] = "before"
			} else {
				end.Dirty[p] = proto.FactsUnknown
			}
		}
		g := r.compare(base, end, r.dir, nil)
		if !g.Partial || len(g.Changed) != maxFactsPaths {
			t.Fatalf("dirty union partial=%v paths=%d", g.Partial, len(g.Changed))
		}
	})
}

func TestFactsSnapshotSlowReadBudget(t *testing.T) {
	r := newFactsRepo(t)
	r.write("only-file", "data\n")
	original := readContent
	release, finished := make(chan struct{}), make(chan struct{})
	readContent = func(*os.Root, string) ([]byte, error) { <-release; close(finished); return []byte("late data"), nil }
	defer func() {
		readContent = original
		close(release)
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Error("slow reader was not started or did not finish")
		}
	}()
	start := time.Now()
	s := r.git.Snapshot(context.Background(), r.dir, time.Now())
	elapsed := time.Since(start)
	if elapsed < factsBudget-200*time.Millisecond || elapsed > factsBudget+time.Second {
		t.Fatalf("snapshot duration = %v", elapsed)
	}
	if s.Error != "" || !s.Partial || s.Dirty["only-file"] != proto.FactsUnknown {
		t.Fatalf("slow snapshot = %+v", s)
	}
}

func TestFactsCompareSlowReadBudget(t *testing.T) {
	r := newFactsRepo(t)
	base := r.snapshot()
	r.write("only-file", "data\n")
	end := r.snapshot()
	original := readContent
	release, finished := make(chan struct{}), make(chan struct{})
	readContent = func(*os.Root, string) ([]byte, error) { <-release; close(finished); return []byte("late data"), nil }
	defer func() {
		readContent = original
		close(release)
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Error("slow reader was not started or did not finish")
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	g, err := r.git.Compare(ctx, base, end, r.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second || !g.Partial {
		t.Fatalf("compare duration=%v partial=%v", time.Since(start), g.Partial)
	}
	c := findChange(t, g, "only-file")
	if c.Added != nil || c.Deleted != nil {
		t.Fatalf("late line counts = %+v", c)
	}
}

func TestFactsPromisorConservativeBooleans(t *testing.T) {
	for _, tt := range []struct {
		value   string
		partial bool
	}{
		{"false", false}, {"NO", false}, {" off ", false}, {"", false},
		{"0", false}, {"00", false}, {"0k", false}, {"0m", false}, {"0g", false}, {"+00", false}, {"-0", false}, {"0x0", false},
		{"2", true}, {"-1", true}, {"01", true}, {"1k", true}, {"0x1", true}, {"invalid", true}, {"0_0", true}, {"+-0", true},
	} {
		t.Run(tt.value, func(t *testing.T) {
			r := newFactsRepo(t)
			r.command("config", "remote.origin.promisor", tt.value)
			s := r.git.Snapshot(context.Background(), r.dir, time.Now())
			if tt.partial {
				if s.Error != "partial clone" {
					t.Fatalf("value %q: error=%q", tt.value, s.Error)
				}
			} else if s.Error != "" {
				t.Fatalf("value %q: %s", tt.value, s.Error)
			}
		})
	}
}

func TestFactsLeafReplacementIsUnknown(t *testing.T) {
	r := newFactsRepo(t)
	r.write("target", "target content\n")
	r.write("victim", "original\n")
	r.commit()
	r.write("victim", "modified\n")
	original := openFactsContentFile
	openFactsContentFile = func(root *os.Root, p string) (*os.File, error) {
		if p == "victim" {
			if err := root.Remove(p); err != nil {
				return nil, err
			}
			if err := os.Symlink("target", path.Join(r.dir, p)); err != nil {
				return nil, err
			}
		}
		return original(root, p)
	}
	defer func() { openFactsContentFile = original }()
	s := r.snapshot()
	if s.Dirty["victim"] != proto.FactsUnknown || !s.Partial {
		t.Fatalf("replacement was hashed: %+v", s)
	}
}

func TestFactsGitCommandOutputLimit(t *testing.T) {
	if _, err := exec.LookPath("head"); err != nil {
		t.Skip("head is unavailable")
	}
	dir := t.TempDir()
	executable := path.Join(dir, "git")
	program := fmt.Sprintf("#!/bin/sh\nexec head -c %d /dev/zero\n", maxGitOutput+1)
	if err := os.WriteFile(executable, []byte(program), 0700); err != nil {
		t.Fatal(err)
	}
	run := gitRun{git: Git{Path: executable}, ctx: t.Context(), dir: dir}
	out, err := run.run("status")
	if out != nil || err == nil || err.Error() != "git output limit exceeded" {
		t.Fatalf("git returned %d bytes, %v", len(out), err)
	}
}
