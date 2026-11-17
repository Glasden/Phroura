package helper

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestPiChatFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/pi/session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var rows []proto.ChatRow
	var cwd string
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		group, meta, _ := (piAgent{}).ChatRecord(line)
		rows = append(rows, group...)
		if meta != nil {
			cwd = meta.CWD
		}
	}
	var kinds []string
	for _, row := range rows {
		kinds = append(kinds, row.Kind)
		if row.At == "" {
			t.Errorf("row without timestamp: %+v", row)
		}
	}
	want := []string{proto.ChatKindUser, proto.ChatKindToolUse, proto.ChatKindToolResult, proto.ChatKindText, proto.ChatKindNotice}
	if !reflect.DeepEqual(kinds, want) || cwd != "/home/u/proj" {
		t.Fatalf("rows or metadata unreadable: %v, %q", kinds, cwd)
	}
	if rows[1].ToolID == "" || rows[1].ToolID != rows[2].ToolID || rows[1].Text != "ls" || rows[2].Text != "notes.txt\n" || rows[4].Notice != proto.ChatNoticeTurnEnd {
		t.Fatalf("unexpected text, tool pairing, or completion: %+v", rows)
	}
}

const piTestHeader = `{"type":"session","version":3,"id":"probe-session","cwd":"/home/u/box"}` + "\n"

func piTestUser(id, parent, text string) string {
	return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","message":{"role":"user","content":"` + text + `"}}`
}

func TestPiChatTreeHistory(t *testing.T) {
	name := filepath.Join(t.TempDir(), "session.jsonl")
	data := piTestHeader + piTestUser("base", "", "base") + "\n" +
		piTestUser("left", "base", "left") + "\n" +
		"{malformed}\n" + piTestUser("right", "base", "right")
	if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tree := piChatTree{forward: chatForward{f: f}, entries: make(map[string]*piChatNode)}
	if err := tree.read(t.Context(), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if tree.last != tree.entries["left"] || tree.entries["right"] != nil {
		t.Fatal("incomplete JSONL line changed the branch index")
	}
	if _, err := f.WriteAt([]byte("\n"), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if err := tree.read(t.Context(), int64(len(data)+1)); err != nil {
		t.Fatal(err)
	}
	if tree.last == nil || tree.last != tree.entries["right"] {
		t.Fatal("the completed entry did not become the latest saved leaf")
	}
	for _, leaf := range []string{"left", "right"} {
		spans, _ := piChatSuffix(tree.entries[leaf], nil)
		branch := append([]chatRecordRange{tree.header}, spans...)
		page, _, _, _, err := chatBackwardBranch(t.Context(), f, piAgent{}, branch, tree.end, 1)
		if err != nil || len(page.Rows) != 1 || page.Rows[0].Text != leaf {
			t.Fatalf("leaf %s: %+v, %v", leaf, page, err)
		}
		older, _, _, _, err := chatBackwardBranch(t.Context(), f, piAgent{}, branch, page.Start, 10)
		if err != nil || older.Start != 0 || len(older.Rows) != 1 || older.Rows[0].Text != "base" {
			t.Fatalf("older page from leaf %s: %+v, %v", leaf, older, err)
		}
	}
	if spans, extends := piChatSuffix(tree.entries["left"], tree.entries["right"]); extends || len(spans) != 2 {
		t.Fatal("branch-only move must replace the previous paths")
	}
	if spans, extends := piChatSuffix(tree.entries["right"], tree.entries["base"]); !extends || len(spans) != 1 {
		t.Fatal("child appended to last active node should report a delta")
	}
}

func TestPiChatEntryPrefix(t *testing.T) {
	line := piTestUser("oversized", "base", strings.Repeat("x", maxPiChatPrefix))
	entry := piChatEntryPrefix([]byte(line)[:maxPiChatPrefix])
	if entry.ID != "oversized" || entry.ParentID != "base" || entry.Type != "message" {
		t.Fatalf("lost the link of an oversized message: %+v", entry)
	}
}

func TestPiChatTarget(t *testing.T) {
	base := &piChatNode{span: chatRecordRange{10, 20}}
	child := &piChatNode{span: chatRecordRange{20, 30}, parent: base}
	tree := &piChatTree{entries: map[string]*piChatNode{"base": base, "child": child}, last: child}
	for _, tc := range []struct {
		name        string
		live        bool
		leaf        string
		selected    *piChatNode
		initialized bool
		legacy      bool
		want        *piChatNode
	}{
		{"no pane", false, "base", nil, false, false, child},
		{"pane's leaf", true, "base", nil, false, false, base},
		{"no entries yet", true, "", nil, false, false, nil},
		// The leaf was appended after the read: the first page stands on the last
		// entry read, rather than on the root with the whole branch to append.
		{"newer leaf, first page", true, "later", nil, false, false, child},
		{"newer leaf, later read", true, "later", base, true, false, base},
		{"legacy", true, "base", nil, false, true, child},
	} {
		tree.legacy = tc.legacy
		if got := piChatTarget(tree, tc.live, tc.leaf, tc.selected, tc.initialized); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
