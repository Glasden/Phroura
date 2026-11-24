//go:build linux

package helper

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

type agyTurnTestLine struct {
	text   string
	toolID string
}

func agyTurnTestPlanner(step int, calls ...string) agyTurnTestLine {
	return agyTurnTestLine{text: fmt.Sprintf(`{"step_index":%d,"source":"MODEL","type":"PLANNER_RESPONSE","tool_calls":[%s]}`+"\n", step, strings.Join(calls, ","))}
}

func agyTurnTestResult(step int, status, text string) agyTurnTestLine {
	return agyTurnTestLine{
		text:   fmt.Sprintf(`{"step_index":%d,"source":"TOOL","type":"GENERIC","status":%q,"content":%q}`+"\n", step, status, text),
		toolID: fmt.Sprintf("s%d", step),
	}
}

func agyTurnTestServe(t *testing.T, workspaceFile, contents string, lines []agyTurnTestLine) (*serveState, proto.ChatTurnFileParams) {
	t.Helper()
	writeTestFile(t, workspaceFile, contents)
	var record strings.Builder
	var changes []proto.ChatTurnChange
	for _, line := range lines {
		if line.toolID != "" {
			changes = append(changes, proto.ChatTurnChange{Offset: int64(record.Len()), ToolID: line.toolID})
		}
		record.WriteString(line.text)
	}
	name := agyTranscript(t.TempDir(), agyTestID)
	writeTestFile(t, name, record.String())
	env := Env{Getuid: os.Getuid}
	f, _, identity, err := openChatFile(name, env)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	s := &serveState{cli: &cli{env: env}}
	p := proto.ChatTurnFileParams{Agent: proto.AgentAgy, Record: name, File: identity, Path: workspaceFile, Changes: changes}
	return s, p
}

func TestAgyChatTurnBefore(t *testing.T) {
	file := path.Join(t.TempDir(), "edit.txt")
	call := func(name, args string) string {
		return fmt.Sprintf(`{"name":%q,"args":{%s}}`, name, args)
	}
	pathArg := fmt.Sprintf(`"Path":%q`, file)
	edit := call("edit_file", pathArg+`,"Target":"old","Replacement":"new"`)
	editPlanner := agyTurnTestPlanner(4, call("read_file", pathArg), edit)
	editOne := agyTurnTestResult(6, "DONE", "Created At: now\nCompleted At: now\nMade 1 replacement (+1/-1 lines)")
	editTwo := agyTurnTestResult(6, "DONE", "Made 2 replacements")
	write := agyTurnTestPlanner(1, call("write_file", pathArg+`,"Content":"start"`))
	writeResult := agyTurnTestResult(2, "DONE", "Created file.")
	overwrite := agyTurnTestPlanner(2, call("write_to_file", fmt.Sprintf(`"TargetFile":%q,"CodeContent":"final","Overwrite":true`, file)))
	overwriteResult := agyTurnTestResult(3, "DONE", "Created file.")
	replace := func(args string) agyTurnTestLine {
		return agyTurnTestPlanner(1, call("replace_file_content", pathArg+`,"TargetContent":"old","ReplacementContent":"new"`+args))
	}
	multi := agyTurnTestPlanner(1, call("multi_replace_file_content", pathArg+`,"ReplacementChunks":[{"TargetContent":"old","ReplacementContent":"middle"},{"TargetContent":"middle","ReplacementContent":"new"}]`))
	editResult := agyTurnTestResult(2, "DONE", "Edited file.")
	for _, tc := range []struct {
		name, now string
		lines     []agyTurnTestLine
		old       *string
		status    string
	}{
		{"one replacement", "new\n", []agyTurnTestLine{editPlanner, editOne}, new("old\n"), proto.ChatTurnModified},
		{"two replacements", "new\nnew\n", []agyTurnTestLine{editPlanner, editTwo}, new("old\nold\n"), proto.ChatTurnModified},
		{"wrong count", "new\nnew\n", []agyTurnTestLine{editPlanner, editOne}, nil, proto.ChatTurnUnknown},
		{"missing count", "new", []agyTurnTestLine{editPlanner, agyTurnTestResult(6, "DONE", "Edited file.")}, nil, proto.ChatTurnUnknown},
		{"failed result", "new", []agyTurnTestLine{editPlanner, agyTurnTestResult(6, "ERROR", "Made 1 replacement")}, nil, proto.ChatTurnUnknown},
		{"wrong result step", "new", []agyTurnTestLine{editPlanner, {text: editOne.text, toolID: "s5"}}, nil, proto.ChatTurnUnknown},
		{"wrong path takes priority", "new", []agyTurnTestLine{agyTurnTestPlanner(5, call("edit_file", fmt.Sprintf(`"Path":"/home/u/other.txt","TargetFile":%q,"Target":"old","Replacement":"new"`, file))), editOne}, nil, proto.ChatTurnUnknown},
		{"wrong parameter type", "new", []agyTurnTestLine{agyTurnTestPlanner(5, call("edit_file", pathArg+`,"Target":42,"Replacement":"new"`)), editOne}, nil, proto.ChatTurnUnknown},
		{"empty replacement", "new", []agyTurnTestLine{agyTurnTestPlanner(5, call("edit_file", pathArg+`,"Target":"old","Replacement":""`)), editOne}, nil, proto.ChatTurnUnknown},
		{"planner after result", "new", []agyTurnTestLine{editOne, editPlanner}, new("old"), proto.ChatTurnModified},
		{"no planner", "new", []agyTurnTestLine{editOne}, nil, proto.ChatTurnUnknown},
		{"replace file content", "new", []agyTurnTestLine{replace(`,"AllowMultiple":false`), editResult}, new("old"), proto.ChatTurnModified},
		{"allow multiple", "new", []agyTurnTestLine{replace(`,"AllowMultiple":true`), editResult}, nil, proto.ChatTurnUnknown},
		{"ambiguous replace file content", "new new", []agyTurnTestLine{replace(""), editResult}, nil, proto.ChatTurnUnknown},
		{"multi replace in reverse order", "new", []agyTurnTestLine{multi, editResult}, new("old"), proto.ChatTurnModified},
		{"ambiguous multi replace", "new middle", []agyTurnTestLine{multi, editResult}, nil, proto.ChatTurnUnknown},
		{"write file creates", "start", []agyTurnTestLine{write, writeResult}, nil, proto.ChatTurnAdded},
		{"different from written", "other", []agyTurnTestLine{write, writeResult}, nil, proto.ChatTurnUnknown},
		{"first write overwrites", "final", []agyTurnTestLine{overwrite, overwriteResult}, nil, proto.ChatTurnUnknown},
		{"previous write supplies overwritten content", "final", []agyTurnTestLine{write, writeResult, overwrite, overwriteResult}, nil, proto.ChatTurnAdded},
		{"previous edit cannot supply overwritten content", "final", []agyTurnTestLine{replace(""), editResult, overwrite, overwriteResult}, nil, proto.ChatTurnUnknown},
		{"undo edit then original write", "new", []agyTurnTestLine{agyTurnTestPlanner(1, call("write_file", pathArg+`,"Content":"old"`)), writeResult, editPlanner, editOne}, nil, proto.ChatTurnAdded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := agyTurnTestServe(t, file, tc.now, tc.lines)
			ctx := context.Background()
			value, err := s.chatTurnFile(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			got := value.(proto.ChatTurnFileResult)
			if got.Unknown != (tc.status == proto.ChatTurnUnknown) || got.New == nil || *got.New != tc.now ||
				(got.Old == nil) != (tc.old == nil) || (tc.old != nil && *got.Old != *tc.old) {
				t.Fatalf("unexpected turn versions: %+v", got)
			}
			value, err = s.chatTurnChanges(ctx, proto.ChatTurnChangesParams{
				Agent: p.Agent, Record: p.Record, File: p.File,
				Files: []proto.ChatTurnFileSpec{{Path: file, Changes: p.Changes}},
			})
			if err != nil {
				t.Fatal(err)
			}
			files := value.(proto.ChatTurnChangesResult).Files
			if len(files) != 1 || files[0].Status != tc.status {
				t.Fatalf("files = %+v, want status %s", files, tc.status)
			}
		})
	}
}

func TestAgyChatTurnPlannerLimits(t *testing.T) {
	file := path.Join(t.TempDir(), "edit.txt")
	planner := agyTurnTestPlanner(4, fmt.Sprintf(`{"name":"edit_file","args":{"Path":%q,"Target":"old","Replacement":"new"}}`, file))
	result := agyTurnTestResult(5, "DONE", "Made 1 replacement")
	lines := func(n int) agyTurnTestLine { return agyTurnTestLine{text: strings.Repeat("{}\n", n)} }
	const budget = 16 << 20
	bytesBefore := func(n int) agyTurnTestLine { return agyTurnTestLine{text: strings.Repeat(" ", n-1) + "\n"} }
	for _, tc := range []struct {
		name  string
		lines []agyTurnTestLine
		known bool
	}{
		{"256 lines before", []agyTurnTestLine{planner, lines(255), result}, true},
		{"257 lines before", []agyTurnTestLine{planner, lines(256), result}, false},
		{"16 lines after", []agyTurnTestLine{result, lines(15), planner}, true},
		{"17 lines after", []agyTurnTestLine{result, lines(16), planner}, false},
		{"byte limit", []agyTurnTestLine{planner, bytesBefore(budget - len(planner.text)), result}, true},
		{"past byte limit", []agyTurnTestLine{planner, bytesBefore(budget - len(planner.text) + 1), result}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := agyTurnTestServe(t, file, "new", tc.lines)
			value, err := s.chatTurnFile(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			got := value.(proto.ChatTurnFileResult)
			if got.Unknown == tc.known || (tc.known && (got.Old == nil || *got.Old != "old")) {
				t.Fatalf("result = %+v, want known=%t", got, tc.known)
			}
		})
	}
}

func TestAgyChatTurnLargeRestoredContent(t *testing.T) {
	file := path.Join(t.TempDir(), "edit.txt")
	const targetSize = 4096
	count := maxChatTurnContent/targetSize + 1
	planner := agyTurnTestPlanner(4, fmt.Sprintf(`{"name":"edit_file","args":{"Path":%q,"Target":%q,"Replacement":"x"}}`, file, strings.Repeat("y", targetSize)))
	result := agyTurnTestResult(5, "DONE", fmt.Sprintf("Made %d replacements", count))
	now := strings.Repeat("x", count)
	s, p := agyTurnTestServe(t, file, now, []agyTurnTestLine{planner, result})
	value, err := s.chatTurnFile(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	got := value.(proto.ChatTurnFileResult)
	if got.Unknown || !got.Truncated || got.Old != nil || got.New == nil || *got.New != now {
		t.Fatalf("result = %+v, want known turn with truncated old side", got)
	}
}
