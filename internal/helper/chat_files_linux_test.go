package helper

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestChatFilesRankProtocolExample(t *testing.T) {
	files := []proto.ChatFile{
		// scrape has c before r: no match.
		{Path: "internal/scrape/app_test.go"},
		{Path: "web/src/components/app_test.go"},
		{Path: "src/app/", Dir: true},
		{Path: "src/app.go"},
		{Path: "src/main.go"},
	}
	want := []proto.ChatFile{
		{Path: "src/app.go", Match: []int{0, 1, 2, 4, 5, 6}},
		{Path: "src/app/", Dir: true, Match: []int{0, 1, 2, 4, 5, 6}},
		{Path: "web/src/components/app_test.go", Match: []int{4, 5, 6, 19, 20, 21}},
	}
	if got := rankChatFiles(files, "srcapp", 20); !reflect.DeepEqual(got, want) {
		t.Fatalf("ranked files = %+v, want %+v", got, want)
	}
	if got := rankChatFiles(files, "srCAPp", 2); !reflect.DeepEqual(got, want[:2]) {
		t.Fatalf("limited files = %+v, want %+v", got, want[:2])
	}
}

func TestChatFilesRankUnicodeAndWordStart(t *testing.T) {
	files := []proto.ChatFile{
		{Path: "中aΣax"},
		{Path: "中/α_ςax"},
		{Path: "中/α-ςax"},
		{Path: "中/ς_a"},
	}
	want := []proto.ChatFile{
		{Path: "中/ς_a", Match: []int{2, 4}},
		{Path: "中/α-ςax", Match: []int{4, 5}},
		{Path: "中/α_ςax", Match: []int{4, 5}},
		{Path: "中aΣax", Match: []int{2, 3}},
	}
	if got := rankChatFiles(files, "σA", 20); !reflect.DeepEqual(got, want) {
		t.Fatalf("ranked files = %+v, want %+v", got, want)
	}
}

func TestChatFilesRankEmptyQuery(t *testing.T) {
	files := []proto.ChatFile{
		{Path: "b/a/a"}, {Path: "b/a/", Dir: true}, {Path: "aa"},
		{Path: "b/", Dir: true}, {Path: "a/", Dir: true}, {Path: "a/z"},
	}
	want := []proto.ChatFile{files[4], files[2], files[3], files[5], files[1], files[0]}
	if got := rankChatFiles(files, "", 20); !reflect.DeepEqual(got, want) {
		t.Fatalf("ranked files = %+v, want %+v", got, want)
	}
}

func TestChatFilesWalk(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"dir/child", ".git/private", "dir/.git/private", "bad\xff", "bad\nname", "dir\xff/hidden"} {
		writeTestFile(t, path.Join(root, name), "")
	}
	if err := os.Mkdir(path.Join(root, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dir", path.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	state := serveState{cli: &cli{env: testMethodEnv(t)}}
	assertChatFilePaths(t, state.listChatFiles(context.Background(), root), true, "dir/", "dir/child", "empty/", "link")

	limited := newChatFileLister(3)
	limited.walk(context.Background(), root)
	if limited.complete || limited.visited != limited.limit || len(limited.files) > limited.limit {
		t.Fatalf("limited listing = %+v", limited)
	}
}

func TestChatFilesWalkDepthAndDeadline(t *testing.T) {
	root := t.TempDir()
	lastDir := strings.Repeat("d/", proto.MaxChatFilesDepth)
	writeTestFile(t, path.Join(root, lastDir, "hidden"), "")
	writeTestFile(t, path.Join(root, "visible"), "")
	listing := newChatFileLister(proto.MaxChatFilesListed)
	listing.walk(context.Background(), root)
	if listing.complete || len(listing.files) != proto.MaxChatFilesDepth+1 {
		t.Fatalf("depth-limited listing = %+v", listing.files)
	}
	if _, ok := listing.seen[lastDir]; !ok {
		t.Fatal("directory at the depth limit is missing")
	}
	if _, ok := listing.seen["visible"]; !ok {
		t.Fatal("shallow sibling is missing")
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	state := serveState{cli: &cli{env: testMethodEnv(t)}}
	assertChatFilePaths(t, state.listChatFiles(ctx, root), false)
}

func TestChatFilesGitStreamLimit(t *testing.T) {
	stream := "? " + strings.Repeat("x", proto.MaxChatFilePathBytes+256) + "\x00? b\x00? c\x00? d\x00"
	listing := newChatFileLister(3)
	if err := listing.readGitPaths(context.Background(), strings.NewReader(stream), ""); err != nil {
		t.Fatal(err)
	}
	assertChatFilePaths(t, listing.chatFileList, false, "b", "c")

	listing = newChatFileLister(3)
	stream = "? a/b/c/d\x00? x\x00"
	if err := listing.readGitPaths(context.Background(), strings.NewReader(stream), ""); err != nil {
		t.Fatal(err)
	}
	assertChatFilePaths(t, listing.chatFileList, false, "a/b/", "a/b/c/", "a/b/c/d")
}

func TestChatFilesGitWorktree(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("sh unavailable")
	}
	env := testMethodEnv(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	env.LookPath = func(name string) (string, error) {
		if name == "git" {
			return git, nil
		}
		return "", exec.ErrNotFound
	}
	state := serveState{cli: &cli{env: env}}
	root := t.TempDir()
	t.Setenv("HOME", root)
	for _, name := range []string{".git/objects", ".git/refs"} {
		if err := os.MkdirAll(path.Join(root, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, path.Join(root, ".git/HEAD"), "ref: refs/heads/main\n")
	writeTestFile(t, path.Join(root, ".git/config"), "[core]\n\trepositoryformatversion = 0\n")
	writeTestFile(t, path.Join(root, ".gitignore"), "*.log\nignored/\n")
	writeTestFile(t, path.Join(root, ".git/info/exclude"), "*.tmp\n")
	for _, name := range []string{"main.go", "outside.log", "src/local.go", "src/local.log", "src/build.tmp", "src/ignored/file", "src/bad\xff", "src/bad\tname"} {
		writeTestFile(t, path.Join(root, name), "")
	}
	writeChatFilesTestIndex(t, root)
	for _, tc := range []struct {
		dir  string
		want []string
	}{
		{root, []string{".gitignore", "main.go", "src/", "src/local.go", "src/tracked.log", "src/vendor/"}},
		{path.Join(root, "src"), []string{"local.go", "tracked.log", "vendor/"}},
	} {
		opened := false
		ctx := context.WithValue(context.Background(), gitViewReadyKey{}, func(g gitRunner) {
			opened = g.view != nil && g.repo == tc.dir
		})
		assertChatFilePaths(t, state.listChatFiles(ctx, tc.dir), true, tc.want...)
		if !opened {
			t.Fatal("listing did not open the controlled view at the requested directory")
		}
	}
	// A failed ls-files must fall back to a walk and discard partial Git output.
	badGit := path.Join(t.TempDir(), "git")
	script := "#!/bin/sh\nfor arg do\n" +
		"  if [ \"$arg\" = ls-files ]; then printf '? from-git\\000'; exit 1; fi\n" +
		"done\nexec " + shellQuote(git) + " \"$@\"\n"
	if err := os.WriteFile(badGit, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	state.cli.env.LookPath = func(string) (string, error) { return badGit, nil }
	assertChatFilePaths(t, state.listChatFiles(context.Background(), path.Join(root, "src")), true,
		"build.tmp", "ignored/", "ignored/file", "local.go", "local.log")
}

// Write a version-2 index with a tracked file and an uninitialized submodule.
// ls-files needs neither of their object contents.
func writeChatFilesTestIndex(t *testing.T, root string) {
	t.Helper()
	var index bytes.Buffer
	index.WriteString("DIRC\x00\x00\x00\x02\x00\x00\x00\x02")
	for _, file := range []struct {
		name string
		mode uint32
	}{{"src/tracked.log", 0o100644}, {"src/vendor", 0o160000}} {
		var entry [62]byte
		binary.BigEndian.PutUint32(entry[24:], file.mode)
		entry[59] = 1 // Nonzero object ID.
		binary.BigEndian.PutUint16(entry[60:], uint16(len(file.name)))
		index.Write(entry[:])
		index.WriteString(file.name)
		index.Write(make([]byte, 8-(len(entry)+len(file.name))%8))
	}
	checksum := sha1.Sum(index.Bytes())
	index.Write(checksum[:])
	if err := os.WriteFile(path.Join(root, ".git/index"), index.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertChatFilePaths(t *testing.T, listing chatFileList, complete bool, want ...string) {
	t.Helper()
	paths := make([]string, 0, len(listing.files))
	for _, file := range listing.files {
		if !file.Valid() || file.Dir != strings.HasSuffix(file.Path, "/") {
			t.Fatalf("invalid candidate %+v", file)
		}
		paths = append(paths, file.Path)
	}
	slices.Sort(paths)
	if !slices.Equal(paths, want) || listing.complete != complete {
		t.Fatalf("files = %q (complete %t), want %q (complete %t)", paths, listing.complete, want, complete)
	}
}

func TestChatFilesCache(t *testing.T) {
	var cache chatFilesCache
	ctx := context.Background()
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	want := chatFileList{files: []proto.ChatFile{{Path: "one"}}, complete: true}
	first := make(chan chatFileList, 1)
	go func() {
		first <- cache.get(ctx, "/root", func() chatFileList {
			close(started)
			<-release
			return want
		})
	}()
	<-started
	noRelist := func() chatFileList {
		t.Error("listed the same root again")
		return chatFileList{}
	}
	// A waiter which is cancelled while the original load cannot finish
	// must return without invoking its own loader.
	waiter, cancel := context.WithCancel(ctx)
	cancel()
	assertChatFilePaths(t, cache.get(waiter, "/root", noRelist), false)
	other := cache.get(ctx, "/other", func() chatFileList { return chatFileList{complete: true} })
	assertChatFilePaths(t, other, true)
	// Unblock the load after registering a live waiter at the same root.
	waiting := make(chan struct{})
	second := make(chan chatFileList, 1)
	go func() { second <- cache.get(chatFilesWaitContext{ctx, waiting}, "/root", noRelist) }()
	select {
	case <-waiting:
	case <-second:
		t.Fatal("second request did not wait for the live load")
	}
	// Send a value to release the only loader without closing the deferred channel.
	release <- struct{}{}
	assertChatFilePaths(t, <-first, true, "one")
	assertChatFilePaths(t, <-second, true, "one")
	assertChatFilePaths(t, cache.get(ctx, "/root", noRelist), true, "one")
	cache.mu.Lock()
	cache.roots["/root"].expires = time.Now().Add(-time.Second)
	cache.mu.Unlock()
	assertChatFilePaths(t, cache.get(ctx, "/root", func() chatFileList {
		return chatFileList{files: []proto.ChatFile{{Path: "two"}}, complete: true}
	}), true, "two")
}

type chatFilesWaitContext struct {
	context.Context
	waiting chan struct{}
}

func (ctx chatFilesWaitContext) Done() <-chan struct{} {
	close(ctx.waiting)
	return ctx.Context.Done()
}

func TestChatFilesServe(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("sh unavailable")
	}
	env := testMethodEnv(t)
	env.ProcRoot = t.TempDir()
	writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "claude", nil}})
	root := t.TempDir()
	writeTestFile(t, path.Join(root, "src/app.go"), "")
	writeTestFile(t, path.Join(root, "src/app_test.go"), "")
	runner := searchFakeRunner(t, "case \"$4\" in\n-V) echo 'tmux 3.4';;\nhas-session) exit 0;;\ndisplay-message) echo '100 0';;\n*) exit 2;;\nesac\n")
	env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return runner.env.LookPath(name)
		}
		return "", exec.ErrNotFound
	}
	peer := newServePeer(t, env, "--tmux-socket", runner.socket)
	peer.hello(t)
	params := proto.ChatFilesParams{Session: "ph-app-1", Agent: proto.AgentClaude, Query: "srcapp", Limit: 1}
	requireCode(t, peer.call(proto.MethodChatFiles, params, nil), proto.CodeInternalError)
	if err := os.Symlink(root, path.Join(env.ProcRoot, "200/cwd")); err != nil {
		t.Fatal(err)
	}
	var got proto.ChatFilesResult
	want := proto.ChatFilesResult{Root: root, Files: []proto.ChatFile{{Path: "src/app.go", Match: []int{0, 1, 2, 4, 5, 6}}}, Complete: true}
	if err := peer.call(proto.MethodChatFiles, params, &got); err != nil || got.Validate() != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("files = %+v, want %+v, err = %v", got, want, err)
	}
	params.Agent = proto.AgentCodex
	var raw json.RawMessage
	if err := peer.call(proto.MethodChatFiles, params, &raw); err != nil || string(raw) != `{"reason":"noAgent"}` {
		t.Fatalf("noAgent result = %s, err = %v", raw, err)
	}
	params.Agent = proto.AgentPi
	requireCode(t, peer.call(proto.MethodChatFiles, params, nil), proto.CodeUnsupported)
	for _, request := range []string{
		`{"session":"ph-app-1","agent":"claude","limit":0}`,
		`{"session":"ph-app-1","agent":"claude","limit":null}`,
		`{"session":"ph-app-1","agent":"claude","limit":51}`,
		`{"session":"ph-app-1","agent":"claude","query":"bad\n"}`,
		"{\"session\":\"ph-app-1\",\"agent\":\"claude\",\"query\":\"bad\xff\"}",
	} {
		requireCode(t, peer.call(proto.MethodChatFiles, json.RawMessage(request), nil), proto.CodeInvalidParams)
	}
}
