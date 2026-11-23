package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"phroura/internal/proto"
)

func TestSetupJSONDeletionSubsets(t *testing.T) {
	setupTestHome(t)
	for _, object := range []bool{false, true} {
		for _, multi := range []bool{false, true} {
			for count := 1; count <= 4; count++ {
				for mask := 0; mask < 1<<count; mask++ {
					var parts []string
					wantArray := []any{}
					wantObject := map[string]any{}
					for i := 0; i < count; i++ {
						value := fmt.Sprintf(`{"value": %d}`, i)
						key := strconv.Itoa(i)
						if object {
							value = strconv.Quote(key) + ": " + value
						}
						parts = append(parts, value)
						if mask&(1<<i) == 0 {
							v := map[string]any{"value": float64(i)}
							wantArray = append(wantArray, v)
							wantObject[key] = v
						}
					}
					open, close, sep := "[", "]", ", "
					if object {
						open, close = "{", "}"
					}
					if multi {
						open += "\r\n\t"
						sep = ",\r\n\t"
						close = "\r\n" + close
					}
					old := []byte(open + strings.Join(parts, sep) + close)
					root, err := scanSetupJSON(old)
					if err != nil {
						t.Fatal(err)
					}
					deleted := map[*jsonSpan]bool{}
					for i, c := range root.children {
						deleted[c] = mask&(1<<i) != 0
					}
					out := setupEdits(old, setupJSONDeleteEdits(root, deleted))
					var got any
					if err := json.Unmarshal(out, &got); err != nil {
						t.Fatalf("object=%v multi=%v count=%d mask=%b: %s: %v", object, multi, count, mask, out, err)
					}
					var want any = wantArray
					if object {
						want = wantObject
					}
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("%s != %+v", out, want)
					}
				}
			}
		}
	}
}

func TestSetupJSONInsertionPreservesOriginalBytes(t *testing.T) {
	setupTestHome(t)
	for _, old := range []string{
		`{"env":{"secret":"<>&","large":9007199254740993}, "hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo <>&"}]}]}, "tail":true}`,
		"{\r\n\t\"env\": {\"keep\": \"<>&\"},\r\n\t\"hooks\": {\r\n\t\t\"Stop\": [\r\n\t\t\t{\"hooks\": [{\"type\":\"command\",\"command\":\"user\"}]}\r\n\t\t]\r\n\t}\r\n}\r\n",
	} {
		f := setupClaudeHookFile()
		out, changes, err := setupPlanHooks([]byte(old), f, false)
		if err != nil {
			t.Fatal(err)
		}
		// The only differences are inserted bytes: every original byte survives
		// in order. The user strings also remain literally unescaped.
		cursor := 0
		for _, b := range []byte(old) {
			i := bytes.IndexByte(out[cursor:], b)
			if i < 0 {
				t.Fatalf("original byte lost in %s", out)
			}
			cursor += i + 1
		}
		if !bytes.Contains(out, []byte(`<>&`)) || len(changes) == 0 {
			t.Fatal(string(out))
		}
		if strings.Contains(old, "\r\n") {
			if bytes.Contains(bytes.ReplaceAll(out, []byte("\r\n"), nil), []byte("\n")) {
				t.Fatal("inserted LF in CRLF file")
			}
			if !bytes.Contains(out, []byte("\r\n\t\t\t{\r\n\t\t\t\t\"hooks\"")) {
				t.Fatal("indentation was not copied")
			}
		}
		again, _, err := setupPlanHooks(out, f, false)
		if err != nil || !bytes.Equal(out, again) {
			t.Fatal("not idempotent", err)
		}
	}
	for _, old := range []string{`{}`, `{ "hooks": {} }`, `{"hooks":{"Stop":[]}}`} {
		out, _, err := setupPlanHooks([]byte(old), setupClaudeHookFile(), false)
		if err != nil || !json.Valid(out) || !bytes.Contains(out, []byte("\n")) {
			t.Fatal(string(out), err)
		}
	}
}

// Apply the public preview semantics independently of the helper's byte edits.
func setupApplyPreview(t *testing.T, old []byte, changes []proto.SetupChange, jsonFile bool) []byte {
	t.Helper()
	if jsonFile {
		var root any
		if len(old) > 0 {
			if err := json.Unmarshal(old, &root); err != nil {
				t.Fatal(err)
			}
		}
		for _, ch := range changes {
			if ch.Op == proto.SetupOpMkdir {
				continue
			}
			var value any
			if err := json.Unmarshal([]byte(ch.Text), &value); err != nil {
				t.Fatal(err)
			}
			if ch.Op == proto.SetupOpCreate {
				root = value
				continue
			}
			parts := strings.Split(strings.TrimPrefix(ch.Pointer, "/"), "/")
			at := root
			for _, part := range parts[:len(parts)-1] {
				part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
				switch v := at.(type) {
				case map[string]any:
					at = v[part]
				case []any:
					i, _ := strconv.Atoi(part)
					at = v[i]
				}
			}
			last := parts[len(parts)-1]
			if obj, ok := at.(map[string]any); ok {
				obj[last] = value
			} else {
				// All array insertions append. Find and replace that array in its parent.
				arr := append(at.([]any), value)
				parent := root
				for _, part := range parts[:len(parts)-2] {
					switch v := parent.(type) {
					case map[string]any:
						parent = v[part]
					case []any:
						i, _ := strconv.Atoi(part)
						parent = v[i]
					}
				}
				parent.(map[string]any)[parts[len(parts)-2]] = arr
			}
		}
		return setupJSONEncode(root)
	}
	var edits []setupEdit
	offsets := []int{0}
	for i, b := range old {
		if b == '\n' {
			offsets = append(offsets, i+1)
		}
	}
	for _, ch := range changes {
		switch ch.Op {
		case proto.SetupOpCreate:
			return []byte(ch.Text)
		case proto.SetupOpInsert:
			offset := len(old)
			if ch.Line <= len(offsets) {
				offset = offsets[ch.Line-1]
			}
			edits = append(edits, setupEdit{offset, offset, []byte(ch.Text)})
		case proto.SetupOpReplace:
			begin, end := 0, len(old)
			if ch.Line > 0 {
				begin = offsets[ch.Line-1]
				if ch.Line-1+ch.Lines < len(offsets) {
					end = offsets[ch.Line-1+ch.Lines]
				}
			}
			edits = append(edits, setupEdit{begin, end, []byte(ch.Text)})
		}
	}
	return setupEdits(old, edits)
}
func setupWithoutSpace(data []byte) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, string(data))
}

func TestSetupPreviewMatchesExecutionAndRoundTrips(t *testing.T) {
	home := setupTestHome(t)
	env := setupEnv{Home: home, Helper: path.Join(home, ".phroura/bin/phroura")}
	var cases []struct {
		agent  string
		target setupTarget
		old    string
		json   bool
	}
	for _, agent := range []string{proto.AgentClaude, proto.AgentCodex} {
		for _, target := range lookupAdapter(agent).(setupInstaller).SetupTargets(path.Join(home, agent), env) {
			if target.Kind == proto.SetupOTel {
				continue // OTel's placeholder previews are exercised with a receiver config.
			}
			old := "user text\n"
			isJSON := target.Kind == proto.SetupHooks || target.Kind == proto.SetupStatusline || target.Kind == proto.SetupPlugin
			if isJSON {
				old = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo user"}]}]}}`
				if agent == proto.AgentClaude {
					old = `{"env":{"user":"<>&"},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo user"}]}]}}`
				}
			}
			if target.Kind == proto.SetupNotify {
				old = "model = 'user'\n[table]\nx=1\n"
			}
			if target.Kind == proto.SetupKeys {
				isJSON = agent == proto.AgentClaude
				if isJSON {
					old = `{"bindings":[{"context":"Chat","bindings":{"ctrl+a":"chat:other"}}]}`
				} else {
					old = "model = 'user'\n[table]\nx=1\n"
				}
			}
			if target.DeleteFile {
				continue
			}
			cases = append(cases, struct {
				agent  string
				target setupTarget
				old    string
				json   bool
			}{agent, target, old, isJSON})
		}
	}
	cases = append(cases, struct {
		agent  string
		target setupTarget
		old    string
		json   bool
	}{"", setupTarget{Kind: proto.SetupPath, Name: ".bashrc", Plan: setupPathPlan, ExistingOnly: true}, "# user\n", false}, struct {
		agent  string
		target setupTarget
		old    string
		json   bool
	}{"", setupTarget{Kind: proto.SetupTmux, Name: "tmux.conf", Plan: setupTmuxPlan}, "# user\n", false})
	for i, tc := range cases {
		t.Run(tc.agent+tc.target.Name, func(t *testing.T) {
			name := path.Join(home, strconv.Itoa(i), tc.target.Name)
			setupTestWrite(t, name, tc.old)
			preview := setupFile(tc.agent, name, proto.SetupCheck, tc.target)
			if preview.Status == proto.SetupError || len(preview.Add) == 0 {
				t.Fatal(preview)
			}
			applied := setupFile(tc.agent, name, proto.SetupApply, tc.target, proto.SetupDigest(preview.Add))
			if !applied.Changed || !reflect.DeepEqual(applied.Add, preview.Add) {
				t.Fatal(applied)
			}
			got := []byte(setupTestRead(t, name))
			want := setupApplyPreview(t, []byte(tc.old), preview.Add, tc.json)
			if tc.json {
				if !setupJSONEqual(got, want) {
					t.Fatalf("%s != %s", got, want)
				}
			} else if setupWithoutSpace(got) != setupWithoutSpace(want) {
				t.Fatalf("%s != %s", got, want)
			}
			enabled := bytes.Clone(got)
			reverse := setupFile(tc.agent, name, proto.SetupCheck, tc.target)
			removed := setupFile(tc.agent, name, proto.SetupRemove, tc.target, proto.SetupDigest(reverse.Remove))
			if !removed.Changed || !reflect.DeepEqual(removed.Remove, reverse.Remove) {
				t.Fatal(removed)
			}
			original := []byte(tc.old)
			if tc.target.Kind == proto.SetupPlugin {
				object, _ := setupReadObject(original)
				object.set(proto.ClaudeMarketplaces, []byte("{}"))
				object.set(proto.ClaudeEnabledPlugins, []byte("{}"))
				original = object.raw()
			}
			if tc.json {
				if !setupJSONEqual([]byte(setupTestRead(t, name)), original) {
					t.Fatal("JSON did not round trip")
				}
			} else if setupWithoutSpace([]byte(setupTestRead(t, name))) != setupWithoutSpace(original) {
				t.Fatal("block did not round trip")
			}
			reapplied := setupFile(tc.agent, name, proto.SetupApply, tc.target)
			if !reapplied.Changed {
				t.Fatal(reapplied)
			}
			if tc.json {
				if !setupJSONEqual([]byte(setupTestRead(t, name)), enabled) {
					t.Fatal("reenable differs")
				}
			} else if setupWithoutSpace([]byte(setupTestRead(t, name))) != setupWithoutSpace(enabled) {
				t.Fatal("reenable differs")
			}
		})
	}
}

func TestSetupCodexRemovalPositionsAndPreconditions(t *testing.T) {
	home := setupTestHome(t)
	helper := path.Join(home, ".phroura/bin/phroura")
	f := setupCodexHookFile(helper)
	group := string(f.group)
	gn, _ := scanSetupJSON(f.group)
	h := gn.get("hooks").children[0]
	handler := string(f.group[h.start:h.end])
	user := `{"hooks":[{"type":"command","command":"echo user"}]}`
	old := []byte(`{"user-top":"keep","hooks":{"SessionStart":[` + user + `,` + group + `,` + group + `],"Stop":[` + group + `,` + user + `],"Interrupt":[{"hooks":[` + handler + `,{"type":"command","command":"other"}]}]}}`)
	next, changes, err := setupPlanHooks(old, f, true)
	if err != nil {
		t.Fatal(err)
	}
	keeps := map[string]string{}
	for _, ch := range changes {
		if ch.Op == proto.SetupOpKeep {
			keeps[ch.Pointer] = ch.Reason
		}
	}
	if !reflect.DeepEqual(keeps, map[string]string{"/hooks/Stop/0": proto.SetupKeepPosition, "/hooks/Interrupt/0": proto.SetupKeepShared}) {
		t.Fatal(changes)
	}
	n, _ := scanSetupJSON(next)
	hooks := n.get("hooks")
	if len(hooks.get("SessionStart").children) != 1 || len(hooks.get("Stop").children) != 2 {
		t.Fatal(string(next))
	}
	dir := path.Join(home, "codex")
	setupTestWrite(t, path.Join(dir, "hooks.json"), string(old))
	setupTestWrite(t, path.Join(dir, "config.toml"), "[features]\nhooks = false\n")
	target := (codexAgent{}).SetupTargets(dir, setupEnv{Home: home, Helper: helper})[0]
	check := setupFile(proto.AgentCodex, path.Join(dir, "hooks.json"), proto.SetupCheck, target)
	if check.Status != proto.SetupConflict || len(check.Add) != 0 || !reflect.DeepEqual(check.Remove, changes) {
		t.Fatal(check)
	}
	result := setupFile(proto.AgentCodex, path.Join(dir, "hooks.json"), proto.SetupRemove, target)
	if result.Status != proto.SetupOK || !result.Changed || !setupJSONEqual([]byte(setupTestRead(t, path.Join(dir, "hooks.json"))), next) {
		t.Fatal(result)
	}
	// Empty hooks remains present, including after deleting the final event.
	only := []byte(`{"hooks":{"Stop":[` + group + `]}}`)
	next, _, err = setupPlanHooks(only, f, true)
	if err != nil || !setupJSONEqual(next, []byte(`{"hooks":{}}`)) {
		t.Fatal(string(next), err)
	}
}

func TestSetupCodexRetainedTrustKnownLimitation(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, ".codex")
	setupTestMkdir(t, dir)
	setupTestOK(t, "--agent", "codex")
	// ADR-0010 known limitation: these hashes may belong to entirely different
	// handlers. The helper checks only nonempty trusted_hash, never its digest.
	setupTestWrite(t, path.Join(dir, "config.toml"), codexTestApproved(dir, 0, 0))
	setupTestOK(t, "--agent", "codex", "--remove", "--no-docs")
	r := setupTestOK(t, "--agent", "codex", "--no-docs")
	if r.Targets[0].Status != proto.SetupUntrusted {
		t.Fatal(r)
	}
	r = setupTestOK(t, "--agent", "codex", "--no-docs", "--check")
	if r.Targets[0].Status != proto.SetupOK {
		t.Fatal("known retained-hash behavior changed", r)
	}
}

func TestSetupExpectAndWriteRace(t *testing.T) {
	home := setupTestHome(t)
	name := path.Join(home, ".bashrc")
	target := setupTarget{Kind: proto.SetupPath, Name: ".bashrc", ExistingOnly: true, Plan: setupPathPlan}
	setupTestWrite(t, name, "# user\n")
	check := setupFile("", name, proto.SetupCheck, target)
	result := setupFile("", name, proto.SetupApply, target, proto.SetupDigest(nil))
	if result.Status != proto.SetupConflict || result.Message != proto.SetupMessageChangedSinceCheck || setupTestRead(t, name) != "# user\n" {
		t.Fatal(result)
	}
	result = setupFile("", name, proto.SetupApply, target, proto.SetupDigest(check.Add))
	if !result.Changed {
		t.Fatal(result)
	}
	before := setupTestRead(t, name)
	result = setupFile("", name, proto.SetupRemove, target, proto.SetupDigest(nil))
	if result.Status != proto.SetupConflict || setupTestRead(t, name) != before {
		t.Fatal(result)
	}
	// A race after preview validation must preserve the other writer's bytes.
	setupBeforeRename = func(name string) { setupTestWrite(t, name, "# concurrent writer\n") }
	t.Cleanup(func() { setupBeforeRename = nil })
	result = setupFile("", name, proto.SetupRemove, target)
	if result.Status != proto.SetupError || result.Message != proto.SetupMessageTargetChanged || result.Changed || setupTestRead(t, name) != "# concurrent writer\n" {
		t.Fatal(result)
	}
	setupTestWrite(t, name, "# user\n")
	result = setupFile("", name, proto.SetupApply, target)
	if result.Message != proto.SetupMessageTargetChanged || result.Changed || setupTestRead(t, name) != "# concurrent writer\n" {
		t.Fatal(result)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".phroura-setup-") {
			t.Fatal("temporary file leaked")
		}
	}
}

func TestSetupSentinelNeverEntersReports(t *testing.T) {
	const sentinel = "PRIVATE_SENTINEL_807269"
	for _, mode := range []string{"--check", "--dry-run", "apply", "--remove"} {
		t.Run(mode, func(t *testing.T) {
			home, env := setupFakeTmux(t)
			helper := path.Join(home, ".phroura/bin/phroura")
			settings, _ := setupClaudeHooks([]byte(`{"env":{"API_KEY":"` + sentinel + `"}}`))
			setupTestWrite(t, path.Join(home, ".claude/settings.json"), string(settings))
			setupTestWrite(t, path.Join(home, ".claude/skills/phroura/SKILL.md"), sentinel)
			setupTestWrite(t, path.Join(home, ".bashrc"), "export PRIVATE='"+sentinel+"'\n"+setupPathBegin+"\n"+sentinel+"\n"+setupPathEnd+"\n")
			setupTestWrite(t, path.Join(home, ".tmux.conf"), "# "+sentinel+"\n"+tmuxSetupBegin+"\n# "+sentinel+"\n"+tmuxSetupEnd+"\n")
			setupTestWrite(t, path.Join(home, ".codex/config.toml"), strings.TrimSuffix(setupNotifyLine(helper), "\n")+" # "+sentinel+"\n")
			f := setupCodexHookFile(helper)
			hooks, _ := setupMergeHooks([]byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo `+sentinel+` phroura hook codex"}]}],"Custom":[{"hooks":[{"type":"command","command":"`+sentinel+`"}]}]}}`), f)
			setupTestWrite(t, path.Join(home, ".codex/hooks.json"), string(hooks))
			setupTestWrite(t, path.Join(home, ".codex/AGENTS.md"), setupBegin+"\n"+sentinel+"\n"+setupEnd+"\n")
			args := []string{"setup", "--json", "--path", "--tmux"}
			if mode != "apply" {
				args = append(args, mode)
			}
			_, out, stderr := runCLI(t, env, args...)
			if strings.Contains(out+stderr, sentinel) {
				t.Fatal("user configuration entered stdout/stderr")
			}
			var report proto.SetupReport
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatal(err)
			}
			for _, target := range report.Targets {
				for _, ch := range append(slices.Clone(target.Add), target.Remove...) {
					if strings.Contains(ch.Text+ch.Path+ch.Pointer, sentinel) {
						t.Fatal("sentinel in change")
					}
				}
				if strings.Contains(target.Message+target.Path+target.Resolved, sentinel) {
					t.Fatal("sentinel in target")
				}
			}
		})
	}
}

func TestSetupUsagePrivacyAndSelection(t *testing.T) {
	home := setupTestHome(t)
	const private = "PRIVATE_ARGUMENT_529"
	digest := proto.SetupDigest(nil)
	for _, args := range [][]string{
		{"--check", "--remove"}, {"--dry-run", "--remove"}, {"--check", "--dry-run", "--remove"},
		{"--path", "--no-agents", "--agent", "claude"}, {"--path", "--no-agents", "--no-docs"}, {"--no-agents"},
		{"--agent", private}, {"--agent-dir", private + "=x"}, {"--" + private}, {private},
		{"--expect", private}, {"--expect", "/x=" + private}, {"--expect", "relative=" + digest},
		{"--expect", "/x=" + digest, "--check"}, {"--expect", "/x=" + digest, "--dry-run"},
		{"--agent", "claude", "--agent-dir", "codex=" + home}, {"--agent", "claude", "--codex-dir", home},
		{"--agent"}, {"--expect"}, {"--agent="}, {"--path=" + private},
	} {
		code, out, stderr := runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup", "--json"}, args...)...)
		if code != 2 || out != "" || strings.Contains(stderr, private) {
			t.Fatalf("code=%d out=%q stderr=%q", code, out, stderr)
		}
	}
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex, proto.AgentPi} {
		r := setupTestOK(t, "--agent", kind, "--agent="+kind, "--check")
		if len(r.Targets) != 1 || r.Targets[0].Agent != kind {
			t.Fatal(r)
		}
	}
	setupTestWrite(t, path.Join(home, ".bashrc"), "# user\n")
	check := setupTestOK(t, "--no-agents", "--path", "--check")
	name := check.Targets[0].Path
	r := setupTestOK(t, "--no-agents", "--path", "--expect", name+"="+proto.SetupDigest(check.Targets[0].Add), "--expect", "/unused="+digest)
	if !r.Targets[0].Changed {
		t.Fatal(r)
	}
}

func TestSetupTmuxRemoveAllCandidatesWithoutExecutable(t *testing.T) {
	home, env := setupFakeTmux(t)
	xdg := path.Join(home, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	names := []string{path.Join(home, ".tmux.conf"), path.Join(xdg, "tmux/tmux.conf"), path.Join(home, ".config/tmux/tmux.conf")}
	for _, n := range names {
		setupTestWrite(t, n, "# keep\n\n"+tmuxSetupBlock()+"\nset -g focus-events off\n")
	}
	// Even with a conflict, the read-only report offers removal for all files.
	code, out, _ := runCLI(t, env, "setup", "--json", "--no-agents", "--tmux", "--check")
	var r proto.SetupReport
	if json.Unmarshal([]byte(out), &r) != nil || code != 1 || len(r.Targets) != 3 || len(r.Targets[0].Remove) == 0 {
		t.Fatal(code, out)
	}
	for _, extra := range r.Targets[1:] {
		if extra.Message != proto.SetupMessageAnotherConfig || len(extra.Add) != 0 || len(extra.Remove) != 1 || extra.Options == nil {
			t.Fatal(extra)
		}
	}
	env.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	code, out, stderr := runCLI(t, env, "setup", "--json", "--no-agents", "--tmux", "--remove")
	if json.Unmarshal([]byte(out), &r) != nil || code != 0 || stderr != "" || len(r.Targets) != 3 {
		t.Fatal(code, out, stderr)
	}
	for i, target := range r.Targets {
		if !target.Changed || target.Running == nil || *target.Running || setupTestRead(t, names[i]) != "# keep\nset -g focus-events off\n" {
			t.Fatal(target)
		}
	}
	if len(tmuxSetCalls(t, env)) != 0 {
		t.Fatal("remove modified live tmux")
	}
}

func TestSetupOwnedFilesRemoveAndDirectoryCleanup(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentPi} {
		t.Run(kind, func(t *testing.T) {
			home := setupTestHome(t)
			dir := path.Join(home, kind)
			setupTestMkdir(t, dir)
			args := []string{"--agent", kind, "--agent-dir", kind + "=" + dir}
			setupTestOK(t, args...)
			skill := path.Join(dir, "skills/phroura/SKILL.md")
			setupTestWrite(t, skill, "modified old skill")
			check := setupTestOK(t, append(slices.Clone(args), "--check")...)
			docs := check.Targets[len(check.Targets)-1]
			if len(docs.Remove) != 3 || docs.Remove[0].Op != proto.SetupOpRemove || docs.Remove[0].Text != "" || docs.Remove[1].Op != proto.SetupOpRmdir {
				t.Fatal(docs)
			}
			removed := setupTestOK(t, append(slices.Clone(args), "--remove")...)
			if !removed.Targets[len(removed.Targets)-1].Changed {
				t.Fatal(removed)
			}
			for _, name := range []string{skill, path.Join(dir, "skills")} {
				if _, err := os.Stat(name); !os.IsNotExist(err) {
					t.Fatal("did not remove empty owned directory", name)
				}
			}
			if _, err := os.Stat(dir); err != nil {
				t.Fatal("removed config directory", err)
			}
			setupTestOK(t, args...)
			if setupTestRead(t, skill) != string(setupSkill) {
				t.Fatal("reenable failed")
			}
			// A neighboring file prevents rmdir, including when owned content is old.
			setupTestWrite(t, path.Join(dir, "skills/neighbor.md"), "user")
			setupTestOK(t, append(slices.Clone(args), "--remove")...)
			if setupTestRead(t, path.Join(dir, "skills/neighbor.md")) != "user" {
				t.Fatal("removed neighbor")
			}
		})
	}
	// SKILL symlinks are kept, and a symlinked skills directory is never rmdir'd.
	home := setupTestHome(t)
	dir := path.Join(home, "claude")
	skill := path.Join(dir, "skills/phroura/SKILL.md")
	setupTestMkdir(t, path.Dir(skill))
	referent := path.Join(home, "user.md")
	setupTestWrite(t, referent, "user")
	if err := os.Symlink(referent, skill); err != nil {
		t.Fatal(err)
	}
	args := []string{"--agent", "claude", "--claude-dir", dir, "--no-hooks"}
	check := setupTestOK(t, append(slices.Clone(args), "--check")...)
	if len(check.Targets[0].Remove) != 1 || check.Targets[0].Remove[0].Reason != proto.SetupKeepSymlink || check.Targets[0].Resolved != referent {
		t.Fatal(check)
	}
	r := setupTestOK(t, append(slices.Clone(args), "--remove")...)
	if r.Targets[0].Changed || r.Targets[0].Remove[0].Reason != proto.SetupKeepSymlink || setupTestRead(t, referent) != "user" {
		t.Fatal(r)
	}
	if err := os.Remove(skill); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("dangling", skill); err != nil {
		t.Fatal(err)
	}
	r = setupTestOK(t, append(slices.Clone(args), "--remove")...)
	if r.Targets[0].Remove[0].Reason != proto.SetupKeepSymlink {
		t.Fatal(r)
	}
}

func TestSetupPathRulesLimitsAndSymlinks(t *testing.T) {
	home := setupTestHome(t)
	name := path.Join(home, ".bashrc")
	target := setupTarget{Kind: proto.SetupPath, Name: ".bashrc", ExistingOnly: true, Plan: setupPathPlan}
	for _, old := range []string{"", "# user", "# user\r\n", setupPathBegin + "\r\nold\r\n" + setupPathEnd + "\r\n# tail\r\n"} {
		setupTestWrite(t, name, old)
		check := setupFile("", name, proto.SetupCheck, target)
		if check.Status == proto.SetupError || len(check.Add) != 1 {
			t.Fatal(check)
		}
		applied := setupFile("", name, proto.SetupApply, target)
		if !applied.Changed {
			t.Fatal(applied)
		}
		next := setupTestRead(t, name)
		block := strings.ReplaceAll(setupPathBlock, "\n", setupNewline([]byte(old)))
		if !strings.Contains(next, block) {
			t.Fatal("wrong newline style", next)
		}
		if strings.HasPrefix(old, "# user") && !strings.HasPrefix(next, old) {
			t.Fatal("changed user bytes")
		}
		ready := setupFile("", name, proto.SetupCheck, target)
		if ready.Status != proto.SetupOK || len(ready.Add) != 0 {
			t.Fatal(ready)
		}
	}
	for _, old := range []string{setupPathBegin + "\n", setupPathEnd + "\n" + setupPathBegin + "\n", setupPathBlock + "\n" + setupPathBlock + "\n", "prefix " + setupPathBlock + "\n"} {
		setupTestWrite(t, name, old)
		for _, mode := range []string{proto.SetupCheck, proto.SetupRemove, proto.SetupApply} {
			r := setupFile("", name, mode, target)
			if r.Status != proto.SetupError || r.Changed || len(r.Add) != 0 || len(r.Remove) != 0 || setupTestRead(t, name) != old {
				t.Fatal(r)
			}
		}
	}
	for _, old := range []string{strings.Repeat("#", tmuxSetupLimit), strings.Repeat("#", tmuxSetupLimit+1)} {
		setupTestWrite(t, name, old)
		r := setupFile("", name, proto.SetupApply, target)
		if r.Message != proto.SetupMessageSizeLimit || r.Changed || setupTestRead(t, name) != old {
			t.Fatal(r)
		}
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	r := setupFile("", name, proto.SetupApply, target)
	if r.Status != proto.SetupSkipped {
		t.Fatal(r)
	}
	referent := path.Join(home, "real.bashrc")
	setupTestWrite(t, referent, "# user\n")
	if err := os.Symlink("real.bashrc", name); err != nil {
		t.Fatal(err)
	}
	r = setupFile("", name, proto.SetupApply, target)
	if !r.Changed || r.Resolved != referent {
		t.Fatal(r)
	}
	r = setupFile("", name, proto.SetupRemove, target)
	if !r.Changed || setupTestRead(t, referent) != "# user\n" {
		t.Fatal(r)
	}
	if link, err := os.Readlink(name); err != nil || link != "real.bashrc" {
		t.Fatal("replaced link", err)
	}
}

func TestSetupChangeLimits(t *testing.T) {
	home := setupTestHome(t)
	handler := `{"type":"command","command":"$HOME/.phroura/bin/phroura hook claude"}`
	group := `{"hooks":[` + handler + `,{"type":"command","command":"user"}]}`
	for _, count := range []int{64, 65} {
		groups := make([]string, count)
		for i := range groups {
			groups[i] = group
		}
		old := `{"hooks":{"Stop":[` + strings.Join(groups, ",") + `]}}`
		name := path.Join(home, "settings.json")
		setupTestWrite(t, name, old)
		target := (claudeAgent{}).SetupTargets("", setupEnv{})[0]
		r := setupFile(proto.AgentClaude, name, proto.SetupCheck, target)
		if count == 64 {
			if r.Status == proto.SetupError || len(r.Remove) != 64 {
				t.Fatal(r)
			}
		} else {
			if r.Status != proto.SetupError || r.Message != proto.SetupMessageTooManyChanges || len(r.Add) != 0 || len(r.Remove) != 0 {
				t.Fatal(r)
			}
			r = setupFile(proto.AgentClaude, name, proto.SetupRemove, target)
			if r.Message != proto.SetupMessageTooManyChanges || setupTestRead(t, name) != old {
				t.Fatal(r)
			}
		}
	}
	for _, size := range []int{proto.SetupMaxText, proto.SetupMaxText + 1} {
		name := path.Join(home, "target")
		setupTestWrite(t, name, "old")
		target := setupTarget{Transform: func([]byte) ([]byte, error) { return bytes.Repeat([]byte("x"), size), nil }}
		r := setupFile("", name, proto.SetupCheck, target)
		if size == proto.SetupMaxText {
			if r.Status == proto.SetupError || len(r.Add) != 1 {
				t.Fatal(r)
			}
		} else if r.Message != proto.SetupMessageTooManyChanges || len(r.Add) != 0 || len(r.Remove) != 0 {
			t.Fatal(r)
		}
	}
}

func TestSetupNotifyRemoveCommentsAndNoOp(t *testing.T) {
	home := setupTestHome(t)
	helper := path.Join(home, ".phroura/bin/phroura")
	for _, tc := range []struct{ old, op string }{
		{setupNotifyLine(helper), proto.SetupOpDelete},
		{"notify = ['" + helper + "', 'hook', 'codex']\n", proto.SetupOpDelete},
		{"notify = [\n'" + helper + "',\n'hook', 'codex',\n]\n", proto.SetupOpDelete},
		{strings.TrimSuffix(setupNotifyLine(helper), "\n") + " # user\n", proto.SetupOpKeep},
		{"notify = [\n'" + helper + "', # user\n'hook', 'codex',\n]\n", proto.SetupOpKeep},
		{"notify=['user']\n", ""},
		{"prompt = '''\n" + setupNotifyLine(helper) + "'''\n", ""},
	} {
		old := []byte(tc.old + "[table]\nuser=true\n")
		next, changes, err := setupNotifyPlan(old, helper, true)
		if err != nil {
			t.Fatal(err)
		}
		if tc.op == "" {
			if len(changes) != 0 || !bytes.Equal(next, old) {
				t.Fatal(changes)
			}
			continue
		}
		if len(changes) != 1 || changes[0].Op != tc.op {
			t.Fatal(changes)
		}
		if tc.op == proto.SetupOpKeep {
			if changes[0].Text != "" || changes[0].Reason != proto.SetupKeepModified || !bytes.Equal(next, old) {
				t.Fatal(changes)
			}
		} else if string(next) != "[table]\nuser=true\n" {
			t.Fatal(string(next))
		}
	}
}

func TestSetupJSONOwnedValuesUseExactNumbers(t *testing.T) {
	setupTestHome(t)
	f := setupCodexHookFile("/bin/phroura")
	for _, number := range []string{"3.0", "3e0", "30e-1"} {
		group := strings.Replace(string(f.group), `"timeout":3`, `"timeout":`+number, 1)
		old := []byte(`{"hooks":{"Stop":[` + group + `]}}`)
		next, changes, err := setupPlanHooks(old, f, true)
		if err != nil || len(changes) != 1 || !setupJSONEqual(next, []byte(`{"hooks":{}}`)) {
			t.Fatal(string(next), changes, err)
		}
	}
	if setupJSONEqual([]byte(`9007199254740992`), []byte(`9007199254740993`)) {
		t.Fatal("rounded away a user number")
	}
	if setupJSONEqual([]byte(`3.0000000000000001`), []byte(`3`)) {
		t.Fatal("rounded away a modified timeout")
	}
}

func TestSetupJSONInsertionExactSplices(t *testing.T) {
	setupTestHome(t)
	f := setupClaudeHookFile()
	f.events = []hookEvent{{Name: "Stop"}}
	user := `{"hooks":[{"command":"echo <>&","type":"command"}]}`
	own := `{"hooks": [{"type": "command", "command": "$HOME/.phroura/bin/phroura hook claude"}]}`
	old := `{"x": "<>&", "hooks":{"Stop":[` + user + `]},"tail": 123}`
	want := strings.Replace(old, user+"]", user+", "+own+"]", 1)
	next, _, err := setupPlanHooks([]byte(old), f, false)
	if err != nil || string(next) != want {
		t.Fatalf("got %s want %s (%v)", next, want, err)
	}
	old = "{\r\n\t\"hooks\": {\r\n\t\t\"Stop\": [\r\n\t\t\t" + user + "\r\n\t\t]\r\n\t}\r\n}\r\n"
	inserted := ",\r\n\t\t\t{\r\n\t\t\t\t\"hooks\": [\r\n\t\t\t\t\t{\r\n\t\t\t\t\t\t\"type\": \"command\",\r\n\t\t\t\t\t\t\"command\": \"$HOME/.phroura/bin/phroura hook claude\"\r\n\t\t\t\t\t}\r\n\t\t\t\t]\r\n\t\t\t}"
	want = strings.Replace(old, user, user+inserted, 1)
	next, _, err = setupPlanHooks([]byte(old), f, false)
	if err != nil || string(next) != want {
		t.Fatalf("got %s want %s (%v)", next, want, err)
	}
	next, _, err = setupPlanHooks([]byte("{\t}"), f, false)
	if err != nil || !bytes.HasPrefix(next, []byte("{\t\n")) {
		t.Fatal("empty container whitespace lost", string(next), err)
	}
}

func TestSetupExpectCLIPathContainingEquals(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "claude=slot")
	setupTestMkdir(t, dir)
	args := []string{"--agent", "claude", "--claude-dir", dir, "--no-docs"}
	check := setupTestOK(t, append(slices.Clone(args), "--check")...)
	r := setupTestOK(t, append(slices.Clone(args), "--expect", check.Targets[0].Path+"="+proto.SetupDigest(check.Targets[0].Add))...)
	if len(r.Targets) != 1 || !r.Targets[0].Changed {
		t.Fatal(r)
	}
	// A mismatched digest also fails when the target currently needs no write.
	code, r, _ := setupTestRun(t, append(slices.Clone(args), "--expect", check.Targets[0].Path+"="+proto.SetupDigest(check.Targets[0].Add))...)
	if code != 1 || r.Targets[0].Message != proto.SetupMessageChangedSinceCheck || r.Targets[0].Changed {
		t.Fatal(code, r)
	}
}

func TestSetupPiCRLFMarkerAndWholeFilePreview(t *testing.T) {
	home := setupTestHome(t)
	name := path.Join(home, "pi/extensions/phroura.ts")
	first, _, _ := bytes.Cut(piExtensionTemplate, []byte("\n"))
	setupTestWrite(t, name, string(first)+"\r\n// previous version\r\n")
	target := (piAgent{}).SetupTargets("", setupEnv{})[0]
	check := setupFile(proto.AgentPi, name, proto.SetupCheck, target)
	if check.Status != proto.SetupOutdated || len(check.Add) != 1 || check.Add[0].Op != proto.SetupOpReplace || check.Add[0].Line != 0 || check.Add[0].Lines != 2 || check.Remove[0].Text != "" {
		t.Fatal(check)
	}
	result := setupFile(proto.AgentPi, name, proto.SetupApply, target)
	if !result.Changed || setupTestRead(t, name) != strings.ReplaceAll(string(piExtension()), "\n", "\r\n") {
		t.Fatal(result)
	}
	ready := setupFile(proto.AgentPi, name, proto.SetupCheck, target)
	if ready.Status != proto.SetupOK || len(ready.Add) != 0 || ready.Remove[0].Text != string(piExtension()) {
		t.Fatal(ready)
	}
	result = setupFile(proto.AgentPi, name, proto.SetupRemove, target)
	if !result.Changed || result.Action != proto.SetupDelete {
		t.Fatal(result)
	}
}
