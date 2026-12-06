package helper

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func agyArtifactCall(t *testing.T, step int, tool string, args map[string]any) string {
	t.Helper()
	return string(chatImageJSON(t, map[string]any{
		"type": "PLANNER_RESPONSE", "step_index": step,
		"tool_calls": []map[string]any{{"name": tool, "args": args}},
	})) + "\n"
}

func TestAgyChatArtifact(t *testing.T) {
	root := "/home/u/config/with/brain/in/its/path"
	brain := path.Join(root, "antigravity-cli", "brain")
	conversation := path.Join(brain, agyTestID)
	record := agyTranscript(root, agyTestID)
	marked := map[string]any{"UserFacing": true}
	private := map[string]any{"UserFacing": false}
	longSummary := strings.Repeat("界", proto.MaxChatArtifactSummary)
	longTarget := conversation + "/" + strings.Repeat("a", proto.MaxChatMetaCWDBytes-len(conversation)-1)
	scratch := path.Join(conversation, "scratch", "plan.md")
	top := path.Join(conversation, "plan.md")
	for _, tc := range []struct {
		name, tool, target string
		metadata           any
		agentDir, artifact bool
		summary            string
		feedback           bool
	}{
		{"marked write", "write_file", top, map[string]any{"UserFacing": true, "RequestFeedback": true, "Summary": "  Plan\n\t review\u2003" + longSummary}, true, true, "Plan review " + strings.Repeat("界", proto.MaxChatArtifactSummary-len("Plan review ")), true},
		{"explicit private", "write_file", scratch, private, true, false, "", false},
		{"private top level", "edit_file", top, private, true, false, "", false},
		{"missing user facing", "write_to_file", scratch, map[string]any{}, true, true, "", false},
		{"null user facing", "edit_file", scratch, map[string]any{"UserFacing": nil}, true, true, "", false},
		{"metadata array", "edit_file", scratch, []any{marked}, true, false, "", false},
		{"metadata string", "edit_file", scratch, "{}", true, false, "", false},
		{"top level edit", "edit_file", top, nil, true, true, "", false},
		{"scratch draft", "edit_file", scratch, nil, true, false, "", false},
		{"system file", "multi_replace_file_content", path.Join(conversation, ".system_generated", "draft.md"), nil, true, false, "", false},
		{"sidecar", "replace_file_content", top + ".metadata.json", nil, true, false, "", false},
		{"hidden", "edit_file", path.Join(conversation, ".hidden.md"), nil, true, false, "", false},
		{"marked hidden", "write_file", path.Join(conversation, ".hidden.md"), marked, true, false, "", false},
		{"marked sidecar", "write_file", top + ".metadata.json", map[string]any{}, true, false, "", false},
		{"zero width joiner", "write_file", conversation + "/a\u200db.md", marked, true, false, "", false},
		{"other conversation", "edit_file", path.Join(brain, agyRevisionSender, "plan.md"), nil, true, false, "", false},
		{"brain prefix only", "write_file", brain + "-other/plan.md", nil, false, false, "", false},
		{"workspace", "write_file", "/home/u/project/plan.md", nil, false, false, "", false},
		{"marked workspace", "write_file", "/home/u/project/plan.md", marked, false, true, "", false},
		{"read", "read_file", top, marked, false, false, "", false},
		{"relative", "write_file", "plan.md", marked, false, false, "", false},
		{"unclean", "write_file", conversation + "/scratch/../plan.md", marked, false, false, "", false},
		{"control in path", "write_file", conversation + "/bad\x00path.md", marked, true, false, "", false},
		{"control in summary", "write_file", top, map[string]any{"Summary": "Bad\x00summary"}, true, false, "", false},
		{"empty summary", "write_file", top, map[string]any{"Summary": " \n\t", "RequestFeedback": "true"}, true, true, "", false},
		{"spaces in path", "edit_file", conversation + "/plan  draft.md", nil, true, true, "", false},
		{"path at byte limit", "edit_file", longTarget, nil, true, true, "", false},
		{"path over byte limit", "edit_file", longTarget + "a", nil, true, false, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := "Path"
			if tc.tool == "write_to_file" || tc.tool == "replace_file_content" {
				key = "TargetFile"
			}
			args := map[string]any{key: tc.target}
			if tc.metadata != nil {
				args["ArtifactMetadata"] = tc.metadata
			}
			line := agyArtifactCall(t, 58, tc.tool, args)
			rows, _, _ := (agyAgent{}).ChatRecordAtPath(record, []byte(line))
			if len(rows) != 1 || rows[0].Kind != proto.ChatKindToolUse || rows[0].Tool != tc.tool {
				t.Fatal("expected one tool call")
			}
			row := rows[0]
			if row.AgentDir != tc.agentDir || (row.Artifact != nil) != tc.artifact {
				t.Fatalf("agentDir = %t, has artifact = %t", row.AgentDir, row.Artifact != nil)
			}
			if tc.artifact {
				want := proto.ChatArtifact{Path: tc.target, Summary: tc.summary, Feedback: tc.feedback}
				if !row.Artifact.Valid() || *row.Artifact != want {
					t.Fatalf("artifact = %+v, want %+v", *row.Artifact, want)
				}
			}
		})
	}
	t.Run("invalid UTF-8 in a path", func(t *testing.T) {
		line := agyArtifactCall(t, 58, "write_file", map[string]any{"Path": top, "ArtifactMetadata": marked})
		line = strings.Replace(line, "plan.md", "plan\xff.md", 1)
		rows, _, _ := (agyAgent{}).ChatRecordAtPath(record, []byte(line))
		if len(rows) != 1 || rows[0].Artifact != nil {
			t.Fatal("invalid UTF-8 produced an artifact")
		}
	})
}

// TestAgyChatArtifactExample: the agy row of protocol.md §6.13 that writes a plan is
// what the adapter makes of the call written out below.
func TestAgyChatArtifactExample(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	var want proto.ChatRow
	for _, l := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(l, "{\"offset\"") && strings.Contains(l, "\"artifact\"") {
			if err := json.Unmarshal([]byte(l), &want); err != nil {
				t.Fatal(err)
			}
		}
	}
	const conversation = "/home/u/.gemini/antigravity-cli/brain/72cc4f01-c09a-4000-a02a-3f6e97ecec25"
	line, _ := json.Marshal(map[string]any{
		"step_index": 52, "type": "PLANNER_RESPONSE", "status": "DONE",
		"tool_calls": []map[string]any{{"name": "write_file", "args": map[string]any{
			"toolSummary": "Write the implementation plan",
			"Path":        conversation + "/implementation_plan.md",
			"Content":     "# Plan\n\n1. Move the form.\n",
			"ArtifactMetadata": map[string]any{"UserFacing": true, "RequestFeedback": true,
				"Summary": "Move the login form to the new API in three steps"},
		}}},
	})
	rows, _, _ := (agyAgent{}).ChatRecordAtPath(conversation+"/.system_generated/logs/transcript_full.jsonl", line)
	if len(rows) != 1 {
		t.Fatalf("%d rows", len(rows))
	}
	got := rows[0]
	got.Offset = want.Offset
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Fatalf("got  %s\nwant %s", g, w)
	}
}

// TestAgyChatArtifactFixture: the report agy wrote in S38, a document of its
// conversation's directory that asks for review, is a call in its own directory that
// writes an artifact, its summary as agy gave it (ADR-0110 §8).
func TestAgyChatArtifactFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/agy/s38/brain/c6ef2f9d-8a4b-46e0-9e45-caf4b702c038/.system_generated/logs/transcript_full.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	const conversation = "/home/u/.gemini/antigravity-cli/brain/c6ef2f9d-8a4b-46e0-9e45-caf4b702c038"
	record := conversation + "/.system_generated/logs/transcript_full.jsonl"
	var found []proto.ChatRow
	for _, line := range bytes.Split(data, []byte("\n")) {
		rows, _, _ := (agyAgent{}).ChatRecordAtPath(record, line)
		for _, row := range rows {
			if row.Artifact != nil || row.AgentDir {
				found = append(found, row)
			}
		}
	}
	want := proto.ChatArtifact{
		Path:     conversation + "/probe_report.md",
		Summary:  "Line count report for src/add.py from the Line Counter subagent (2 lines).",
		Feedback: true,
	}
	if len(found) != 1 || found[0].Tool != "write_file" || !found[0].AgentDir || found[0].Artifact == nil || *found[0].Artifact != want {
		t.Fatalf("found %+v", found)
	}
}
