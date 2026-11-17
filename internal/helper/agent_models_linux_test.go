//go:build linux

package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

// Keep the tests independent of installed agents and the developer's config.
func agentModelTestEnv(t *testing.T, extra map[string]string) Env {
	t.Helper()
	values := map[string]string{"HOME": t.TempDir(), "PATH": t.TempDir()}
	for key, value := range extra {
		values[key] = value
	}
	return Env{
		Getenv: mapEnv(values), Getuid: os.Getuid,
		Environ: func() []string {
			out := []string{}
			for key, value := range values {
				out = append(out, key+"="+value)
			}
			return out
		},
		LookPath: func(name string) (string, error) {
			return exec.LookPath(path.Join(values["PATH"], name))
		},
	}
}

func writeAgentModelScript(t *testing.T, name, script string) {
	t.Helper()
	writeTestFile(t, name, "#!/bin/sh\n"+script)
	if err := os.Chmod(name, 0700); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeAgentModelReader(t *testing.T) {
	fixture := `{"unrelated":{"keep":"ignored"},"additionalModelOptionsCache":[
		{"value":"claude-fable-5-2[1m]","label":"Fable","description":"Ignored"},
		{"value":"opus","label":"Duplicate alias"},
		{"value":"claude-fable-5-2[1m]","label":"Duplicate extra"},
		{"value":"bad id","label":"Bad"}, 42, null, {"value":42},
		{"value":"same","label":"same"},
		{"value":"unsafe","label":"Bad\u0000Name"},
		{"value":"long","label":"` + strings.Repeat("a", 65) + `"},
		{"value":"last","label":"Last"}
	]}`
	want := append(proto.ClaudeModelAliases(),
		proto.AgentModelOption{ID: "claude-fable-5-2[1m]", Name: "Fable"},
		proto.AgentModelOption{ID: "same"}, proto.AgentModelOption{ID: "unsafe"},
		proto.AgentModelOption{ID: "long"}, proto.AgentModelOption{ID: "last", Name: "Last"})
	for _, config := range []string{"", "relative", "/absolute"} {
		t.Run("config="+config, func(t *testing.T) {
			extra := map[string]string{"CLAUDE_CONFIG_DIR": config}
			if config == "/absolute" {
				extra["CLAUDE_CONFIG_DIR"] = t.TempDir()
			}
			env := agentModelTestEnv(t, extra)
			root := env.getenv("CLAUDE_CONFIG_DIR")
			if !path.IsAbs(root) {
				root, _ = env.homeDir()
			}
			writeTestFile(t, path.Join(root, ".claude.json"), fixture)
			got := (claudeAgent{}).AgentModelOptions(context.Background(), env)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("catalog = %#v, want %#v", got, want)
			}
		})
	}
}

func TestClaudeAgentModelReaderUnavailable(t *testing.T) {
	env := agentModelTestEnv(t, nil)
	home, _ := env.homeDir()
	file := path.Join(home, ".claude.json")
	check := func() {
		t.Helper()
		if got := (claudeAgent{}).AgentModelOptions(context.Background(), env); !reflect.DeepEqual(got, proto.ClaudeModelAliases()) {
			t.Fatalf("catalog = %#v, want aliases", got)
		}
	}
	check() // Missing file.
	for _, input := range []string{"{", `{"additionalModelOptionsCache":{}}`, `{"additionalModelOptionsCache":["bad",{},null]}`} {
		writeTestFile(t, file, input)
		check()
	}
	writeTestFile(t, file+".real", `{"additionalModelOptionsCache":[{"value":"extra","label":"Extra"}]}`)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file+".real", file); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, file, `{"additionalModelOptionsCache":[{"value":"extra"}]}`)
	env.Getuid = func() int { return os.Getuid() + 1 }
	check() // Wrong owner.
}

func TestCodexAgentModelCatalogCacheAndBundled(t *testing.T) {
	for _, config := range []string{"", "relative", "/absolute"} {
		t.Run("config="+config, func(t *testing.T) {
			if config == "/absolute" {
				config = t.TempDir()
			}
			env := agentModelTestEnv(t, map[string]string{"CODEX_HOME": config})
			home, _ := env.homeDir()
			root := config
			if !path.IsAbs(root) {
				root = path.Join(home, ".codex")
			}
			cache := path.Join(root, "models_cache.json")
			writeTestFile(t, cache, `{"models":[{"slug":"cached","visibility":"list","default_reasoning_level":"none","supported_reasoning_levels":[{"effort":"none"},{"effort":"minimal"},{"effort":"ultra"}]}]}`)
			want := []proto.AgentModelOption{{ID: "cached", Efforts: []string{"none", "minimal", "ultra"}, DefaultEffort: "none"}}
			got := (codexAgent{}).AgentModelOptions(context.Background(), env)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("cache catalog = %#v", got)
			}
			tool := path.Join(env.getenv("PATH"), "codex")
			writeAgentModelScript(t, tool, "[ \"$*\" = 'debug models --bundled' ] && [ \"$CODEX_HOME\" = \"$PWD\" ] && [ \"$HOME\" = \"$PWD\" ] && [ \"$XDG_CONFIG_HOME\" = \"$PWD\" ] && [ \"$XDG_DATA_HOME\" = \"$PWD\" ] || exit 1\n"+
				"printf '%s' "+shellQuote(`{"models":[{"slug":"bundled","display_name":"Bundled","visibility":"list","supported_reasoning_levels":[{"effort":"ultra"}]}]}`)+"\n")
			if err := os.Remove(cache); err != nil {
				t.Fatal(err)
			}
			want = []proto.AgentModelOption{{ID: "bundled", Name: "Bundled", Efforts: []string{"ultra"}}}
			checkBundled := func() {
				t.Helper()
				if got := (codexAgent{}).AgentModelOptions(context.Background(), env); !reflect.DeepEqual(got, want) {
					t.Fatalf("bundled catalog = %#v", got)
				}
			}
			checkBundled() // No cache and no foreground process.
			writeTestFile(t, cache+".real", `{"models":[{"slug":"symlinked","visibility":"list"}]}`)
			if err := os.Symlink(cache+".real", cache); err != nil {
				t.Fatal(err)
			}
			checkBundled() // Refuse a symlink and fall back to the command.
			if err := os.Remove(cache); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, cache, `{"models":[]}`)
			checkBundled() // An empty cache also falls back.
		})
	}
}

func TestAgentModelExecutableFallback(t *testing.T) {
	env := agentModelTestEnv(t, nil)
	home, _ := env.homeDir()
	for _, name := range []string{"codex", "agy"} {
		candidate := path.Join(home, ".local/bin", name)
		if got := agentCatalogExecutable(env, name); got != "" {
			t.Fatalf("missing executable = %q", got)
		}
		writeTestFile(t, candidate, "#!/bin/sh\nexit 0\n")
		if got := agentCatalogExecutable(env, name); got != "" {
			t.Fatalf("nonexecutable file = %q", got)
		}
		if err := os.Chmod(candidate, 0700); err != nil {
			t.Fatal(err)
		}
		if got := agentCatalogExecutable(env, name); got != candidate {
			t.Fatalf("fallback executable = %q, want %q", got, candidate)
		}
		fromPath := path.Join(env.getenv("PATH"), name)
		writeAgentModelScript(t, fromPath, "exit 0\n")
		if got := agentCatalogExecutable(env, name); got != fromPath {
			t.Fatalf("PATH executable = %q, want %q", got, fromPath)
		}
	}
}

func TestAgentModelCatalogFileLimit(t *testing.T) {
	env := agentModelTestEnv(t, nil)
	home, _ := env.homeDir()
	file := path.Join(home, "catalog")
	writeTestFile(t, file, "1234")
	if got := readAgentCatalogFile(env, file, 4); string(got) != "1234" {
		t.Fatalf("file at limit = %q", got)
	}
	if got := readAgentCatalogFile(env, file, 3); got != nil {
		t.Fatal("accepted an oversized catalog")
	}
	if got := readAgentCatalogFile(env, home, 4); got != nil {
		t.Fatal("accepted a directory")
	}
}

func TestServeAgentModels(t *testing.T) {
	env := agentModelTestEnv(t, map[string]string{"MODEL_TEST": "inherited"})
	tool := path.Join(env.getenv("PATH"), "agy")
	writeAgentModelScript(t, tool, "[ \"$*\" = models ] && [ \"$PWD\" = \"$HOME\" ] && [ \"$MODEL_TEST\" = inherited ] || exit 1\n"+
		"if read value; then exit 1; fi\nprintf '%s' "+shellQuote(agyAgentModelFixture)+"\necho hidden >&2\n")
	peer := newServePeer(t, env)
	peer.hello(t)
	var got proto.AgentModelsResult
	if err := peer.call(proto.MethodAgentModels, proto.AgentModelsParams{Agent: proto.AgentAgy}, &got); err != nil || !got.Valid() || !reflect.DeepEqual(got.Models, parseAgyAgentModelCatalog(agyAgentModelFixture)) {
		t.Fatalf("catalog = %#v, %v", got, err)
	}
	requireCode(t, peer.call(proto.MethodAgentModels, proto.AgentModelsParams{Agent: proto.AgentPi}, nil), proto.CodeUnsupported)
	requireCode(t, peer.call(proto.MethodAgentModels, proto.AgentModelsParams{Agent: "unregistered"}, nil), proto.CodeInvalidParams)
	requireCode(t, peer.call(proto.MethodAgentModels, map[string]any{"agent": 42}, nil), proto.CodeInvalidParams)
	if err := os.Remove(tool); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{proto.AgentAgy, proto.AgentCodex} {
		var raw json.RawMessage
		if err := peer.call(proto.MethodAgentModels, proto.AgentModelsParams{Agent: kind}, &raw); err != nil || string(raw) != `{"models":[]}` {
			t.Fatalf("unavailable catalog = %s, %v", raw, err)
		}
	}
	if strings.Contains(peer.logs.String(), "hidden") || strings.Contains(peer.logs.String(), tool) {
		t.Fatal("command details reached logs")
	}
}

func TestServeAgentModelsDeferredResponse(t *testing.T) {
	env := agentModelTestEnv(t, nil)
	home, _ := env.homeDir()
	started, release := path.Join(home, "started"), path.Join(home, "release")
	writeAgentModelScript(t, path.Join(env.getenv("PATH"), "agy"),
		"printf started > \"$HOME/started\"\nwhile [ ! -e \"$HOME/release\" ]; do /bin/sleep 0.01; done\nprintf 'family-high\\tFamily (High)\\n'\n")
	peer := newServePeer(t, env)
	peer.hello(t)
	answer := make(chan error, 1)
	go func() {
		var result proto.AgentModelsResult
		err := peer.call(proto.MethodAgentModels, proto.AgentModelsParams{Agent: proto.AgentAgy}, &result)
		if err == nil && (!result.Valid() || len(result.Models) != 1 || result.Models[0].ID != "family") {
			err = errors.New("invalid deferred catalog")
		}
		answer <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("catalog command did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(peer.ctx, time.Second)
	defer cancel()
	if err := peer.conn.Call(ctx, proto.MethodLaunchGet, proto.LaunchGetParams{}, nil); err != nil {
		t.Fatalf("later request blocked behind the catalog: %v", err)
	}
	select {
	case err := <-answer:
		t.Fatalf("catalog returned before release: %v", err)
	default:
	}
	writeTestFile(t, release, "release")
	select {
	case err := <-answer:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("catalog did not return after release")
	}
}

func TestAgyAgentModelCommandFailures(t *testing.T) {
	for _, test := range []struct {
		name, script string
		cancel       bool
	}{
		{"exit", "printf 'family-high\\tFamily (High)\\n'\nexit 1\n", false},
		{"bad-output", "echo 'Fetching available models...'\n", false},
		{"overflow", "/bin/dd if=/dev/zero bs=1048577 count=1 2>/dev/null\nprintf 'family-high\\tFamily (High)\\n'\n", false},
		{"timeout", "/bin/sleep 30 &\nwait\n", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			env := agentModelTestEnv(t, nil)
			writeAgentModelScript(t, path.Join(env.getenv("PATH"), "agy"), test.script)
			ctx := context.Background()
			if test.cancel {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			if got := (agyAgent{}).AgentModelOptions(ctx, env); len(got) != 0 {
				t.Fatalf("failed command catalog = %#v", got)
			}
		})
	}
}

// TestAgentModelCommandLeavesNothing: what an agent's catalog command starts
// ends with it, on a timeout or after it exits, as npm's codex wrapper and
// its native child do (§6.27).
func TestAgentModelCommandLeavesNothing(t *testing.T) {
	gone := func(pid int) bool {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return true
		}
		s := string(data)
		i := strings.LastIndex(s, ") ")
		return i >= 0 && len(s) > i+2 && s[i+2] == 'Z'
	}
	for _, test := range []struct {
		name, tail string
		timeout    bool
		want       []proto.AgentModelOption
	}{
		{"timeout", "wait\n", true, nil},
		{"exit", "printf '%s' " + shellQuote(`{"models":[{"slug":"bundled","visibility":"list"}]}`) + "\n", false, []proto.AgentModelOption{{ID: "bundled"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			env := agentModelTestEnv(t, nil)
			pidFile := path.Join(t.TempDir(), "child")
			writeAgentModelScript(t, path.Join(env.getenv("PATH"), "codex"),
				"/bin/sleep 30 >/dev/null 2>&1 &\necho $! > "+shellQuote(pidFile)+"\n"+test.tail)
			ctx := context.Background()
			if test.timeout {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 300*time.Millisecond)
				defer cancel()
			}
			if got := (codexAgent{}).AgentModelOptions(ctx, env); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("catalog = %#v, want %#v", got, test.want)
			}
			data, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(2 * time.Second)
			for !gone(pid) {
				if time.Now().After(deadline) {
					_ = exec.Command("/bin/kill", "-9", strconv.Itoa(pid)).Run()
					t.Fatalf("the command's child %d outlived it", pid)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
