package helper

import (
	"encoding/json"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestCodexChatChangesFixture(t *testing.T) {
	lines := imageFixture(t, "codex-cards")
	rows, _, _ := (codexAgent{}).ChatRecord(lines[0])
	if len(rows) != 8 {
		t.Fatalf("got %d rows, want 8", len(rows))
	}
	for i, want := range []struct {
		name, patch    string
		added, removed int
	}{
		{"/workspace/a", "@@ -0,0 +1,2 @@\n+one\n+two", 2, 0},
		{"/workspace/b", "@@ -1,2 +0,0 @@\n-x\n-y", 0, 2},
		{"/workspace/renamed", "@@ -1,1 +1,1 @@\n-old\n+new\n", 1, 1},
		{"/workspace/d", "@@ -1,2 +1,2 @@\n-old\n+new\n same\n", 1, 1},
	} {
		use, result := rows[i*2], rows[i*2+1]
		// /bad/../path sorts before /workspace/* and occupies ordinal zero.
		suffix := string(rune('1' + i))
		if use.Kind != proto.ChatKindToolUse || use.Tool != "apply_patch" || !use.Nested || use.Command || use.Script || use.Summary != want.name || use.Text != want.name || !strings.HasSuffix(use.ToolID, ":"+suffix) || use.At == "" {
			t.Fatalf("incorrect file use %d: %+v", i, use)
		}
		if result.Kind != proto.ChatKindToolResult || result.ToolID != use.ToolID || result.Error || result.Text != "" || result.Added == nil || result.Removed == nil || *result.Added != want.added || *result.Removed != want.removed || result.Patch != want.patch || result.At != use.At {
			t.Fatalf("incorrect file result %d: %+v", i, result)
		}
	}
	for i, want := range []string{"/workspace/spaced shot.png", "https://example.test/shot.png"} {
		rows, _, _ := (codexAgent{}).ChatRecord(lines[i+1])
		if len(rows) != 2 || rows[0].Tool != "view_image" || !rows[0].Nested || rows[0].Summary != want || rows[0].Text != want || rows[1].ToolID != rows[0].ToolID || rows[1].Kind != proto.ChatKindToolResult || rows[1].Text != "" || rows[1].Images != 0 {
			t.Fatalf("incorrect image view: %+v", rows)
		}
	}
}

func fileChangeRecord(t *testing.T, change any, status string) []byte {
	t.Helper()
	line, err := json.Marshal(map[string]any{"ordinal": 1, "type": "event_msg", "payload": map[string]any{"type": "item_completed", "item": map[string]any{"type": "FileChange", "id": "exec-00000000-0000-4000-a000-000000000001", "changes": map[string]any{"/workspace/file": change}, "status": status, "stdout": "ignored stdout", "stderr": "fixed failure"}}})
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func TestCodexChatChangeEdgeCases(t *testing.T) {
	for _, tc := range []struct {
		name           string
		change         any
		known          bool
		added, removed int
		patch          string
	}{
		{"empty add", map[string]any{"type": "add", "content": ""}, true, 0, 0, "@@ -0,0 +1,0 @@"},
		{"empty delete", map[string]any{"type": "delete", "content": ""}, true, 0, 0, ""},
		{"add no newline", map[string]any{"type": "add", "content": "a"}, true, 1, 0, "@@ -0,0 +1,1 @@\n+a"},
		{"delete trailing newline", map[string]any{"type": "delete", "content": "a\n"}, true, 0, 1, "@@ -1,1 +0,0 @@\n-a"},
		{"blank lines", map[string]any{"type": "add", "content": "\n\n"}, true, 2, 0, "@@ -0,0 +1,2 @@\n+\n+"},
		{"no content", map[string]any{"type": "add"}, false, 0, 0, ""},
		{"bad content", map[string]any{"type": "delete", "content": 7}, false, 0, 0, ""},
		{"null diff", map[string]any{"type": "update", "unified_diff": nil}, false, 0, 0, ""},
		{"empty diff", map[string]any{"type": "update", "unified_diff": ""}, true, 0, 0, ""},
		{"large patch", map[string]any{"type": "add", "content": strings.Repeat("x\n", proto.MaxChatPatchBytes)}, true, proto.MaxChatPatchBytes, 0, ""},
		{"large update", map[string]any{"type": "update", "unified_diff": strings.Repeat("+x\n-y\n", proto.MaxChatPatchBytes)}, true, proto.MaxChatPatchBytes, proto.MaxChatPatchBytes, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, _, _ := (codexAgent{}).ChatRecord(fileChangeRecord(t, tc.change, "completed"))
			if len(rows) != 2 {
				t.Fatalf("got %d rows", len(rows))
			}
			r := rows[1]
			if (r.Added != nil) != tc.known || (r.Removed != nil) != tc.known || tc.known && (*r.Added != tc.added || *r.Removed != tc.removed) || r.Patch != tc.patch {
				t.Fatalf("incorrect stats: added=%v removed=%v patch length=%d", r.Added, r.Removed, len(r.Patch))
			}
		})
	}
	for _, status := range []string{"failed", "declined", "in_progress", ""} {
		rows, _, _ := (codexAgent{}).ChatRecord(fileChangeRecord(t, map[string]any{"type": "add", "content": "x"}, status))
		if len(rows) != 2 || !rows[1].Error || rows[1].Text != "fixed failure" {
			t.Fatalf("missing failure: %+v", rows)
		}
	}
	base := fileChangeRecord(t, map[string]any{"type": "add", "content": "x"}, "completed")
	for _, bad := range []string{"call_direct", "exec-00000000-0000-1000-a000-000000000001"} {
		line := strings.ReplaceAll(string(base), "exec-00000000-0000-4000-a000-000000000001", bad)
		if rows, _, _ := (codexAgent{}).ChatRecord([]byte(line)); len(rows) != 0 {
			t.Fatal("direct/non-v4 call generated nested rows")
		}
	}
	for _, bad := range []string{"relative", "/path/../file", "/path\nfile", strings.Repeat("/a", 2100)} {
		line := fileChangeRecord(t, map[string]any{"type": "update", "unified_diff": "+x", "move_path": bad}, "completed")
		if rows, _, _ := (codexAgent{}).ChatRecord(line); len(rows) != 0 {
			t.Fatal("invalid moved path generated rows")
		}
	}
}

func TestCodexImageViewFallback(t *testing.T) {
	const id = "exec-00000000-0000-4000-a000-000000000001"
	for _, name := range []string{"file:///a/../b", "file:///bad%zz", "file://remote/a", "file:///a?query", "file:///a#fragment", "relative.png", "https://example.test/" + strings.Repeat("x", 1024)} {
		raw, _ := json.Marshal(map[string]any{"id": id, "path": name})
		rows := codexChatImageRows(raw)
		if len(rows) != 2 || rows[0].Summary != chatSummary(name) || rows[0].Text != chatSummary(name) {
			t.Fatal("incorrect image path fallback")
		}
	}
	if rows := codexChatImageRows([]byte(`{"id":"call_direct","path":"file:///a"}`)); len(rows) != 0 {
		t.Fatal("direct image view duplicated")
	}
}

func TestCodexPTCCardScripts(t *testing.T) {
	for _, script := range []string{
		`await tools.apply_patch("patch");`,
		`image(await tools.view_image({path:"/a"}));`,
		`await tools.exec_command(a); await tools.write_stdin(b); await tools.apply_patch(c); await tools.view_image(d);`,
	} {
		for _, paginated := range []bool{false, true} {
			row := proto.ChatRow{Tool: "exec", Text: script}
			if !codexPTCLabel(&row) {
				t.Fatal("card script not recognized")
			}
			payload, _ := json.Marshal(map[string]any{"type": "custom_tool_call", "call_id": "call_script", "name": "exec", "input": script})
			parsed := codexChatTool(payload, paginated)
			if parsed.Script != paginated || parsed.Tool != row.Tool || parsed.Summary != row.Summary || parsed.Text != script {
				t.Fatalf("incorrect script label: %+v", parsed)
			}
		}
	}
	row := proto.ChatRow{Tool: "exec", Text: `await tools.apply_patch(a); await tools.web__run(b);`}
	if codexPTCLabel(&row) {
		t.Fatal("mixed script marked as card script")
	}
}

func TestChatPatchEscapingLimit(t *testing.T) {
	// A patch below 64 KiB can still exceed the row limit after JSON escaping.
	row := proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "x", Patch: strings.Repeat("\x00", proto.MaxChatPatchBytes), Text: "result"}
	limited, n := limitChatRowSized(row)
	if n > proto.MaxChatRowBytes || limited.Patch != "" || limited.Text != "result" {
		t.Fatal("oversized escaped patch not dropped intact")
	}
}
