//go:build linux

package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"strings"
	"syscall"
	"testing"

	"phroura/internal/proto"
)

func chatTurnPeer(t *testing.T, agent, data, file string) (*servePeer, proto.ChatTurnFileParams) {
	t.Helper()
	name := chatTestFile(t, data)
	if agent == proto.AgentCodex {
		name = path.Join(t.TempDir(), "sessions", "2026", "11", "12", "rollout-turn.jsonl")
		writeTestFile(t, name, data)
	}
	env := testMethodEnv(t)
	f, _, identity, err := openChatFile(name, env)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	peer := newServePeer(t, env)
	peer.hello(t)
	return peer, proto.ChatTurnFileParams{Agent: agent, Record: name, File: identity, Path: file, Changes: []proto.ChatTurnChange{{ToolID: "tool_turn"}}}
}

func chatTurnClaudeLine(name string, original any) string {
	record := map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "tool_turn", "content": "private-tool-sentinel"}}}, "toolUseResult": map[string]any{"filePath": name, "originalFile": original}}
	b, _ := json.Marshal(record)
	return string(b) + "\n"
}

func chatTurnGet(t *testing.T, peer *servePeer, p proto.ChatTurnFileParams) (proto.ChatTurnFileResult, proto.ChatTurnFileChange) {
	t.Helper()
	var file proto.ChatTurnFileResult
	if err := peer.call(proto.MethodChatTurnFile, p, &file); err != nil {
		t.Fatal(err)
	}
	var changes proto.ChatTurnChangesResult
	if err := peer.call(proto.MethodChatTurnChanges, proto.ChatTurnChangesParams{Agent: p.Agent, Record: p.Record, File: p.File, Files: []proto.ChatTurnFileSpec{{Path: p.Path, Changes: p.Changes}}}, &changes); err != nil {
		t.Fatal(err)
	}
	if len(changes.Files) != 1 {
		t.Fatal("missing change result")
	}
	return file, changes.Files[0]
}

func TestChatTurnClaudeFixtureServe(t *testing.T) {
	data, err := os.ReadFile("testdata/chat/claude-turn.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	data = bytes.ReplaceAll(data, []byte("/workspace/proj"), []byte(root))
	lines := bytes.SplitAfter(data, []byte{'\n'})
	main, css := path.Join(root, "main.py"), path.Join(root, "style.css")
	writeTestFile(t, main, "private-now-sentinel\n")
	writeTestFile(t, css, "new css\n")
	peer, p := chatTurnPeer(t, "claude", string(data), main)
	p.Changes = []proto.ChatTurnChange{{ToolID: "toolu_mock_4_0"}, {Offset: 1, ToolID: "ignored-later-invalid-change"}}
	var original struct {
		Result struct {
			Original string `json:"originalFile"`
		} `json:"toolUseResult"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(lines[0]), &original); err != nil {
		t.Fatal(err)
	}
	got, change := chatTurnGet(t, peer, p)
	if got.Unknown || got.Old == nil || *got.Old != original.Result.Original || got.New == nil || *got.New != "private-now-sentinel\n" || change.Status != proto.ChatTurnModified || change.Additions == nil {
		t.Fatal("fixture Edit not reconstructed")
	}
	cssChanges := []proto.ChatTurnChange{{Offset: int64(len(lines[0]) + len(lines[1])), ToolID: "toolu_mock_7_0"}}
	p.Path, p.Changes = css, cssChanges
	got, change = chatTurnGet(t, peer, p)
	if got.Unknown || got.Old != nil || change.Status != proto.ChatTurnAdded || change.Additions == nil || *change.Additions != 1 || *change.Deletions != 0 {
		t.Fatal("fixture Write-create not added")
	}
	// Order follows the request, even when one of the changes cannot be read.
	var result proto.ChatTurnChangesResult
	if err := peer.call(proto.MethodChatTurnChanges, proto.ChatTurnChangesParams{Agent: p.Agent, Record: p.Record, File: p.File, Files: []proto.ChatTurnFileSpec{{Path: css, Changes: cssChanges}, {Path: main, Changes: []proto.ChatTurnChange{{Offset: 1, ToolID: "toolu_mock_4_0"}}}}}, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 2 || result.Files[0].Path != css || result.Files[0].Status != proto.ChatTurnAdded || result.Files[1].Path != main || result.Files[1].Status != proto.ChatTurnUnknown {
		t.Fatal("order or per-file failure lost")
	}
	if peer.logs.String() != "" {
		t.Fatal("file contents generated diagnostics")
	}
}

func TestChatTurnClaudeUnknownServe(t *testing.T) {
	for _, kind := range []string{"two results", "missing original", "wrong original", "path mismatch", "tool mismatch", "wrong type", "offset", "eof", "unfinished", "overlong"} {
		t.Run(kind, func(t *testing.T) {
			name := path.Join(t.TempDir(), "file")
			writeTestFile(t, name, "private-new-sentinel\n")
			var record map[string]any
			json.Unmarshal([]byte(chatTurnClaudeLine(name, "private-old-sentinel\n")), &record)
			switch kind {
			case "two results":
				record["message"].(map[string]any)["content"] = []any{map[string]any{"type": "tool_result", "tool_use_id": "tool_turn"}, map[string]any{"type": "tool_result", "tool_use_id": "other"}}
			case "missing original":
				delete(record["toolUseResult"].(map[string]any), "originalFile")
			case "wrong original":
				record["toolUseResult"].(map[string]any)["originalFile"] = 42
			case "path mismatch":
				record["toolUseResult"].(map[string]any)["filePath"] = "/other"
			case "wrong type":
				record["type"] = "assistant"
			}
			b, _ := json.Marshal(record)
			data := string(b) + "\n"
			if kind == "unfinished" {
				data = string(b)
			}
			if kind == "overlong" {
				data = strings.Repeat(" ", proto.MaxChatLineBytes) + "\n"
			}
			peer, p := chatTurnPeer(t, "claude", data, name)
			if kind == "offset" {
				p.Changes[0].Offset = 1
			}
			if kind == "eof" {
				p.Changes[0].Offset = int64(len(data))
			}
			if kind == "tool mismatch" {
				p.Changes[0].ToolID = "other"
			}
			got, change := chatTurnGet(t, peer, p)
			if !got.Unknown || got.Old != nil || got.New == nil || *got.New != "private-new-sentinel\n" || change.Status != proto.ChatTurnUnknown || change.Additions != nil || change.Deletions != nil {
				t.Fatal("not isolated as unknown with new content")
			}
			if peer.logs.String() != "" {
				t.Fatal("file/record content leaked into logs")
			}
		})
	}
}

func TestChatTurnCallErrorsServe(t *testing.T) {
	name := path.Join(t.TempDir(), "file")
	peer, base := chatTurnPeer(t, "claude", chatTurnClaudeLine(name, nil), name)
	for _, tc := range []struct {
		name string
		edit func(*proto.ChatTurnFileParams)
		code int
	}{
		{"identity", func(p *proto.ChatTurnFileParams) { p.File = "0:0" }, proto.CodeNotFound},
		{"record missing", func(p *proto.ChatTurnFileParams) { p.Record = path.Join(path.Dir(p.Record), "missing.jsonl") }, proto.CodeNotFound},
		{"rejected path", func(p *proto.ChatTurnFileParams) { p.Record = "/unrecognized.jsonl" }, proto.CodeNotFound},
		{"unsupported", func(p *proto.ChatTurnFileParams) { p.Agent = "gemini" }, proto.CodeUnsupported},
		{"unregistered", func(p *proto.ChatTurnFileParams) { p.Agent = "new-agent" }, proto.CodeUnsupported},
		{"bad offset", func(p *proto.ChatTurnFileParams) {
			p.Changes = []proto.ChatTurnChange{{Offset: -1, ToolID: "tool_turn"}}
		}, proto.CodeInvalidParams},
		{"unclean path", func(p *proto.ChatTurnFileParams) { p.Path = "/some/../file" }, proto.CodeInvalidParams},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			tc.edit(&p)
			requireCode(t, peer.call(proto.MethodChatTurnFile, p, nil), tc.code)
			requireCode(t, peer.call(proto.MethodChatTurnChanges, proto.ChatTurnChangesParams{Agent: p.Agent, Record: p.Record, File: p.File, Files: []proto.ChatTurnFileSpec{{Path: p.Path, Changes: p.Changes}}}, nil), tc.code)
		})
	}
	// A replacement inode invalidates the identity even with the same record path.
	replacement := base.Record + ".replacement"
	writeTestFile(t, replacement, chatTurnClaudeLine(name, nil))
	if err := os.Rename(replacement, base.Record); err != nil {
		t.Fatal(err)
	}
	requireCode(t, peer.call(proto.MethodChatTurnFile, base, nil), proto.CodeNotFound)
	if peer.logs.String() != "" {
		t.Fatal("errors produced diagnostics")
	}
}

func TestChatTurnNowServe(t *testing.T) {
	for _, kind := range []string{"symlink", "directory", "fifo", "added", "deleted", "both missing", "unchanged", "large old", "large new", "large binary", "binary nul", "binary utf8", "encoded cap", "over comparison limit"} {
		t.Run(kind, func(t *testing.T) {
			name := path.Join(t.TempDir(), "file")
			var old any = "private-old-sentinel\n"
			now := "private-new-sentinel\n"
			exists := true
			switch kind {
			case "added":
				old = nil
			case "deleted":
				exists = false
			case "both missing":
				old = nil
				exists = false
			case "unchanged":
				now = old.(string)
			case "large old":
				old = strings.Repeat("x", maxGitContent+1)
			case "large new":
				now = strings.Repeat("x", maxGitContent+1)
			case "large binary":
				now = strings.Repeat("\x00", maxGitContent+1)
			case "binary nul":
				now = "secret\x00sentinel"
			case "binary utf8":
				now = string([]byte{255, 254})
			case "encoded cap":
				old = strings.Repeat("\x01", maxGitContent)
				now = old.(string)
			case "over comparison limit":
				now = strings.Repeat("x", maxChatTurnContent+1)
			}
			switch kind {
			case "directory":
				if err := os.Mkdir(name, 0700); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				chatTurnFIFO(t, name)
			case "symlink":
				target := name + ".target"
				writeTestFile(t, target, now)
				if err := os.Symlink(target, name); err != nil {
					t.Fatal(err)
				}
			default:
				if exists {
					writeTestFile(t, name, now)
				}
			}
			peer, p := chatTurnPeer(t, "claude", chatTurnClaudeLine(name, old), name)
			file, change := chatTurnGet(t, peer, p)
			switch kind {
			case "directory", "fifo":
				if !file.Unknown || change.Status != proto.ChatTurnUnknown {
					t.Fatal("nonregular file known")
				}
			case "large old", "large new", "large binary", "over comparison limit":
				if !file.Truncated || file.Binary || change.Binary || file.Unknown || change.Additions != nil || change.Deletions != nil || change.Status != proto.ChatTurnModified {
					t.Fatal("large side handling")
				}
				if kind == "large old" && (file.Old != nil || file.New == nil) || kind != "large old" && (file.New != nil || file.Old == nil) {
					t.Fatal("wrong large side suppressed")
				}
			case "binary nul", "binary utf8":
				if !file.Binary || file.New != nil || !change.Binary || change.Additions != nil || change.Deletions != nil {
					t.Fatal("binary side handling")
				}
			case "encoded cap":
				if !file.Truncated || file.Old != nil || file.New != nil || change.Status != proto.ChatTurnUnchanged {
					t.Fatal("encoded cap")
				}
			default:
				want := proto.ChatTurnModified
				if kind == "added" {
					want = proto.ChatTurnAdded
				}
				if kind == "deleted" {
					want = proto.ChatTurnDeleted
				}
				if kind == "both missing" || kind == "unchanged" {
					want = proto.ChatTurnUnchanged
				}
				if file.Unknown || change.Status != want || change.Additions == nil || change.Deletions == nil {
					t.Fatal("incorrect now comparison")
				}
				if kind == "symlink" && (file.New == nil || *file.New != now) {
					t.Fatal("symlink not followed")
				}
			}
			if peer.logs.String() != "" {
				t.Fatal("contents generated diagnostics")
			}
		})
	}
}

func TestChatTurnRereadsServe(t *testing.T) {
	name := path.Join(t.TempDir(), "file")
	writeTestFile(t, name, "new\n")
	peer, p := chatTurnPeer(t, "claude", chatTurnClaudeLine(name, "old\n"), name)
	chatTurnGet(t, peer, p)
	writeTestFile(t, name, "other\n")
	writeTestFile(t, p.Record, chatTurnClaudeLine(name, "earlier\n"))
	file, _ := chatTurnGet(t, peer, p)
	if file.Old == nil || *file.Old != "earlier\n" || file.New == nil || *file.New != "other\n" {
		t.Fatal("record or file was cached")
	}
}

func TestChatTurnCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	name := path.Join(t.TempDir(), "file")
	writeTestFile(t, name, "content")
	if _, ok := chatTurnNow(ctx, name); ok {
		t.Fatal("canceled read")
	}
	if _, ok := chatTurnReversePatch(ctx, "new\n", "@@ -1 +1 @@\n-old\n+new\n"); ok {
		t.Fatal("canceled patch")
	}
}

func chatTurnFIFO(t *testing.T, name string) {
	t.Helper()
	if err := syscall.Mkfifo(name, 0600); err != nil {
		t.Fatal(err)
	}
}
