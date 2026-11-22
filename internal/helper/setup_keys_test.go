package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSetupClaudeKeys(t *testing.T) {
	for _, tc := range []struct {
		name, old, pointer, undoPointer, undoJSON string
	}{
		{"last Chat block", `{"bindings":[{"context":"Chat","bindings":{}},{"context":"Chat","bindings":{"ctrl+a":"chat:other"}}]}`, "/bindings/1/bindings/" + proto.ClaudeSteerKey, "/bindings/1/bindings/" + proto.ClaudeSteerKey, `{"bindings":[{"context":"Chat","bindings":{}},{"context":"Chat","bindings":{"ctrl+a":"chat:other"}}]}`},
		{"append block", `{"bindings":[{"context":"Global","bindings":{"ctrl+a":null}}]}`, "/bindings/1", "/bindings/1", `{"bindings":[{"context":"Global","bindings":{"ctrl+a":null}}]}`},
		{"create array", `{"extra":17}`, "/bindings", "/bindings/0", `{"extra":17,"bindings":[]}`},
		{"keep extra member", `{"bindings":[{"context":"Chat","bindings":{},"extra":"sentinel-value"}]}`, "/bindings/0/bindings/" + proto.ClaudeSteerKey, "/bindings/0/bindings/" + proto.ClaudeSteerKey, `{"bindings":[{"context":"Chat","bindings":{},"extra":"sentinel-value"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := []byte(tc.old)
			next, add, err := setupClaudeKeys(old, false)
			if err != nil || len(add) != 1 || add[0].Op != proto.SetupOpInsert || add[0].Pointer != tc.pointer {
				t.Fatalf("add: %+v, %v", add, err)
			}
			if _, add, err := setupClaudeKeys(next, false); err != nil || len(add) != 0 {
				t.Fatalf("reapply: %+v, %v", add, err)
			}
			restored, remove, err := setupClaudeKeys(next, true)
			if err != nil || !setupJSONEqual(restored, []byte(tc.undoJSON)) || len(remove) != 1 || remove[0].Op != proto.SetupOpDelete || remove[0].Pointer != tc.undoPointer {
				t.Fatalf("remove: %+v, %v", remove, err)
			}
			wire, _ := json.Marshal(append(add, remove...))
			if bytes.Contains(wire, []byte("sentinel-value")) || bytes.Contains(wire, []byte("chat:other")) {
				t.Fatal("report included a user's value")
			}
		})
	}
}

func TestSetupClaudeKeysConflictsAndAliases(t *testing.T) {
	for _, tc := range []struct{ binding, message string }{
		{`"CTRL+x Control+y": null`, string(claudeSteerTaken)},
		{`"CTRL+x Control+y": "chat:other"`, string(claudeSteerTaken)},
		{`"Control+X": "chat:other"`, string(claudePrefixTaken)},
	} {
		t.Run(tc.binding, func(t *testing.T) {
			old := []byte(`{"bindings":[{"context":"Chat","bindings":{` + tc.binding + `}}]}`)
			if _, _, err := setupClaudeKeys(old, false); err == nil || setupMessage(err) != tc.message {
				t.Fatalf("conflict: %v", err)
			}
		})
	}
	old := []byte(`{"bindings":[{"context":"Chat","bindings":{"Control+x  CTRL+Y":"chat:queueSubmit","ctrl+x ctrl+s":null}}]}`)
	cfg, err := readClaudeKeys(old)
	if err != nil || !cfg.ready || cfg.conflict != nil || cfg.sendNow {
		t.Fatalf("alias neither conflicts nor enables immediate send: %+v, %v", cfg, err)
	}
	next, remove, err := setupClaudeKeys(old, true)
	if err != nil || !bytes.Equal(next, old) || len(remove) != 1 || remove[0].Op != proto.SetupOpKeep || remove[0].Reason != proto.SetupKeepModified || remove[0].Pointer != "/bindings/0" {
		t.Fatalf("alias removal: %+v, %v", remove, err)
	}
	for _, old := range []string{
		`{"bindings":null}`, `{"bindings":[null]}`, `{"bindings":[{"context":"Chat","bindings":{"x":1}}]}`,
		`{"bindings":[{"context":"Chat","bindings":{"x":null,"x":null}}]}`,
	} {
		if _, _, err := setupClaudeKeys([]byte(old), false); err != errInvalidKeys {
			t.Errorf("invalid shape accepted: %v", err)
		}
	}
}

func TestSetupClaudeKeysOutsideChat(t *testing.T) {
	for _, tc := range []struct {
		context, binding string
		conflict         error
	}{
		{"Confirmation", `"CTRL+x Control+y": "confirm:yes"`, claudeSteerTaken},
		{"Global", `"ctrl+x ctrl+y": null`, claudeSteerTaken},
		{"Confirmation", `"ctrl+x ctrl+y": "chat:queueSubmit"`, claudeSteerTaken},
		{"Global", `"Control+X": null`, claudePrefixTaken},
		{"Confirmation", `"ctrl+x ctrl+s": "chat:sendNow"`, nil},
		{"Global", `"ctrl+x ctrl+s": null`, nil},
	} {
		t.Run(tc.context+"/"+tc.binding, func(t *testing.T) {
			outside := `{"context":"` + tc.context + `","bindings":{` + tc.binding + `}}`
			old := []byte(`{"bindings":[` + outside + `,` + claudeKeysBlock + `]}`)
			cfg, err := readClaudeKeys(old)
			if err != nil || cfg.conflict != tc.conflict || cfg.sendNow != (tc.conflict == claudeSteerTaken) {
				t.Fatalf("conflict=%v sendNow=%t error=%v", cfg.conflict, cfg.sendNow, err)
			}
			if _, _, err := setupClaudeKeys(old, false); err != tc.conflict {
				t.Fatalf("setup error=%v, want %v", err, tc.conflict)
			}
			restored, changes, err := setupClaudeKeys(old, true)
			if err != nil || len(changes) != 1 || !setupJSONEqual(restored, []byte(`{"bindings":[`+outside+`]}`)) {
				t.Fatalf("undo: %s %+v %v", restored, changes, err)
			}
		})
	}
}

const codexKeysFixture = "[tui.keymap.composer]\nsubmit = [\"enter\", \"ctrl-x ctrl-y\"]\nqueue = [\"tab\", \"ctrl-x ctrl-t\"]\n"

func TestSetupCodexKeysInsert(t *testing.T) {
	submit := `submit = ["enter", "ctrl-x ctrl-y"]` + "\n"
	queue := `queue = ["tab", "ctrl-x ctrl-t"]` + "\n"
	for _, tc := range []struct {
		name, old, want, text string
		line                  int
	}{
		{"empty file", "", codexKeysFixture, codexKeysFixture, 1},
		{"append to root", "name = 'demo'", "name = 'demo'\n\n" + codexKeysFixture, codexKeysFixture, 2},
		{"composer table", "[tui.keymap.composer]\n# composer\n\n[other]\nn = 1\n", "[tui.keymap.composer]\n# composer\n" + submit + queue + "\n[other]\nn = 1\n", submit + queue, 3},
		{"keymap table", "['tui'.\"keymap\"]", "['tui'.\"keymap\"]\ncomposer." + submit + "composer." + queue, "composer." + submit + "composer." + queue, 2},
		{"outer table", "[tui]\nkeymap.composer." + submit, "[tui]\nkeymap.composer." + submit + "keymap.composer." + queue, "keymap.composer." + queue, 3},
		{"existing CRLF", "[tui]\r\n# demo\r\n", "[tui]\r\n# demo\r\nkeymap.composer." + strings.TrimSuffix(submit, "\n") + "\r\nkeymap.composer." + strings.TrimSuffix(queue, "\n") + "\r\n", "keymap.composer." + submit + "keymap.composer." + queue, 3},
		{"skip multiline string", "name = '''\n[tui.keymap]\n'''\n", "name = '''\n[tui.keymap]\n'''\n\n" + codexKeysFixture, codexKeysFixture, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next, add, err := setupCodexKeys([]byte(tc.old), false)
			want := []proto.SetupChange{{Op: proto.SetupOpInsert, Line: tc.line, Text: tc.text}}
			if err != nil || string(next) != tc.want || !reflect.DeepEqual(add, want) {
				t.Fatalf("next=%q changes=%+v err=%v", next, add, err)
			}
			if _, changes, err := setupCodexKeys(next, false); err != nil || len(changes) != 0 {
				t.Fatalf("reapply: %+v, %v", changes, err)
			}
		})
	}
}

func TestSetupCodexKeysWrapAndRemove(t *testing.T) {
	header := "[tui.keymap.composer]\n"
	userSubmit := `submit = [ "ctrl-a", 'enter'  ]` + "\n"
	old := []byte(header + userSubmit)
	next, add, err := setupCodexKeys(old, false)
	want := header + `submit = [ "ctrl-a", 'enter', "ctrl-x ctrl-y"  ]` + "\n" + `queue = ["tab", "ctrl-x ctrl-t"]` + "\n"
	if err != nil || string(next) != want || len(add) != 2 || add[0] != (proto.SetupChange{Op: proto.SetupOpWrap, Line: 2, Suffix: `, "ctrl-x ctrl-y"`}) {
		t.Fatalf("wrap: %q %+v %v", next, add, err)
	}
	restored, remove, err := setupCodexKeys(next, true)
	if err != nil || !bytes.Equal(restored, old) || len(remove) != 2 || remove[0] != (proto.SetupChange{Op: proto.SetupOpUnwrap, Line: 2, Suffix: `, "ctrl-x ctrl-y"`}) || remove[1].Op != proto.SetupOpDelete {
		t.Fatalf("unwrap: %q %+v %v", restored, remove, err)
	}
	next, remove, err = setupCodexKeys([]byte("name = 'demo'\n\n"+codexKeysFixture+"\n[other]\nx=1\n"), true)
	if err != nil || string(next) != "name = 'demo'\n\n\n[other]\nx=1\n" || len(remove) != 3 || remove[0].Text != header {
		t.Fatalf("empty table removal: %q %+v %v", next, remove, err)
	}
	commented := strings.Replace(codexKeysFixture, "\"ctrl-x ctrl-y\"]\n", "\"ctrl-x ctrl-y\"] # sentinel\n", 1)
	next, remove, err = setupCodexKeys([]byte(commented), true)
	if err != nil || !strings.Contains(string(next), "# sentinel") || len(remove) != 2 || remove[0].Op != proto.SetupOpKeep || remove[0].Reason != proto.SetupKeepModified || remove[0].Text != "" {
		t.Fatalf("commented line: %+v %v", remove, err)
	}
}

func TestSetupCodexKeysRemovesTrailingSeparator(t *testing.T) {
	const model = `model = "mock-model"`
	for _, newline := range []string{"\n", "\r\n", ""} {
		t.Run(fmt.Sprintf("newline=%q", newline), func(t *testing.T) {
			old := []byte(model + newline)
			next, _, err := setupCodexKeys(old, false)
			if err != nil {
				t.Fatal(err)
			}
			// Installing on a file without a final newline can leave a final newline.
			want := model + newline
			if newline == "" {
				want += "\n"
			}
			restored, changes, err := setupCodexKeys(next, true)
			blank := proto.SetupChange{Op: proto.SetupOpDelete, Line: 2, Lines: 1, Text: "\n"}
			if err != nil || string(restored) != want || len(changes) != 4 || changes[0] != blank {
				t.Fatalf("undo: %q %+v %v", restored, changes, err)
			}
		})
	}
}

func TestCodexKeysRejectsUnicodeWhitespace(t *testing.T) {
	for _, whitespace := range []string{"\u00a0", "\u0085", "\u1680", "\u2003", "\u2028", "\u2029", "\u202f", "\u3000", "\v", "\f"} {
		t.Run(fmt.Sprintf("%U", []rune(whitespace)[0]), func(t *testing.T) {
			data := []byte(strings.Replace(codexKeysFixture, "\nsubmit", "\n"+whitespace+"submit", 1))
			if _, err := readCodexKeys(data); err != errInvalidKeys {
				t.Fatalf("keys error = %v", err)
			}
		})
	}
	ascii := strings.Replace(codexKeysFixture, "\nsubmit", "\n \tsubmit", 1)
	if cfg, err := readCodexKeys([]byte(strings.ReplaceAll(ascii, "\n", "\r\n"))); err != nil || !cfg.ready() {
		t.Fatalf("ASCII whitespace and CRLF: %+v, %v", cfg, err)
	}
}

func TestSetupCodexKeysConflicts(t *testing.T) {
	for _, tc := range []struct {
		old string
		err error
	}{
		{"tui = {}\n", codexKeysPlacement},
		{"[tui]\nkeymap = {}\n", codexKeysPlacement},
		{"[[tui.keymap.composer]]\n", codexKeysPlacement},
		{"[tui.keymap.composer]\nsubmit = []\n", codexKeysPlacement},
		{"[tui.keymap.composer]\nsubmit = 'enter'\n", codexKeysPlacement},
		{"[tui.keymap.composer]\nsubmit = ['enter',]\n", codexKeysPlacement},
		{"[tui.keymap.composer]\nsubmit = [\n'enter'\n]\n", codexKeysPlacement},
		{"tui.keymap.composer.submit = ['enter']\n", codexKeysPlacement},
		{"[tui.keymap.global]\naccept = ['ctrl-x ctrl-o']\n", codexPrefixTaken},
		{"[tui.keymap.global]\naccept = [\n'ctrl-x',\n]\n", codexPrefixTaken},
		{"[tui.keymap.composer]\nsubmit = ['ctrl-x']\n", codexPrefixTaken},
		{"[tui.keymap.composer]\nsubmit = ['enter'\n", errInvalidKeys},
		{"bad line\n", errInvalidKeys},
	} {
		_, _, err := setupCodexKeys([]byte(tc.old), false)
		if err != tc.err {
			t.Errorf("%q: got %v, want %v", tc.old, err, tc.err)
		}
	}
}

func TestSetupKeysFlagsAndReports(t *testing.T) {
	home := setupTestHome(t)
	setupTestMkdir(t, path.Join(home, ".claude"))
	setupTestMkdir(t, path.Join(home, ".codex"))
	for _, flags := range [][]string{
		{"--keys"}, {"--keys", "--remove"}, {"--keys", "--no-hooks", "--statusline"},
		{"--keys", "--no-hooks", "--remove", "--plugin"}, {"--keys", "--check", "--agent", "pi"},
		{"--keys", "--dry-run", "--no-agents", "--path"},
	} {
		code, _, _ := runCLI(t, Env{Getenv: os.Getenv}, append([]string{"setup"}, flags...)...)
		if code != 2 {
			t.Errorf("usage %v: %d", flags, code)
		}
	}
	for _, mode := range []string{"--check", "--dry-run"} {
		report := setupTestOK(t, mode, "--agent", "claude", "--agent", "codex", "--keys", "--statusline", "--plugin")
		var kinds []string
		for _, target := range report.Targets {
			kinds = append(kinds, target.Kind)
			if target.Changed || target.Add == nil || target.Remove == nil {
				t.Fatalf("unexpected preview: %+v", target)
			}
		}
		if !reflect.DeepEqual(kinds, []string{"hooks", "docs", "statusline", "plugin", "keys", "hooks", "notify", "rules", "docs", "keys"}) {
			t.Fatalf("unexpected target order: %v", kinds)
		}
	}
	apply := setupTestOK(t, "--keys", "--no-hooks", "--no-docs")
	if len(apply.Targets) != 2 {
		t.Fatalf("isolated apply: %+v", apply)
	}
	for _, target := range apply.Targets {
		if target.Kind != proto.SetupKeys || target.Action != proto.SetupCreate || target.Status != proto.SetupOK || !target.Changed || len(target.Add) != 1 {
			t.Fatalf("create target: %+v", target)
		}
	}
	check := setupTestOK(t, "--check", "--keys", "--no-hooks", "--no-docs")
	for _, target := range check.Targets {
		if target.Status != proto.SetupOK || len(target.Add) != 0 || len(target.Remove) == 0 {
			t.Fatalf("installed target: %+v", target)
		}
	}
	removed := setupTestOK(t, "--remove", "--keys", "--no-hooks", "--no-docs")
	for i, target := range removed.Targets {
		if !target.Changed || target.Action != proto.SetupUpdate || !reflect.DeepEqual(target.Remove, check.Targets[i].Remove) {
			t.Fatalf("removed target: %+v", target)
		}
	}
}
