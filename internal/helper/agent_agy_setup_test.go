package helper

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestAgyHooksPlan(t *testing.T) {
	const legacy = `{"SessionStart":[{"type":"command","command":"phroura hook agy old","timeout":1}]}`
	current := []byte(proto.AgyHooksValue)
	for _, tc := range []struct {
		name, input, op string
		conflict        bool
	}{
		{"insert", `{"user": {"private": "SENTINEL"}}`, proto.SetupOpInsert, false},
		{"equal", `{"phroura":` + string(current) + `}`, "", false},
		{"legacy", `{"user": 17, "phroura":` + legacy + `}`, proto.SetupOpReplace, false},
		{"disabled", `{"phroura":{"enabled":false,"Stop":[]}}`, "", true},
		{"foreign", `{"phroura":{"Stop":[{"command":"echo SENTINEL"}]}}`, "", true},
		{"invalid", `{"phroura":null}`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, bom := range []bool{false, true} {
				old := []byte(tc.input)
				if bom {
					old = append(bytes.Clone(utf8BOM), old...)
				}
				next, changes, err := setupAgyHooksPlan(old, false)
				if tc.conflict {
					if err == nil || err.Error() != proto.SetupMessageNamedHooksConflict {
						t.Fatal("conflict", err)
					}
					kept, removal, err := setupAgyHooksPlan(old, true)
					if err != nil || !bytes.Equal(kept, old) || len(removal) != 1 || removal[0].Op != proto.SetupOpKeep || removal[0].Reason != proto.SetupKeepModified || removal[0].Text != "" {
						t.Fatal("modified removal", removal, err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if tc.op == "" {
					if len(changes) != 0 || !bytes.Equal(next, old) {
						t.Fatal("equal rewritten")
					}
				} else if len(changes) != 1 || changes[0].Op != tc.op || changes[0].Pointer != "/phroura" {
					t.Fatal("plan", changes)
				}
				if bom != bytes.HasPrefix(next, utf8BOM) {
					t.Fatal("BOM changed")
				}
				if tc.name == "legacy" && !bytes.Contains(next, []byte(`"user": 17`)) {
					t.Fatal("user key changed")
				}
				for _, ch := range changes {
					if strings.Contains(ch.Text, "SENTINEL") {
						t.Fatal("reported user content")
					}
				}
				removed, removals, err := setupAgyHooksPlan(next, true)
				if err != nil || len(removals) != 1 || removals[0].Op != proto.SetupOpDelete || removals[0].Pointer != "/phroura" {
					t.Fatal("remove", removals, err)
				}
				var obj map[string]any
				if json.Unmarshal(bytes.TrimPrefix(removed, utf8BOM), &obj) != nil || obj["phroura"] != nil || bom != bytes.HasPrefix(removed, utf8BOM) {
					t.Fatal("bad removal")
				}
				if tc.name == "insert" && !bytes.Contains(removed, []byte(`"user": {"private": "SENTINEL"}`)) {
					t.Fatal("user bytes changed")
				}
			}
		})
	}
	// Values compare by JSON meaning, including reordered keys/numeric formatting.
	reordered := strings.ReplaceAll(string(current), `"timeout":3`, `"timeout":3.0`)
	var object map[string]any
	if json.Unmarshal([]byte(reordered), &object) != nil {
		t.Fatal("invalid current")
	}
	encoded, _ := json.Marshal(object)
	old := []byte(`{"phroura":` + string(encoded) + `}`)
	next, ch, err := setupAgyHooksPlan(old, false)
	if err != nil || len(ch) != 0 || !bytes.Equal(old, next) {
		t.Fatal("value comparison", ch, err)
	}
	old = []byte(`{"phroura":` + legacy + `}`)
	_, ch, err = setupAgyHooksPlan(old, true)
	if err != nil || len(ch) != 1 || ch[0].Op != proto.SetupOpDelete || ch[0].Text != "" {
		t.Fatal("legacy removal", ch, err)
	}
	for _, invalid := range []string{`[]`, `{"phroura":{},"phroura":{}}`, `{`} {
		if _, _, err := setupAgyHooksPlan([]byte(invalid), false); err == nil {
			t.Fatal("invalid JSON accepted")
		}
	}
}

func TestAgySetupProbeAndLifecycle(t *testing.T) {
	home := setupTestHome(t)
	dir := path.Join(home, "custom")
	setupTestMkdir(t, dir)
	args := []string{"--agent", proto.AgentAgy, "--agent-dir", proto.AgentAgy + "=" + dir}
	for _, mode := range []string{"", "--check", "--dry-run", "--remove"} {
		flags := append([]string{}, args...)
		if mode != "" {
			flags = append(flags, mode)
		}
		r := setupTestOK(t, flags...)
		if len(r.Targets) != 1 || r.Targets[0].Kind != proto.SetupDirectory || r.Targets[0].Path != dir || r.Targets[0].Status != proto.SetupSkipped || r.Targets[0].Message != proto.SetupMessageAgentNotRun || r.Targets[0].Action != proto.SetupNone {
			t.Fatal("probe", r)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatal("probe created files")
		}
	}
	setupTestMkdir(t, path.Join(dir, "config"))
	check := setupTestOK(t, append(args, "--check")...)
	if len(check.Targets) != 2 || check.Targets[0].Action != proto.SetupCreate || check.Targets[0].Kind != proto.SetupHooks || check.Targets[1].Kind != proto.SetupDocs {
		t.Fatal("targets", check)
	}
	applied := setupTestOK(t, args...)
	if !applied.Targets[0].Changed || !applied.Targets[1].Changed {
		t.Fatal("not applied")
	}
	if setupTestRead(t, path.Join(dir, "config/skills/phroura/SKILL.md")) != string(setupSkill) {
		t.Fatal("wrong skill")
	}
	if err := os.Remove(path.Join(dir, "config/hooks.json")); err != nil {
		t.Fatal(err)
	}
	preview := setupTestOK(t, append(args, "--check")...)
	for _, change := range preview.Targets[1].Remove {
		if change.Op == proto.SetupOpRmdir && change.Path == path.Join(dir, "config") {
			t.Fatal("cleanup crossed probe boundary")
		}
	}
	setupTestOK(t, append(args, "--remove")...)
	if info, err := os.Stat(path.Join(dir, "config")); err != nil || !info.IsDir() {
		t.Fatal("removed config probe")
	}
	if _, err := os.Stat(path.Join(dir, "config/skills")); !os.IsNotExist(err) {
		t.Fatal("skills not cleaned")
	}
	if _, err := os.Stat(path.Join(dir, "config/hooks.json")); !os.IsNotExist(err) {
		t.Fatal("remove created hooks file")
	}
	setupTestWrite(t, path.Join(dir, "config/hooks.json"), `{"phroura":`+proto.AgyHooksValue+`}`)
	setupTestOK(t, append(args, "--remove")...)
	if data := setupTestRead(t, path.Join(dir, "config/hooks.json")); !json.Valid([]byte(data)) || strings.Contains(data, "phroura") {
		t.Fatal("hooks not removed")
	}
}

func TestAgyProtocolHooks(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### agy（")
	if !ok {
		t.Fatal("missing agy appendix")
	}
	_, example, ok := strings.Cut(section, "```json\n")
	if !ok {
		t.Fatal("missing JSON vector")
	}
	example, _, _ = strings.Cut(example, "\n```")
	var object map[string]json.RawMessage
	if json.Unmarshal([]byte(example), &object) != nil || !setupJSONEqual(object["phroura"], []byte(proto.AgyHooksValue)) {
		t.Fatal("installed hooks differ from protocol appendix B")
	}
}
