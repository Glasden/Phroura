package helper

import (
	"strings"

	"phroura/internal/proto"
)

// claudeSubagentChat reads the record of one of Claude Code's own subagents for a
// Chat the user opened on it (§6.13, ADR-0044). It is the conversation's reader but
// for what its file is and which lines are its own: all of a subagent's are
// sidechain, which a conversation's reader passes over. It tells no model
// settings, and a subagent's record has no background work beside it nor usage
// that is the conversation's, so none of those come of it.
type claudeSubagentChat struct{ claudeAgent }

func (claudeAgent) ChatSubagentReader() chatReader { return claudeSubagentChat{} }

func (claudeSubagentChat) ChatPath(name string) bool {
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	return spec.SubagentTranscript(name) != ""
}

func (claudeSubagentChat) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	rows, meta, _ := claudeChatRecord(line, true)
	return claudeHarnessRows(rows), meta, nil
}

// The two messages a workflow's harness opens each of its agents' records with
// (2.1.322): the request of the conversation's user, relayed, and the task its
// script worked out. Each is a line of framing, then the text, every line of it
// two spaces in.
const (
	claudeHarnessRequest = "[Workflow harness — user request]"
	claudeHarnessTask    = "[Workflow harness — computed task]"
)

// claudeHarnessRows takes the harness's framing off a workflow agent's first
// messages: the relayed request goes, as it is the conversation's, and of the task
// what is left is its text as the script gave it.
func claudeHarnessRows(rows []proto.ChatRow) []proto.ChatRow {
	out := rows[:0]
	for _, r := range rows {
		if r.Kind == proto.ChatKindUser {
			switch {
			case strings.HasPrefix(r.Text, claudeHarnessRequest):
				continue
			case strings.HasPrefix(r.Text, claudeHarnessTask):
				_, task, _ := strings.Cut(r.Text, "\n")
				lines := strings.Split(task, "\n")
				for i, line := range lines {
					lines[i] = strings.TrimPrefix(line, "  ")
				}
				if r.Text = strings.Join(lines, "\n"); strings.TrimSpace(r.Text) == "" {
					continue
				}
			}
		}
		out = append(out, r)
	}
	return out
}
