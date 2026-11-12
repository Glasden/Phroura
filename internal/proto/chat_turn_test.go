package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// TestChatTurnProtocolVectors: §6.18's examples decode, validate and come back
// as they were.
func TestChatTurnProtocolVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "### 6.18 ")
	if !ok {
		t.Fatal("missing section")
	}
	section, _, _ = strings.Cut(section, "### 6.19 ")
	counts := map[string]int{}
	for line := range strings.Lines(section) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var v any
		switch {
		case strings.HasPrefix(line, `{"agent":`) && strings.Contains(line, `"files":`):
			p := &ChatTurnChangesParams{}
			v = p
			if err := json.Unmarshal([]byte(line), p); err != nil || p.Validate() != nil {
				t.Fatalf("invalid turn changes request %s: %v", line, err)
			}
			counts["changes params"]++
		case strings.HasPrefix(line, `{"agent":`):
			p := &ChatTurnFileParams{}
			v = p
			if err := json.Unmarshal([]byte(line), p); err != nil || p.Validate() != nil {
				t.Fatalf("invalid turn file request %s: %v", line, err)
			}
			counts["file params"]++
		case strings.HasPrefix(line, `{"files":`):
			r := &ChatTurnChangesResult{}
			v = r
			if err := json.Unmarshal([]byte(line), r); err != nil || len(r.Files) == 0 {
				t.Fatalf("invalid turn changes result %s: %v", line, err)
			}
			for _, f := range r.Files {
				switch f.Status {
				case ChatTurnAdded, ChatTurnDeleted, ChatTurnModified, ChatTurnUnchanged, ChatTurnUnknown:
				default:
					t.Fatalf("status %q", f.Status)
				}
				if (f.Additions == nil) != (f.Deletions == nil) {
					t.Fatalf("counts come together: %s", line)
				}
			}
			counts["changes result"]++
		case strings.HasPrefix(line, `{"old":`):
			r := &ChatTurnFileResult{}
			v = r
			if err := json.Unmarshal([]byte(line), r); err != nil || r.Unknown && r.Old != nil {
				t.Fatalf("invalid turn file result %s: %v", line, err)
			}
			counts["file result"]++
		default:
			t.Fatalf("unexpected vector %s", line)
		}
		out, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		json.Unmarshal([]byte(line), &a)
		json.Unmarshal(out, &b)
		if !reflect.DeepEqual(a, b) {
			t.Errorf("roundtrip %s => %s", line, out)
		}
	}
	want := map[string]int{"changes params": 1, "file params": 1, "changes result": 1, "file result": 2}
	if !reflect.DeepEqual(counts, want) {
		t.Fatalf("vectors %v, want %v", counts, want)
	}
}

// TestChatTurnParamsValidate: what §6.18 turns away.
func TestChatTurnParamsValidate(t *testing.T) {
	change := []ChatTurnChange{{Offset: 1, ToolID: "t"}}
	good := func() ChatTurnChangesParams {
		return ChatTurnChangesParams{Agent: "claude", Record: "/r/a.jsonl", File: "1:2", Files: []ChatTurnFileSpec{{Path: "/w/a", Changes: change}}}
	}
	for name, edit := range map[string]func(p *ChatTurnChangesParams){
		"agent":      func(p *ChatTurnChangesParams) { p.Agent = "No Agent" },
		"relative":   func(p *ChatTurnChangesParams) { p.Record = "r/a.jsonl" },
		"unclean":    func(p *ChatTurnChangesParams) { p.Record = "/r/../a.jsonl" },
		"file":       func(p *ChatTurnChangesParams) { p.File = "x" },
		"no files":   func(p *ChatTurnChangesParams) { p.Files = nil },
		"same file":  func(p *ChatTurnChangesParams) { p.Files = append(p.Files, p.Files[0]) },
		"no changes": func(p *ChatTurnChangesParams) { p.Files[0].Changes = nil },
		"offset":     func(p *ChatTurnChangesParams) { p.Files[0].Changes = []ChatTurnChange{{Offset: -1, ToolID: "t"}} },
		"tool": func(p *ChatTurnChangesParams) {
			p.Files[0].Changes = []ChatTurnChange{{ToolID: strings.Repeat("t", 129)}}
		},
		"path":          func(p *ChatTurnChangesParams) { p.Files[0].Path = "/w/./a" },
		"too many":      func(p *ChatTurnChangesParams) { p.Files[0].Changes = make([]ChatTurnChange, MaxChatTurnChanges+1) },
		"too many file": func(p *ChatTurnChangesParams) { p.Files = make([]ChatTurnFileSpec, MaxChatTurnFiles+1) },
	} {
		p := good()
		edit(&p)
		if p.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p := good()
	if e := p.Validate(); e != nil {
		t.Fatal(e)
	}
	f := ChatTurnFileParams{Agent: "codex", Record: "/r/a.jsonl", File: "1:2", Path: "/w/a"}
	if f.Validate() == nil {
		t.Fatal("a file without changes accepted")
	}
}
