package delegation

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func newReviewGitRepo(t *testing.T) *factsRepo {
	t.Helper()
	r := newFactsRepo(t)
	home := t.TempDir()
	r.git.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + home}
	return r
}

func linkReviewGitRepo(t *testing.T, r *factsRepo, name, start string) *factsRepo {
	t.Helper()
	dir := path.Join(t.TempDir(), name)
	r.command("worktree", "add", "--detach", "--", dir, start)
	return &factsRepo{t: t, dir: dir, git: r.git}
}

func reviewGitFingerprint(t *testing.T, git Git, dir string) ReviewFingerprint {
	t.Helper()
	got, err := git.ReviewFingerprint(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func mkdirReviewGitParent(t *testing.T, r *factsRepo) string {
	t.Helper()
	r.write(".git/info/exclude", "/.phroura/\n")
	parent := path.Join(r.dir, ".phroura/worktrees")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	return parent
}

type reviewGitFile struct {
	Contents string
	Mode     fs.FileMode
	ModTime  time.Time
}

func readReviewGitFile(t *testing.T, filename string) reviewGitFile {
	t.Helper()
	info, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	return reviewGitFile{Contents: string(contents), Mode: info.Mode(), ModTime: info.ModTime()}
}

func captureReviewGitFiles(t *testing.T, dir string, skipGitDir bool) map[string]reviewGitFile {
	t.Helper()
	files := make(map[string]reviewGitFile)
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if skipGitDir && (name == ".git" || name == ".phroura") {
				return fs.SkipDir
			}
			return nil
		}
		files[name] = readReviewGitFile(t, path.Join(dir, name))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func checkReviewGitContents(t *testing.T, root, name, want string) {
	t.Helper()
	got := readReviewGitFile(t, path.Join(root, name))
	if got.Contents != want {
		t.Errorf("%q = %q, want %q", name, got.Contents, want)
	}
}

func checkReviewGitAbsent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%q still exists or is inaccessible: %v", name, err)
	}
}

func TestReviewGitPatchAndIntegration(t *testing.T) {
	ctx := context.Background()
	main := newReviewGitRepo(t)
	for name, content := range map[string]string{
		".gitignore": "ignored\n",
		"binary":     "\x00before\xff\n",
		"deleted":    "remove me\n",
		"renamed":    "move me\n",
		"mode":       "echo ok\n",
		"committed":  "before\n",
		"only-right": "start\n",
	} {
		main.write(name, content)
	}
	main.commit()
	start := main.command("rev-parse", "HEAD")
	left := linkReviewGitRepo(t, main, "left", start)
	parent := mkdirReviewGitParent(t, main)
	target := path.Join(parent, "review")
	left.write("committed", "worker commit\n")
	left.commit()
	left.write("binary", "\x00after\xff\n")
	left.command("add", "--", "binary")
	left.write("binary", "\x00worktree\xff\n")
	left.write("new\tfile\n", "untracked\n")
	left.write("ignored", "excluded\n")
	if err := os.Remove(path.Join(left.dir, "deleted")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path.Join(left.dir, "renamed"), path.Join(left.dir, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path.Join(left.dir, "mode"), 0700); err != nil {
		t.Fatal(err)
	}
	main.write("only-right", "updated\n")
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)

	head, treeFiles, refs := map[string]string{}, map[string]map[string]reviewGitFile{}, captureReviewGitFiles(t, path.Join(main.dir, ".git/refs"), false)
	indexes := map[string]reviewGitFile{}
	for _, repo := range []*factsRepo{left, main} {
		gitDir := repo.command("rev-parse", "--absolute-git-dir")
		head[gitDir] = readReviewGitFile(t, path.Join(gitDir, "HEAD")).Contents
		indexes[gitDir] = readReviewGitFile(t, path.Join(gitDir, "index"))
		treeFiles[repo.dir] = captureReviewGitFiles(t, repo.dir, true)
	}

	var patch bytes.Buffer
	leftFP, err := main.git.ExtractReviewPatch(ctx, left.dir, start, &patch)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"GIT binary patch", "deleted file mode", "rename from renamed", "rename to moved",
		"new mode 100755", "+worker commit", "+untracked"} {
		if !strings.Contains(patch.String(), want) {
			t.Errorf("patch missing %q:\n%s", want, patch.String())
		}
	}
	if strings.Contains(patch.String(), "ignored") || strings.Contains(patch.String(), "only-right") {
		t.Errorf("unexpected change in left patch:\n%s", patch.String())
	}
	blocks := []ReviewBlock{{Name: "left", Worktree: left.dir, Start: start}, {Name: "right", Worktree: main.dir, Start: start}}
	res := main.git.BuildReviewIntegration(ctx, target, blocks, ReviewFingerprint{}, "")
	if res.Error != "" || res.Path != target || res.Start != start || !slices.Equal(res.Applied, []string{"left", "right"}) {
		t.Fatalf("integration = %+v", res)
	}
	parsed, err := ParseReviewFingerprint(res.Fingerprint)
	if err != nil || parsed != reviewGitFingerprint(t, main.git, target) ||
		res.BlockFingerprints["left"] != leftFP || res.BlockFingerprints["right"] != reviewGitFingerprint(t, main.git, main.dir) {
		t.Fatalf("integration fingerprints = %+v, %v", res, err)
	}
	integration := &factsRepo{t: t, dir: target, git: main.git}
	if actual := integration.command("rev-parse", "HEAD"); actual != start {
		t.Errorf("integration HEAD = %q, want %q", actual, start)
	}
	if actual := integration.command("rev-parse", "--abbrev-ref", "HEAD"); actual != "HEAD" {
		t.Errorf("integration HEAD is attached: %q", actual)
	}
	for name, want := range map[string]string{
		"binary": "\x00worktree\xff\n", "moved": "move me\n", "committed": "worker commit\n",
		"new\tfile\n": "untracked\n", "only-right": "updated\n",
	} {
		checkReviewGitContents(t, target, name, want)
	}
	for _, absent := range []string{"deleted", "renamed", "ignored"} {
		checkReviewGitAbsent(t, path.Join(target, absent))
	}
	if mode := readReviewGitFile(t, path.Join(target, "mode")).Mode; mode&0100 == 0 {
		t.Error("integration lost executable bit")
	}
	diff := integration.command("diff", "--name-only")
	for _, name := range []string{"binary", "committed", "deleted", "mode", "moved", "new\\tfile\\n", "only-right"} {
		if !strings.Contains(diff, name) {
			t.Errorf("%q is missing from integration git diff: %q", name, diff)
		}
	}
	if staged := integration.command("diff", "--cached", "--name-only"); staged != "" {
		t.Errorf("integration staged paths: %q", staged)
	}

	for _, repo := range []*factsRepo{left, main} {
		gitDir := repo.command("rev-parse", "--absolute-git-dir")
		if got := readReviewGitFile(t, path.Join(gitDir, "index")); got != indexes[gitDir] {
			t.Errorf("index bytes, mode or mtime changed in %q", repo.dir)
		}
		checkReviewGitContents(t, gitDir, "HEAD", head[gitDir])
		if got := captureReviewGitFiles(t, repo.dir, true); !reflect.DeepEqual(got, treeFiles[repo.dir]) {
			t.Errorf("worktree files changed in %q", repo.dir)
		}
	}
	if got := captureReviewGitFiles(t, path.Join(main.dir, ".git/refs"), false); !reflect.DeepEqual(got, refs) {
		t.Error("refs changed")
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Errorf("temporary files remain: %v, %v", entries, err)
	}
}

func TestReviewGitFingerprintAndTreeChanges(t *testing.T) {
	ctx := context.Background()
	r := newReviewGitRepo(t)
	r.write(".gitignore", "ignored\n")
	r.write("alpha", "x")
	r.write("renamed", "some unique content\n")
	r.commit()
	before := reviewGitFingerprint(t, r.git, r.dir)
	if got, err := ParseReviewFingerprint(before.String()); err != nil || got != before {
		t.Fatalf("parse %q = %+v, %v", before, got, err)
	}
	for _, invalid := range []string{"", "unborn", before.Head + " short", before.Head + " " + before.Tree + " "} {
		if _, err := ParseReviewFingerprint(invalid); err == nil {
			t.Errorf("accepted invalid fingerprint %q", invalid)
		}
	}
	r.write("ignored", "not part of snapshot")
	if ignored := reviewGitFingerprint(t, r.git, r.dir); ignored != before {
		t.Errorf("ignored file changed fingerprint: %+v -> %+v", before, ignored)
	}
	r.write("alpha", "y")
	singleByte := reviewGitFingerprint(t, r.git, r.dir)
	if singleByte.Head != before.Head || singleByte.Tree == before.Tree {
		t.Fatalf("one byte produced %+v from %+v", singleByte, before)
	}
	r.write("untracked\nname", "new")
	untracked := reviewGitFingerprint(t, r.git, r.dir)
	if untracked.Tree == singleByte.Tree {
		t.Fatal("untracked file did not change fingerprint")
	}
	if err := os.Rename(path.Join(r.dir, "renamed"), path.Join(r.dir, "renamed-new")); err != nil {
		t.Fatal(err)
	}
	after := reviewGitFingerprint(t, r.git, r.dir)
	changes, more, err := r.git.ReviewTreeChanges(ctx, r.dir, before.Tree, after.Tree)
	want := []ReviewTreeChange{
		{Status: "M", Path: "alpha"}, {Status: "R100", Path: "renamed-new", OldPath: "renamed"},
		{Status: "A", Path: "untracked\nname"},
	}
	if err != nil || more != 0 || !slices.Equal(changes, want) {
		t.Fatalf("changes = %v, more = %d, err = %v", changes, more, err)
	}
	for i := range 65 {
		r.write(path.Join("many", string(rune('A'+i))+"-file"), "new")
	}
	many := reviewGitFingerprint(t, r.git, r.dir)
	changes, more, err = r.git.ReviewTreeChanges(ctx, r.dir, after.Tree, many.Tree)
	if err != nil || len(changes) != 60 || more != 5 {
		t.Fatalf("got %d changes and %d more, err = %v", len(changes), more, err)
	}
}

func TestReviewGitUnborn(t *testing.T) {
	ctx := context.Background()
	r := newReviewGitRepo(t)
	tmpAlias := path.Join(t.TempDir(), "tmp-alias")
	if err := os.Symlink(r.dir, tmpAlias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmpAlias)
	before := reviewGitFingerprint(t, r.git, r.dir)
	if before.Head != "unborn" {
		t.Fatalf("fingerprint of unborn worktree = %v", before)
	}
	r.write("new", "untracked\n")
	var patch bytes.Buffer
	after, err := r.git.ExtractReviewPatch(ctx, r.dir, "", &patch)
	if err != nil || after.Head != "unborn" || before.Tree == after.Tree || !strings.Contains(patch.String(), "+untracked") {
		t.Fatalf("unborn patch = %q, fingerprint = %v, err = %v", patch.String(), after, err)
	}
	if got := reviewGitFingerprint(t, r.git, r.dir); got != after {
		t.Fatalf("temporary directories changed the snapshot: %v != %v", got, after)
	}
	checkReviewGitAbsent(t, path.Join(r.dir, ".git/index"))
	target := path.Join(mkdirReviewGitParent(t, r), "review")
	res := r.git.BuildReviewIntegration(ctx, target, []ReviewBlock{{Name: "unborn", Worktree: r.dir}}, ReviewFingerprint{}, "")
	if res.Error != "no common start" {
		t.Fatalf("integration with unborn start = %+v", res)
	}
	checkReviewGitAbsent(t, target)
}

func TestReviewGitDoesNotRunConfiguredPrograms(t *testing.T) {
	ctx := context.Background()
	r := newReviewGitRepo(t)
	r.write(".gitattributes", "tracked filter=single diff=runner\nprocess filter=stream\nglobal filter=global\nworktree filter=worktree\n")
	for _, file := range []string{"tracked", "process", "global", "worktree"} {
		r.write(file, "\x00base\n")
	}
	r.commit()
	start := r.command("rev-parse", "HEAD")
	block := linkReviewGitRepo(t, r, "block", start)
	cfgHome := strings.TrimPrefix(r.git.Env[0], "HOME=")
	marker := path.Join(cfgHome, "ran")
	program := path.Join(cfgHome, "driver")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s\\n' \"$0 $*\" >> '"+marker+"'\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(cfgHome, ".gitconfig"), []byte("[filter \"global\"]\n\tclean = "+program+" clean\n\tsmudge = "+program+" smudge\n\trequired = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	hooks := path.Join(cfgHome, "hooks")
	if err := os.Mkdir(hooks, 0700); err != nil {
		t.Fatal(err)
	}
	for _, hook := range []string{"post-checkout", "reference-transaction", "post-index-change"} {
		if err := os.Link(program, path.Join(hooks, hook)); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range map[string]string{
		"core.hooksPath": hooks, "core.fsmonitor": program,
		"filter.single.clean": program + " clean", "filter.single.smudge": program + " smudge", "filter.single.required": "true",
		"filter.stream.process": program + " process", "filter.stream.required": "true",
		"diff.runner.command": program + " diff", "diff.runner.textconv": program + " textconv",
		"extensions.worktreeConfig": "true",
	} {
		r.command("config", key, value)
	}
	block.command("config", "--worktree", "filter.worktree.clean", program+" worktree")
	block.command("config", "--worktree", "filter.worktree.required", "true")
	for _, file := range []string{"tracked", "process", "global", "worktree"} {
		block.write(file, "\x00changed\n")
	}
	target := path.Join(mkdirReviewGitParent(t, r), "review")
	var patch bytes.Buffer
	if _, err := r.git.ExtractReviewPatch(ctx, block.dir, start, &patch); err != nil || patch.Len() == 0 {
		t.Fatalf("patch length = %d, err = %v", patch.Len(), err)
	}
	build := r.git.BuildReviewIntegration(ctx, target, []ReviewBlock{{Name: "block", Worktree: block.dir, Start: start}}, ReviewFingerprint{}, "")
	if build.Error != "" {
		t.Fatalf("integration failed: %+v", build)
	}
	for _, file := range []string{"tracked", "process", "global", "worktree"} {
		checkReviewGitContents(t, target, file, "\x00changed\n")
	}
	fingerprint := reviewGitFingerprint(t, r.git, target)
	if gone, err := r.git.RemoveReviewIntegration(ctx, target, fingerprint, build.Mark); err != nil || !gone {
		t.Fatalf("remove = %v, %v", gone, err)
	}
	if contents, err := os.ReadFile(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("configured program ran: %v, %q", err, contents)
	}
}

func TestReviewGitStartAndConflicts(t *testing.T) {
	ctx := context.Background()
	r := newReviewGitRepo(t)
	r.write("left", "old\n")
	r.write("right", "old\n")
	r.commit()
	first := r.command("rev-parse", "HEAD")
	left := linkReviewGitRepo(t, r, "left", first)
	right := linkReviewGitRepo(t, r, "right", first)
	r.write("new-base", "new start\n")
	r.commit()
	latest := r.command("rev-parse", "HEAD")
	left.write("left", "left change\n")
	r.write("right", "right change\n")
	r.write(".git/info/exclude", "/.phroura/\n")
	parent := path.Join(r.dir, ".phroura/worktrees")
	target := path.Join(parent, "newest")
	older := ReviewBlock{Name: "left", Worktree: left.dir, Start: first}
	newer := ReviewBlock{Name: "right", Worktree: r.dir, Start: latest}
	build := r.git.BuildReviewIntegration(ctx, target, []ReviewBlock{older, newer}, ReviewFingerprint{}, "")
	if build.Error != "" || build.Start != latest {
		t.Fatalf("newest start = %+v", build)
	}
	checkReviewGitContents(t, target, "new-base", "new start\n")
	checkReviewGitContents(t, target, "left", "left change\n")
	checkReviewGitContents(t, target, "right", "right change\n")

	right.write("left", "conflict\n")
	conflicting := ReviewBlock{Name: "conflict", Worktree: right.dir, Start: first}
	conflictTarget := path.Join(parent, "conflicting")
	conflict := r.git.BuildReviewIntegration(ctx, conflictTarget, []ReviewBlock{older, conflicting}, ReviewFingerprint{}, "")
	if conflict.Error != "conflict: patch does not apply" || !slices.Equal(conflict.Applied, []string{"left"}) {
		t.Fatalf("conflict = %+v", conflict)
	}
	checkReviewGitAbsent(t, conflictTarget)
	if paths := r.command("worktree", "list", "--porcelain"); strings.Contains(paths, conflictTarget) {
		t.Fatalf("failed integration remains registered: %s", paths)
	}

	right.commit()
	conflicting.Start = right.command("rev-parse", "HEAD")
	diverged := r.git.BuildReviewIntegration(ctx, conflictTarget, []ReviewBlock{newer, conflicting}, ReviewFingerprint{}, "")
	if diverged.Error != "no common start" {
		t.Fatalf("diverged starts = %+v", diverged)
	}
	checkReviewGitAbsent(t, conflictTarget)

	foreign := newReviewGitRepo(t)
	foreign.write("foreign", "file\n")
	foreign.commit()
	unrelated := ReviewBlock{Name: "different", Worktree: foreign.dir, Start: foreign.command("rev-parse", "HEAD")}
	if got := r.git.BuildReviewIntegration(ctx, conflictTarget, []ReviewBlock{older, unrelated}, ReviewFingerprint{}, ""); got.Error != "blocks are in different repositories" {
		t.Fatalf("different repositories = %+v", got)
	}
}

func TestReviewGitOccupiedAndRemoval(t *testing.T) {
	ctx := context.Background()
	r := newReviewGitRepo(t)
	r.write("file", "start\n")
	r.commit()
	start := r.command("rev-parse", "HEAD")
	r.write("file", "block change\n")
	blocks := []ReviewBlock{{Name: "a", Worktree: r.dir, Start: start}}
	parent := mkdirReviewGitParent(t, r)
	target := path.Join(parent, "review")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if got := r.git.BuildReviewIntegration(ctx, target, blocks, ReviewFingerprint{}, ""); got.Error != "path occupied" {
		t.Fatalf("unregistered target = %+v", got)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	first := r.git.BuildReviewIntegration(ctx, target, blocks, ReviewFingerprint{}, "")
	if first.Error != "" {
		t.Fatalf("first integration = %+v", first)
	}
	prior, err := ParseReviewFingerprint(first.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.git.CheckReviewIntegrationPath(ctx, r.dir, target, prior, first.Mark); err != nil {
		t.Fatalf("own target rejected: %v", err)
	}
	if err := r.git.CheckReviewIntegrationPath(ctx, r.dir, target, ReviewFingerprint{}, ""); !errors.Is(err, ErrReviewPathOccupied) {
		t.Fatalf("occupied target accepted: %v", err)
	}
	r.write("file", "more\n")
	second := r.git.BuildReviewIntegration(ctx, target, blocks, prior, first.Mark)
	if second.Error != "" || second.Fingerprint == first.Fingerprint {
		t.Fatalf("rebuild = %+v", second)
	}
	checkReviewGitContents(t, target, "file", "more\n")
	if got := r.git.BuildReviewIntegration(ctx, target, blocks, prior, first.Mark); got.Error != "path occupied" {
		t.Fatalf("changed target = %+v", got)
	}
	if gone, err := r.git.RemoveReviewIntegration(ctx, target, prior, first.Mark); err != nil || gone {
		t.Fatalf("remove changed integration = %v, %v", gone, err)
	}
	checkReviewGitContents(t, target, "file", "more\n")

	falseTarget := path.Join(parent, "copied")
	if err := os.Mkdir(falseTarget, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path.Join(target, ".git"), path.Join(falseTarget, ".git")); err != nil {
		t.Fatal(err)
	}
	current := reviewGitFingerprint(t, r.git, target)
	if !validReviewMark(second.Mark) || second.Mark == first.Mark {
		t.Fatalf("rebuilt integration reused its mark: first=%q second=%q", first.Mark, second.Mark)
	}
	if err := r.git.CheckReviewIntegrationPath(ctx, r.dir, target, current, first.Mark); !errors.Is(err, ErrReviewPathOccupied) {
		t.Fatalf("matching fingerprint with an old mark accepted: %v", err)
	}
	if got := r.git.BuildReviewIntegration(ctx, target, blocks, current, first.Mark); got.Error != "path occupied" {
		t.Fatalf("matching fingerprint with an old mark allowed replacement: %+v", got)
	}
	if gone, err := r.git.RemoveReviewIntegration(ctx, target, current, ""); err != nil || gone {
		t.Fatalf("missing mark allowed removal: %v %v", gone, err)
	}
	if err := r.git.CheckReviewIntegrationPath(ctx, r.dir, falseTarget, current, second.Mark); !errors.Is(err, ErrReviewPathOccupied) {
		t.Fatalf("copied .git target accepted: %v", err)
	}
	if gone, err := r.git.RemoveReviewIntegration(ctx, target, current, second.Mark); err != nil || !gone {
		t.Fatalf("remove matching integration = %v, %v", gone, err)
	}
	checkReviewGitAbsent(t, target)
	if gone, err := r.git.RemoveReviewIntegration(ctx, target, current, second.Mark); err != nil || gone {
		t.Fatalf("remove absent integration = %v, %v", gone, err)
	}
}

func TestReviewGitPartialClone(t *testing.T) {
	ctx := context.Background()
	r := newReviewGitRepo(t)
	r.write("base", "base\n")
	r.commit()
	start := r.command("rev-parse", "HEAD")
	r.command("config", "remote.origin.promisor", "true")
	if _, err := r.git.ReviewFingerprint(ctx, r.dir); !errors.Is(err, ErrPartialClone) {
		t.Fatalf("partial clone fingerprint error = %v", err)
	}
	target := path.Join(mkdirReviewGitParent(t, r), "review")
	result := r.git.BuildReviewIntegration(ctx, target, []ReviewBlock{{Name: "block", Worktree: r.dir, Start: start}}, ReviewFingerprint{}, "")
	if result.Error != "partial clone" {
		t.Fatalf("partial clone integration = %+v", result)
	}
	checkReviewGitAbsent(t, target)
}

func TestReviewGitRejectsRedirectedWorktreeRoot(t *testing.T) {
	r := newReviewGitRepo(t)
	r.write("base", "base\n")
	r.commit()
	r.command("config", "core.worktree", t.TempDir())
	if _, err := r.git.ReviewFingerprint(context.Background(), r.dir); err == nil {
		t.Fatal("fingerprinted the worktree redirected by repository configuration")
	}
}
