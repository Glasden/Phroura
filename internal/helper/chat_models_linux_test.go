package helper

import (
	"context"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

const codexModelCatalogFixture = `{"fetched_at":"2026-11-09T05:12:32Z","models":[
 {"slug":"gpt-6-luna","display_name":"GPT-6-Luna","visibility":"list","priority":6,"default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"medium"},{"effort":"max"}],"service_tiers":{}},
 {"slug":"codex-auto-review","visibility":"hide","supported_reasoning_levels":[{"effort":"ultra"}]},
 {"slug":"gpt-6.1-sol","display_name":"GPT-6.1-Sol","visibility":"list","priority":1,"default_reasoning_level":"low","supported_reasoning_levels":[{"effort":"low"},{"effort":"ultra"}],"service_tiers":[{"id":"priority"},42,{"id":"priority"},{"id":"bad-tier"},{"id":"ultrafast"}]},
 {"slug":"gpt-6.1-sol","visibility":"list","priority":2,"supported_reasoning_levels":[{"effort":"max"}]},
 {"slug":"model --reasoning=ultra","visibility":"list","supported_reasoning_levels":[{"effort":"low"}]},
 {"slug":"future","display_name":"Unsafe\u202e name","visibility":"list","priority":7,"default_reasoning_level":"future","supported_reasoning_levels":[{"effort":"auto"},{"effort":"high"},{"effort":"future"},{"effort":"high"}],"service_tiers":[{"id":"a"},{"id":"b"},{"id":"c"},{"id":"d"},{"id":"e"},{"id":"f"},{"id":"flex"},{"id":"g"},{"id":"h"}]},
 {"slug":42,"visibility":"list","supported_reasoning_levels":[{"effort":"ultra"}]}
]}`

const codexPaneCatalogFixture = `{"models":[
 {"slug":"gpt-6.1-sol","display_name":"GPT-6.1-Sol","visibility":"list","supported_reasoning_levels":[{"effort":"high"},{"effort":"xhigh"}],"service_tiers":[{"id":"priority"}]},
 {"slug":"gpt-6.2-sol","display_name":"GPT-6.2-Sol","visibility":"list","supported_reasoning_levels":[{"effort":"high"},{"effort":"xhigh"}],"service_tiers":[{"id":"priority"},{"id":"ultrafast"}]}
]}`

func codexTestCapture(status string, identity bool) string {
	header := "100 0 0 80 8 2 4 1"
	if identity {
		header += " %1 1"
	}
	composer := "\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m"
	return header + "\n\n\n\n\n" + composer + "\n\n" + status + "\n\n"
}

func TestCodexChatModelsFromPane(t *testing.T) {
	dir := t.TempDir()
	config, home := path.Join(dir, "custom"), path.Join(dir, "home")
	writeTestFile(t, path.Join(config, "models_cache.json"), codexPaneCatalogFixture)
	writeTestFile(t, path.Join(home, ".codex/models_cache.json"), codexPaneCatalogFixture)
	wantModels := []proto.ChatModelOption{
		{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Efforts: []string{"high", "xhigh"}, Tiers: []string{"priority"}},
		{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", Efforts: []string{"high", "xhigh"}, Tiers: []string{"priority", "ultrafast"}},
	}
	wantCurrent := &proto.ChatModelSelection{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Effort: "high", Speed: "priority"}
	for _, tc := range []struct {
		name, agent, environ string
		currentOnly          bool
		wantCatalog          bool
	}{
		{"CODEX_HOME takes precedence", "codex", "CODEX_HOME=" + config + "\x00HOME=" + path.Join(dir, "absent") + "\x00", false, true},
		{"current only", "codex", "CODEX_HOME=" + config + "\x00", true, true},
		{"HOME fallback", "codex", "CODEX_HOME=relative\x00HOME=" + home + "\x00", false, true},
		{"different foreground agent", "claude", "CODEX_HOME=" + config + "\x00", false, false},
		{"relative paths", "codex", "CODEX_HOME=relative\x00HOME=relative\x00", false, false},
		{"truncated environ", "codex", "CODEX_HOME=" + config + "\x00HOME=/truncated", false, false},
		{"missing environ", "codex", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testMethodEnv(t)
			helperHome, err := env.homeDir()
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, path.Join(helperHome, ".codex/models_cache.json"), codexModelCatalogFixture)
			env.ProcRoot = t.TempDir()
			writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, tc.agent, nil}})
			if tc.environ != "" {
				writeTestFile(t, path.Join(env.ProcRoot, "200/environ"), tc.environ)
			}
			capture := path.Join(t.TempDir(), "capture")
			writeTestFile(t, capture, codexTestCapture("\x1b[2m  GPT-6.1-Sol high fast · /home/u/proj · hello there\x1b[0m", false))
			runner := searchFakeRunner(t, "case \"$4\" in\n-V) echo 'tmux 3.4';;\ndisplay-message) /bin/cat "+shellQuote(capture)+";;\n*) exit 2;;\nesac\n")
			env.LookPath = func(name string) (string, error) {
				if name == "tmux" {
					return runner.env.LookPath(name)
				}
				return "", exec.ErrNotFound
			}
			peer := newServePeer(t, env, "--tmux-socket", runner.socket)
			peer.hello(t)
			params := proto.ChatModelsParams{Session: "ph-app-1", Agent: proto.AgentCodex, CurrentOnly: tc.currentOnly}
			want := proto.ChatModelsResult{Models: []proto.ChatModelOption{}}
			if tc.wantCatalog {
				want.Current = wantCurrent
				if !tc.currentOnly {
					want.Models = wantModels
				}
			}
			var got proto.ChatModelsResult
			if err := peer.call(proto.MethodChatModels, params, &got); err != nil || !got.Valid() || !reflect.DeepEqual(got, want) {
				t.Fatalf("catalog = %+v, current = %+v, want current %+v, err = %v", got, got.Current, want.Current, err)
			}
		})
	}
}

func TestCodexChatModelsFromSubscriptionCache(t *testing.T) {
	env := testMethodEnv(t)
	env.ProcRoot = t.TempDir()
	writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "codex", nil}})
	runner := searchFakeRunner(t, "case \"$4\" in\n-V) echo 'tmux 3.4';;\ndisplay-message) echo '100 0 0';;\n*) exit 2;;\nesac\n")
	env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return runner.env.LookPath(name)
		}
		return "", exec.ErrNotFound
	}
	peer := newServePeer(t, env, "--tmux-socket", runner.socket)
	peer.hello(t)
	root := t.TempDir()
	cache := path.Join(root, "models_cache.json")
	writeTestFile(t, cache, codexModelCatalogFixture)
	sub := proto.ChatSubscribeParams{
		SubscriptionID: "cs_codex", Agent: proto.AgentCodex,
		Path: path.Join(root, "sessions/2026/11/09/rollout-catalog.jsonl"),
	}
	params := proto.ChatModelsParams{SubscriptionID: sub.SubscriptionID, Session: "external session;"}
	requireCode(t, peer.call(proto.MethodChatModels, params, nil), proto.CodeNotFound)
	if err := peer.call(proto.MethodChatSubscribe, sub, nil); err != nil {
		t.Fatal(err)
	}
	var got proto.ChatModelsResult
	want := proto.ChatModelsResult{Models: []proto.ChatModelOption{
		{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Efforts: []string{"low", "ultra"}, DefaultEffort: "low", Tiers: []string{"priority", "ultrafast"}},
		{ID: "gpt-6-luna", Name: "GPT-6-Luna", Efforts: []string{"medium", "max"}, DefaultEffort: "medium"},
		{ID: "future", Efforts: []string{"high"}, Tiers: []string{"a", "b", "c", "d", "e", "f", "flex", "g"}},
	}}
	if err := peer.call(proto.MethodChatModels, params, &got); err != nil || !got.Valid() || !reflect.DeepEqual(got, want) {
		t.Fatalf("catalog = %+v, %v", got, err)
	}
	if err := os.Rename(cache, cache+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cache+".original", cache); err != nil {
		t.Fatal(err)
	}
	if err := peer.call(proto.MethodChatModels, params, &got); err != nil || !got.Valid() || len(got.Models) != 0 {
		t.Fatalf("symlink catalog = %+v, %v", got, err)
	}
}

func TestBundledCodexChatModelsRequiresMatchedExecutable(t *testing.T) {
	env := testMethodEnv(t)
	env.ProcRoot = t.TempDir()
	writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
	executable := path.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\n[ \"$*\" = 'debug models --bundled' ] && [ \"$CODEX_HOME\" = \"$PWD\" ] && [ \"$HOME\" = \"$PWD\" ] || exit 1\n" +
		"printf '%s' " + shellQuote(codexModelCatalogFixture) + "\necho hidden >&2\n"
	writeTestFile(t, executable, script)
	if err := os.Chmod(executable, 0700); err != nil {
		t.Fatal(err)
	}
	live := path.Join(env.ProcRoot, "200/exe")
	writeTestFile(t, live, script)
	env.LookPath = func(string) (string, error) { return executable, nil }
	if got := bundledCodexModelCatalog(context.Background(), env, 200); len(got) != 0 {
		t.Fatal("ran unrelated executable")
	}
	if err := os.Remove(live); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(executable, live); err != nil {
		t.Fatal(err)
	}
	if got := bundledCodexModelCatalog(context.Background(), env, 200); strings.TrimSpace(string(got)) != codexModelCatalogFixture {
		t.Fatal("failed to read the bundled catalog in isolation")
	}
}
