package proto

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestChatArtifactVector: the agy row of protocol.md §6.13 that writes a plan in its
// brain decodes to a call in the agent's own directory, with the artifact's path,
// summary and request for review (ADR-0110 §8).
func TestChatArtifactVector(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	var line string
	for _, l := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(l, "{\"offset\"") && strings.Contains(l, "\"artifact\"") {
			line = l
		}
	}
	var row ChatRow
	if err := json.Unmarshal([]byte(line), &row); err != nil {
		t.Fatalf("%v in %q", err, line)
	}
	if !row.AgentDir || row.Artifact == nil || !row.Artifact.Valid() || !row.Artifact.Feedback ||
		row.Artifact.Path != row.Summary || row.Artifact.Summary == "" {
		t.Fatalf("decoded %+v %+v", row, row.Artifact)
	}
	back, _ := json.Marshal(row)
	var again ChatRow
	if err := json.Unmarshal(back, &again); err != nil || *again.Artifact != *row.Artifact || !again.AgentDir {
		t.Fatalf("round trip %s", back)
	}
}

// TestChatArtifactValid: a path that isn't clean and absolute, or text not fit to
// show, isn't an artifact's.
func TestChatArtifactValid(t *testing.T) {
	for _, a := range []ChatArtifact{
		{Path: ""}, {Path: "plan.md"}, {Path: "/a/../plan.md"}, {Path: "/a/plan.md/"},
		{Path: "/a/\x1b[31mplan.md"}, {Path: "/a/plan.md", Summary: "two\nlines"},
		{Path: "/a/plan.md", Summary: strings.Repeat("é", MaxChatArtifactSummary+1)},
		{Path: "/" + strings.Repeat("a", MaxChatMetaCWDBytes)},
		{Path: "/a/\u200dplan.md"}, {Path: "/a/\u202eplan.md"}, {Path: "/a/\ufffd.md"},
	} {
		if a.Valid() {
			t.Errorf("%q valid", a.Path)
		}
	}
	if !(ChatArtifact{Path: "/a/plan.md", Summary: strings.Repeat("é", MaxChatArtifactSummary)}).Valid() {
		t.Error("a full summary isn't valid")
	}
}
